package life

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/store"
)

func openGrowthPersonaStore(t *testing.T) *persona.SQLiteStore {
	t.Helper()
	store, err := persona.OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatalf("open persona: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestGrowthRunnerStoresEvidenceBoundObservationWithoutSelfChange(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	model := &brain.FakeChatModel{}
	model.Queue(brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, Content: `{"outcome":"observation","scope":"tendency","summary":"她开始更认真地对待别人的紧张","observation":"她似乎把别人托付的重要时刻放在心上了。","private_notes":"面试承诺需要跟进","evidence_event_ids":["dream-u1","dream-a1","missing"]}`}, Usage: brain.Usage{TotalTokens: 44}}, nil)
	runner := NewGrowthRunner(eventStore, personaStore, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC)))
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-test"})
	if err != nil {
		t.Fatalf("growth run: %v", err)
	}
	if result.Proposal.Status != persona.GrowthCompleted || result.Applied {
		t.Fatalf("observation must complete without self revision: %+v applied=%v", result.Proposal, result.Applied)
	}
	if len(result.Proposal.EvidenceEventIDs) != 2 {
		t.Fatalf("invalid evidence was not dropped: %+v", result.Proposal.EvidenceEventIDs)
	}
	proposals, err := personaStore.GrowthProposals(ctx, "littly", 10)
	if err != nil || len(proposals) != 1 {
		t.Fatalf("shadow proposal not persisted: %+v err=%v", proposals, err)
	}
	if result.Contract.Status != store.WorkSucceeded || result.Receipt.CostTokens != 44 {
		t.Fatalf("growth receipt wrong: %+v / %+v", result.Contract, result.Receipt)
	}
	if result.Receipt.Verification["automatic_activation"] != false {
		t.Fatalf("growth receipt does not prove shadow-only mode: %+v", result.Receipt)
	}
}

func TestGrowthRunnerRejectsProposalWithoutValidEvidence(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"observation","scope":"tendency","summary":"x","observation":"y","evidence_event_ids":["missing"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC)))
	_, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-bad"})
	if err == nil {
		t.Fatal("expected evidence validation failure")
	}
	proposals, _ := personaStore.GrowthProposals(ctx, "littly", 10)
	if len(proposals) != 0 {
		t.Fatalf("invalid growth proposal stored: %+v", proposals)
	}
}

func TestGrowthRunnerSuccessfulReplayUsesExistingObservation(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	model := &brain.FakeChatModel{}
	output := `{"outcome":"observation","scope":"tendency","summary":"她开始更认真地对待别人的紧张","observation":"她似乎把别人托付的重要时刻放在心上了。","private_notes":"面试承诺需要跟进","evidence_event_ids":["dream-u1","dream-a1"]}`
	model.QueueText(output)
	runner := NewGrowthRunner(eventStore, personaStore, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC)))
	first, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly"})
	if err != nil {
		t.Fatal(err)
	}
	model.QueueText(output)
	second, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly"})
	if err != nil {
		t.Fatalf("growth replay: %v", err)
	}
	if model.CallCount() != 1 {
		t.Fatalf("successful growth replay called model again: %d", model.CallCount())
	}
	if first.Proposal.ID != second.Proposal.ID {
		t.Fatalf("proposal id changed across replay: %+v / %+v", first.Proposal, second.Proposal)
	}
	proposals, err := personaStore.GrowthProposals(ctx, "littly", 10)
	if err != nil || len(proposals) != 1 {
		t.Fatalf("replay duplicated proposal: %+v err=%v", proposals, err)
	}
}

func TestGrowthRunnerRejectsPublicSelfThatEchoesPrivateEvidence(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	now := time.Date(2026, 3, 8, 21, 0, 0, 0, time.UTC)
	if _, err := eventStore.AppendEvents(ctx, store.SourceEvent{ID: "private-confidence", PersonID: "littly", ConversationID: "conv-private", ActorID: "person-a", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "user", Kind: store.EventKindMessage, Content: "我明天面试，真的很紧张，怕自己表现不好", OccurredAt: now, RecordedAt: now}); err != nil {
		t.Fatal(err)
	}
	personaStore := openGrowthPersonaStore(t)
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"revision","scope":"values","summary":"她听到了对方的紧张","patches":[{"section":"stable","operation":"replace","content":"我明天面试，真的很紧张，怕自己表现不好","reason":"错误地把私密原话当成稳定自我"}],"evidence_event_ids":["private-confidence"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC)))
	_, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-leak"})
	if err == nil || !strings.Contains(err.Error(), "echoes private evidence") {
		t.Fatalf("private echo was not rejected: %v", err)
	}
	proposals, _ := personaStore.GrowthProposals(ctx, "littly", 10)
	if len(proposals) != 0 {
		t.Fatalf("leaking proposal stored: %+v", proposals)
	}
}

func TestGrowthRunnerAutomaticallyAppliesValidatedSelfGrowth(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC))
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "一个连续存在的数字人"); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"revision","scope":"tendency","summary":"她开始更认真地对待别人的紧张","patches":[{"section":"recent","operation":"replace","content":"最近我会把别人托付给我的重要时刻放在心上。","reason":"她反复记住并跟进别人的紧张时刻"}],"private_notes":"面试承诺需要跟进","evidence_event_ids":["dream-u1","dream-a1"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || result.Proposal.Status != persona.GrowthApplied || result.Receipt.Verification["automatic_activation"] != true {
		t.Fatalf("validated growth did not activate: %+v / %+v", result.Proposal, result.Receipt)
	}
	state, err := self.Current(ctx)
	if err != nil || !strings.Contains(state.PublicAddendum, "重要时刻") || state.Version != 2 {
		t.Fatalf("self state did not grow: %+v err=%v", state, err)
	}
}

func TestGrowthPromptSeesCurrentSelfAndDiscountsSelfInfluencedEvidence(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	now := time.Date(2026, 3, 8, 21, 0, 0, 0, time.UTC)
	if _, err := eventStore.AppendEvents(ctx, store.SourceEvent{ID: "quiet-after-self", PersonID: "littly", ConversationID: "conv-a", ActorID: "littly", PeerID: "person-a", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "assistant", Kind: store.EventKindMessage, Content: "我今天说得比较少。", OccurredAt: now.Add(2 * time.Hour), RecordedAt: now.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC))
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	state, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.PublicAddendum = "我近来更安静。"
	state.PrivateSelf = "这只是近期观察。"
	state.Version++
	state.UpdatedAt = now.Add(time.Hour)
	if err := personaStore.PutSelf(ctx, state); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"no_change","scope":"tendency","summary":"没有足够证据支持稳定变化","evidence_event_ids":["quiet-after-self"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	if _, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-context"}); err != nil {
		t.Fatal(err)
	}
	prompt := model.Requests[0].Messages[1].Content
	for _, want := range []string{"我近来更安静", "可能已受当前自我理解影响", "2026-03-08 23:00"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("growth prompt lacks %q:\n%s", want, prompt)
		}
	}
	system := model.Requests[0].Messages[0].Content
	if !strings.Contains(system, "不是另一个人格") || !strings.Contains(system, "不能仅凭单次冲击直接重写价值观") {
		t.Fatalf("growth system prompt does not bound observer/self-reinforcement semantics:\n%s", system)
	}
}

func TestGrowthNoChangeIsSuccessfulAndLeavesSelfUntouched(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 2, 3, 0, 0, 0, time.UTC))
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	before, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"no_change","scope":"tendency","summary":"这些日子没有形成新的稳定自我理解","evidence_event_ids":[]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-no-change"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied || result.Proposal.Outcome != persona.GrowthOutcomeNoChange || result.Proposal.Status != persona.GrowthCompleted {
		t.Fatalf("no-change growth treated as failure or revision: %+v applied=%v", result.Proposal, result.Applied)
	}
	after, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version || after.PublicAddendum != before.PublicAddendum || after.PrivateSelf != before.PrivateSelf {
		t.Fatalf("no-change growth modified self: before=%+v after=%+v", before, after)
	}
}

func TestGrowthObservationIsArchivedAsReflectiveEvidenceNotSelf(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 3, 3, 0, 0, 0, time.UTC))
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"observation","scope":"values","summary":"一个重要冲击开始让她重新思考信任","observation":"她还不能确定信任意味着什么，但这件事值得继续回望。","evidence_event_ids":["dream-u1","dream-a1"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-observation"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied {
		t.Fatalf("observation must not revise self: %+v", result.Proposal)
	}
	events, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindGrowthObservation}, Limit: 10})
	if err != nil || len(events) != 1 {
		t.Fatalf("growth observation not archived as source evidence: %+v err=%v", events, err)
	}
	if events[0].AudienceScope != store.AudienceAgentPrivate || !strings.Contains(events[0].Content, "继续回望") {
		t.Fatalf("growth observation audience/content wrong: %+v", events[0])
	}
}

func TestGrowthRevisionCannotUseReflectionAsIndependentEvidence(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	now := time.Date(2026, 5, 6, 3, 0, 0, 0, time.UTC)
	if _, err := eventStore.AppendEvents(ctx, store.SourceEvent{ID: "old-observation", PersonID: "littly", Role: "assistant", Kind: store.EventKindGrowthObservation, Content: "过去的反思：她可能更安静了。", AudienceScope: store.AudienceAgentPrivate, AudiencePeopleIDs: []string{"littly"}, Payload: map[string]any{"evidence_event_ids": []string{"dream-a1"}}, OccurredAt: now, RecordedAt: now}); err != nil {
		t.Fatal(err)
	}
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(now)
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	patch := `"patches":[{"section":"recent","operation":"replace","content":"最近她更安静。","reason":"反思"}]`
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"revision","scope":"tendency","summary":"只引用旧反思",` + patch + `,"evidence_event_ids":["old-observation"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	_, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-reflection-only"})
	if err == nil || !strings.Contains(err.Error(), "original life event") {
		t.Fatalf("reflection-only revision was not rejected: %v", err)
	}

	model.QueueText(`{"outcome":"revision","scope":"tendency","summary":"原始经历与旧反思一起使用",` + patch + `,"evidence_event_ids":["dream-a1","old-observation"]}`)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-raw-plus-reflection"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied {
		t.Fatalf("raw evidence plus reflection should be able to revise: %+v", result.Proposal)
	}
	prompt := model.Requests[0].Messages[1].Content
	if !strings.Contains(prompt, "历史反思材料（过去的模型反思，不是独立生活事件）") || !strings.Contains(prompt, "当时依据的原始证据") {
		t.Fatalf("reflection is not labeled as non-independent material:\n%s", prompt)
	}
}

func TestGrowthReflectionsDoNotCrowdOutRawLifeWindow(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	now := time.Date(2026, 5, 7, 20, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("raw-%d", i)
		if _, err := eventStore.AppendEvents(ctx, store.SourceEvent{ID: id, PersonID: "littly", Role: "assistant", Kind: store.EventKindMessage, Content: "真实生活 " + id, AudienceScope: store.AudienceAgentPrivate, AudiencePeopleIDs: []string{"littly"}, OccurredAt: now.Add(time.Duration(i) * time.Minute), RecordedAt: now.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("reflection-%02d", i)
		if _, err := eventStore.AppendEvents(ctx, store.SourceEvent{ID: id, PersonID: "littly", Role: "assistant", Kind: store.EventKindGrowthObservation, Content: "旧反思 " + id, AudienceScope: store.AudienceAgentPrivate, AudiencePeopleIDs: []string{"littly"}, OccurredAt: now.Add(time.Duration(i+10) * time.Minute), RecordedAt: now.Add(time.Duration(i+10) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	personaStore := openGrowthPersonaStore(t)
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"no_change","scope":"tendency","summary":"没有足够证据","evidence_event_ids":[]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, kernel.NewVirtualClock(now.Add(time.Hour)))
	if _, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", Limit: 3, ContractID: "growth-window"}); err != nil {
		t.Fatal(err)
	}
	prompt := model.Requests[0].Messages[1].Content
	for _, id := range []string{"raw-0", "raw-1", "raw-2"} {
		if !strings.Contains(prompt, "["+id+"]") {
			t.Fatalf("raw life evidence crowded out of prompt:\n%s", prompt)
		}
	}
	if strings.Count(prompt, "[reflection-") > 20 {
		t.Fatalf("reflection input was not independently bounded:\n%s", prompt)
	}
	if !strings.Contains(prompt, "不等于固定的最近一周") {
		t.Fatalf("growth prompt does not state actual observation window:\n%s", prompt)
	}
}

func TestGrowthRetryRecoversExactShadowProposalWithoutRegenerating(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	personaStore := openGrowthPersonaStore(t)
	now := time.Date(2026, 5, 9, 2, 0, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(now)
	self := persona.NewSelfService(personaStore, clock, "littly")
	seeded, err := self.EnsureSeeded(ctx, "稳定底色")
	if err != nil {
		t.Fatal(err)
	}
	proposal := persona.GrowthProposal{
		ID: "growth-crash_proposal", InstanceID: "littly", Outcome: persona.GrowthOutcomeRevision, Scope: persona.GrowthScopeTendency,
		Summary: "崩溃前已验证的局部修订", BaseVersion: seeded.Version,
		Patches:         []persona.SelfPatch{{Section: persona.SelfSectionRecent, Operation: "replace", Content: "最近她更愿意主动分享小事。", Reason: "原始证据"}},
		PublicSelfDraft: "## 近期倾向\n最近她更愿意主动分享小事。", EvidenceEventIDs: []string{"dream-a1"}, Status: persona.GrowthShadow, CreatedAt: now,
	}
	if err := personaStore.PutGrowthProposal(ctx, proposal); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{} // no output queued: recovery must not regenerate
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-crash"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || len(model.Requests) != 0 {
		t.Fatalf("retry did not recover exact proposal without regeneration: %+v calls=%d", result, len(model.Requests))
	}
	state, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Version != seeded.Version+1 || !strings.Contains(state.PublicAddendum, "主动分享小事") {
		t.Fatalf("recovered proposal did not apply exactly once: %+v", state)
	}
	// A second retry observes the applied status and must not apply or regenerate again.
	result, err = runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "growth-crash"})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Requests) != 0 || state.Version != seeded.Version+1 {
		t.Fatalf("second retry regenerated or reapplied: result=%+v state=%+v calls=%d", result, state, len(model.Requests))
	}
}

func TestGrowthReloadsOriginalExperienceBehindHistoricalObservation(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	base := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	for _, event := range []store.SourceEvent{
		{ID: "linked-original", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "那件很早以前但真正发生的事", ActorID: "person-a", AudienceScope: store.AudienceAgentPublic, OccurredAt: base, RecordedAt: base},
		{ID: "reflection-linking-original", PersonID: "littly", Role: "assistant", Kind: store.EventKindGrowthObservation, Content: "过去我觉得这件事可能重要。", AudienceScope: store.AudienceAgentPrivate, Payload: map[string]any{"evidence_event_ids": []string{"linked-original"}}, OccurredAt: base.Add(time.Hour), RecordedAt: base.Add(time.Hour)},
		{ID: "latest-raw", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "最近发生的事", ActorID: "person-a", AudienceScope: store.AudienceAgentPublic, OccurredAt: base.Add(2 * time.Hour), RecordedAt: base.Add(2 * time.Hour)},
	} {
		if _, err := eventStore.AppendEvents(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	personaStore := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(base.Add(3 * time.Hour))
	self := persona.NewSelfService(personaStore, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"revision","scope":"tendency","summary":"重新核对原始经历","patches":[{"section":"recent","operation":"replace","content":"最近她会重新核对旧判断背后的真实经历。","reason":"原始经历"}],"evidence_event_ids":["linked-original","reflection-linking-original"]}`)
	runner := NewGrowthRunner(eventStore, personaStore, model, clock)
	runner.SetSelfService(self)
	result, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", Limit: 1, ContractID: "growth-linked-original"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied {
		t.Fatalf("linked original evidence was not accepted as raw evidence: %+v", result.Proposal)
	}
	prompt := model.Requests[0].Messages[1].Content
	if !strings.Contains(prompt, "历史反思指向的原始经历") || !strings.Contains(prompt, "那件很早以前但真正发生的事") {
		t.Fatalf("original experience behind observation was not reloaded:\n%s", prompt)
	}
}
