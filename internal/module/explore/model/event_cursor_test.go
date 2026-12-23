package model

import (
	"errors"
	"testing"
	"time"
)

func TestEventCursorRoundTrip(t *testing.T) {
	want := EventCursor{
		IngestedAt: time.Date(2026, 12, 23, 4, 17, 46, 123000000, time.UTC),
		Ledger:     61234567,
		ID:         "0000000000000000001-0",
	}
	got, err := DecodeEventCursor(EncodeEventCursor(want))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.IngestedAt.Equal(want.IngestedAt) || got.Ledger != want.Ledger || got.ID != want.ID {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestDecodeEventCursorRejectsMalformed(t *testing.T) {
	cases := map[string]string{
		"not base64":  "!!!",
		"not json":    "bm90LWpzb24", // "not-json"
		"missing id":  EncodeEventCursor(EventCursor{IngestedAt: time.Now(), Ledger: 1}),
		"zero ledger": EncodeEventCursor(EventCursor{IngestedAt: time.Now(), ID: "x"}),
		"zero time":   EncodeEventCursor(EventCursor{Ledger: 1, ID: "x"}),
	}
	for name, token := range cases {
		if _, err := DecodeEventCursor(token); !errors.Is(err, ErrInvalidEventCursor) {
			t.Errorf("%s: err = %v, want ErrInvalidEventCursor", name, err)
		}
	}
}
