package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
)

func openGoldenRuntime(t *testing.T, model *brain.FakeChatModel, channel brain.Channel) *Runtime {
	t.Helper()
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, channel, kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	return runtime
}

func TestGoldenRetryDoesNotDuplicateSendOrModelCall(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	channel := &captureChannel{}
	runtime := openGoldenRuntime(t, model, channel)
	input := brain.IncomingMessage{
		RequestKey: "same-human-request", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "你在吗",
	}
	first, err := runtime.Conversation.HandleMessage(ctx, input)
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	second, err := runtime.Conversation.HandleMessage(ctx, input)
	if err != nil {
		t.Fatalf("retry turn: %v", err)
	}
	if !second.Duplicate || first.Turn.TurnID != second.Turn.TurnID {
		t.Fatalf("retry was not deduplicated: %+v / %+v", first.Turn, second.Turn)
	}
	if model.CallCount() != 1 || len(channel.messages) != 1 {
		t.Fatalf("retry duplicated side effects: model=%d sends=%d", model.CallCount(), len(channel.messages))
	}
}

func TestGoldenHerOwnPromiseBecomesOpenCommitment(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我记得。我明天提醒你面试的事。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	_, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "promise-turn", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "我明天面试，好紧张",
	})
	if err != nil {
		t.Fatalf("promise turn: %v", err)
	}
	goals, err := runtime.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen, Limit: 10})
	if err != nil {
		t.Fatalf("goals: %v", err)
	}
	if len(goals) != 1 || !strings.Contains(goals[0].Text, "明天提醒") || goals[0].SourceEventID == "" {
		t.Fatalf("commitment was not recorded with provenance: %+v", goals)
	}
}

func TestGoldenDyadMemoryDoesNotLeakToAnotherPerson(t *testing.T) {
	ctx := context.Background()
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	events := []store.SourceEvent{
		{ID: "owner-secret", PersonID: "littly", ConversationID: "owner-chat", ConversationType: "private", Channel: "cli", ActorID: "owner", PeerID: "owner", ParticipantIDs: []string{"owner"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "user", Kind: store.EventKindMessage, Content: "我其实特别怕明天面试失败", OccurredAt: now, RecordedAt: now},
		{ID: "other-message", PersonID: "littly", ConversationID: "other-chat", ConversationType: "private", Channel: "cli", ActorID: "other", PeerID: "other", ParticipantIDs: []string{"other"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"other"}, Role: "user", Kind: store.EventKindMessage, Content: "我喜欢摇滚现场", OccurredAt: now, RecordedAt: now},
	}
	if _, err := runtime.Events.AppendEvents(ctx, events...); err != nil {
		t.Fatalf("append events: %v", err)
	}
	recaller := memory.NewLexicalRecaller(runtime.Events)
	ownerItems, err := recaller.Recall(ctx, memory.RecallQuery{Viewer: memory.Viewer{PeopleID: "owner", ConversationID: "owner-chat"}, Text: "面试失败", Limit: 5})
	if err != nil || len(ownerItems) != 1 {
		t.Fatalf("owner recall wrong: %+v err=%v", ownerItems, err)
	}
	otherItems, err := recaller.Recall(ctx, memory.RecallQuery{Viewer: memory.Viewer{PeopleID: "other", ConversationID: "other-chat"}, Text: "面试失败", Limit: 5})
	if err != nil {
		t.Fatalf("other recall: %v", err)
	}
	if len(otherItems) != 0 {
		t.Fatalf("dyad-private memory leaked to another person: %+v", otherItems)
	}
}

func TestGoldenPromptDoesNotExposeHarnessBureaucracy(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我在听。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	_, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "prompt-check", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "今天过得怎么样",
	})
	if err != nil {
		t.Fatalf("prompt turn: %v", err)
	}
	if len(model.Requests) != 1 {
		t.Fatalf("model requests missing: %+v", model.Requests)
	}
	var promptText strings.Builder
	for _, message := range model.Requests[0].Messages {
		promptText.WriteString(message.Content)
		promptText.WriteByte('\n')
	}
	for _, forbidden := range []string{"corr_id", "change_seq", "outbox", "Gate 1", "Gate 2", "tool_call", "prompt block"} {
		if strings.Contains(strings.ToLower(promptText.String()), strings.ToLower(forbidden)) {
			t.Fatalf("model-facing prompt exposes harness bureaucracy %q:\n%s", forbidden, promptText.String())
		}
	}
}

func TestGoldenDueCommitmentBecomesOneProactiveAssistantMessage(t *testing.T) {
	ctx := context.Background()
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC))
	model := &brain.FakeChatModel{}
	model.QueueText("我记得。我明天提醒你面试的事。")
	model.QueueText("面试前记得深呼吸，我在。")
	channel := &captureChannel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, channel, clock)
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer runtime.Close()
	_, err = runtime.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "commitment-source", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "我明天面试，真的很紧张",
	})
	if err != nil {
		t.Fatalf("source turn: %v", err)
	}
	clock.Advance(49 * time.Hour)
	tick, err := runtime.TickLife(ctx)
	if err != nil {
		t.Fatalf("tick life: %v", err)
	}
	if !tick.Acted || !tick.Delivered {
		t.Fatalf("commitment did not act/deliver: %+v", tick)
	}
	if len(channel.messages) != 2 || model.CallCount() != 2 {
		t.Fatalf("proactive side effects wrong: messages=%d calls=%d", len(channel.messages), model.CallCount())
	}
	goals, err := runtime.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Limit: 10})
	if err != nil || len(goals) != 1 || goals[0].Status != persona.GoalDone {
		t.Fatalf("commitment not completed: %+v err=%v", goals, err)
	}
	// A second tick must not send the same reminder again.
	tick, err = runtime.TickLife(ctx)
	if err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if tick.Acted || len(channel.messages) != 2 || model.CallCount() != 2 {
		t.Fatalf("completed commitment repeated: %+v messages=%d calls=%d", tick, len(channel.messages), model.CallCount())
	}
}

func TestToolExecutionLeavesAppendOnlyAuditEvent(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.Queue(brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, ToolCalls: []brain.ToolCall{{ID: "call-now", Name: "update_now", Arguments: json.RawMessage(`{"activity":"整理思路"}`)}}}}, nil)
	model.QueueText("我整理好了。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	_, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "audit-tool", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "整理一下",
	})
	if err != nil {
		t.Fatalf("handle message: %v", err)
	}
	events, err := runtime.Events.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindAudit}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[0].AudienceScope != store.AudienceAgentPrivate || events[0].Payload["tool_name"] != "update_now" {
		t.Fatalf("tool audit missing or wrong: %+v", events)
	}
	if events[0].Payload["arguments_hash"] == "" || strings.Contains(events[0].Content, "整理思路") {
		t.Fatalf("audit leaked arguments or missing hash: %+v", events[0])
	}
}

func TestPromptBuildLeavesMetadataOnlyAuditEvent(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	_, err := runtime.Conversation.HandleMessage(ctx, brain.IncomingMessage{
		RequestKey: "audit-prompt", ConversationID: "local", ConversationType: "private",
		Channel: "cli", ActorID: "owner", PeerID: "owner", Content: "这是一句不应进入审计的话",
	})
	if err != nil {
		t.Fatal(err)
	}
	events, err := runtime.Events.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindAudit}, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Payload["trace"] == "prompt_build" {
			found = true
			if event.Payload["static_hash"] == "" || strings.Contains(event.Content, "不应进入审计") {
				t.Fatalf("bad prompt audit: %+v", event)
			}
		}
	}
	if !found {
		t.Fatalf("prompt audit missing: %+v", events)
	}
}
