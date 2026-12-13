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
	if strings.TrimSpace(updated.PublicAddendum) != strings.TrimSpace(proposal.PublicSelfDraft) {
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

func TestGrowthScopeSectionMappingAndBaseVersionValidation(t *testing.T) {
	validPatch := func(section string) []SelfPatch {
		return []SelfPatch{{Section: section, Operation: "replace", Content: "新的描述", Reason: "证据支持"}}
	}
	base := GrowthProposal{ID: "p", InstanceID: "littly", Outcome: GrowthOutcomeRevision, Summary: "s", BaseVersion: 1, PublicSelfDraft: "x", EvidenceEventIDs: []string{"e"}, Status: GrowthShadow, CreatedAt: time.Now()}
	cases := []struct {
		scope   string
		section string
		valid   bool
	}{
		{GrowthScopeMood, SelfSectionRecent, false},
		{GrowthScopeTendency, SelfSectionRecent, true},
		{GrowthScopeTendency, SelfSectionStable, false},
		{GrowthScopeStableTrait, SelfSectionStable, true},
		{GrowthScopeStableTrait, SelfSectionContextual, false},
		{GrowthScopeValues, SelfSectionStable, true},
		{GrowthScopeValues, SelfSectionRecent, false},
		{GrowthScopeContextual, SelfSectionContextual, true},
		{GrowthScopeContextual, SelfSectionStable, false},
	}
	for _, tc := range cases {
		proposal := base
		proposal.Scope = tc.scope
		proposal.Patches = validPatch(tc.section)
		err := ValidateGrowthProposal(proposal)
		if tc.valid && err != nil {
			t.Fatalf("%s/%s should be valid: %v", tc.scope, tc.section, err)
		}
		if !tc.valid && err == nil {
			t.Fatalf("%s/%s should be rejected", tc.scope, tc.section)
		}
	}
	proposal := base
	proposal.Scope = GrowthScopeTendency
	proposal.Patches = validPatch(SelfSectionRecent)
	proposal.BaseVersion = 0
	if err := ValidateGrowthProposal(proposal); err == nil || !strings.Contains(err.Error(), "base version") {
		t.Fatalf("base version zero revision was not rejected: %v", err)
	}
}

func TestSelfPatchPreservesUntouchedMarkdownBytes(t *testing.T) {
	base := "## 稳定自我理解\n她重视诚实。\n\n  - 嵌套列表保持缩进\n\n```markdown\n## 近期倾向\n代码块里的标题不是结构\n```\n\n## 近期倾向\n最近安静。\n\n## 关系中的不同表现\n和熟人在一起时会开玩笑。\n"
	patched, _, err := ApplySelfPatches(base, []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "最近她开始主动分享小事。", Reason: "近期证据"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"  - 嵌套列表保持缩进\n\n```markdown\n## 近期倾向\n代码块里的标题不是结构\n```", "## 关系中的不同表现\n和熟人在一起时会开玩笑。\n"} {
		if !strings.Contains(patched, preserved) {
			t.Fatalf("untouched markdown was re-rendered or damaged:\n%s", patched)
		}
	}
	if strings.Count(patched, "## 近期倾向") != 2 { // one inside fenced code, one real heading
		t.Fatalf("section headings were not preserved correctly:\n%s", patched)
	}
	if _, _, err := ApplySelfPatches("## 稳定自我理解\na\n\n## 稳定自我理解\nb\n", []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "x", Reason: "r"}}); err == nil {
		t.Fatal("duplicate sections must be rejected")
	}
	if err := ValidateSelfPatch(SelfPatch{Section: SelfSectionRecent, Operation: "replace", Content: "文字\n## 稳定自我理解\n伪装结构", Reason: "r"}); err == nil {
		t.Fatal("reserved structural heading in patch content must be rejected")
	}
	if err := ValidateSelfPatch(SelfPatch{Section: SelfSectionRecent, Operation: "replace", Content: "```\n## 稳定自我理解\n```", Reason: "r"}); err != nil {
		t.Fatalf("heading inside fenced code should be safe: %v", err)
	}
}

func TestConcurrentSameBaseGrowthProposalsCannotBothApply(t *testing.T) {
	ctx := context.Background()
	store := openSelfStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 8, 8, 0, 0, 0, time.UTC))
	service := NewSelfService(store, clock, "littly")
	seeded, err := service.EnsureSeeded(ctx, "稳定底色")
	if err != nil {
		t.Fatal(err)
	}
	makeProposal := func(id, content string) GrowthProposal {
		return GrowthProposal{
			ID: id, InstanceID: "littly", Outcome: GrowthOutcomeRevision, Scope: GrowthScopeTendency, Summary: "局部修订",
			Patches:     []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: content, Reason: "证据"}},
			BaseVersion: seeded.Version, PublicSelfDraft: "audit", EvidenceEventIDs: []string{"evt"}, Status: GrowthShadow, CreatedAt: clock.Now(),
		}
	}
	first := makeProposal("growth-a", "第一种近期倾向")
	second := makeProposal("growth-b", "第一种近期倾向") // identical text must not make this a substitute for growth-a
	if err := store.PutGrowthProposal(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrowthProposal(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyGrowthProposal(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyGrowthProposal(ctx, second.ID); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("same-base second proposal should conflict rather than overwrite: %v", err)
	}
	state, err := service.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.PublicAddendum, "第一种近期倾向") {
		t.Fatalf("first proposal did not apply: %+v", state)
	}
	secondStored, found, err := store.GrowthProposal(ctx, second.ID)
	if err != nil || !found || secondStored.Status != GrowthShadow {
		t.Fatalf("identical text from another proposal was mistaken for the applied proposal: %+v found=%v err=%v", secondStored, found, err)
	}
}

func TestGrowthRevisionTransactionRollsBackWhenProposalRowIsMissing(t *testing.T) {
	ctx := context.Background()
	store := openSelfStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 11, 8, 0, 0, 0, time.UTC))
	service := NewSelfService(store, clock, "littly")
	seeded, err := service.EnsureSeeded(ctx, "稳定底色")
	if err != nil {
		t.Fatal(err)
	}
	next := seeded
	next.PublicAddendum = seeded.PublicAddendum + "\n\n## 近期倾向\n不应落库。"
	next.Version++
	next.UpdatedAt = clock.Now()
	proposal := GrowthProposal{
		ID: "missing-proposal", InstanceID: "littly", Outcome: GrowthOutcomeRevision, Scope: GrowthScopeTendency, Summary: "不存在的事务行",
		Patches:     []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "不应落库。", Reason: "测试"}},
		BaseVersion: seeded.Version, PublicSelfDraft: next.PublicAddendum, EvidenceEventIDs: []string{"evt"}, Status: GrowthApplied, CreatedAt: clock.Now(),
	}
	ok, err := store.ApplyGrowthRevision(ctx, next, seeded.Version, proposal)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("missing proposal row was reported as applied")
	}
	current, err := service.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != seeded.Version || strings.Contains(current.PublicAddendum, "不应落库") {
		t.Fatalf("failed growth transaction left half-applied self state: %+v", current)
	}
	revisions, err := store.SelfRevisions(ctx, "littly", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range revisions {
		if revision.Version == next.Version {
			t.Fatalf("failed growth transaction left revision history: %+v", revision)
		}
	}
}

func TestSelfPatchSupportsMultipleAndRepeatedPatchesWithoutRerendering(t *testing.T) {
	base := "## 稳定自我理解\n稳定第一段。\n\n## 近期倾向\n旧近期。\n\n## 关系中的不同表现\n关系原文。\n\n    indented code stays\n"
	patches := []SelfPatch{
		{Section: SelfSectionStable, Operation: "replace", Content: "稳定第一段被局部修订。", Reason: "一次"},
		{Section: SelfSectionRecent, Operation: "replace", Content: "近期第一段。", Reason: "一次"},
	}
	patched, _, err := ApplySelfPatches(base, patches)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patched, "稳定第一段被局部修订。") || !strings.Contains(patched, "近期第一段。") || !strings.Contains(patched, "    indented code stays") {
		t.Fatalf("multiple patches damaged untouched markdown:\n%s", patched)
	}
	repatched, _, err := ApplySelfPatches(patched, []SelfPatch{{Section: SelfSectionRecent, Operation: "replace", Content: "近期第二段。", Reason: "二次"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(repatched, "稳定第一段被局部修订。") || !strings.Contains(repatched, "近期第二段。") || strings.Contains(repatched, "近期第一段。") {
		t.Fatalf("repeated patch did not splice only target section:\n%s", repatched)
	}
}
