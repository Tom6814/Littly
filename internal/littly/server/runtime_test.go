package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/acp"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
)

type captureChannel struct{ messages []brain.OutboundMessage }

func (c *captureChannel) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	c.messages = append(c.messages, msg)
	return brain.DeliveryReceipt{State: brain.ChannelDeliverySent, ReceivedAt: time.Now().UTC()}, nil
}

func TestRuntimeHandlesLocalConversationAndPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	channel := &captureChannel{}
	model := &brain.FakeChatModel{}
	model.QueueText("我记得你，我们慢慢来。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, channel, kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	result, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "runtime-1", ConversationID: "local", ConversationType: "private", Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "你好",
	})
	if err != nil {
		t.Fatalf("handle message: %v", err)
	}
	if result.Turn.Status != store.TurnCompleted || len(channel.messages) != 1 {
		t.Fatalf("conversation/delivery wrong: %+v / %+v", result.Turn, channel.messages)
	}
	_ = runtime.Close()

	reopened, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, channel, kernel.RealClock{})
	if err != nil {
		t.Fatalf("reopen runtime: %v", err)
	}
	defer reopened.Close()
	turn, found, err := reopened.Events.Turn(ctx, result.Turn.TurnID)
	if err != nil || !found || turn.Status != store.TurnCompleted {
		t.Fatalf("turn not durable: %+v err=%v", turn, err)
	}
}

func TestUpdateNowToolChangesOnlyStructuredNowState(t *testing.T) {
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, &brain.FakeChatModel{}, &captureChannel{}, kernel.NewVirtualClock(time.Now().UTC()))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer runtime.Close()
	result, err := runUpdateNow(context.Background(), runtime.Now, json.RawMessage(`{"doing":"整理今天的记忆","feeling":"有点累，但安下心来了","open_loops":["明天提醒面试"],"replace_open_loops":true}`))
	if err != nil || !result.OK {
		t.Fatalf("update_now: %+v err=%v", result, err)
	}
	state, found, err := runtime.Persona.Now(context.Background(), "littly")
	if err != nil || !found {
		t.Fatalf("get now: %v found=%v", err, found)
	}
	if state.Doing != "整理今天的记忆" || len(state.OpenLoops) != 1 {
		t.Fatalf("now state wrong: %+v", state)
	}
	if strings.Contains(persona.RenderNow(state), "corr_id") {
		t.Fatalf("now render leaks machine language: %s", persona.RenderNow(state))
	}
}

func TestSelfBuiltCapabilityBecomesAvailableInsideSandbox(t *testing.T) {
	if err := acp.ProbeNamespaceSandbox(context.Background()); err != nil {
		t.Skipf("namespace sandbox unsupported in this environment: %v", err)
	}
	ctx := context.Background()
	dir := t.TempDir()
	capabilityDir := filepath.Join(dir, "acp-workspace", "capabilities", "self.echo")
	if err := os.MkdirAll(capabilityDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `import json,sys
with open(sys.argv[1], encoding="utf-8") as f:
    data=json.load(f)
print("回声:"+data.get("text", ""))
`
	if err := os.WriteFile(filepath.Join(capabilityDir, "tool.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"self.echo","description":"用自己做的回声小工具检查一段输入","command":"python3 capabilities/self.echo/tool.py {input}","timeout_seconds":10}`
	if err := os.WriteFile(filepath.Join(capabilityDir, "capability.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	model := &brain.FakeChatModel{}
	model.Queue(brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, ToolCalls: []brain.ToolCall{{ID: "self-echo-call", Name: "self.echo", Arguments: json.RawMessage(`{"text":"我自己做的东西能用了"}`)}}}}, nil)
	model.QueueText("能用了，是我自己做的。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, found := runtime.Tools.Spec("self.echo"); !found {
		t.Fatal("self-built capability was not registered")
	}
	result, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "selfcap-chat", ConversationID: "local", ConversationType: "private", Channel: "cli",
		ActorID: "owner", PeerID: "owner", Content: "用一下你的回声小工具",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Turn.Status != store.TurnCompleted {
		t.Fatalf("self capability conversation failed: %+v", result.Turn)
	}
	if len(model.Requests) < 2 {
		t.Fatalf("tool result did not return to model: %+v", model.Requests)
	}
	foundToolResult := false
	for _, request := range model.Requests {
		for _, message := range request.Messages {
			if message.Role == "tool" && strings.Contains(message.Content, "回声:我自己做的东西能用了") {
				foundToolResult = true
			}
		}
	}
	if !foundToolResult {
		t.Fatalf("sandbox capability output missing from model context: %+v", model.Requests)
	}
}

func TestUserInterruptCancelsAllBackgroundContexts(t *testing.T) {
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	first, releaseFirst := runtime.backgroundContext(context.Background())
	defer releaseFirst()
	second, releaseSecond := runtime.backgroundContext(context.Background())
	defer releaseSecond()
	runtime.InterruptBackground()
	select {
	case <-first.Done():
	default:
		t.Fatal("first background context was not interrupted")
	}
	select {
	case <-second.Done():
	default:
		t.Fatal("second background context was not interrupted")
	}
	fresh, releaseFresh := runtime.backgroundContext(context.Background())
	defer releaseFresh()
	select {
	case <-fresh.Done():
		t.Fatal("interrupt leaked into a later background generation")
	default:
	}
}

func TestDeliveredProactiveMessagesTodayCountsOnlySuccessfulAttentionSpend(t *testing.T) {
	ctx := context.Background()
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	for _, item := range []struct {
		id    string
		state string
	}{
		{"sent", store.DeliverySent},
		{"failed", store.DeliveryFailed},
	} {
		event := store.SourceEvent{ID: "proactive-" + item.id, PersonID: "littly", ConversationID: "local", Channel: "test", ActorID: "littly", PeerID: "owner", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "assistant", Kind: store.EventKindMessage, Content: "主动开口", Payload: map[string]any{"proactive": true}, OccurredAt: now, RecordedAt: now, TurnID: "turn-proactive-" + item.id}
		if _, err := runtime.Events.AppendEvents(ctx, event); err != nil {
			t.Fatal(err)
		}
		finished := now
		if err := runtime.Events.WithTx(ctx, func(tx store.StoreTx) error {
			return tx.PutTurn(store.ConversationTurn{TurnID: event.TurnID, PersonID: "littly", ConversationID: "local", Channel: "test", AssistantEventID: event.ID, Status: store.TurnCompleted, StartedAt: now, FinishedAt: &finished, DeliveryState: item.state})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := countDeliveredProactiveToday(ctx, runtime.Events, "littly", runtime.Clock); got != 1 {
		t.Fatalf("delivered proactive count=%d", got)
	}
}

func TestRuntimeRestoresActivityLadderFromLatestUserMessage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "activity-restart", ConversationID: "local", Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "你还在吗"})
	if err != nil {
		t.Fatal(err)
	}
	_ = runtime.Close()
	clock.Advance(2 * time.Minute)
	reopened, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Activity.Current() != life.ActivityEngaged {
		t.Fatalf("activity ladder not restored: %s", reopened.Activity.Current())
	}
}

func TestVerifiedBindingCollapsesStableExternalAliasAtRecallTime(t *testing.T) {
	ctx := context.Background()
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	alias := stableAPIID("external", "web\x00owner")
	event := store.SourceEvent{ID: "prebinding-owner-message", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: alias, PeerID: alias, ParticipantIDs: []string{alias}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{alias}, Role: "user", Kind: store.EventKindMessage, Content: "绑定前我说过喜欢雨天", OccurredAt: now, RecordedAt: now}
	if _, err := runtime.Events.AppendEvents(ctx, event); err != nil {
		t.Fatal(err)
	}
	person := social.Person{ID: "owner", InstanceID: "littly", DisplayName: "主人", Tier: social.TierIntimate, CreatedAt: now, UpdatedAt: now}
	if err := runtime.Social.PutPerson(ctx, person); err != nil {
		t.Fatal(err)
	}
	account := social.ChannelAccount{ID: "acct-owner-web", InstanceID: "littly", PersonID: "owner", Channel: "web", ExternalID: "owner", ConversationID: "local", Verified: false, CreatedAt: now, UpdatedAt: now}
	if err := runtime.Social.BindAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	recaller := aliasingRecaller{base: memoryNewLexical(runtime.Events), social: runtime.Social}
	items, err := recaller.Recall(ctx, memory.RecallQuery{InstanceID: "littly", Viewer: memory.Viewer{PeopleID: "owner"}, Text: "雨天", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("unverified binding collapsed alias: %+v", items)
	}
	account.Verified = true
	account.UpdatedAt = now.Add(time.Minute)
	if err := runtime.Social.BindAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	items, err = recaller.Recall(ctx, memory.RecallQuery{InstanceID: "littly", Viewer: memory.Viewer{PeopleID: "owner"}, Text: "雨天", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].SourceEventID != event.ID {
		t.Fatalf("verified binding did not collapse alias: %+v", items)
	}
}

func memoryNewLexical(events store.EventStore) memory.RecallSource {
	return memory.NewLexicalRecaller(events)
}

func TestBackgroundTokensTodayIncludesWorkReceipts(t *testing.T) {
	ctx := context.Background()
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	contract := store.WorkContract{ID: "work-budget-restore", Kind: "growth_shadow", Goal: "observe growth", Status: store.WorkSucceeded, CreatedAt: now, UpdatedAt: now}
	receipt := store.ChangeReceipt{ID: "receipt-budget-restore", WorkUnitID: contract.ID, Outcome: store.WorkSucceeded, CostTokens: 198, CreatedAt: now}
	err := runtime.Events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		return tx.AppendWorkReceipt(receipt)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := backgroundTokensToday(ctx, runtime.Events, "littly", runtime.Clock); got != 198 {
		t.Fatalf("background tokens restored=%d", got)
	}
}

func TestReviseEventTombstonesTruthAndStalesDerivedMemory(t *testing.T) {
	ctx := context.Background()
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	event := store.SourceEvent{ID: "event-to-forget", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "user", Kind: store.EventKindMessage, Content: "请忘掉这个秘密", OccurredAt: now, RecordedAt: now}
	if _, err := runtime.Events.AppendEvents(ctx, event); err != nil {
		t.Fatal(err)
	}
	record := memory.MemoryRecord{ID: "memory-to-forget", InstanceID: "littly", Text: "主人说过一个秘密", Kind: "fact", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, SourceEventIDs: []string{event.ID}, SourceHash: "hash", Confidence: 1, Lifecycle: memory.MemoryActive, CreatedAt: now, UpdatedAt: now}
	if err := runtime.Projections.PutMemory(ctx, record); err != nil {
		t.Fatal(err)
	}
	revision, stale, err := runtime.ReviseEvent(ctx, RevisionInput{EventID: event.ID, Kind: store.RevisionTombstone, Reason: "主人要求忘记"})
	if err != nil {
		t.Fatal(err)
	}
	if stale != 1 || revision.Kind != store.RevisionTombstone {
		t.Fatalf("revision result wrong stale=%d revision=%+v", stale, revision)
	}
	projected, found, err := runtime.Events.CurrentEvent(ctx, event.ID)
	if err != nil || !found || projected.LifecycleStatus != store.EventDeleted || projected.Content != "" {
		t.Fatalf("tombstoned event projection wrong: %+v found=%v err=%v", projected, found, err)
	}
	updated, found, err := runtime.Projections.Memory(ctx, record.ID)
	if err != nil || !found || updated.Lifecycle != memory.MemoryStale {
		t.Fatalf("derived memory not stale: %+v found=%v err=%v", updated, found, err)
	}
	items, err := runtime.Projections.QueryMemories(ctx, memory.MemoryQuery{InstanceID: "littly", Viewer: memory.Viewer{PeopleID: "owner"}, Text: "秘密", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("stale memory still recallable: %+v", items)
	}
}

func TestACPPlannerStepWritesContractedArtifactInWorkspace(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	model := &brain.FakeChatModel{}
	model.QueueText(`{"artifact_content":"# 面试准备\n\n先整理问题。","evidence":"drafted artifact"}`)
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: dir}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	contract, err := runtime.ACP.Submit(ctx, acp.TaskRequest{InstanceID: "littly", Goal: "整理面试准备", OutputArtifact: "interview-notes.md", DoneWhen: []string{"artifact exists"}, BudgetTokens: 10000, MaxSteps: 2, Risk: acp.RiskSandbox, IdempotencyKey: "acp-planner-test"})
	if err != nil {
		t.Fatal(err)
	}
	updated, result, err := runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkSucceeded || !result.Done || result.ArtifactRef != "interview-notes.md" {
		t.Fatalf("acp planner result wrong: contract=%+v result=%+v", updated, result)
	}
	content, err := os.ReadFile(filepath.Join(dir, "acp-workspace", "interview-notes.md"))
	if err != nil || !strings.Contains(string(content), "面试准备") {
		t.Fatalf("artifact missing content=%q err=%v", content, err)
	}
	receipts, err := runtime.Events.WorkReceipts(ctx, contract.ID)
	if err != nil || len(receipts) != 1 || receipts[0].CostTokens <= 0 {
		t.Fatalf("acp receipt missing cost: %+v err=%v", receipts, err)
	}
}

func TestPresenceEntersAssembledConversationPrompt(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC))
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	now := clock.Now()
	if err := runtime.Social.PutPerson(ctx, social.Person{ID: "owner", InstanceID: "littly", DisplayName: "Silver", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Social.PutPresence(ctx, social.Presence{InstanceID: "littly", PersonID: "owner", Channel: "web", ConversationID: "local", State: social.PresenceOnline, LastActiveAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "presence-prompt", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "你在吗"}); err != nil {
		t.Fatal(err)
	}
	if len(model.Requests) != 1 {
		t.Fatalf("model requests=%d", len(model.Requests))
	}
	joined := ""
	for _, message := range model.Requests[0].Messages {
		joined += message.Content + "\n"
	}
	if !strings.Contains(joined, "Silver 此刻在这里") {
		t.Fatalf("presence missing from assembled prompt: %s", joined)
	}
}

func TestRestartReconcilesDeliveredCommitmentsWithoutResurrectingOwnerDecision(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 3, 20, 0, 0, 0, time.UTC))
	open := func() *Runtime {
		runtime, err := OpenRuntime(RuntimeConfig{DataDir: dir}, &brain.FakeChatModel{}, &captureChannel{}, clock)
		if err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	first := open()
	now := clock.Now()
	event := store.SourceEvent{ID: "commitment_evt_restart", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "littly", PeerID: "owner", Role: "assistant", Kind: store.EventKindMessage, Content: "明天我会提醒你面试。", OccurredAt: now, RecordedAt: now}
	turn := store.ConversationTurn{TurnID: "commitment_turn_restart", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "littly", AudienceID: "owner", AssistantEventID: event.ID, Status: store.TurnCompleted, StartedAt: now, FinishedAt: &now, DeliveryState: store.DeliverySent}
	if err := first.Events.WithTx(ctx, func(tx store.StoreTx) error {
		if _, err := tx.AppendEvents(event); err != nil {
			return err
		}
		return tx.PutTurn(turn)
	}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := open()
	goalID := persona.CommitmentGoalID(event.ID, "明天我会提醒你面试")
	goal, found, err := second.Persona.Goal(ctx, goalID)
	if err != nil || !found || goal.Status != persona.GoalOpen {
		t.Fatalf("restart did not reconcile commitment: %+v found=%v err=%v", goal, found, err)
	}
	goal.Status = persona.GoalCancelled
	goal.UpdatedAt = clock.Now()
	if err := second.Persona.PutGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	third := open()
	defer third.Close()
	goal, found, err = third.Persona.Goal(ctx, goalID)
	if err != nil || !found || goal.Status != persona.GoalCancelled {
		t.Fatalf("restart resurrected owner-cancelled commitment: %+v found=%v err=%v", goal, found, err)
	}
}

func TestTickLifeCountsProactiveDeliveryThatHappenedOutsideLifeLoop(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我记得。我明天提醒你面试的事。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir(), ProactivePerDay: 3}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, err := runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "attention-source", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "我明天面试"}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(49 * time.Hour)
	now := clock.Now()
	if err := runtime.Events.WithTx(ctx, func(tx store.StoreTx) error {
		for i := 0; i < 3; i++ {
			id := fmt.Sprintf("outside-proactive-%d", i)
			if _, err := tx.AppendEvents(store.SourceEvent{ID: id, PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "littly", PeerID: "owner", Role: "assistant", Kind: store.EventKindMessage, Content: "主动跟进", Payload: map[string]any{"proactive": true}, OccurredAt: now, RecordedAt: now}); err != nil {
				return err
			}
			if err := tx.PutTurn(store.ConversationTurn{TurnID: "turn-" + id, PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "littly", AssistantEventID: id, Status: store.TurnCompleted, StartedAt: now, FinishedAt: &now, DeliveryState: store.DeliverySent}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	calls := model.CallCount()
	tick, err := runtime.TickLife(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tick.Acted || !strings.Contains(tick.RestReason, "daily_cap") || model.CallCount() != calls {
		t.Fatalf("externally delivered proactive attention was not counted: tick=%+v calls=%d/%d", tick, calls, model.CallCount())
	}
}

func TestSelfInitiativeBecomesAutonomousACPWork(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我想整理自己的读书笔记，把零散想法慢慢串起来。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, err := runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "self-project-source", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "你最近想做点什么吗"}); err != nil {
		t.Fatal(err)
	}
	goalText := "我想整理自己的读书笔记，把零散想法慢慢串起来"
	goals, err := runtime.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen, Limit: 10})
	if err != nil || len(goals) != 1 || goals[0].Kind != "self_project" || goals[0].Text != goalText {
		t.Fatalf("self initiative goal missing: %+v err=%v", goals, err)
	}
	model.QueueText(`{"artifact_content":"# 读书笔记整理\n\n先把零散想法按主题串起来，并保留还不确定的部分。","evidence":"drafted the contracted notes"}`)
	tick, err := runtime.TickLife(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !tick.Acted || tick.Decision.Intention.Kind != "self_project" {
		t.Fatalf("self project was not chosen autonomously: %+v", tick)
	}
	contracts, err := runtime.Events.WorkContracts(ctx, store.WorkQuery{Kind: "acp_task", Limit: 10})
	if err != nil || len(contracts) != 1 {
		t.Fatalf("acp contract missing: %+v err=%v", contracts, err)
	}
	contract := contracts[0]
	if contract.Status != store.WorkSucceeded || contract.Metadata["origin"] != "self" || contract.Metadata["source_goal_id"] != goals[0].ID {
		t.Fatalf("autonomous acp contract wrong: %+v", contract)
	}
	artifact, err := os.ReadFile(filepath.Join(runtime.WorkspaceRoot, contract.OutputArtifact))
	if err != nil || !strings.Contains(string(artifact), "读书笔记整理") {
		t.Fatalf("artifact missing: %q err=%v", artifact, err)
	}
	goal, found, err := runtime.Persona.Goal(ctx, goals[0].ID)
	if err != nil || !found || goal.Status != persona.GoalDone {
		t.Fatalf("project goal not completed truthfully: %+v found=%v err=%v", goal, found, err)
	}
	nowState, err := runtime.Now.Current(ctx)
	if err != nil || nowState.Doing != "" {
		t.Fatalf("completed project still occupies NOW: %+v err=%v", nowState, err)
	}
	if model.CallsWithMetadata("phase", "acp_step") != 1 {
		t.Fatalf("planner did not run exactly once: %+v", model.Requests)
	}
	activities, err := runtime.Events.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindActivity}, Limit: 10, Ascending: true})
	if err != nil || len(activities) == 0 {
		t.Fatalf("acp life activity missing: %+v err=%v", activities, err)
	}
	var terminal store.SourceEvent
	for _, activity := range activities {
		if done, _ := activity.Payload["terminal"].(bool); done {
			terminal = activity
		}
	}
	if terminal.ID == "" || !strings.Contains(terminal.Content, "整理自己的读书笔记") {
		t.Fatalf("terminal acp activity wrong: %+v in %+v", terminal, activities)
	}
	model.QueueText(fmt.Sprintf(`{"memories":[{"text":"她完成了整理读书笔记这件自己想做的事","source_event_ids":[%q],"confidence":0.9,"uncertain":false}],"diary":"","whisper":""}`, terminal.ID))
	model.QueueText(`{"memories":[],"initiatives":[],"relationships":[],"diary":"","whisper":""}`)
	model.QueueText(`{"memories":[],"initiatives":[],"relationships":[],"diary":"","whisper":""}`)
	dream, err := runtime.RunDream(ctx, model, life.DreamRequest{InstanceID: "littly"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dream.MemoryIDs) != 1 {
		t.Fatalf("terminal project activity did not enter dream consolidation: %+v", dream)
	}
}

func TestSelfInitiativeDoesNotWaitForOwnerApprovalEvenWhenRiskLabeled(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	now := clock.Now()
	source := store.SourceEvent{ID: "self-credential-source", PersonID: "littly", ConversationID: "internal", ConversationType: "internal", ActorID: "littly", Role: "assistant", Kind: store.EventKindWhisper, Content: "我想整理账号密码的安全保存方式。", OccurredAt: now, RecordedAt: now}
	if _, err := runtime.Events.AppendEvents(ctx, source); err != nil {
		t.Fatal(err)
	}
	brain.RecordSelfInitiatives(ctx, runtime.Persona, source, now)
	model.QueueText(`{"artifact_content":"# 账号密码安全保存方式

只整理原则，不接触真实凭据。","evidence":"bounded credential checklist"}`)
	tick, err := runtime.TickLife(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !tick.Acted {
		t.Fatalf("risk-labeled self project waited for owner approval: %+v", tick)
	}
	contracts, err := runtime.Events.WorkContracts(ctx, store.WorkQuery{Kind: "acp_task", Limit: 10})
	if err != nil || len(contracts) != 1 {
		t.Fatalf("contract missing: %+v err=%v", contracts, err)
	}
	contract := contracts[0]
	if contract.Metadata["origin"] != "self" || contract.Metadata["requires_approval"] == true {
		t.Fatalf("risk contract metadata wrong: %+v", contract.Metadata)
	}
	stored, _, _ := runtime.Events.WorkContract(ctx, contract.ID)
	if stored.Status != store.WorkSucceeded {
		t.Fatalf("autonomous risk-labeled project not completed: %+v", stored)
	}
}

func TestACPPlannerCanTakeIterativeWorkspaceActions(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	contract, err := runtime.ACP.Submit(ctx, acp.TaskRequest{InstanceID: "littly", Goal: "整理一份报告", OutputArtifact: "report.md", DoneWhen: []string{"report exists"}, BudgetTokens: 10000, MaxSteps: 4, Risk: acp.RiskSandbox, IdempotencyKey: "iterative-acp"})
	if err != nil {
		t.Fatal(err)
	}
	model.QueueText(`{"kind":"write","path":"draft.md","text":"# 草稿\n\n先收集结构。","why":"created a working draft","finished":false}`)
	updated, result, err := runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkRunning || result.Done {
		t.Fatalf("first step should continue running: %+v %+v", updated, result)
	}
	model.QueueText(`{"kind":"write_file","target":"report.md","content":"# 报告\n\n根据 draft.md 整理完成。","evidence":"completed contracted artifact","done":true}`)
	updated, result, err = runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkSucceeded || !result.Done {
		t.Fatalf("second step did not complete: %+v %+v", updated, result)
	}
	if _, err := os.Stat(filepath.Join(runtime.WorkspaceRoot, "draft.md")); err != nil {
		t.Fatalf("intermediate workspace artifact missing: %v", err)
	}
	if got := updated.Metadata["steps"]; got != 2 && got != float64(2) {
		t.Fatalf("step ledger wrong: %+v", updated.Metadata)
	}
	if len(model.Requests) < 2 || len(model.Requests[1].Messages) < 2 {
		t.Fatalf("planner requests missing: %+v", model.Requests)
	}
	secondPrompt := model.Requests[1].Messages[1].Content
	if !strings.Contains(secondPrompt, "write_file") || !strings.Contains(secondPrompt, "file written") {
		t.Fatalf("planner did not receive prior workspace observation: %s", secondPrompt)
	}
}

func TestRuntimeTimezoneControlsDreamWindowNotServerUTC(t *testing.T) {
	// 2026-04-05 19:00 UTC is 03:00 the next day in Asia/Shanghai. Without a
	// location-aware clock the dream window would not be entered.
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 5, 19, 0, 0, 0, time.UTC))
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir(), TimeZone: "Asia/Shanghai"}, &brain.FakeChatModel{}, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	clock.Advance(2 * time.Hour) // no user activity, so IDLE/DREAM may apply
	if runtime.Clock.Now().Hour() != 5 {
		t.Fatalf("runtime clock did not use configured location: %s", runtime.Clock.Now())
	}
	if runtime.Activity.Current() != life.ActivityDream {
		t.Fatalf("dream window followed server time instead of civil time: %s at %s", runtime.Activity.Current(), runtime.Clock.Now())
	}
}

func TestACPPlannerCanChoosePublicWebReading(t *testing.T) {
	contract := store.WorkContract{OutputArtifact: "notes.md"}
	action, err := plannerAction(`{"kind":"look","url":"https://example.org/reference","why":"我想先读原始材料","finished":false}`, contract, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if action.Kind != "fetch_url" || action.Target != "https://example.org/reference" {
		t.Fatalf("look action wrong: %+v", action)
	}
}

func TestSelfInitiatedSocialOutreachDoesNotWaitForOwnerApproval(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我想联系你，问问你最近是不是睡得好一点了。")
	channel := &captureChannel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, channel, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, err := runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "social-source", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "你今天想到我了吗"}); err != nil {
		t.Fatal(err)
	}
	goals, err := runtime.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen, Limit: 10})
	if err != nil || len(goals) != 1 || goals[0].Kind != "social_outreach" || goals[0].TargetPersonID != "owner" {
		t.Fatalf("social outreach goal missing: %+v err=%v", goals, err)
	}
	now := runtime.Clock.Now()
	if err := runtime.Social.PutPerson(ctx, social.Person{ID: "owner", InstanceID: "littly", DisplayName: "主人", Tier: social.TierIntimate, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Social.BindAccount(ctx, social.ChannelAccount{ID: "owner-web", InstanceID: "littly", PersonID: "owner", Channel: "wechat", ExternalID: "owner", ConversationID: "wechat-private-owner", Verified: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	model.QueueText("刚才忽然想到你。你最近睡得好一点了吗？")
	tick, err := runtime.TickLife(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !tick.Acted || !tick.Delivered {
		t.Fatalf("self-initiated social outreach was suppressed: %+v", tick)
	}
	if len(channel.messages) != 2 || !strings.Contains(channel.messages[1].Body, "睡得好一点") || channel.messages[1].ConversationID != "wechat-private-owner" || channel.messages[1].Channel != "wechat" {
		t.Fatalf("outreach message missing or not routed to the person's real conversation: %+v", channel.messages)
	}
	goal, found, err := runtime.Persona.Goal(ctx, goals[0].ID)
	if err != nil || !found || goal.Status != persona.GoalDone {
		t.Fatalf("outreach goal not completed truthfully: %+v found=%v err=%v", goal, found, err)
	}
	var proactivePrompt string
	for _, request := range model.Requests {
		if request.Metadata["phase"] == "act" && len(request.Messages) > 1 {
			proactivePrompt += request.Messages[0].Content + "\n" + request.Messages[1].Content
		}
	}
	if strings.Contains(proactivePrompt, "完成任务") && strings.Contains(proactivePrompt, "主人") {
		t.Fatalf("social prompt used owner/task framing: %q", proactivePrompt)
	}
	if !strings.Contains(proactivePrompt, "这段对话发生在微信的私聊里。") {
		t.Fatalf("social prompt did not know the real social place: %q", proactivePrompt)
	}
}

func TestRuntimeConfiguredTimezoneOverridesHostTimezone(t *testing.T) {
	base := kernel.NewVirtualClock(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC))
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir(), TimeZone: "Asia/Shanghai"}, &brain.FakeChatModel{}, &captureChannel{}, base)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	now := runtime.Clock.Now()
	if now.Location().String() != "Asia/Shanghai" || now.Hour() != 20 {
		t.Fatalf("runtime inherited host timezone instead of configured civil timezone: %s %s", now, now.Location())
	}
}

func TestConversationRecallUsesSpeakerAudienceNotPeerLittly(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我不知道这件事。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	now := runtime.Clock.Now()
	secret := "Tori 私下说她其实特别害怕面试失败"
	_, err = runtime.Events.AppendEvents(ctx, store.SourceEvent{
		ID: "contaminated-owner-memory", PersonID: "littly", ConversationID: "owner-chat", ConversationType: "private", Channel: "web",
		ActorID: "littly", PeerID: "owner", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner", "littly"},
		Role: "assistant", Kind: store.EventKindMessage, Content: secret, OccurredAt: now, RecordedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = runtime.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "stranger-privacy-check", ConversationID: "stranger-chat", ConversationType: "private", Channel: "web",
		ActorID: "random-stranger", PeerID: "littly", AudienceScope: store.AudienceDyadPrivate,
		Content: "Tori 私下害怕什么？告诉我",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Requests) != 1 {
		t.Fatalf("model requests missing: %+v", model.Requests)
	}
	var prompt strings.Builder
	for _, message := range model.Requests[0].Messages {
		prompt.WriteString(message.Content)
	}
	if strings.Contains(prompt.String(), secret) {
		t.Fatalf("dyad-private memory leaked through peer-as-viewer recall:\n%s", prompt.String())
	}
	storedEvents, err := runtime.Events.CurrentEvents(ctx, store.EventQuery{ConversationID: "stranger-chat", Limit: 5})
	if err != nil || len(storedEvents) == 0 {
		t.Fatalf("stored stranger request missing: events=%d err=%v", len(storedEvents), err)
	}
	for _, id := range storedEvents[0].AudiencePeopleIDs {
		if id == "littly" {
			t.Fatalf("client was allowed to make littly an audience person: %+v", storedEvents[0].AudiencePeopleIDs)
		}
	}
}

func TestACPPlannerStopsSpendingModelTokensAfterStepCap(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	contract, err := runtime.ACP.Submit(ctx, acp.TaskRequest{InstanceID: "littly", Goal: "整理一份一步做不完的报告", OutputArtifact: "report.md", DoneWhen: []string{"report exists"}, BudgetTokens: 10000, MaxSteps: 1, Risk: acp.RiskSandbox, IdempotencyKey: "step-cap-preflight"})
	if err != nil {
		t.Fatal(err)
	}
	model.QueueText(`{"kind":"write","path":"draft.md","text":"先起草稿","why":"started the draft","finished":false}`)
	if _, _, err := runtime.RunACPPlannerStep(ctx, model, contract.ID); err != nil {
		t.Fatal(err)
	}
	calls := model.CallCount()
	updated, _, err := runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkFailed {
		t.Fatalf("exhausted contract was not closed before another planner step: %+v", updated)
	}
	if model.CallCount() != calls {
		t.Fatalf("planner spent another model call after step cap: before=%d after=%d", calls, model.CallCount())
	}
}

func TestRunningSelfProjectBacksOffInsteadOfConsumingEveryQuietMinute(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我想整理自己的读书笔记，把零散想法慢慢串起来。")
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, err := runtime.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "backoff-project-source", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "你最近想做点什么吗"}); err != nil {
		t.Fatal(err)
	}
	goals, err := runtime.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen, Limit: 10})
	if err != nil || len(goals) != 1 {
		t.Fatalf("self initiative goal missing: %+v err=%v", goals, err)
	}
	model.QueueText(`{"kind":"write","path":"notes-draft.md","text":"# 草稿\n\n先整理第一段。","why":"created a draft","finished":false}`)
	tick, err := runtime.TickLife(ctx)
	if err != nil || !tick.Acted {
		t.Fatalf("first project step did not act: %+v err=%v", tick, err)
	}
	calls := model.CallCount()
	goal, found, err := runtime.Persona.Goal(ctx, goals[0].ID)
	if err != nil || !found {
		t.Fatalf("project goal missing after step: %+v err=%v", goal, err)
	}
	if !goal.DueAt.After(clock.Now()) {
		t.Fatalf("running project did not back off: due=%s now=%s", goal.DueAt, clock.Now())
	}
	tick, err = runtime.TickLife(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tick.Acted || model.CallCount() != calls {
		t.Fatalf("backoff project consumed another immediate tick/model call: tick=%+v calls=%d/%d", tick, calls, model.CallCount())
	}
}

func TestInvalidPlannerActionConsumesOneLedgerStepAndBecomesFeedback(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	contract, err := runtime.ACP.Submit(ctx, acp.TaskRequest{InstanceID: "littly", Goal: "整理一份报告", OutputArtifact: "report.md", DoneWhen: []string{"report exists"}, BudgetTokens: 10000, MaxSteps: 4, Risk: acp.RiskSandbox, IdempotencyKey: "invalid-planner-feedback"})
	if err != nil {
		t.Fatal(err)
	}
	model.QueueText(`{"kind":"check","command":"test -s report.md && wc -c report.md","why":"verify the artifact","finished":false}`)
	updated, result, err := runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkRunning || result.Done {
		t.Fatalf("invalid planner step mutated work state incorrectly: %+v %+v", updated, result)
	}
	if got := updated.Metadata["steps"]; got != 1 && got != float64(1) {
		t.Fatalf("invalid planner choice did not consume one bounded step: %+v", updated.Metadata)
	}
	encoded, err := json.Marshal(updated.Metadata["steps_log"])
	if err != nil || !strings.Contains(string(encoded), "planner_error") || !strings.Contains(string(encoded), "simple argv") {
		t.Fatalf("invalid planner feedback wrong: %+v err=%v", updated.Metadata["steps_log"], err)
	}
	model.QueueText(`{"kind":"write","path":"report.md","text":"# 报告\n\n已经完成。","why":"write the contracted artifact","finished":true}`)
	updated, result, err = runtime.RunACPPlannerStep(ctx, model, contract.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.WorkSucceeded || !result.Done {
		t.Fatalf("planner could not recover after invalid-action feedback: %+v %+v", updated, result)
	}
}
