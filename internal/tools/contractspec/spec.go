package contractspec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Param is one field of an Atlas event schema body (see docs/sep-0048-naralabs-schema-format.md).
type Param struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Location string `json:"location"`
}

// SchemaBody is the Atlas event schema JSON stored in event_schemas.schema_body.
type SchemaBody struct {
	Name         string   `json:"name"`
	PrefixTopics []string `json:"prefix_topics,omitempty"`
	DataFormat   string   `json:"data_format"`
	Params       []Param  `json:"params"`
}

// Skipped records an event from the spec that could not be converted faithfully.
type Skipped struct {
	Name   string
	Reason string
}

// ParseSpecEntries decodes the concatenated XDR ScSpecEntry records of a contractspecv0 section.
func ParseSpecEntries(section []byte) ([]xdr.ScSpecEntry, error) {
	var out []xdr.ScSpecEntry
	pos := 0
	for pos < len(section) {
		var entry xdr.ScSpecEntry
		r := bytes.NewReader(section[pos:])
		n, err := xdr.Unmarshal(r, &entry)
		if err != nil {
			return nil, fmt.Errorf("decode spec entry at offset %d: %w", pos, err)
		}
		if n <= 0 {
			return nil, fmt.Errorf("decode spec entry at offset %d: no progress", pos)
		}
		out = append(out, entry)
		pos += n
	}
	return out, nil
}

// EventSchemas converts every SEP-0048 event entry into an Atlas schema body.
// Events whose parameter types or layout Atlas cannot decode faithfully are
// returned in skipped with the reason, never converted approximately.
func EventSchemas(entries []xdr.ScSpecEntry) ([]SchemaBody, []Skipped) {
	var bodies []SchemaBody
	var skipped []Skipped
	for _, entry := range entries {
		if entry.Kind != xdr.ScSpecEntryKindScSpecEntryEventV0 {
			continue
		}
		ev := entry.MustEventV0()
		body, reason := convertEvent(ev)
		if reason != "" {
			skipped = append(skipped, Skipped{Name: string(ev.Name), Reason: reason})
			continue
		}
		bodies = append(bodies, body)
	}
	return bodies, skipped
}

func convertEvent(ev xdr.ScSpecEventV0) (SchemaBody, string) {
	name := string(ev.Name)
	if name == "" {
		return SchemaBody{}, "empty event name"
	}

	body := SchemaBody{Name: name}
	for _, t := range ev.PrefixTopics {
		body.PrefixTopics = append(body.PrefixTopics, string(t))
	}

	switch ev.DataFormat {
	case xdr.ScSpecEventDataFormatScSpecEventDataFormatSingleValue:
		body.DataFormat = "single_value"
	case xdr.ScSpecEventDataFormatScSpecEventDataFormatVec:
		body.DataFormat = "vec"
	case xdr.ScSpecEventDataFormatScSpecEventDataFormatMap:
		body.DataFormat = "map"
	default:
		return SchemaBody{}, fmt.Sprintf("unknown data format %d", ev.DataFormat)
	}

	dataParams := 0
	for _, p := range ev.Params {
		typ, ok := atlasType(p.Type.Type)
		if !ok {
			return SchemaBody{}, fmt.Sprintf("param %s has unsupported type %s", p.Name, p.Type.Type.String())
		}
		var location string
		switch p.Location {
		case xdr.ScSpecEventParamLocationV0ScSpecEventParamLocationData:
			location = "data"
			dataParams++
		case xdr.ScSpecEventParamLocationV0ScSpecEventParamLocationTopicList:
			location = "topic"
		default:
			return SchemaBody{}, fmt.Sprintf("param %s has unknown location %d", p.Name, p.Location)
		}
		body.Params = append(body.Params, Param{Name: string(p.Name), Type: typ, Location: location})
	}

	// SEP-0048 single_value carries exactly one data value; vec and map carry several.
	if body.DataFormat == "single_value" && dataParams > 1 {
		return SchemaBody{}, "single_value event declares more than one data param"
	}
	return body, ""
}

// atlasType maps a SEP-0048 scalar type to the type names the Atlas decoder
// understands. Compound types (vec, map, tuple, option, UDT, ...) are rejected
// because the decoder does not yet read them faithfully.
func atlasType(t xdr.ScSpecType) (string, bool) {
	switch t {
	case xdr.ScSpecTypeScSpecTypeBool:
		return "bool", true
	case xdr.ScSpecTypeScSpecTypeU32:
		return "u32", true
	case xdr.ScSpecTypeScSpecTypeI32:
		return "i32", true
	case xdr.ScSpecTypeScSpecTypeU64:
		return "u64", true
	case xdr.ScSpecTypeScSpecTypeI64:
		return "i64", true
	case xdr.ScSpecTypeScSpecTypeTimepoint:
		return "timepoint", true
	case xdr.ScSpecTypeScSpecTypeDuration:
		return "duration", true
	case xdr.ScSpecTypeScSpecTypeU128:
		return "u128", true
	case xdr.ScSpecTypeScSpecTypeI128:
		return "i128", true
	case xdr.ScSpecTypeScSpecTypeU256:
		return "u256", true
	case xdr.ScSpecTypeScSpecTypeI256:
		return "i256", true
	case xdr.ScSpecTypeScSpecTypeBytes:
		return "bytes", true
	case xdr.ScSpecTypeScSpecTypeString:
		return "string", true
	case xdr.ScSpecTypeScSpecTypeSymbol:
		return "symbol", true
	case xdr.ScSpecTypeScSpecTypeAddress:
		return "address", true
	}
	return "", false
}

// MarshalJSON-compatible canonical form of a schema body, one line.
func (b SchemaBody) JSON() (string, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}
