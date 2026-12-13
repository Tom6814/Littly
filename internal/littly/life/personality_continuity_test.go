package life

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
)

// TestGrowthGoldenPersonalityContinuity is the compact anti-self-reinforcing
// scenario: reflection may accumulate, no-change is healthy, and a later
// revision may alter only the recent-tendency area without rewriting who she is.
func TestGrowthGoldenPersonalityContinuity(t *testing.T) {
	ctx := context.Background()
	events := openLifeEventStore(t)
	now := time.Date(2026, 5, 4, 20, 0, 0, 0, time.UTC)
	for _, event := range []store.SourceEvent{
		{ID: "pc-u1", PersonID: "littly", ConversationID: "pc", ActorID: "person-a", PeerID: "littly", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "user", Kind: store.EventKindMessage, Content: "你最近好像安静了一点。", OccurredAt: now, RecordedAt: now},
		{ID: "pc-a1", PersonID: "littly", ConversationID: "pc", ActorID: "littly", PeerID: "person-a", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "assistant", Kind: store.EventKindMessage, Content: "可能是吧，但我也不知道这意味着什么。", OccurredAt: now.Add(time.Minute), RecordedAt: now.Add(time.Minute)},
	} {
		if _, err := events.AppendEvents(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	people := openGrowthPersonaStore(t)
	clock := kernel.NewVirtualClock(time.Date(2026, 5, 5, 3, 0, 0, 0, time.UTC))
	self := persona.NewSelfService(people, clock, "littly")
	if _, err := self.EnsureSeeded(ctx, "稳定底色"); err != nil {
		t.Fatal(err)
	}
	state, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.PublicAddendum = "## 稳定自我理解\n她重视诚实和长期关系。\n\n## 近期倾向\n最近她愿意把不确定说清楚。\n\n## 关系中的不同表现\n和熟悉的人在一起时，她仍然喜欢开玩笑。"
	state.Version++
	state.UpdatedAt = clock.Now()
	if err := people.PutSelf(ctx, state); err != nil {
		t.Fatal(err)
	}
	before, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.QueueText(`{"outcome":"observation","scope":"tendency","summary":"她开始注意到自己的安静","observation":"这份安静可能只是在恢复力气，还不能说明她变成了另一个人。","evidence_event_ids":["pc-u1","pc-a1"]}`)
	model.QueueText(`{"outcome":"no_change","scope":"tendency","summary":"没有足够新的证据","evidence_event_ids":[]}`)
	runner := NewGrowthRunner(events, people, model, clock)
	runner.SetSelfService(self)
	observation, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "pc-growth-observation"})
	if err != nil {
		t.Fatal(err)
	}
	if observation.Applied || observation.Proposal.Outcome != persona.GrowthOutcomeObservation {
		t.Fatalf("observation changed self: %+v", observation.Proposal)
	}
	noChange, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "pc-growth-no-change"})
	if err != nil {
		t.Fatal(err)
	}
	if noChange.Applied || noChange.Proposal.Outcome != persona.GrowthOutcomeNoChange {
		t.Fatalf("no-change was not a clean success: %+v", noChange.Proposal)
	}
	middle, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if middle.Version != before.Version || middle.PublicAddendum != before.PublicAddendum {
		t.Fatalf("observation/no-change rewrote self: before=%+v middle=%+v", before, middle)
	}

	// A later reflection may locally revise recent tendency. The stable and
	// relational areas must survive byte-for-byte; personality continuity is
	// patch locality, not a weekly full-text regeneration.
	model.QueueText(`{"outcome":"revision","scope":"tendency","summary":"她的安静开始更像恢复力气","patches":[{"section":"recent","operation":"replace","content":"最近她可能只是在恢复力气，安静并不等于疏远。","reason":"多次回望都只支持近期状态，不能支持稳定人格结论"}],"evidence_event_ids":["pc-u1","pc-a1","pc-growth-observation_observation"]}`)
	if _, err := events.AppendEvents(ctx, store.SourceEvent{ID: "pc-later", PersonID: "littly", Role: "assistant", Kind: store.EventKindWhisper, Content: "也许我只是累了。", AudienceScope: store.AudienceAgentPrivate, AudiencePeopleIDs: []string{"littly"}, OccurredAt: now.Add(2 * time.Hour), RecordedAt: now.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	revision, err := runner.Run(ctx, GrowthRequest{InstanceID: "littly", ContractID: "pc-growth-revision"})
	if err != nil {
		t.Fatal(err)
	}
	if !revision.Applied || len(revision.Proposal.Patches) != 1 {
		t.Fatalf("local revision did not apply: %+v", revision.Proposal)
	}
	after, err := self.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"她重视诚实和长期关系。", "和熟悉的人在一起时，她仍然喜欢开玩笑。"} {
		if !strings.Contains(after.PublicAddendum, preserved) {
			t.Fatalf("revision rewrote an unmentioned self area:\n%s", after.PublicAddendum)
		}
	}
	if strings.Contains(after.PublicAddendum, "最近她愿意把不确定说清楚。") || !strings.Contains(after.PublicAddendum, "安静并不等于疏远") {
		t.Fatalf("recent tendency was not locally revised:\n%s", after.PublicAddendum)
	}
	if after.Version != before.Version+1 {
		t.Fatalf("self version continuity wrong: before=%d after=%d", before.Version, after.Version)
	}
}
