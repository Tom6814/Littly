package social

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	archive "github.com/felinics/memoh/internal/littly/store"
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

func TestRelationshipAssessmentAllowsDashedInferenceButRequiresCredibleEvidence(t *testing.T) {
	ctx := context.Background()
	socialStore, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer socialStore.Close()
	events, err := archive.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	person := Person{ID: "person-a", InstanceID: "littly", DisplayName: "A", Tier: TierStranger, CreatedAt: now, UpdatedAt: now}
	if err := socialStore.PutPerson(ctx, person); err != nil {
		t.Fatal(err)
	}
	event := archive.SourceEvent{ID: "ev-a", PersonID: "littly", ConversationID: "conv-a", ActorID: "person-a", PeerID: "person-a", ParticipantIDs: []string{"person-a"}, AudienceScope: archive.AudienceDyadPrivate, Role: "user", Kind: archive.EventKindMessage, Content: "我和小周最近闹掰了", OccurredAt: now, RecordedAt: now}
	if _, err := events.AppendEvents(ctx, event); err != nil {
		t.Fatal(err)
	}
	service := NewRelationshipService(socialStore, events, kernel.NewVirtualClock(now))
	confirmationGoals := []RelationshipAssessment{}
	service.SetConfirmationGoalHandler(func(ctx context.Context, assessment RelationshipAssessment) error {
		confirmationGoals = append(confirmationGoals, assessment)
		return nil
	})
	if _, err := service.Assess(ctx, RelationshipInput{PersonID: "person-a", Relationship: "朋友？", Summary: "别人随口说的", SourceEventIDs: []string{"missing"}}); err == nil {
		t.Fatal("assessment accepted evidence that does not exist")
	}
	assessment, err := service.Assess(ctx, RelationshipInput{
		PersonID: "person-a", Tier: TierAcquaintance, Relationship: "熟人，可能正在经历友情裂痕",
		Boundaries: "她不喜欢别人替她追问小周", Summary: "她亲口说自己和小周闹掰了；我知道她的处境，但还不知道小周是谁。",
		SourceEventIDs: []string{"ev-a"}, Certainty: RelationshipSpeculative,
		ConfirmationQuestion: "小周和你是什么关系？",
	})
	if err != nil {
		t.Fatalf("assess: %v", err)
	}
	if assessment.Certainty != RelationshipSpeculative || !assessment.NeedsConfirmation {
		t.Fatalf("speculative assessment not honestly marked: %+v", assessment)
	}
	if len(confirmationGoals) != 1 || confirmationGoals[0].ID != assessment.ID {
		t.Fatalf("speculative confirmation did not become a possible autonomous intention: %+v", confirmationGoals)
	}
	updated, found, err := socialStore.Person(ctx, "littly", "person-a")
	if err != nil || !found || updated.Tier != TierAcquaintance || updated.Relationship == "" || !strings.Contains(updated.Boundaries, "不喜欢") {
		t.Fatalf("person projection not revised: %+v found=%v err=%v", updated, found, err)
	}
	confirmed, err := service.Assess(ctx, RelationshipInput{
		PersonID: "person-a", Tier: TierFriend, Relationship: "朋友",
		Summary:        "后来的交流已经足以说明我们不只是点头之交。",
		SourceEventIDs: []string{"ev-a"}, Certainty: RelationshipConfirmed, SupersedesID: assessment.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.SupersedesID != assessment.ID || confirmed.Certainty != RelationshipConfirmed {
		t.Fatalf("relationship revision chain wrong: %+v", confirmed)
	}
	items, err := socialStore.RelationshipAssessments(ctx, "littly", "person-a", 10)
	if err != nil || len(items) != 2 || items[0].ID != confirmed.ID {
		t.Fatalf("assessment history wrong: %+v err=%v", items, err)
	}
}

func TestRelationshipAssessmentSchemaUpgradesEarlierTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "social-upgrade.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE v3_relationship_assessments (
		id TEXT PRIMARY KEY,
		instance_id TEXT NOT NULL,
		person_id TEXT NOT NULL,
		tier TEXT NOT NULL,
		relationship TEXT NOT NULL,
		brief TEXT NOT NULL,
		summary TEXT NOT NULL,
		source_event_ids TEXT NOT NULL,
		created_by TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	assessment := RelationshipAssessment{ID: "rel-upgrade", InstanceID: "littly", PersonID: "person-a", Summary: "升级后的猜测", SourceEventIDs: []string{"ev"}, Certainty: RelationshipSpeculative, CreatedAt: now}
	if err := store.PutRelationshipAssessment(context.Background(), assessment); err != nil {
		t.Fatalf("upgraded table rejected assessment: %v", err)
	}
}
