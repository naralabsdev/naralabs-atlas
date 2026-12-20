// Package model holds the webhook registration and delivery types.
package model

import (
	"encoding/json"
	"time"
)

const (
	// KindDecoded marks a delivery whose event matched a registered schema.
	KindDecoded = "decoded"
	// KindRaw marks a delivery for an event with no schema (raw topics and value).
	KindRaw = "raw"

	StatusPending   = "pending"
	StatusDelivered = "delivered"
	StatusFailed    = "failed"

	// MaxAttempts is the number of HTTP attempts before a delivery is marked failed.
	MaxAttempts = 8
)

// Endpoint is one webhook registration owned by a user.
type Endpoint struct {
	ID          string    `json:"id"`
	UserID      string    `json:"-"`
	Network     string    `json:"network"`
	URL         string    `json:"url"`
	Secret      string    `json:"-"`
	ContractIDs []string  `json:"contract_ids"`
	EventNames  []string  `json:"event_names"`
	StartLedger uint64    `json:"start_ledger"`
	Active      bool      `json:"active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// EndpointPatch changes the mutable fields of an endpoint. Nil means unchanged.
type EndpointPatch struct {
	URL         *string
	ContractIDs *[]string
	EventNames  *[]string
	Active      *bool
}

// Delivery is one outbound POST of one event to one endpoint.
type Delivery struct {
	ID             string          `json:"id"`
	EndpointID     string          `json:"endpoint_id"`
	EventID        string          `json:"event_id"`
	Network        string          `json:"network"`
	ContractID     string          `json:"contract_id"`
	Ledger         uint64          `json:"ledger"`
	Kind           string          `json:"kind"`
	Status         string          `json:"status"`
	Attempts       int             `json:"attempts"`
	LastStatusCode *int            `json:"last_status_code,omitempty"`
	LastError      string          `json:"last_error"`
	CreatedAt      time.Time       `json:"created_at"`
	DeliveredAt    *time.Time      `json:"delivered_at,omitempty"`
	Payload        json.RawMessage `json:"-"`
}

// NewDelivery is a delivery to enqueue for an event that matched an endpoint.
type NewDelivery struct {
	EndpointID string
	EventID    string
	Network    string
	ContractID string
	Ledger     uint64
	Kind       string
	Payload    []byte
}

// DueDelivery is a claimed delivery together with the endpoint it is sent to.
type DueDelivery struct {
	Delivery Delivery
	URL      string
	Secret   string
}

// Outcome records the result of one delivery attempt.
type Outcome struct {
	Status        string
	Attempts      int
	NextAttemptAt time.Time
	StatusCode    *int
	Error         string
	DeliveredAt   *time.Time
}
