package service

import (
	"context"
	"encoding/json"
	"time"

	ingestmodel "github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
)

const (
	EventTypeDecoded = "event.decoded"
	EventTypeRaw     = "event.raw"
)

// Storage is the part of the repository the enqueuer needs.
type Storage interface {
	ListActiveEndpoints(ctx context.Context, network string) ([]model.Endpoint, error)
	InsertDeliveries(ctx context.Context, items []model.NewDelivery) error
}

// Enqueuer matches newly stored events to active endpoints and writes their
// deliveries. The ingest worker calls it after the events are stored.
type Enqueuer struct {
	store Storage
}

func NewEnqueuer(store Storage) *Enqueuer {
	return &Enqueuer{store: store}
}

// Enqueue writes deliveries for events that match an active endpoint.
func (e *Enqueuer) Enqueue(ctx context.Context, network string, events []ingestmodel.ContractEvent) error {
	if len(events) == 0 {
		return nil
	}
	endpoints, err := e.store.ListActiveEndpoints(ctx, network)
	if err != nil {
		return err
	}
	if len(endpoints) == 0 {
		return nil
	}
	return e.store.InsertDeliveries(ctx, BuildDeliveries(endpoints, events, time.Now().UTC()))
}

// BuildDeliveries returns one delivery per (endpoint, event) pair that matches.
// An event matches when it is in a ledger after the endpoint's start ledger,
// its contract is in the endpoint's list, and, if the endpoint lists event
// names, its first topic symbol is one of them.
// now is the creation time written into each body.
func BuildDeliveries(endpoints []model.Endpoint, events []ingestmodel.ContractEvent, now time.Time) []model.NewDelivery {
	var out []model.NewDelivery
	for _, ev := range events {
		symbol := firstTopicSymbol(ev.TopicsJSON)
		kind, render := buildPayload(ev, symbol, now)
		for _, ep := range endpoints {
			if uint64(ev.Ledger) <= ep.StartLedger {
				continue
			}
			if !contains(ep.ContractIDs, ev.ContractID) {
				continue
			}
			if len(ep.EventNames) > 0 && !contains(ep.EventNames, symbol) {
				continue
			}
			out = append(out, model.NewDelivery{
				EndpointID: ep.ID,
				EventID:    ev.ID,
				Network:    ev.Network,
				ContractID: ev.ContractID,
				Ledger:     uint64(ev.Ledger),
				Kind:       kind,
				Payload:    render(ep),
			})
		}
	}
	return out
}

type eventBody struct {
	ID          string          `json:"id"`
	Ledger      uint32          `json:"ledger"`
	ContractID  string          `json:"contract_id"`
	TxnHash     string          `json:"txn_hash"`
	EventName   *string         `json:"event_name"`
	Decoded     bool            `json:"decoded"`
	SchemaVer   *uint16         `json:"schema_version,omitempty"`
	DecodedFlds json.RawMessage `json:"decoded_fields,omitempty"`
	Topics      json.RawMessage `json:"topics,omitempty"`
	Value       json.RawMessage `json:"value,omitempty"`
}

type envelope struct {
	Type       string    `json:"type"`
	Network    string    `json:"network"`
	EndpointID string    `json:"endpoint_id"`
	CreatedAt  time.Time `json:"created_at"`
	Event      eventBody `json:"event"`
}

// buildPayload returns the delivery kind and a function that renders the body
// for one endpoint. The endpoint ID is part of the body, so rendering is per
// endpoint.
func buildPayload(ev ingestmodel.ContractEvent, symbol string, now time.Time) (string, func(model.Endpoint) []byte) {
	decoded := ev.SemanticDecoded && ev.DecodedFieldsJSON != "" && json.Valid([]byte(ev.DecodedFieldsJSON))

	name := symbol
	if ev.DecodedEventName != "" {
		name = ev.DecodedEventName
	}
	var namePtr *string
	if name != "" {
		namePtr = &name
	}

	body := eventBody{
		ID:         ev.ID,
		Ledger:     ev.Ledger,
		ContractID: ev.ContractID,
		TxnHash:    ev.TxnHash,
		EventName:  namePtr,
		Decoded:    decoded,
	}

	kind := model.KindRaw
	eventType := EventTypeRaw
	if decoded {
		kind = model.KindDecoded
		eventType = EventTypeDecoded
		body.DecodedFlds = json.RawMessage(ev.DecodedFieldsJSON)
		if ev.SchemaVersion > 0 {
			v := ev.SchemaVersion
			body.SchemaVer = &v
		}
	} else {
		body.Topics = json.RawMessage(nonEmptyJSON(ev.TopicsJSON, "[]"))
		body.Value = json.RawMessage(nonEmptyJSON(ev.ValueJSON, "null"))
	}

	render := func(ep model.Endpoint) []byte {
		raw, _ := json.Marshal(envelope{
			Type:       eventType,
			Network:    ev.Network,
			EndpointID: ep.ID,
			CreatedAt:  now,
			Event:      body,
		})
		return raw
	}
	return kind, render
}

// firstTopicSymbol returns the symbol of the first topic, which is how event
// names are defined on Soroban (for example "fee" or "transfer"). It returns ""
// when the first topic is not a symbol.
func firstTopicSymbol(topicsJSON string) string {
	var topics []map[string]any
	if err := json.Unmarshal([]byte(topicsJSON), &topics); err != nil || len(topics) == 0 {
		return ""
	}
	s, _ := topics[0]["symbol"].(string)
	return s
}

func nonEmptyJSON(value, fallback string) string {
	if value != "" && json.Valid([]byte(value)) {
		return value
	}
	return fallback
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
