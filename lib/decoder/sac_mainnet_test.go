package decoder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type sacSample struct {
	Name       string            `json:"name"`
	Shape      string            `json:"shape"`
	ContractID string            `json:"contract_id"`
	Topics     []json.RawMessage `json:"topics"`
	Value      json.RawMessage   `json:"value"`
}

type sacSchemaRow struct {
	Version    int             `json:"version"`
	Name       string          `json:"name"`
	SchemaBody json.RawMessage `json:"schema_body"`
}

func repoTestdata(t *testing.T, rel string) []byte {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "testdata", rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return raw
}

// TestSACSchemasDecodeRealMainnetEvents runs the production decoder over real
// mainnet Stellar Asset Contract events. Each sample must decode with the
// schema of its own name and value shape, and no other schema may decode it.
func TestSACSchemasDecodeRealMainnetEvents(t *testing.T) {
	var samples []sacSample
	if err := json.Unmarshal(repoTestdata(t, "decoder/sac/mainnet_samples.json"), &samples); err != nil {
		t.Fatal(err)
	}
	var schemas []sacSchemaRow
	if err := json.Unmarshal(repoTestdata(t, "registry/sac/sac_event_schemas.json"), &schemas); err != nil {
		t.Fatal(err)
	}
	if len(samples) == 0 || len(schemas) == 0 {
		t.Fatal("empty fixtures")
	}

	for _, s := range samples {
		var matches []int
		for _, sch := range schemas {
			res := DecodeEvent(s.Topics, s.Value, sch.SchemaBody, "")
			if res.DecodeStatus == "decoded" {
				matches = append(matches, sch.Version)
			}
		}
		if len(matches) != 1 {
			t.Fatalf("%s/%s on %s: decoded by schema versions %v, want exactly one", s.Name, s.Shape, s.ContractID, matches)
		}
		want := expectedVersion(s.Name, s.Shape)
		if matches[0] != want {
			t.Fatalf("%s/%s: decoded by version %d, want %d", s.Name, s.Shape, matches[0], want)
		}
	}
}

// TestSACSchemaFieldsMatchChainValues checks decoded fields against the raw value
// so a wrong param location or index would fail the test.
func TestSACSchemaFieldsMatchChainValues(t *testing.T) {
	var samples []sacSample
	if err := json.Unmarshal(repoTestdata(t, "decoder/sac/mainnet_samples.json"), &samples); err != nil {
		t.Fatal(err)
	}
	var schemas []sacSchemaRow
	if err := json.Unmarshal(repoTestdata(t, "registry/sac/sac_event_schemas.json"), &schemas); err != nil {
		t.Fatal(err)
	}
	bodyFor := func(version int) json.RawMessage {
		for _, s := range schemas {
			if s.Version == version {
				return s.SchemaBody
			}
		}
		t.Fatalf("no schema version %d", version)
		return nil
	}

	for _, s := range samples {
		res := DecodeEvent(s.Topics, s.Value, bodyFor(expectedVersion(s.Name, s.Shape)), "")
		if res.DecodeStatus != "decoded" {
			t.Fatalf("%s/%s not decoded", s.Name, s.Shape)
		}
		asset, _ := res.Fields["asset"].(string)
		if asset == "" {
			t.Fatalf("%s: asset topic missing", s.Name)
		}
		if _, ok := res.Fields["amount"]; s.Name != "set_authorized" && !ok {
			t.Fatalf("%s: amount missing", s.Name)
		}
		if s.Name == "set_authorized" {
			if _, ok := res.Fields["authorize"].(bool); !ok {
				t.Fatalf("set_authorized: authorize not bool: %v", res.Fields["authorize"])
			}
		}
		if s.Name == "approve" {
			if _, ok := res.Fields["live_until_ledger"]; !ok {
				t.Fatal("approve: live_until_ledger missing")
			}
		}
		if s.Name == "transfer" || s.Name == "mint" || s.Name == "burn" || s.Name == "clawback" {
			if want := chainAmount(t, s.Value, s.Shape); res.Fields["amount"] != want {
				t.Fatalf("%s/%s amount %v, chain %v", s.Name, s.Shape, res.Fields["amount"], want)
			}
		}
	}
}

func expectedVersion(name, shape string) int {
	switch name + "/" + shape {
	case "transfer/i128":
		return 1
	case "transfer/map":
		return 2
	case "mint/i128":
		return 3
	case "mint/map":
		return 4
	case "burn/i128":
		return 5
	case "clawback/i128":
		return 6
	case "approve/vec":
		return 7
	case "set_authorized/bool":
		return 8
	}
	return -1
}

// chainAmount reads the i128 amount straight from the raw value, independent of the decoder.
func chainAmount(t *testing.T, value json.RawMessage, shape string) any {
	t.Helper()
	if shape == "i128" {
		var doc struct {
			I128 string `json:"i128"`
		}
		if err := json.Unmarshal(value, &doc); err != nil || doc.I128 == "" {
			t.Fatalf("raw i128 value: %v", err)
		}
		return doc.I128
	}
	var doc struct {
		Map struct {
			Entries []struct {
				K struct {
					Symbol string `json:"symbol"`
				} `json:"k"`
				V struct {
					I128 string `json:"i128"`
				} `json:"v"`
			} `json:"entries"`
		} `json:"map"`
	}
	if err := json.Unmarshal(value, &doc); err != nil {
		t.Fatalf("raw map value: %v", err)
	}
	for _, e := range doc.Map.Entries {
		if e.K.Symbol == "amount" {
			return e.V.I128
		}
	}
	t.Fatal("raw map has no amount entry")
	return nil
}
