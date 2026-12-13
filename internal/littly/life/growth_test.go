package life

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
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
