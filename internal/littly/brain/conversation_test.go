package brain

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

func openConversationStore(t *testing.T) *store.SQLiteEventStore {
	t.Helper()
	eventStore, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "littly.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = eventStore.Close() })
	return eventStore
}

func testClock() *kernel.VirtualClock {
	return kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC))
}

func incoming(key, content string) IncomingMessage {
	return IncomingMessage{
		RequestKey: key, PersonID: "littly", ConversationID: "conv-a",
		ConversationType: "private", Channel: "test", ActorID: "person-a", PeerID: "person-a",
		Content: content,
	}
}

func newConversationService(eventStore store.EventStore, model ChatModel, channel Channel, clock kernel.Clock, toolExec ToolExecutor, specs []tools.Spec) *ConversationService {
	return NewConversationService(
		eventStore, model, PromptBuilder{}, memory.NewLexicalRecaller(eventStore), toolExec, nil, specs, channel, clock,
		ConversationConfig{
			InstanceID: "littly",
			Identity: StaticIdentity{
				Name: "Littly", Nature: "一个连续存在的数字人",
				Values: []string{"珍惜真实的关系"}, Expression: []string{"说话自然、简短"},
			},
			MaxContextChars: 12000,
		},
	)
}

func TestConversationFastPathRecordsAssistantAndDeliverySeparately(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.QueueText("我在，慢慢说。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent, ExternalID: "platform-1"}}}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)

	result, err := service.HandleMessage(ctx, incoming("req-1", "你在吗？"))
	if err != nil {
		t.Fatalf("handle message: %v", err)
	}
	if result.Turn.Status != store.TurnCompleted {
		t.Fatalf("turn not completed: %+v", result.Turn)
	}
	if result.Turn.DeliveryState != store.DeliverySent {
		t.Fatalf("delivery not recorded separately as sent: %+v", result.Turn)
	}
	if result.AssistantEvent.ID == "" || result.AssistantEvent.Role != "assistant" {
		t.Fatalf("assistant event missing: %+v", result.AssistantEvent)
	}
	if result.AssistantEvent.TurnID != result.Turn.TurnID || result.AssistantEvent.CorrelationID == "" {
		t.Fatalf("assistant event lacks traceability: %+v", result.AssistantEvent)
	}
	if len(channel.Sent) != 1 || channel.Sent[0].DeliveryID != "delivery_"+result.Turn.TurnID {
		t.Fatalf("outbound delivery was not stable/idempotent: %+v", channel.Sent)
	}
	if model.CallCount() != 1 {
		t.Fatalf("model called %d times", model.CallCount())
	}
	if got := model.Requests[0].Metadata["correlation_id"]; got == "" {
		t.Fatal("model invocation lacks correlation metadata")
	}
	userCount := 0
	for _, message := range model.Requests[0].Messages {
		if message.Role == "user" && strings.Contains(message.Content, "你在吗") {
			userCount++
		}
	}
	if userCount != 1 {
		t.Fatalf("current user message appeared %d times", userCount)
	}
}

func TestConversationSameRequestKeyDoesNotDuplicateModelEventOrDelivery(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.QueueText("我记得这件事。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)
	input := incoming("req-repeat", "别重复处理我")

	first, err := service.HandleMessage(ctx, input)
	if err != nil {
		t.Fatalf("first handle: %v", err)
	}
	second, err := service.HandleMessage(ctx, input)
	if err != nil {
		t.Fatalf("retry handle: %v", err)
	}
	if !second.Duplicate || second.Turn.TurnID != first.Turn.TurnID {
		t.Fatalf("retry did not reuse existing turn: first=%+v second=%+v", first.Turn, second.Turn)
	}
	if model.CallCount() != 1 || len(channel.Sent) != 1 {
		t.Fatalf("retry duplicated work: model=%d sends=%d", model.CallCount(), len(channel.Sent))
	}
	events, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", ConversationID: "conv-a"})
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected exactly request+assistant events, got %d: %+v", len(events), events)
	}
}

func TestConversationConcurrentSameRequestKeyWaitsForSingleExecution(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)
	input := incoming("req-concurrent-repeat", "并发重试只应执行一次")

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	model.Handler = func(ctx context.Context, req ChatRequest) (ChatResponse, error) {
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			return ChatResponse{Message: Message{Role: RoleAssistant, Content: "只生成一次。"}, FinishReason: "stop"}, nil
		case <-ctx.Done():
			return ChatResponse{}, ctx.Err()
		}
	}

	const callers = 12
	type outcome struct {
		result ConversationResult
		err    error
	}
	outcomes := make(chan outcome, callers)
	go func() {
		result, err := service.HandleMessage(ctx, input)
		outcomes <- outcome{result: result, err: err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first model call did not start")
	}
	for index := 1; index < callers; index++ {
		go func() {
			result, err := service.HandleMessage(ctx, input)
			outcomes <- outcome{result: result, err: err}
		}()
	}
	close(release)

	duplicates := 0
	turnID := ""
	for index := 0; index < callers; index++ {
		out := <-outcomes
		if out.err != nil {
			t.Fatalf("concurrent duplicate returned error: %v", out.err)
		}
		if turnID == "" {
			turnID = out.result.Turn.TurnID
		} else if out.result.Turn.TurnID != turnID {
			t.Fatalf("concurrent duplicates used different turns: %q vs %q", turnID, out.result.Turn.TurnID)
		}
		if out.result.Duplicate {
			duplicates++
		}
	}
	if duplicates != callers-1 {
		t.Fatalf("expected %d waiting duplicates, got %d", callers-1, duplicates)
	}
	if model.CallCount() != 1 || len(channel.Sent) != 1 {
		t.Fatalf("concurrent retry duplicated work: model=%d sends=%d", model.CallCount(), len(channel.Sent))
	}
	events, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", ConversationID: "conv-a"})
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected exactly request+assistant events, got %d: %+v", len(events), events)
	}
}

func TestConversationConcurrentConflictingRequestKeyRejected(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	model.Handler = func(ctx context.Context, req ChatRequest) (ChatResponse, error) {
		startOnce.Do(func() { close(started) })
		<-release
		return ChatResponse{Message: Message{Role: RoleAssistant, Content: "原始请求。"}, FinishReason: "stop"}, nil
	}
	firstDone := make(chan error, 1)
	go func() {
		_, err := service.HandleMessage(ctx, incoming("req-conflict-race", "原始内容"))
		firstDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first model call did not start")
	}
	_, err := service.HandleMessage(ctx, incoming("req-conflict-race", "不同内容"))
	if !errors.Is(err, store.ErrEventConflict) {
		t.Fatalf("conflicting concurrent request did not fail as conflict: %v", err)
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	if model.CallCount() != 1 {
		t.Fatalf("conflicting retry reached the model: %d", model.CallCount())
	}
}

func TestConversationModelFailureLeavesNoAssistantMemory(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.Queue(ChatResponse{}, errors.New("provider exploded"))
	channel := &FakeChannel{}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)

	_, err := service.HandleMessage(ctx, incoming("req-fail", "这次会失败"))
	if err == nil {
		t.Fatal("expected model error")
	}
	turn, found, err := eventStore.Turn(ctx, inputTurnID(incoming("req-fail", "")))
	if err != nil || !found {
		t.Fatalf("turn missing: found=%v err=%v", found, err)
	}
	if turn.Status != store.TurnFailed || turn.FailureClass != store.FailureModel {
		t.Fatalf("failure lifecycle wrong: %+v", turn)
	}
	assistantEvents, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Roles: []string{"assistant"}})
	if err != nil {
		t.Fatalf("query assistant events: %v", err)
	}
	if len(assistantEvents) != 0 {
		t.Fatalf("failed turn invented assistant memory: %+v", assistantEvents)
	}
	if len(channel.Sent) != 0 {
		t.Fatalf("failed turn attempted delivery: %+v", channel.Sent)
	}
}

func TestConversationEmptyModelAnswerIsValidNoReply(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.QueueText("")
	channel := &FakeChannel{}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)
	result, err := service.HandleMessage(ctx, incoming("req-silent", "……"))
	if err != nil {
		t.Fatalf("no-reply should not be an error: %v", err)
	}
	if result.Turn.Status != store.TurnNoReply {
		t.Fatalf("expected no_reply, got %+v", result.Turn)
	}
	if len(channel.Sent) != 0 {
		t.Fatalf("silent turn sent a message: %+v", channel.Sent)
	}
}

func TestConversationToolResultContinuesAndIsRecordedAsPrivateFact(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.Queue(ChatResponse{Message: Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call-1", Name: "lookup", Arguments: json.RawMessage(`{"q":"雨"}`)}}}}, nil)
	model.QueueText("查到了，明天可能会下雨。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	registry := tools.NewRegistry()
	spec := tools.Spec{
		Name: "lookup", Description: "查找一条简短事实", Parameters: json.RawMessage(`{"type":"object"}`),
		Risk: tools.RiskRead, SideEffect: tools.SideEffectRead,
	}
	if err := registry.Register(spec); err != nil {
		t.Fatalf("register tool: %v", err)
	}
	calls := 0
	executor := tools.NewGuardedExecutor(registry, func(ctx context.Context, call tools.Call) (tools.Result, error) {
		calls++
		return tools.Result{OK: true, Content: "预报说明天有雨"}, nil
	}, nil, testClock())
	service := newConversationService(eventStore, model, channel, testClock(), executor, registry.Specs())

	result, err := service.HandleMessage(ctx, incoming("req-tool", "明天会下雨吗"))
	if err != nil {
		t.Fatalf("handle tool turn: %v", err)
	}
	if result.Turn.Status != store.TurnCompleted || calls != 1 {
		t.Fatalf("tool turn wrong: result=%+v calls=%d", result.Turn, calls)
	}
	toolEvents, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindToolResult}})
	if err != nil {
		t.Fatalf("query tool events: %v", err)
	}
	if len(toolEvents) != 1 || toolEvents[0].AudienceScope != store.AudienceAgentPrivate {
		t.Fatalf("tool fact missing or not private: %+v", toolEvents)
	}
	if model.CallCount() != 2 {
		t.Fatalf("expected tool continuation model call, got %d", model.CallCount())
	}
}

func TestOutboxRetriesUndeliveredTurnOnceWithoutDuplicatingAfterReceipt(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	clock := testClock()
	now := clock.Now()
	assistant := store.SourceEvent{
		ID: "assistant-outbox", PersonID: "littly", ConversationID: "conv-a", ConversationType: "private",
		Channel: "test", ActorID: "littly", PeerID: "person-a", AudienceScope: store.AudienceDyadPrivate,
		AudiencePeopleIDs: []string{"person-a"}, Role: "assistant", Kind: store.EventKindMessage,
		Content: "补发这句话", OccurredAt: now, RecordedAt: now, TurnID: "turn-outbox",
	}
	if _, err := eventStore.AppendEvents(ctx, assistant); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	finished := now
	turn := store.ConversationTurn{
		TurnID: "turn-outbox", PersonID: "littly", ConversationID: "conv-a", Channel: "test",
		RequestEventID: "request-outbox", AssistantEventID: assistant.ID, Status: store.TurnCompleted,
		StartedAt: now, FinishedAt: &finished, DeliveryState: store.DeliveryNotAttempted,
	}
	if err := eventStore.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
		t.Fatalf("put turn: %v", err)
	}
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	outbox := NewOutbox(eventStore, channel, clock)
	delivered, err := outbox.DeliverPending(ctx, "littly", 10)
	if err != nil {
		t.Fatalf("deliver pending: %v", err)
	}
	if delivered != 1 || len(channel.Sent) != 1 || channel.Sent[0].DeliveryID != "delivery_turn-outbox" {
		t.Fatalf("outbox delivery wrong: delivered=%d sent=%+v", delivered, channel.Sent)
	}
	delivered, err = outbox.DeliverPending(ctx, "littly", 10)
	if err != nil {
		t.Fatalf("second deliver pending: %v", err)
	}
	if delivered != 0 || len(channel.Sent) != 1 {
		t.Fatalf("outbox duplicated delivery after receipt: delivered=%d sent=%+v", delivered, channel.Sent)
	}
}

func TestConflictingRequestKeyWritesNeitherEventNorTurn(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	channel := &FakeChannel{}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)
	input := incoming("req-conflict", "原始内容")
	event := store.SourceEvent{
		ID: inputEventID(input), PersonID: "littly", ConversationID: input.ConversationID,
		ActorID: input.ActorID, PeerID: input.PeerID, ParticipantIDs: []string{input.ActorID},
		AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{input.ActorID},
		Role: "user", Kind: store.EventKindMessage, Content: "不同内容",
		OccurredAt: testClock().Now(), RecordedAt: testClock().Now(), RequestKey: input.RequestKey,
	}
	if _, err := eventStore.AppendEvents(ctx, event); err != nil {
		t.Fatalf("seed conflicting event: %v", err)
	}
	if _, err := service.HandleMessage(ctx, input); err == nil {
		t.Fatal("expected conflict error")
	}
	if _, found, err := eventStore.Turn(ctx, inputTurnID(input)); err != nil || found {
		t.Fatalf("conflicting request created turn: found=%v err=%v", found, err)
	}
	if model.CallCount() != 0 || len(channel.Sent) != 0 {
		t.Fatalf("conflicting request reached model/channel")
	}
}

func TestTurnRecoveryMarksOnlyExpiredProcessingTurnsInterrupted(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	clock := testClock()
	started := clock.Now()
	for _, turnID := range []string{"old-turn", "fresh-turn"} {
		turn := store.ConversationTurn{
			TurnID: turnID, PersonID: "littly", ConversationID: "conv-a", Status: store.TurnProcessing,
			StartedAt: started, DeliveryState: store.DeliveryNotAttempted,
		}
		if turnID == "fresh-turn" {
			turn.StartedAt = started.Add(90 * time.Second)
		}
		if err := eventStore.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
			t.Fatalf("put turn: %v", err)
		}
	}
	clock.Advance(2 * time.Minute)
	recovered, err := NewTurnRecovery(eventStore, clock, time.Minute).RecoverInterrupted(ctx, "littly", 10)
	if err != nil {
		t.Fatalf("recover interrupted: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("expected one expired turn, recovered %d", recovered)
	}
	oldTurn, _, _ := eventStore.Turn(ctx, "old-turn")
	freshTurn, _, _ := eventStore.Turn(ctx, "fresh-turn")
	if oldTurn.Status != store.TurnInterrupted || oldTurn.FailureClass != store.FailureCancelled {
		t.Fatalf("old turn not interrupted correctly: %+v", oldTurn)
	}
	if freshTurn.Status != store.TurnProcessing {
		t.Fatalf("fresh turn was incorrectly interrupted: %+v", freshTurn)
	}
}

func TestConversationSuccessfulReplyExtractsHerCommitments(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	personaStore, err := persona.OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatalf("open persona store: %v", err)
	}
	defer personaStore.Close()
	model := &FakeChatModel{}
	model.QueueText("我会明天提醒你面试。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	service := newConversationService(eventStore, model, channel, testClock(), nil, nil)
	service.SetPersonaStore(personaStore)
	result, err := service.HandleMessage(ctx, incoming("req-commitment", "明天面试好紧张"))
	if err != nil {
		t.Fatalf("handle commitment turn: %v", err)
	}
	goals, err := personaStore.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen})
	if err != nil {
		t.Fatalf("query goals: %v", err)
	}
	if len(goals) != 1 || goals[0].SourceEventID != result.AssistantEvent.ID || goals[0].DueText != "明天" {
		t.Fatalf("commitment missing provenance/due evidence: %+v", goals)
	}
}

func TestOutboxChannelFailureDoesNotBlockOtherPendingMessages(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	clock := testClock()
	now := clock.Now()
	for _, id := range []string{"a", "b"} {
		assistant := store.SourceEvent{ID: "assistant-" + id, PersonID: "littly", ConversationID: "conv", Channel: "test", ActorID: "littly", AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "assistant", Kind: store.EventKindMessage, Content: "message " + id, OccurredAt: now, RecordedAt: now, TurnID: "turn-" + id}
		if _, err := eventStore.AppendEvents(ctx, assistant); err != nil {
			t.Fatal(err)
		}
		finished := now
		if err := eventStore.WithTx(ctx, func(tx store.StoreTx) error {
			return tx.PutTurn(store.ConversationTurn{TurnID: "turn-" + id, PersonID: "littly", ConversationID: "conv", Channel: "test", RequestEventID: "request-" + id, AssistantEventID: assistant.ID, Status: store.TurnCompleted, StartedAt: now, FinishedAt: &finished, DeliveryState: store.DeliveryNotAttempted})
		}); err != nil {
			t.Fatal(err)
		}
	}
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliveryFailed, Error: "down"}, {State: ChannelDeliverySent}}}
	outbox := NewOutbox(eventStore, channel, clock)
	delivered, err := outbox.DeliverPending(ctx, "littly", 10)
	if err != nil {
		t.Fatalf("channel failure blocked pending scan: %v", err)
	}
	if delivered != 1 || len(channel.Sent) != 2 {
		t.Fatalf("pending scan wrong delivered=%d sent=%+v", delivered, channel.Sent)
	}
}

func TestInterruptedTurnRetriesSameRequestWithoutDuplicatingHumanEvent(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	clock := testClock()
	input := incoming("req-interrupted-retry", "刚才断掉了吗")
	started := clock.Now()
	input.OccurredAt = started
	normalized := input
	normalized.AudienceScope = store.AudienceDyadPrivate
	normalized.AudiencePeopleIDs = []string{"person-a"}
	normalized.ParticipantIDs = []string{"person-a"}
	request := store.SourceEvent{
		ID: inputEventID(normalized), PersonID: normalized.PersonID, ConversationID: normalized.ConversationID,
		ConversationType: normalized.ConversationType, Channel: normalized.Channel,
		ActorID: normalized.ActorID, PeerID: normalized.PeerID, ParticipantIDs: normalized.ParticipantIDs,
		AudienceScope: normalized.AudienceScope, AudiencePeopleIDs: normalized.AudiencePeopleIDs,
		Role: "user", Kind: store.EventKindMessage, Content: normalized.Content,
		OccurredAt: started, RecordedAt: started, TurnID: inputTurnID(normalized), RequestKey: normalized.RequestKey,
	}
	if _, err := eventStore.AppendEvents(ctx, request); err != nil {
		t.Fatal(err)
	}
	finished := started.Add(time.Minute)
	turn := store.ConversationTurn{
		TurnID: inputTurnID(normalized), PersonID: normalized.PersonID, ConversationID: normalized.ConversationID,
		ConversationType: normalized.ConversationType, Channel: normalized.Channel,
		ActorID: normalized.ActorID, AudienceID: normalized.PeerID, RequestEventID: request.ID,
		Status: store.TurnInterrupted, StartedAt: started, FinishedAt: &finished, Attempt: 1,
		DeliveryState: store.DeliveryNotAttempted,
	}
	if err := eventStore.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
		t.Fatal(err)
	}
	clock.Advance(3 * time.Minute)
	model := &FakeChatModel{}
	model.QueueText("我还在，刚才只是断了一下。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	service := newConversationService(eventStore, model, channel, clock, nil, nil)
	result, err := service.HandleMessage(ctx, input)
	if err != nil {
		t.Fatalf("retry interrupted turn: %v", err)
	}
	if result.Turn.Status != store.TurnCompleted || result.Turn.Attempt != 2 || len(channel.Sent) != 1 {
		t.Fatalf("interrupted retry wrong: turn=%+v sent=%+v", result.Turn, channel.Sent)
	}
	events, err := eventStore.CurrentEvents(ctx, store.EventQuery{PersonID: "littly", ConversationID: "conv-a", Roles: []string{"user"}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ID != request.ID {
		t.Fatalf("retry duplicated human event: %+v", events)
	}
}

func TestCommitmentProjectsOnlyAfterSuccessfulDelivery(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	personaStore, err := persona.OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer personaStore.Close()
	model := &FakeChatModel{}
	model.QueueText("明天我会提醒你面试。")
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliveryUnknown}, {State: ChannelDeliverySent}}}
	clock := testClock()
	service := newConversationService(eventStore, model, channel, clock, nil, nil)
	service.SetPersonaStore(personaStore)
	result, err := service.HandleMessage(ctx, incoming("req-delivery-commitment", "明天面试"))
	if err != nil {
		t.Fatal(err)
	}
	goals, err := personaStore.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen})
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 0 {
		t.Fatalf("undelivered promise became commitment: %+v", goals)
	}
	pending, found, err := eventStore.Turn(ctx, result.Turn.TurnID)
	if err != nil || !found || pending.DeliveryAttempts != 1 || pending.NextDeliveryAt == nil {
		t.Fatalf("retry backoff was not persisted: %+v found=%v err=%v", pending, found, err)
	}
	clock.Advance(61 * time.Second)
	outbox := NewOutbox(eventStore, channel, clock)
	outbox.SetPersonaStore(personaStore)
	if _, err := outbox.DeliverPending(ctx, "littly", 10); err != nil {
		t.Fatal(err)
	}
	goals, err = personaStore.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen})
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 || goals[0].SourceEventID != result.AssistantEvent.ID {
		t.Fatalf("delivered promise did not project commitment: %+v", goals)
	}
	stored, found, err := eventStore.Turn(ctx, result.Turn.TurnID)
	if err != nil || !found || stored.DeliveryAttempts != 2 || stored.NextDeliveryAt != nil || stored.DeliveryState != store.DeliverySent {
		t.Fatalf("delivery backoff state wrong: %+v found=%v err=%v", stored, found, err)
	}
}

func TestIncomingTimePrecisionIsNotUpgraded(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	model := &FakeChatModel{}
	model.QueueText("我记得这件事是晚些时候才送到的。")
	service := newConversationService(eventStore, model, &FakeChannel{}, testClock(), nil, nil)
	external := testClock().Now().Add(-time.Hour)
	if _, err := service.HandleMessage(ctx, IncomingMessage{
		RequestKey: "time-precision", ConversationID: "conv", Channel: "test", ActorID: "owner", PeerID: "owner",
		Content: "延迟送达", OccurredAt: external,
	}); err != nil {
		t.Fatal(err)
	}
	events, err := eventStore.CurrentEvents(ctx, store.EventQuery{ConversationID: "conv", Roles: []string{"user"}, Limit: 5})
	if err != nil || len(events) != 1 {
		t.Fatalf("time precision event missing: %+v err=%v", events, err)
	}
	if events[0].TimePrecision != store.PrecisionMinute {
		t.Fatalf("external timestamp was silently upgraded: %+v", events[0])
	}
	if !events[0].OccurredAt.Equal(external) || events[0].RecordedAt.Equal(events[0].OccurredAt) {
		t.Fatalf("occurred/recorded semantics wrong: %+v", events[0])
	}
}

func TestCommitmentRelativeTimeUsesUtteranceTimeNotDeliveryRecoveryTime(t *testing.T) {
	ctx := context.Background()
	personaStore, err := persona.OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer personaStore.Close()
	uttered := time.Date(2026, 3, 8, 22, 0, 0, 0, time.UTC)
	event := store.SourceEvent{ID: "assistant-delayed", PersonID: "littly", Role: "assistant", Kind: store.EventKindMessage, Content: "我明天提醒你面试。", OccurredAt: uttered, RecordedAt: uttered}
	recovered := uttered.Add(72 * time.Hour)
	RecordCommitments(ctx, personaStore, event, recovered)
	goals, err := personaStore.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen})
	if err != nil || len(goals) != 1 {
		t.Fatalf("goal missing: %+v err=%v", goals, err)
	}
	want := time.Date(2026, 3, 9, 0, 0, 0, 0, uttered.Location())
	if !goals[0].DueAt.Equal(want) {
		t.Fatalf("delivery recovery moved relative time: got=%s want=%s", goals[0].DueAt, want)
	}
}

func TestTimePulseIgnoresBackgroundArtifactsAsHumanConversation(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	clock := testClock()
	lastHuman := clock.Now().Add(-20 * time.Minute)
	if _, err := eventStore.AppendEvents(ctx,
		store.SourceEvent{ID: "last-human", PersonID: "littly", ConversationID: "conv-a", ActorID: "person-a", Role: "user", Kind: store.EventKindMessage, Content: "上次说话", OccurredAt: lastHuman, RecordedAt: lastHuman},
		store.SourceEvent{ID: "recent-dream", PersonID: "littly", ConversationID: "conv-a", ActorID: "littly", Role: "assistant", Kind: store.EventKindWhisper, Content: "内心整理", OccurredAt: clock.Now().Add(-time.Minute), RecordedAt: clock.Now().Add(-time.Minute)},
	); err != nil {
		t.Fatal(err)
	}
	model := &FakeChatModel{}
	model.QueueText("嗯，过了一会儿。")
	service := newConversationService(eventStore, model, &FakeChannel{}, clock, nil, nil)
	if _, err := service.HandleMessage(ctx, incoming("time-pulse", "你刚刚是不是想了什么")); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range model.Requests[0].Messages {
		if strings.Contains(message.Content, "过了一会儿") {
			found = true
		}
	}
	if !found {
		t.Fatalf("background artifact suppressed/reset human time pulse: %+v", model.Requests[0].Messages)
	}
}
