package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ingestmodel "github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
)

var testNow = time.Unix(1_800_000_100, 0).UTC()

const (
	contractA = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
	contractB = "CAVZBJSSENTMZJW3K2PR66FTBPJTZBPRGO3PDFOVJYMHITFHTPKFCKYP"
)

func decodedEvent(id string, ledger uint32, contract string) ingestmodel.ContractEvent {
	return ingestmodel.ContractEvent{
		ID:                id,
		Network:           "testnet",
		ContractID:        contract,
		Ledger:            ledger,
		TxnHash:           "abc",
		TopicsJSON:        `[{"symbol":"fee"},{"address":"GA"}]`,
		ValueJSON:         `{"i128":"-5089"}`,
		SemanticDecoded:   true,
		DecodedEventName:  "fee",
		SchemaVersion:     1,
		DecodedFieldsJSON: `{"amount":"-5089"}`,
		IngestedAt:        time.Unix(1_800_000_000, 0).UTC(),
	}
}

func rawEvent(id string, ledger uint32, contract string) ingestmodel.ContractEvent {
	ev := decodedEvent(id, ledger, contract)
	ev.SemanticDecoded = false
	ev.DecodedEventName = ""
	ev.DecodedFieldsJSON = ""
	ev.TopicsJSON = `[{"symbol":"mint"},{"string":"native"}]`
	return ev
}

func endpoint(id string, start uint64, names ...string) model.Endpoint {
	return model.Endpoint{ID: id, StartLedger: start, ContractIDs: []string{contractA, contractB}, EventNames: names, Active: true}
}

func TestBuildDeliveriesDecodedAndRawPayloads(t *testing.T) {
	events := []ingestmodel.ContractEvent{decodedEvent("e1-0", 100, contractA), rawEvent("e2-0", 101, contractB)}
	out := BuildDeliveries([]model.Endpoint{endpoint("ep1", 0)}, events, testNow)
	if len(out) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(out))
	}

	if out[0].Kind != model.KindDecoded {
		t.Fatalf("first kind = %s", out[0].Kind)
	}
	var decoded struct {
		Type  string `json:"type"`
		Event struct {
			ID            string          `json:"id"`
			EventName     *string         `json:"event_name"`
			Decoded       bool            `json:"decoded"`
			SchemaVersion *uint16         `json:"schema_version"`
			DecodedFields json.RawMessage `json:"decoded_fields"`
			Topics        json.RawMessage `json:"topics"`
		} `json:"event"`
	}
	if err := json.Unmarshal(out[0].Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Type != EventTypeDecoded || !decoded.Event.Decoded || decoded.Event.ID != "e1-0" {
		t.Fatalf("decoded body = %+v", decoded)
	}
	if string(decoded.Event.DecodedFields) != `{"amount":"-5089"}` {
		t.Fatalf("decoded_fields = %s", decoded.Event.DecodedFields)
	}
	if decoded.Event.Topics != nil {
		t.Fatalf("decoded payload should not carry raw topics: %s", decoded.Event.Topics)
	}

	if out[1].Kind != model.KindRaw {
		t.Fatalf("second kind = %s", out[1].Kind)
	}
	var raw map[string]any
	if err := json.Unmarshal(out[1].Payload, &raw); err != nil {
		t.Fatal(err)
	}
	ev := raw["event"].(map[string]any)
	if raw["type"] != EventTypeRaw || ev["decoded"] != false {
		t.Fatalf("raw body = %v", raw)
	}
	if _, ok := ev["decoded_fields"]; ok {
		t.Fatal("raw payload must not carry decoded_fields")
	}
	if ev["topics"] == nil || ev["value"] == nil {
		t.Fatalf("raw payload missing topics or value: %v", ev)
	}
	if ev["event_name"] != "mint" {
		t.Fatalf("raw event_name = %v, want first topic symbol", ev["event_name"])
	}
}

func TestBuildDeliveriesRespectsStartLedgerContractAndNames(t *testing.T) {
	events := []ingestmodel.ContractEvent{
		decodedEvent("old-0", 50, contractA),    // at or before start ledger: skipped
		decodedEvent("new-0", 101, contractA),   // matches
		decodedEvent("other-0", 101, contractB), // contract not in this endpoint's list
	}
	ep := endpoint("ep1", 100, "fee")
	ep.ContractIDs = []string{contractA}

	out := BuildDeliveries([]model.Endpoint{ep}, events, testNow)
	if len(out) != 1 || out[0].EventID != "new-0" {
		t.Fatalf("deliveries = %+v, want only new-0", out)
	}

	// Event name filter: transfer is not in the list, so no delivery.
	ev := decodedEvent("t-0", 200, contractA)
	ev.TopicsJSON = `[{"symbol":"transfer"}]`
	if got := BuildDeliveries([]model.Endpoint{ep}, []ingestmodel.ContractEvent{ev}, testNow); len(got) != 0 {
		t.Fatalf("name filter let through %d deliveries", len(got))
	}
}

func TestBuildDeliveriesOneRowPerEndpointAndEvent(t *testing.T) {
	events := []ingestmodel.ContractEvent{decodedEvent("e-0", 10, contractA)}
	out := BuildDeliveries([]model.Endpoint{endpoint("ep1", 0), endpoint("ep2", 0)}, events, testNow)
	if len(out) != 2 || out[0].EndpointID == out[1].EndpointID {
		t.Fatalf("deliveries = %+v", out)
	}
}

func TestFirstTopicSymbol(t *testing.T) {
	cases := map[string]string{
		`[{"symbol":"fee"},{"address":"GA"}]`: "fee",
		`[{"address":"GA"}]`:                  "",
		`not json`:                            "",
		``:                                    "",
	}
	for in, want := range cases {
		if got := firstTopicSymbol(in); got != want {
			t.Errorf("firstTopicSymbol(%q) = %q, want %q", in, got, want)
		}
	}
}

type fakeStorage struct {
	endpoints []model.Endpoint
	inserted  []model.NewDelivery
}

func (f *fakeStorage) ListActiveEndpoints(context.Context, string) ([]model.Endpoint, error) {
	return f.endpoints, nil
}

func (f *fakeStorage) InsertDeliveries(_ context.Context, items []model.NewDelivery) error {
	f.inserted = append(f.inserted, items...)
	return nil
}

func TestEnqueuerWritesMatchingDeliveries(t *testing.T) {
	store := &fakeStorage{endpoints: []model.Endpoint{endpoint("ep1", 0, "fee")}}
	e := NewEnqueuer(store)
	if err := e.Enqueue(context.Background(), "testnet", []ingestmodel.ContractEvent{decodedEvent("e-0", 5, contractA)}); err != nil {
		t.Fatal(err)
	}
	if len(store.inserted) != 1 {
		t.Fatalf("inserted = %d", len(store.inserted))
	}
	if err := e.Enqueue(context.Background(), "testnet", nil); err != nil {
		t.Fatal(err)
	}
}
