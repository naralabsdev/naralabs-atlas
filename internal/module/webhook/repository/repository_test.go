package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
	"github.com/naralabs/naralabs-atlas/lib/db"
)

// These tests need a real Postgres. They run only when WEBHOOK_TEST_POSTGRES_URL
// is set, and they migrate that database. Point it at a scratch database.
const testContract = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"

func setupRepo(t *testing.T) (*Repository, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("WEBHOOK_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("WEBHOOK_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool, "../../../../db/migrations/postgres"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE webhook_deliveries, webhook_endpoints, users CASCADE"); err != nil {
		t.Fatal(err)
	}
	return New(pool), pool
}

func makeUser(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestEndpointCRUDIsOwnerScoped(t *testing.T) {
	repo, pool := setupRepo(t)
	ctx := context.Background()
	alice := makeUser(t, pool, "alice@test.invalid")
	bob := makeUser(t, pool, "bob@test.invalid")

	e, err := repo.InsertEndpoint(ctx, model.Endpoint{
		UserID: alice, Network: "testnet", URL: "https://example.com/a",
		Secret: "whsec_1", ContractIDs: []string{testContract}, EventNames: []string{"fee"},
		StartLedger: 42, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if e.StartLedger != 42 || len(e.ContractIDs) != 1 {
		t.Fatalf("inserted = %+v", e)
	}

	if _, err := repo.GetEndpoint(ctx, bob, e.ID); err != ErrNotFound {
		t.Fatalf("bob get err = %v, want ErrNotFound", err)
	}
	if _, err := repo.UpdateEndpoint(ctx, bob, e.ID, model.EndpointPatch{}); err != ErrNotFound {
		t.Fatalf("bob update err = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteEndpoint(ctx, bob, e.ID); err != ErrNotFound {
		t.Fatalf("bob delete err = %v, want ErrNotFound", err)
	}

	off := false
	newURL := "https://example.com/b"
	updated, err := repo.UpdateEndpoint(ctx, alice, e.ID, model.EndpointPatch{URL: &newURL, Active: &off})
	if err != nil {
		t.Fatal(err)
	}
	if updated.URL != newURL || updated.Active || len(updated.EventNames) != 1 {
		t.Fatalf("updated = %+v", updated)
	}

	active, err := repo.ListActiveEndpoints(ctx, "testnet")
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 0 {
		t.Fatalf("paused endpoint listed as active: %d", len(active))
	}
}

func TestInsertDeliveriesIsIdempotentPerEvent(t *testing.T) {
	repo, pool := setupRepo(t)
	ctx := context.Background()
	user := makeUser(t, pool, "carol@test.invalid")
	e, err := repo.InsertEndpoint(ctx, model.Endpoint{
		UserID: user, Network: "testnet", URL: "https://example.com", Secret: "s",
		ContractIDs: []string{testContract}, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	item := model.NewDelivery{
		EndpointID: e.ID, EventID: "6296396000000-0", Network: "testnet",
		ContractID: testContract, Ledger: 6296396, Kind: model.KindRaw,
		Payload: []byte(`{"type":"event.raw"}`),
	}
	// Enqueue twice, as a retried ingest batch would.
	if err := repo.InsertDeliveries(ctx, []model.NewDelivery{item, item}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertDeliveries(ctx, []model.NewDelivery{item}); err != nil {
		t.Fatal(err)
	}
	rows, err := repo.ListDeliveries(ctx, user, e.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(rows))
	}
}

func TestClaimLeasesDeliveryOnce(t *testing.T) {
	repo, pool := setupRepo(t)
	ctx := context.Background()
	user := makeUser(t, pool, "dave@test.invalid")
	e, err := repo.InsertEndpoint(ctx, model.Endpoint{
		UserID: user, Network: "testnet", URL: "https://example.com", Secret: "whsec_s",
		ContractIDs: []string{testContract}, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertDeliveries(ctx, []model.NewDelivery{{
		EndpointID: e.ID, EventID: "e-1", Network: "testnet", ContractID: testContract,
		Ledger: 10, Kind: model.KindDecoded, Payload: []byte(`{"type":"event.decoded"}`),
	}}); err != nil {
		t.Fatal(err)
	}

	first, err := repo.ClaimDue(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].URL != "https://example.com" || first[0].Secret != "whsec_s" {
		t.Fatalf("first claim = %+v", first)
	}
	// The lease keeps a second dispatcher from taking the same row.
	second, err := repo.ClaimDue(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Fatalf("second claim got %d rows during lease", len(second))
	}

	// After a successful attempt the row is delivered and never claimed again.
	now := time.Now()
	code := 204
	if err := repo.RecordOutcome(ctx, first[0].Delivery.ID, model.Outcome{
		Status: model.StatusDelivered, Attempts: 1, NextAttemptAt: now, StatusCode: &code, DeliveredAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := repo.ListDeliveries(ctx, user, e.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != model.StatusDelivered || rows[0].LastStatusCode == nil || *rows[0].LastStatusCode != 204 {
		t.Fatalf("delivery log = %+v", rows)
	}
	again, err := repo.ClaimDue(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatal("delivered row was claimed again")
	}
}

func TestClaimSkipsPausedEndpoint(t *testing.T) {
	repo, pool := setupRepo(t)
	ctx := context.Background()
	user := makeUser(t, pool, "erin@test.invalid")
	e, err := repo.InsertEndpoint(ctx, model.Endpoint{
		UserID: user, Network: "testnet", URL: "https://example.com", Secret: "s",
		ContractIDs: []string{testContract}, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertDeliveries(ctx, []model.NewDelivery{{
		EndpointID: e.ID, EventID: "e-2", Network: "testnet", ContractID: testContract,
		Ledger: 11, Kind: model.KindRaw, Payload: []byte(`{}`),
	}}); err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := repo.UpdateEndpoint(ctx, user, e.ID, model.EndpointPatch{Active: &off}); err != nil {
		t.Fatal(err)
	}
	claimed, err := repo.ClaimDue(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatal("paused endpoint's delivery was claimed")
	}
}
