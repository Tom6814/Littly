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

func TestPresenceRequiresKnownPersonAndScopesConversation(t *testing.T) {
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "presence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	if err := store.PutPresence(context.Background(), Presence{InstanceID: "littly", PersonID: "missing", Channel: "web", ConversationID: "local", State: PresenceOnline, UpdatedAt: now}); err == nil {
		t.Fatal("presence accepted unknown person")
	}
	person := Person{ID: "owner", InstanceID: "littly", DisplayName: "Silver", Tier: TierIntimate, CreatedAt: now, UpdatedAt: now}
	if err := store.PutPerson(context.Background(), person); err != nil {
		t.Fatal(err)
	}
	presence := Presence{InstanceID: "littly", PersonID: "owner", Channel: "web", ConversationID: "local", State: PresenceTyping, LastActiveAt: now, UpdatedAt: now}
	if err := store.PutPresence(context.Background(), presence); err != nil {
		t.Fatal(err)
	}
	items, err := store.PresenceForConversation(context.Background(), "littly", "web", "local")
	if err != nil || len(items) != 1 || items[0].State != PresenceTyping {
		t.Fatalf("presence wrong: %+v err=%v", items, err)
	}
	items, err = store.PresenceForConversation(context.Background(), "littly", "web", "other")
	if err != nil || len(items) != 0 {
		t.Fatalf("presence leaked across conversations: %+v err=%v", items, err)
	}
	offline := presence
	offline.State = PresenceOffline
	offline.LastActiveAt = now.Add(2 * time.Minute)
	offline.UpdatedAt = now.Add(2 * time.Minute)
	if err := store.PutPresence(context.Background(), offline); err != nil {
		t.Fatal(err)
	}
	staleAway := presence
	staleAway.State = PresenceAway
	staleAway.LastActiveAt = now.Add(time.Minute)
	staleAway.UpdatedAt = now.Add(3 * time.Minute)
	if err := store.PutPresence(context.Background(), staleAway); err != nil {
		t.Fatal(err)
	}
	items, err = store.PresenceForConversation(context.Background(), "littly", "web", "local")
	if err != nil || len(items) != 1 || items[0].State != PresenceOffline {
		t.Fatalf("stale presence overwrote newer observation: %+v err=%v", items, err)
	}
}
