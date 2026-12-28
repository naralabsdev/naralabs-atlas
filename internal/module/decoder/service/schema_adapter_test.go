package service

import (
	"context"
	"errors"
	"testing"

	registermodel "github.com/naralabs/naralabs-atlas/internal/module/registry/model"
)

type countingSchemaReader struct {
	calls int
	err   error
}

func (c *countingSchemaReader) ListByContract(context.Context, string, string) ([]registermodel.EventSchema, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	return []registermodel.EventSchema{{}}, nil
}

func (c *countingSchemaReader) GetEventSchema(context.Context, string, string, string, int) (registermodel.EventSchema, error) {
	return registermodel.EventSchema{}, nil
}

// Decoding runs per event, so repeated lookups for one contract must hit the
// database once within the TTL.
func TestSchemaAdapterCachesListByContract(t *testing.T) {
	repo := &countingSchemaReader{}
	a := NewSchemaRepositoryAdapter(repo)
	for i := 0; i < 1000; i++ {
		if _, err := a.ListByContract(context.Background(), "testnet", "C1"); err != nil {
			t.Fatal(err)
		}
	}
	if repo.calls != 1 {
		t.Fatalf("db calls=%d, want 1", repo.calls)
	}
}

// Errors must not be cached, so a transient failure is retried on the next event.
func TestSchemaAdapterDoesNotCacheErrors(t *testing.T) {
	repo := &countingSchemaReader{err: errors.New("db down")}
	a := NewSchemaRepositoryAdapter(repo)
	_, _ = a.ListByContract(context.Background(), "testnet", "C1")
	repo.err = nil
	if _, err := a.ListByContract(context.Background(), "testnet", "C1"); err != nil {
		t.Fatalf("retry after error failed: %v", err)
	}
	if repo.calls != 2 {
		t.Fatalf("db calls=%d, want 2", repo.calls)
	}
}

// ListDecodableByContract mirrors ListByContract for the decoder's schema lookup.
func (c *countingSchemaReader) ListDecodableByContract(ctx context.Context, network, contractID string) ([]registermodel.EventSchema, error) {
	return c.ListByContract(ctx, network, contractID)
}
