package model

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

var ErrInvalidEventCursor = errors.New("invalid event cursor")

// EventCursor is the position of the last event on a page. Events are listed
// newest first by (ingested_at, ledger, id), so the next page holds every event
// strictly before this position. Unlike an offset, it does not need a count.
type EventCursor struct {
	IngestedAt time.Time `json:"t"`
	Ledger     uint32    `json:"l"`
	ID         string    `json:"i"`
}

// EncodeEventCursor returns an opaque token for c. Clients must not parse it.
func EncodeEventCursor(c EventCursor) string {
	raw, _ := json.Marshal(c) // plain fields; Marshal cannot fail here
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeEventCursor parses a token from EncodeEventCursor.
func DecodeEventCursor(token string) (EventCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return EventCursor{}, ErrInvalidEventCursor
	}
	var c EventCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return EventCursor{}, ErrInvalidEventCursor
	}
	if c.IngestedAt.IsZero() || c.Ledger == 0 || c.ID == "" {
		return EventCursor{}, ErrInvalidEventCursor
	}
	return c, nil
}

// EventsCursorPage is one page of events without a total count. NextCursor is
// empty when there is no further page.
type EventsCursorPage struct {
	Items      []EventItem `json:"items"`
	PageSize   int         `json:"page_size"`
	NextCursor string      `json:"next_cursor,omitempty"`
}
