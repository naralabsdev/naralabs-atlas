package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	registermodel "github.com/naralabs/naralabs-atlas/internal/module/registry/model"
	registryservice "github.com/naralabs/naralabs-atlas/internal/module/registry/service"
)

// versionedLookup mirrors the registry: ListByContract keeps only the newest
// version per event name (DISTINCT ON), while ListDecodableByContract returns
// every published version. The decoder must use the second one.
type versionedLookup struct {
	all []registermodel.EventSchema
}

func (v *versionedLookup) ListByContract(_ context.Context, _, _ string) ([]registermodel.EventSchema, error) {
	newest := map[string]registermodel.EventSchema{}
	var order []string
	for _, s := range v.all {
		cur, ok := newest[s.EventName]
		if !ok {
			order = append(order, s.EventName)
		}
		if !ok || s.Version > cur.Version {
			newest[s.EventName] = s
		}
	}
	out := make([]registermodel.EventSchema, 0, len(order))
	for _, name := range order {
		out = append(out, newest[name])
	}
	return out, nil
}

func (v *versionedLookup) ListDecodableByContract(_ context.Context, _, _ string) ([]registermodel.EventSchema, error) {
	return v.all, nil
}

func (v *versionedLookup) GetEventSchema(_ context.Context, _, _, _ string, _ int) (registermodel.EventSchema, error) {
	return registermodel.EventSchema{}, registryservice.ErrSchemaNotFound
}

// TestDecodeTriesEveryPublishedVersionOfAnEventName guards against a regression
// where only the newest version per event name was tried. Real mainnet SAC
// transfers come in two shapes (i128 data and map data) registered as two
// versions of "transfer"; each shape must decode.
func TestDecodeTriesEveryPublishedVersionOfAnEventName(t *testing.T) {
	var bodies []struct {
		Version    int             `json:"version"`
		Name       string          `json:"name"`
		SchemaBody json.RawMessage `json:"schema_body"`
	}
	if err := json.Unmarshal(readRepoFile(t, "testdata/registry/sac/sac_event_schemas.json"), &bodies); err != nil {
		t.Fatal(err)
	}
	var all []registermodel.EventSchema
	for _, b := range bodies {
		all = append(all, registermodel.EventSchema{
			ContractID: "CAPDSTUB",
			Network:    "mainnet",
			EventName:  b.Name,
			Version:    b.Version,
			SchemaBody: b.SchemaBody,
			Status:     "published",
		})
	}
	svc := NewDecodeService(&versionedLookup{all: all})

	var samples []struct {
		Name   string            `json:"name"`
		Shape  string            `json:"shape"`
		Topics []json.RawMessage `json:"topics"`
		Value  json.RawMessage   `json:"value"`
	}
	if err := json.Unmarshal(readRepoFile(t, "testdata/decoder/sac/mainnet_samples.json"), &samples); err != nil {
		t.Fatal(err)
	}

	wantVersion := map[string]int{
		"transfer/i128": 1, "transfer/map": 2, "mint/i128": 3, "mint/map": 4,
		"burn/i128": 5, "clawback/i128": 6, "approve/vec": 7, "set_authorized/bool": 8,
	}
	for _, s := range samples {
		res, err := svc.Decode(context.Background(), DecodeEventInput{
			Network:    "mainnet",
			ContractID: "CAPDSTUB",
			TopicsJSON: s.Topics,
			ValueJSON:  s.Value,
		})
		if err != nil {
			t.Fatalf("%s/%s: %v", s.Name, s.Shape, err)
		}
		if res.DecodeStatus != "decoded" {
			t.Fatalf("%s/%s stayed %s; only the newest version per name was tried", s.Name, s.Shape, res.DecodeStatus)
		}
		if want := wantVersion[s.Name+"/"+s.Shape]; res.SchemaVersion != want {
			t.Fatalf("%s/%s decoded with version %d, want %d", s.Name, s.Shape, res.SchemaVersion, want)
		}
	}
}

func readRepoFile(t *testing.T, rel string) []byte {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return raw
}
