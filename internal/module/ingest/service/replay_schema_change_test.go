package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	decoderservice "github.com/naralabs/naralabs-atlas/internal/module/decoder/service"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	registermodel "github.com/naralabs/naralabs-atlas/internal/module/registry/model"
	registryservice "github.com/naralabs/naralabs-atlas/internal/module/registry/service"
	"github.com/stellar/go-stellar-sdk/xdr"
)

const schemaChangeContract = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"

// registryStub returns whatever schemas the test currently publishes for the contract.
type registryStub struct {
	schemas []registermodel.EventSchema
}

func (r *registryStub) ListByContract(ctx context.Context, network, contractID string) ([]registermodel.EventSchema, error) {
	return r.schemas, nil
}

func (r *registryStub) GetEventSchema(ctx context.Context, network, contractID, eventName string, version int) (registermodel.EventSchema, error) {
	return registermodel.EventSchema{}, registryservice.ErrSchemaNotFound
}

func counterSchema(version int, param string) registermodel.EventSchema {
	body := `{"name":"counter_incremented","prefix_topics":["cntr","incr"],"data_format":"single_value","params":[{"name":"` + param + `","type":"u32","location":"data"}]}`
	return registermodel.EventSchema{
		ContractID: schemaChangeContract,
		Network:    "testnet",
		EventName:  "counter_incremented",
		Version:    version,
		SchemaBody: json.RawMessage(body),
		Status:     "published",
	}
}

// counterEvent is a stored event with real XDR topics and value, so replay can re-decode it.
func counterEvent(t *testing.T, id string, ledger uint32) model.ContractEvent {
	t.Helper()
	topic0, _ := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: ptrSymbol("cntr")})
	topic1, _ := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: ptrSymbol("incr")})
	u := xdr.Uint32(42)
	value, err := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u})
	if err != nil {
		t.Fatal(err)
	}
	return model.ContractEvent{
		ID: id, Network: "testnet", ContractID: schemaChangeContract, Ledger: ledger,
		TopicsXDR: []string{topic0, topic1}, ValueXDR: value,
	}
}

func ptrSymbol(s string) *xdr.ScSymbol {
	sym := xdr.ScSymbol(s)
	return &sym
}

// TestReplayAfterSchemaChangeUpdatesDecodedOutput checks the D2 requirement:
// after a schema change, replay over a fixed ledger range reproduces the new decoded output.
func TestReplayAfterSchemaChangeUpdatesDecodedOutput(t *testing.T) {
	registry := &registryStub{schemas: []registermodel.EventSchema{counterSchema(1, "count")}}
	decode := decoderservice.NewDecodeService(registry)
	semantic := NewSemanticEnricher(decode)

	events := &fakeEventRepo{listResult: []model.ContractEvent{counterEvent(t, "evt-1", 100)}}
	replay := NewReplayService(testConfig(), testLogger(), events, &fakeDerivedRepo{}, semantic)

	if err := replay.Run(context.Background(), 100, 100); err != nil {
		t.Fatal(err)
	}
	before := events.events[len(events.events)-1]
	if before.SchemaVersion != 1 || !strings.Contains(before.DecodedFieldsJSON, `"count"`) {
		t.Fatalf("v1 replay: version=%d fields=%s", before.SchemaVersion, before.DecodedFieldsJSON)
	}

	// Publish v2 that renames the field, then replay the same range.
	registry.schemas = []registermodel.EventSchema{counterSchema(2, "total")}
	events.listResult = []model.ContractEvent{counterEvent(t, "evt-1", 100)}
	if err := replay.Run(context.Background(), 100, 100); err != nil {
		t.Fatal(err)
	}
	after := events.events[len(events.events)-1]
	if after.SchemaVersion != 2 {
		t.Fatalf("v2 replay: schema version=%d, want 2", after.SchemaVersion)
	}
	if !strings.Contains(after.DecodedFieldsJSON, `"total"`) || strings.Contains(after.DecodedFieldsJSON, `"count"`) {
		t.Fatalf("v2 replay did not update decoded fields: %s", after.DecodedFieldsJSON)
	}
}

// ListDecodableByContract mirrors ListByContract for the decoder's schema lookup.
func (r *registryStub) ListDecodableByContract(ctx context.Context, network, contractID string) ([]registermodel.EventSchema, error) {
	return r.ListByContract(ctx, network, contractID)
}
