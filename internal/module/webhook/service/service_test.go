package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	ingestmodel "github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/repository"
)

type fakeCursor struct{ ledger uint32 }

func (f fakeCursor) Get(context.Context, string) (ingestmodel.IngestState, error) {
	return ingestmodel.IngestState{LastLedger: f.ledger}, nil
}

func (f fakeCursor) Upsert(context.Context, string, uint32, string) error { return nil }

type fakeAuth struct{}

func (fakeAuth) ParseUserID(raw string) (string, error) {
	if raw == "jwt-user" {
		return "user-jwt", nil
	}
	return "", errors.New("bad token")
}

func (fakeAuth) ResolveAPIKeyAuth(_ context.Context, raw string) (string, string, error) {
	if raw == "nl_api_good" {
		return "user-key", "key-1", nil
	}
	return "", "", errors.New("bad key")
}

// fakeRepo keeps endpoints in memory and enforces per-user ownership like the
// real repository.
type fakeRepo struct {
	endpoints []model.Endpoint
}

func (f *fakeRepo) CountEndpoints(_ context.Context, userID string) (int, error) {
	n := 0
	for _, e := range f.endpoints {
		if e.UserID == userID {
			n++
		}
	}
	return n, nil
}

func (f *fakeRepo) InsertEndpoint(_ context.Context, e model.Endpoint) (model.Endpoint, error) {
	// Ids must be canonical UUIDs, as the service rejects anything else as not found.
	e.ID = fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.endpoints)+1)
	f.endpoints = append(f.endpoints, e)
	return e, nil
}

func (f *fakeRepo) ListEndpoints(_ context.Context, userID string) ([]model.Endpoint, error) {
	var out []model.Endpoint
	for _, e := range f.endpoints {
		if e.UserID == userID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeRepo) GetEndpoint(_ context.Context, userID, id string) (model.Endpoint, error) {
	for _, e := range f.endpoints {
		if e.ID == id && e.UserID == userID {
			return e, nil
		}
	}
	return model.Endpoint{}, repository.ErrNotFound
}

func (f *fakeRepo) UpdateEndpoint(ctx context.Context, userID, id string, patch model.EndpointPatch) (model.Endpoint, error) {
	cur, err := f.GetEndpoint(ctx, userID, id)
	if err != nil {
		return model.Endpoint{}, err
	}
	if patch.URL != nil {
		cur.URL = *patch.URL
	}
	if patch.ContractIDs != nil {
		cur.ContractIDs = *patch.ContractIDs
	}
	if patch.Active != nil {
		cur.Active = *patch.Active
	}
	return cur, nil
}

func (f *fakeRepo) DeleteEndpoint(ctx context.Context, userID, id string) error {
	if _, err := f.GetEndpoint(ctx, userID, id); err != nil {
		return err
	}
	return nil
}

func (f *fakeRepo) ListDeliveries(context.Context, string, string, int) ([]model.Delivery, error) {
	return nil, nil
}

func newTestService(repo Repo, ledger uint32) *Service {
	return NewService(repo, fakeAuth{}, fakeCursor{ledger: ledger}, Config{
		Network:             "testnet",
		MaxEndpointsPerUser: 2,
	})
}

const validContract = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"

func TestCreateReturnsSecretAndStartsAtCursor(t *testing.T) {
	repo := &fakeRepo{}
	svc := newTestService(repo, 6_296_400)

	created, err := svc.Create(context.Background(), "Bearer jwt-user", CreateInput{
		URL:         "https://example.com/hook",
		ContractIDs: []string{validContract},
		EventNames:  []string{"fee", "fee"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Secret, "whsec_") || len(created.Secret) < 40 {
		t.Fatalf("secret = %q", created.Secret)
	}
	if created.Endpoint.StartLedger != 6_296_400 {
		t.Fatalf("start ledger = %d", created.Endpoint.StartLedger)
	}
	if got := created.Endpoint.EventNames; len(got) != 1 {
		t.Fatalf("event names not de-duplicated: %v", got)
	}
}

func TestCreateAcceptsAPIKey(t *testing.T) {
	svc := newTestService(&fakeRepo{}, 1)
	if _, err := svc.Create(context.Background(), "Bearer nl_api_good", CreateInput{
		URL:         "https://example.com/hook",
		ContractIDs: []string{validContract},
	}); err != nil {
		t.Fatalf("API key rejected: %v", err)
	}
}

func TestCreateRejectsBadCredentials(t *testing.T) {
	svc := newTestService(&fakeRepo{}, 1)
	_, err := svc.Create(context.Background(), "Bearer nope", CreateInput{URL: "https://e.com", ContractIDs: []string{validContract}})
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestCreateValidation(t *testing.T) {
	svc := newTestService(&fakeRepo{}, 1)
	ctx := context.Background()
	tooMany := make([]string, 0, maxContractIDs+1)
	for i := 0; i <= maxContractIDs; i++ {
		tooMany = append(tooMany, validContract[:1]+strings.Repeat("A", 55))
	}
	cases := map[string]CreateInput{
		"http url":           {URL: "http://example.com", ContractIDs: []string{validContract}},
		"ftp url":            {URL: "ftp://example.com", ContractIDs: []string{validContract}},
		"credentials":        {URL: "https://u:p@example.com", ContractIDs: []string{validContract}},
		"private literal":    {URL: "https://10.0.0.5/hook", ContractIDs: []string{validContract}},
		"loopback literal":   {URL: "https://127.0.0.1/hook", ContractIDs: []string{validContract}},
		"no contracts":       {URL: "https://example.com", ContractIDs: nil},
		"bad contract":       {URL: "https://example.com", ContractIDs: []string{"GABC"}},
		"duplicate":          {URL: "https://example.com", ContractIDs: []string{validContract, validContract}},
		"too many contracts": {URL: "https://example.com", ContractIDs: tooMany},
		"bad event name":     {URL: "https://example.com", ContractIDs: []string{validContract}, EventNames: []string{"fee-x"}},
		"too many names":     {URL: "https://example.com", ContractIDs: []string{validContract}, EventNames: []string{"a", "b", "c", "d", "e", "f"}},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Create(ctx, "Bearer jwt-user", in)
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrURLNotAllowed) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestHTTPAllowedOnlyWhenConfigured(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo, fakeAuth{}, fakeCursor{}, Config{Network: "testnet", AllowHTTP: true, MaxEndpointsPerUser: 2})
	if _, err := svc.Create(context.Background(), "Bearer jwt-user", CreateInput{URL: "http://localhost:9000/x", ContractIDs: []string{validContract}}); err != nil {
		t.Fatalf("http with AllowHTTP rejected: %v", err)
	}
}

func TestEndpointLimitPerUser(t *testing.T) {
	svc := newTestService(&fakeRepo{}, 1)
	in := CreateInput{URL: "https://example.com", ContractIDs: []string{validContract}}
	for i := 0; i < 2; i++ {
		if _, err := svc.Create(context.Background(), "Bearer jwt-user", in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(context.Background(), "Bearer jwt-user", in); !errors.Is(err, ErrLimitReached) {
		t.Fatalf("third create err = %v, want ErrLimitReached", err)
	}
}

func TestOwnershipIsEnforced(t *testing.T) {
	repo := &fakeRepo{}
	svc := newTestService(repo, 1)
	created, err := svc.Create(context.Background(), "Bearer jwt-user", CreateInput{URL: "https://example.com", ContractIDs: []string{validContract}})
	if err != nil {
		t.Fatal(err)
	}
	// The API key belongs to a different user, so it must not see or change the endpoint.
	if _, err := svc.Get(context.Background(), "Bearer nl_api_good", created.Endpoint.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get by other user err = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(context.Background(), "Bearer nl_api_good", created.Endpoint.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete by other user err = %v, want ErrNotFound", err)
	}
}

func TestUpdateValidatesNewURL(t *testing.T) {
	repo := &fakeRepo{}
	svc := newTestService(repo, 1)
	created, err := svc.Create(context.Background(), "Bearer jwt-user", CreateInput{URL: "https://example.com", ContractIDs: []string{validContract}})
	if err != nil {
		t.Fatal(err)
	}
	bad := "http://example.com"
	if _, err := svc.Update(context.Background(), "Bearer jwt-user", created.Endpoint.ID, model.EndpointPatch{URL: &bad}); !errors.Is(err, ErrURLNotAllowed) {
		t.Fatalf("update err = %v, want ErrURLNotAllowed", err)
	}
	off := false
	if _, err := svc.Update(context.Background(), "Bearer jwt-user", created.Endpoint.ID, model.EndpointPatch{Active: &off}); err != nil {
		t.Fatalf("pause rejected: %v", err)
	}
}
