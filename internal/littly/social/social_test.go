package social

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPeopleAndChannelAccounts(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatalf("open social: %v", err)
	}
	defer store.Close()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	person := Person{ID: "owner", InstanceID: "littly", DisplayName: "Silver", Tier: TierIntimate, Important: true, CreatedAt: now, UpdatedAt: now}
	if err := store.PutPerson(ctx, person); err != nil {
		t.Fatalf("put person: %v", err)
	}
	account := ChannelAccount{ID: "acct-1", InstanceID: "littly", PersonID: "owner", Channel: "cli", ExternalID: "local-owner", ConversationID: "local", Verified: true, CreatedAt: now, UpdatedAt: now}
	if err := store.BindAccount(ctx, account); err != nil {
		t.Fatalf("bind account: %v", err)
	}
	resolved, found, err := store.AccountByExternal(ctx, "littly", "cli", "local-owner")
	if err != nil || !found || resolved.PersonID != "owner" {
		t.Fatalf("resolve account: %+v found=%v err=%v", resolved, found, err)
	}
	accounts, err := store.AccountsForPerson(ctx, "littly", "owner")
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts: %+v err=%v", accounts, err)
	}
}

func TestChannelAccountCannotBindMissingPerson(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatalf("open social: %v", err)
	}
	defer store.Close()
	now := time.Now().UTC()
	err = store.BindAccount(ctx, ChannelAccount{ID: "acct-orphan", InstanceID: "littly", PersonID: "missing", Channel: "cli", ExternalID: "x", Verified: true, CreatedAt: now, UpdatedAt: now})
	if err == nil {
		t.Fatal("expected orphan binding rejection")
	}
}
