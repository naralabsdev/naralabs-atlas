package service

import (
	"context"
	"sync"
	"time"

	registermodel "github.com/naralabs/naralabs-atlas/internal/module/registry/model"
)

// schemaListTTL bounds how stale a contract's schema list can be on the ingest
// path. Decoding runs per event, so without this each event costs a database
// query. Registry changes reach ingest within this window.
const schemaListTTL = 30 * time.Second

type SchemaRepositoryAdapter struct {
	repo SchemaReader

	mu    sync.Mutex
	lists map[string]cachedSchemaList
}

type cachedSchemaList struct {
	schemas []registermodel.EventSchema
	expires time.Time
}

type SchemaReader interface {
	ListByContract(ctx context.Context, network, contractID string) ([]registermodel.EventSchema, error)
	ListDecodableByContract(ctx context.Context, network, contractID string) ([]registermodel.EventSchema, error)
	GetEventSchema(ctx context.Context, network, contractID, eventName string, version int) (registermodel.EventSchema, error)
}

func NewSchemaRepositoryAdapter(repo SchemaReader) *SchemaRepositoryAdapter {
	return &SchemaRepositoryAdapter{repo: repo, lists: make(map[string]cachedSchemaList)}
}

// ListByContract returns the contract's schemas, cached for schemaListTTL.
// Errors are not cached.
func (a *SchemaRepositoryAdapter) ListByContract(
	ctx context.Context,
	network, contractID string,
) ([]registermodel.EventSchema, error) {
	key := network + "\x00" + contractID
	now := time.Now()

	a.mu.Lock()
	if c, ok := a.lists[key]; ok && now.Before(c.expires) {
		a.mu.Unlock()
		return c.schemas, nil
	}
	a.mu.Unlock()

	schemas, err := a.repo.ListByContract(ctx, network, contractID)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if a.lists == nil {
		a.lists = make(map[string]cachedSchemaList)
	}
	a.lists[key] = cachedSchemaList{schemas: schemas, expires: now.Add(schemaListTTL)}
	a.mu.Unlock()
	return schemas, nil
}

// ListDecodableByContract returns every published schema version for the contract,
// cached for schemaListTTL. The decoder tries each version, so an event name with
// several shapes is decoded whichever shape the chain uses.
func (a *SchemaRepositoryAdapter) ListDecodableByContract(
	ctx context.Context,
	network, contractID string,
) ([]registermodel.EventSchema, error) {
	key := "decodable\x00" + network + "\x00" + contractID
	now := time.Now()

	a.mu.Lock()
	if c, ok := a.lists[key]; ok && now.Before(c.expires) {
		a.mu.Unlock()
		return c.schemas, nil
	}
	a.mu.Unlock()

	schemas, err := a.repo.ListDecodableByContract(ctx, network, contractID)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if a.lists == nil {
		a.lists = make(map[string]cachedSchemaList)
	}
	a.lists[key] = cachedSchemaList{schemas: schemas, expires: now.Add(schemaListTTL)}
	a.mu.Unlock()
	return schemas, nil
}

func (a *SchemaRepositoryAdapter) GetEventSchema(
	ctx context.Context,
	network, contractID, eventName string,
	version int,
) (registermodel.EventSchema, error) {
	return a.repo.GetEventSchema(ctx, network, contractID, eventName, version)
}
