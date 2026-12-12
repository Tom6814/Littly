package migration

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/social"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestImportV2StateImportsOnlyEvidenceBackedData(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	state := store.State{
		People: []store.Person{{ID: "owner", DisplayName: "Silver", Channel: "web", ExternalID: "owner", Tier: "intimate", Relationship: "owner", Important: true, CreatedAt: at, UpdatedAt: at}},
		Messages: []store.Message{
			{ID: "m1", ConversationID: "c1", ConversationType: "private", Channel: "web", PeopleID: "owner", Role: "user", Content: "明天面试", At: at},
			{ID: "m2", ConversationID: "c1", ConversationType: "private", Channel: "web", PeopleID: "owner", Role: "assistant", Content: "我记得", At: at.Add(time.Minute)},
		},
		Memories: []store.Memory{
			{ID: "mem-ok", Kind: "episodic", Body: "owner 明天有面试", Status: "active", Visibility: "relationship", VisibilityPeopleID: "owner", SourceIDs: []string{"m1", "m2"}},
			{ID: "mem-review", Kind: "semantic", Body: "没有证据", Status: "active", Visibility: "public"},
		},
		Diaries: []store.Diary{{ID: "d1", Content: "今天记住了他的紧张", At: at}},
	}
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	projections, err := memory.OpenSQLiteProjectionStore(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer projections.Close()
	socialStore, err := social.OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer socialStore.Close()
	result, err := ImportV2State(ctx, state, events, projections, socialStore, kernel.NewVirtualClock(time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if result.ImportedEvents != 3 || result.ImportedMemories != 1 || result.ImportedDiaries != 1 || result.ImportedPeople != 1 || result.ImportedBindings != 1 {
		t.Fatalf("import counts wrong: %+v", result)
	}
	if result.WorkContract.Status != store.WorkSucceeded || result.Receipt.Outcome != store.WorkSucceeded {
		t.Fatalf("migration receipt wrong: %+v %+v", result.WorkContract, result.Receipt)
	}
	record, found, err := projections.Memory(ctx, "migration_memory_mem-ok")
	if err != nil || !found {
		t.Fatalf("memory missing: found=%v err=%v", found, err)
	}
	if len(record.SourceEventIDs) != 2 || record.SourceHash == "" || record.AudienceScope != store.AudienceDyadPrivate {
		t.Fatalf("imported memory lacks provenance/audience: %+v", record)
	}
	diary, found, err := events.CurrentEvent(ctx, "migration_diary_d1")
	if err != nil || !found || diary.Kind != store.EventKindDiary || diary.AudienceScope != store.AudienceAgentPrivate {
		t.Fatalf("diary wrong: %+v found=%v err=%v", diary, found, err)
	}
	account, found, err := socialStore.AccountByExternal(ctx, "littly", "web", "owner")
	if err != nil || !found || !account.Verified || account.PersonID != "owner" || account.ConversationID != "c1" {
		t.Fatalf("imported binding wrong: %+v found=%v err=%v", account, found, err)
	}
}

func TestImportV2StateRerunSkipsIdenticalEvidenceInsteadOfDuplicating(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	state := store.State{
		People:   []store.Person{{ID: "owner", DisplayName: "Silver", Channel: "web", ExternalID: "owner", Tier: "intimate", Relationship: "owner", Important: true, CreatedAt: at, UpdatedAt: at}},
		Messages: []store.Message{{ID: "m1", ConversationID: "c1", ConversationType: "private", Channel: "web", PeopleID: "owner", Role: "user", Content: "明天面试", At: at}},
	}
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	projections, err := memory.OpenSQLiteProjectionStore(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer projections.Close()
	socialStore, err := social.OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer socialStore.Close()
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC))
	first, err := ImportV2State(ctx, state, events, projections, socialStore, clock)
	if err != nil || first.ImportedEvents != 1 {
		t.Fatalf("first import: %+v err=%v", first, err)
	}
	clock.Advance(time.Minute)
	second, err := ImportV2State(ctx, state, events, projections, socialStore, clock)
	if err != nil {
		t.Fatalf("rerun import: %v", err)
	}
	if second.ImportedEvents != 0 {
		t.Fatalf("rerun duplicated imported events: %+v", second)
	}
	if second.WorkContract.ID != first.WorkContract.ID {
		t.Fatalf("same evidence produced a new migration contract: first=%+v second=%+v", first.WorkContract, second.WorkContract)
	}
	all, err := events.CurrentEvents(ctx, store.EventQuery{Limit: 10})
	if err != nil || len(all) != 1 {
		t.Fatalf("rerun changed source fact count: %+v err=%v", all, err)
	}
}
