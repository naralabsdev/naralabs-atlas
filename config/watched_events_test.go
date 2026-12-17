package config

import "testing"

func TestWatchedEventNamesParsesCSV(t *testing.T) {
	cfg := &Config{}
	cfg.Ingest.WatchedEvents = " fee, transfer ,"
	got := cfg.WatchedEventNames()
	if len(got) != 2 || got[0] != "fee" || got[1] != "transfer" {
		t.Fatalf("got %v", got)
	}
}

func TestValidateWatchedEventsLimits(t *testing.T) {
	if err := validateWatchedEvents([]string{"a", "b", "c", "d", "e"}); err != nil {
		t.Fatalf("five names should be allowed: %v", err)
	}
	if err := validateWatchedEvents([]string{"a", "b", "c", "d", "e", "f"}); err == nil {
		t.Fatal("six names must be rejected")
	}
	if err := validateWatchedEvents([]string{"bad-name"}); err == nil {
		t.Fatal("names with dashes must be rejected")
	}
	long := "abcdefghijklmnopqrstuvwxyz0123456789"
	if err := validateWatchedEvents([]string{long}); err == nil {
		t.Fatal("names over 32 characters must be rejected")
	}
}
