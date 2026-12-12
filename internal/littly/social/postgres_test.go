package social

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

func openPostgresSocialStoreForTest(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN not set")
	}
	store, err := OpenPostgresStore(dsn)
	if err != nil {
		t.Fatalf("open postgres social store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestPostgresSocialStorePersistsPeopleAccountsAndPresence(t *testing.T) {
	store := openPostgresSocialStoreForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	instance := "pg_social_" + suffix
	person := Person{ID: "owner", InstanceID: instance, DisplayName: "Silver", Tier: TierIntimate, Relationship: "owner", Important: true, CreatedAt: now, UpdatedAt: now}
	if err := store.PutPerson(ctx, person); err != nil {
		t.Fatalf("put person: %v", err)
	}
	account := ChannelAccount{ID: "acct_" + suffix, InstanceID: instance, PersonID: "owner", Channel: "web", ExternalID: "owner", ConversationID: "local", Verified: true, CreatedAt: now, UpdatedAt: now}
	if err := store.BindAccount(ctx, account); err != nil {
		t.Fatalf("bind account: %v", err)
	}
	got, found, err := store.AccountByExternal(ctx, instance, "web", "owner")
	if err != nil || !found || got.PersonID != "owner" || !got.Verified {
		t.Fatalf("account wrong: %+v found=%v err=%v", got, found, err)
	}
	presence := Presence{InstanceID: instance, PersonID: "owner", Channel: "web", ConversationID: "local", State: PresenceTyping, LastActiveAt: now, UpdatedAt: now}
	if err := store.PutPresence(ctx, presence); err != nil {
		t.Fatalf("put presence: %v", err)
	}
	items, err := store.PresenceForConversation(ctx, instance, "web", "local")
	if err != nil || len(items) != 1 || items[0].State != PresenceTyping {
		t.Fatalf("presence wrong: %+v err=%v", items, err)
	}
	offline := presence
	offline.State = PresenceOffline
	offline.LastActiveAt = now.Add(2 * time.Minute)
	offline.UpdatedAt = now.Add(2 * time.Minute)
	if err := store.PutPresence(ctx, offline); err != nil {
		t.Fatalf("put offline presence: %v", err)
	}
	stale := presence
	stale.State = PresenceAway
	stale.LastActiveAt = now.Add(time.Minute)
	stale.UpdatedAt = now.Add(3 * time.Minute)
	if err := store.PutPresence(ctx, stale); err != nil {
		t.Fatalf("put stale presence: %v", err)
	}
	items, err = store.PresenceForConversation(ctx, instance, "web", "local")
	if err != nil || len(items) != 1 || items[0].State != PresenceOffline {
		t.Fatalf("stale postgres presence overwrote newer observation: %+v err=%v", items, err)
	}
}
