package store

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// This test uses a dedicated schema and never changes an application's tables.
func TestPostgresAtomicCommitAndStaleWriter(t *testing.T) {
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN is not configured")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "test_" + NewID("memory")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	a, err := OpenPostgres(ctx, t.TempDir(), pool, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Mutate(func(st *State) error {
		st.Memories = []Memory{{ID: "one", Domain: "life", Kind: "episodic", Title: "before", EventTime: st.Runtime.LastTickAt, RecordTime: st.Runtime.LastTickAt, Visibility: "public"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stale, err := OpenPostgres(ctx, t.TempDir(), pool, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE littly_memories ADD CONSTRAINT reject_bad CHECK (title <> 'bad')`); err != nil {
		t.Fatal(err)
	}
	if err := a.Mutate(func(st *State) error { st.Memories[0].Title = "bad"; return nil }); err == nil {
		t.Fatal("domain failure committed")
	}
	reopened, err := OpenPostgres(ctx, t.TempDir(), pool, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Snapshot().Memories[0].Title != "before" {
		t.Fatal("canonical data escaped rollback")
	}
	if err := a.Mutate(func(st *State) error { st.Memories[0].Title = "after"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := stale.Mutate(func(st *State) error { st.Memories[0].Title = "stale"; return nil }); err == nil {
		t.Fatal("stale writer overwrote state")
	}
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM littly_memories WHERE id='one'`).Scan(&title); err != nil || title != "after" {
		t.Fatalf("domain diverged: %s %v", title, err)
	}
}
