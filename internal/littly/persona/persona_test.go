package persona

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

func personaTime() time.Time {
	return time.Date(2026, 3, 8, 22, 30, 0, 0, time.UTC)
}

func openPersonaStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatalf("open persona store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestNowPatchIsStructuredBoundedAndRendered(t *testing.T) {
	state := NowState{InstanceID: "littly"}
	doing := "整理今天听到的面试焦虑"
	feeling := "有点挂念，也很安静"
	updated, err := ApplyNowPatch(state, NowPatch{
		Doing: &doing, Feeling: &feeling,
		Situation: []string{"窗外已经很晚了"}, OpenLoops: []string{"明天要记得问她结果"},
		ReplaceSituation: true, ReplaceOpenLoops: true,
	}, personaTime())
	if err != nil {
		t.Fatalf("apply now patch: %v", err)
	}
	rendered := RenderNow(updated)
	if !strings.Contains(rendered, "此刻你正在") || !strings.Contains(rendered, "还没放下的事") {
		t.Fatalf("now did not render as lived state: %q", rendered)
	}
	if len(strings.Split(rendered, "\n")) > MaxNowLines {
		t.Fatalf("now exceeds line cap: %q", rendered)
	}
}

func TestNowRejectsMachineNoiseInsteadOfSanitizingItAway(t *testing.T) {
	doing := "查看 corr_id 和 outbox"
	_, err := ApplyNowPatch(NowState{InstanceID: "littly"}, NowPatch{Doing: &doing}, personaTime())
	if err == nil {
		t.Fatal("machine operational language entered NOW")
	}
}

func TestSQLitePersonaStorePersistsNowAndGoals(t *testing.T) {
	ctx := context.Background()
	store := openPersonaStore(t)
	now := personaTime()
	doing := "守住一个承诺"
	state := NowState{InstanceID: "littly", Doing: doing, UpdatedAt: now}
	if err := store.PutNow(ctx, state); err != nil {
		t.Fatalf("put now: %v", err)
	}
	goal := Goal{
		ID: "goal-1", InstanceID: "littly", Text: "明天提醒她面试", Kind: "commitment",
		Status: GoalOpen, SourceEventID: "assistant-event-1", DueText: "明天",
		DueAt: now.Add(12 * time.Hour), CreatedAt: now, UpdatedAt: now,
	}
	if err := store.PutGoal(ctx, goal); err != nil {
		t.Fatalf("put goal: %v", err)
	}
	storedNow, found, err := store.Now(ctx, "littly")
	if err != nil || !found || storedNow.Doing != doing {
		t.Fatalf("now missing: %+v found=%v err=%v", storedNow, found, err)
	}
	goals, err := store.Goals(ctx, GoalQuery{InstanceID: "littly", Status: GoalOpen, DueBefore: now.Add(24 * time.Hour)})
	if err != nil {
		t.Fatalf("query goals: %v", err)
	}
	if len(goals) != 1 || goals[0].SourceEventID != "assistant-event-1" || goals[0].DueText != "明天" {
		t.Fatalf("goal lacks provenance/due text: %+v", goals)
	}
}

func TestExtractCommitmentsIsConservative(t *testing.T) {
	now := personaTime()
	commitments := ExtractCommitments("我会明天提醒你面试。今天天气不错。我稍后也帮你看看资料！", now)
	if len(commitments) != 2 {
		t.Fatalf("expected two commitments, got %+v", commitments)
	}
	if commitments[0].DueText != "明天" || commitments[0].DueAt.IsZero() {
		t.Fatalf("tomorrow commitment lacks due evidence: %+v", commitments[0])
	}
	for _, candidate := range commitments {
		if strings.Contains(candidate.Text, "天气不错") {
			t.Fatalf("ordinary sentence became commitment: %+v", candidate)
		}
	}
	if got := ExtractCommitments("你明天要加油", now); len(got) != 0 {
		t.Fatalf("user obligation became her commitment: %+v", got)
	}
	if got := ExtractCommitments("我会记住的", now); len(got) != 0 {
		t.Fatalf("bare acknowledgement became actionable commitment: %+v", got)
	}
}

func TestNowServiceAppliesPatchAtomicallyWithInjectedClock(t *testing.T) {
	ctx := context.Background()
	store := openPersonaStore(t)
	clock := kernel.NewVirtualClock(personaTime())
	service := NewNowService(store, clock, "littly")
	doing := "安静地整理今天"
	state, err := service.UpdateNow(ctx, NowPatch{Doing: &doing})
	if err != nil {
		t.Fatalf("update now: %v", err)
	}
	if state.Doing != doing || !state.UpdatedAt.Equal(clock.Now()) {
		t.Fatalf("now service returned wrong state: %+v", state)
	}
	rendered, err := service.Render(ctx)
	if err != nil {
		t.Fatalf("render now: %v", err)
	}
	if !strings.Contains(rendered, doing) {
		t.Fatalf("render does not include update: %q", rendered)
	}
}

func TestWorkspaceItemsSeparateNotesDraftsAndSkills(t *testing.T) {
	store := openPersonaStore(t)
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	for _, item := range []WorkspaceItem{
		{ID: "n1", InstanceID: "littly", Kind: WorkspaceNote, Title: "草稿", Body: "想给 owner 写一段话", CreatedAt: now, UpdatedAt: now},
		{ID: "s1", InstanceID: "littly", Kind: WorkspaceSkill, Title: "提醒", Body: "先确认时间和对象，再给温和提醒", CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.PutWorkspaceItem(context.Background(), item); err != nil {
			t.Fatal(err)
		}
	}
	items, err := store.WorkspaceItems(context.Background(), WorkspaceQuery{InstanceID: "littly", Text: "提醒"})
	if err != nil || len(items) != 1 || items[0].Kind != WorkspaceSkill {
		t.Fatalf("workspace query wrong: %+v err=%v", items, err)
	}
	if err := store.PutWorkspaceItem(context.Background(), WorkspaceItem{ID: "bad", InstanceID: "littly", Kind: "memory", Title: "x", Body: "x", CreatedAt: now, UpdatedAt: now}); err == nil {
		t.Fatal("workspace accepted memory kind")
	}
}

func TestExtractSelfInitiativesSeparatesHerProjectsFromServicePromises(t *testing.T) {
	items := ExtractSelfInitiatives("我想整理自己的读书笔记。我想帮你整理书架。我打算开始研究影像生成！今天天气不错。")
	if len(items) != 2 {
		t.Fatalf("initiatives=%+v", items)
	}
	if items[0].Text != "我想整理自己的读书笔记" || items[1].Text != "我打算开始研究影像生成" {
		t.Fatalf("initiative text wrong: %+v", items)
	}
}
