package persona

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

func openSelfStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatalf("open persona: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestSelfGrowthActivationIsExplicitVersionedAndKeepsBase(t *testing.T) {
	ctx := context.Background()
	store := openSelfStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 8, 0, 0, 0, time.UTC))
	service := NewSelfService(store, clock, "littly")
	seeded, err := service.EnsureSeeded(ctx, "她是 Littly，一个连续存在的数字人。")
	if err != nil {
		t.Fatalf("seed self: %v", err)
	}
	proposal := GrowthProposal{
		ID: "growth-1", InstanceID: "littly", Outcome: GrowthOutcomeRevision, Scope: GrowthScopeTendency, Summary: "更珍惜承诺",
		Patches:     []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "最近我会把别人托付给我的重要时刻放在心上。", Reason: "她持续记得这个承诺"}},
		BaseVersion: seeded.Version, PublicSelfDraft: "## 近期倾向\n最近我会把别人托付给我的重要时刻放在心上。",
		PrivateNotes: "面试承诺不能丢", EvidenceEventIDs: []string{"evt-1"},
		Status: GrowthShadow, CreatedAt: clock.Now(),
	}
	if err := store.PutGrowthProposal(ctx, proposal); err != nil {
		t.Fatalf("put proposal: %v", err)
	}
	updated, err := service.ApplyGrowthProposal(ctx, proposal.ID)
	if err != nil {
		t.Fatalf("apply proposal: %v", err)
	}
	if updated.ImmutableBase != seeded.ImmutableBase || updated.Version != seeded.Version+1 {
		t.Fatalf("base/version wrong: %+v seeded=%+v", updated, seeded)
	}
	if updated.PublicAddendum != proposal.PublicSelfDraft {
		t.Fatalf("public addendum not applied: %+v", updated)
	}
	proposalAfter, found, _ := store.GrowthProposal(ctx, proposal.ID)
	if !found || proposalAfter.Status != GrowthApplied {
		t.Fatalf("proposal status wrong: %+v found=%v", proposalAfter, found)
	}
	if _, err := service.ApplyGrowthProposal(ctx, proposal.ID); err == nil {
		t.Fatal("applied proposal must not be re-applied")
	}
}

func TestSelfRejectsMachineNoiseInPublicAddendum(t *testing.T) {
	err := ValidateSelfState(SelfState{
		InstanceID: "littly", ImmutableBase: "base", PublicAddendum: "我的 corr_id 很稳定",
		Version: 1, UpdatedAt: time.Now().UTC(),
	})
	if err == nil {
		t.Fatal("expected machine noise rejection")
	}
}

func TestSelfHistoryDiffAndRollbackAppendNewVersion(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC))
	service := NewSelfService(store, clock, "littly")
	if _, err := service.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	state, err := service.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.PublicAddendum = "我近来更安静。"
	state.PrivateSelf = "观察：也许只是这段日子累。"
	state.Version++
	state.UpdatedAt = clock.Now()
	if err := store.PutSelf(ctx, state); err != nil {
		t.Fatal(err)
	}
	revisions, err := service.Revisions(ctx, 10)
	if err != nil || len(revisions) != 2 || revisions[0].Version != 2 || revisions[1].Version != 1 {
		t.Fatalf("self history missing: %+v err=%v", revisions, err)
	}
	if diff := DiffSelfText("", revisions[0].PublicAddendum); !strings.Contains(diff, "我近来更安静") {
		t.Fatalf("self diff missing added tendency: %q", diff)
	}
	restored, err := service.Rollback(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Version != 3 || restored.PublicAddendum != "" {
		t.Fatalf("rollback did not append restored snapshot: %+v", restored)
	}
	revisions, err = service.Revisions(ctx, 10)
	if err != nil || len(revisions) != 3 {
		t.Fatalf("rollback erased or failed to append history: %+v err=%v", revisions, err)
	}
}

func TestSelfPatchPreservesUnmentionedSectionsAndRejectsStaleBase(t *testing.T) {
	base := "## 稳定自我理解\n她重视诚实和长期关系。\n\n## 近期倾向\n最近她更常独处。\n\n## 关系中的不同表现\n和熟悉的人在一起时，她仍然喜欢开玩笑。"
	patched, diff, err := ApplySelfPatches(base, []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "最近她又开始主动分享小事。", Reason: "最近几周她多次主动开启轻的话题"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patched, "她重视诚实和长期关系。") || !strings.Contains(patched, "和熟悉的人在一起时，她仍然喜欢开玩笑。") {
		t.Fatalf("unmentioned self sections were not preserved:\n%s", patched)
	}
	if strings.Contains(patched, "最近她更常独处。") || !strings.Contains(patched, "最近她又开始主动分享小事。") {
		t.Fatalf("recent section was not locally patched:\n%s", patched)
	}
	if diff == "" {
		t.Fatal("patch diff missing")
	}

	ctx := context.Background()
	store := openSelfStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC))
	service := NewSelfService(store, clock, "littly")
	seeded, err := service.EnsureSeeded(ctx, "稳定底色")
	if err != nil {
		t.Fatal(err)
	}
	state, err := service.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.PublicAddendum = base
	state.Version++
	state.UpdatedAt = clock.Now()
	if err := store.PutSelf(ctx, state); err != nil {
		t.Fatal(err)
	}
	stale := GrowthProposal{
		ID: "stale-growth", InstanceID: "littly", Outcome: GrowthOutcomeRevision, Scope: GrowthScopeTendency,
		Summary: "过期反思", Patches: []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "过期倾向", Reason: "旧证据"}},
		BaseVersion: seeded.Version, PublicSelfDraft: "过期", EvidenceEventIDs: []string{"evt-old"},
		Status: GrowthShadow, CreatedAt: clock.Now(),
	}
	if err := store.PutGrowthProposal(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyGrowthProposal(ctx, stale.ID); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale base version was not rejected: %v", err)
	}
}
