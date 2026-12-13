package persona

import (
	"context"
	"os"
	"testing"
	"time"
)

func openPostgresPersonaStore(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN not set")
	}
	store, err := OpenPostgresStore(dsn)
	if err != nil {
		t.Fatalf("open postgres persona store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestPostgresPersonaStorePersistsNowGoalsSelfAndWorkspace(t *testing.T) {
	store := openPostgresPersonaStore(t)
	ctx := context.Background()
	now := time.Date(2026, 4, 1, 8, 30, 0, 0, time.UTC)
	suffix := now.Format("150405")
	if err := store.PutNow(ctx, NowState{InstanceID: "pg_" + suffix, Doing: "陪着主人", Feeling: "安静", Situation: []string{"主人在"}, UpdatedAt: now}); err != nil {
		t.Fatalf("put now: %v", err)
	}
	if got, found, err := store.Now(ctx, "pg_"+suffix); err != nil || !found || got.Doing != "陪着主人" {
		t.Fatalf("now wrong: %+v found=%v err=%v", got, found, err)
	}
	goal := Goal{ID: "pg_goal_" + suffix, InstanceID: "pg_" + suffix, Text: "明天提醒主人", Kind: "commitment", SourceEventID: "ev", Status: GoalOpen, DueText: "明天", DueAt: now.Add(24 * time.Hour), CreatedAt: now, UpdatedAt: now}
	if err := store.PutGoal(ctx, goal); err != nil {
		t.Fatalf("put goal: %v", err)
	}
	goals, err := store.Goals(ctx, GoalQuery{InstanceID: "pg_" + suffix, Status: GoalOpen, DueBefore: now.Add(48 * time.Hour)})
	if err != nil || len(goals) != 1 || goals[0].Text != goal.Text {
		t.Fatalf("goals wrong: %+v err=%v", goals, err)
	}
	if err := store.PutSelf(ctx, SelfState{InstanceID: "pg_" + suffix, ImmutableBase: "base", PublicAddendum: "public", PrivateSelf: "private", Version: 2, UpdatedAt: now}); err != nil {
		t.Fatalf("put self: %v", err)
	}
	if self, found, err := store.Self(ctx, "pg_"+suffix); err != nil || !found || self.Version != 2 || self.PublicAddendum != "public" {
		t.Fatalf("self wrong: %+v found=%v err=%v", self, found, err)
	}
	optimistic := SelfState{InstanceID: "pg_" + suffix, ImmutableBase: "base", PublicAddendum: "public v2", PrivateSelf: "private", Version: 3, UpdatedAt: now.Add(time.Minute)}
	ok, err := store.PutSelfIfVersion(ctx, optimistic, 2)
	if err != nil || !ok {
		t.Fatalf("self optimistic update failed: ok=%v err=%v", ok, err)
	}
	stale := optimistic
	stale.Version = 4
	stale.PublicAddendum = "stale"
	ok, err = store.PutSelfIfVersion(ctx, stale, 2)
	if err != nil || ok {
		t.Fatalf("stale self version unexpectedly applied: ok=%v err=%v", ok, err)
	}
	proposal := GrowthProposal{ID: "pg_growth_" + suffix, InstanceID: "pg_" + suffix, Outcome: GrowthOutcomeRevision, Scope: GrowthScopeTendency, Summary: "观察", Patches: []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "最近更安静", Reason: "证据"}}, BaseVersion: 3, PublicSelfDraft: "## 近期倾向\n最近更安静", EvidenceEventIDs: []string{"ev"}, Status: GrowthShadow, CreatedAt: now}
	if err := store.PutGrowthProposal(ctx, proposal); err != nil {
		t.Fatalf("put growth proposal: %v", err)
	}
	loaded, found, err := store.GrowthProposal(ctx, proposal.ID)
	if err != nil || !found || loaded.Outcome != GrowthOutcomeRevision || len(loaded.Patches) != 1 || loaded.BaseVersion != 3 {
		t.Fatalf("growth proposal roundtrip wrong: %+v found=%v err=%v", loaded, found, err)
	}
	item := WorkspaceItem{ID: "pg_ws_" + suffix, InstanceID: "pg_" + suffix, Kind: WorkspaceNote, Title: "读书", Body: "今晚继续", SourceEventIDs: []string{"ev"}, CreatedAt: now, UpdatedAt: now}
	if err := store.PutWorkspaceItem(ctx, item); err != nil {
		t.Fatalf("put workspace: %v", err)
	}
	items, err := store.WorkspaceItems(ctx, WorkspaceQuery{InstanceID: "pg_" + suffix, Kind: WorkspaceNote, Text: "今晚"})
	if err != nil || len(items) != 1 || items[0].Title != "读书" {
		t.Fatalf("workspace wrong: %+v err=%v", items, err)
	}
}
