package observability

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/felinics/memoh/internal/littly/tools"
)

type stubBrainModel struct {
	response brain.ChatResponse
	requests []brain.ChatRequest
}

func (m *stubBrainModel) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	m.requests = append(m.requests, req)
	return m.response, nil
}

type stubToolExecutor struct {
	result tools.Result
	calls  []tools.Call
}

func (e *stubToolExecutor) Execute(ctx context.Context, call tools.Call) (tools.Result, error) {
	e.calls = append(e.calls, call)
	return e.result, nil
}

func openTraceStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatalf("open trace store: %v", err)
	}
	return store
}

func TestTracingModelPersistsStructuredProviderTraceAcrossRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "traces.db")
	store := openTraceStore(t, path)
	model := &stubBrainModel{response: brain.ChatResponse{
		Message:  brain.Message{Role: brain.RoleAssistant, Content: " final ", ReasoningContent: "provider raw reasoning", ToolCalls: []brain.ToolCall{{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)}}},
		Usage:    brain.Usage{InputTokens: 11, OutputTokens: 7, TotalTokens: 18, ReasoningTokens: 5},
		Provider: "deepseek", Model: "deepseek-flash", ProviderResponseID: "cmpl-1", ProviderRequestID: "ds-trace-1", ThinkingEnabled: true, StreamEventsJSON: json.RawMessage(`[{"delta":{"reasoning_content":"provider raw reasoning"}}]`),
		ReasoningEffort: "low", Streaming: true, Complete: true,
	}}
	traced := NewTracingModel(model, store)
	response, err := traced.Chat(ctx, brain.ChatRequest{
		Route: "conversation", Messages: []brain.Message{{Role: brain.RoleUser, Content: "private prompt"}},
		Metadata: map[string]string{"correlation_id": "corr-1", "turn_id": "turn-1", "round": "2", "context_version": "ctx-v", "prompt_static_hash": "hash", "memory_refs": "ev1,ev2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.ModelCallID == "" {
		t.Fatal("model call id missing")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTraceStore(t, path)
	defer reopened.Close()
	replay, err := reopened.Trace(ctx, "corr-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.ModelCalls) != 1 {
		t.Fatalf("model calls after restart: %+v", replay.ModelCalls)
	}
	record := replay.ModelCalls[0]
	if record.Provider != "deepseek" || record.ProviderResponseID != "cmpl-1" || record.ProviderRequestID != "ds-trace-1" || !record.ThinkingEnabled || !record.Streaming || record.ReasoningEffort != "low" {
		t.Fatalf("provider metadata wrong: %+v", record)
	}
	if record.ReasoningContent != "provider raw reasoning" || record.Content != " final " || len(record.ToolCalls) != 1 {
		t.Fatalf("reasoning/content/tool calls not distinct: %+v", record)
	}
	if record.Usage.ReasoningTokens != 5 || record.ReasoningState != CompletenessComplete || record.ReasoningOrigin != OriginProvider || !record.Persisted {
		t.Fatalf("trace state wrong: %+v", record)
	}
	if !strings.Contains(string(record.StreamEventsJSON), "reasoning_content") {
		t.Fatalf("provider stream chunks missing: %s", record.StreamEventsJSON)
	}
	if !strings.Contains(string(record.RequestJSON), "private prompt") || !strings.Contains(string(record.RequestJSON), "corr-1") {
		t.Fatalf("request json missing actual prompt/context: %s", record.RequestJSON)
	}
	if len(record.MemoryRefs) != 2 || record.ContextVersion != "ctx-v" || record.PromptStaticHash != "hash" {
		t.Fatalf("context association wrong: %+v", record)
	}
	reasoning, found, err := reopened.ReasoningForTurnContent(ctx, "turn-1", "final")
	if err != nil || !found || reasoning != "provider raw reasoning" {
		t.Fatalf("reasoning hydration: found=%v reasoning=%q err=%v", found, reasoning, err)
	}
}

func TestTracingToolExecutionReplayLinksModelCallAndResult(t *testing.T) {
	ctx := context.Background()
	store := openTraceStore(t, filepath.Join(t.TempDir(), "traces.db"))
	defer store.Close()
	executor := &stubToolExecutor{result: tools.Result{OK: true, Content: "tool result", Data: map[string]any{"value": 3}}}
	traced := NewTracingToolExecutor(executor, store)
	_, err := traced.Execute(ctx, tools.Call{
		ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`), CorrelationID: "corr-tool",
		ModelCallID: "mc-1", Round: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := store.Trace(ctx, "corr-tool")
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.ToolExecutions) != 1 {
		t.Fatalf("tool executions: %+v", replay.ToolExecutions)
	}
	execution := replay.ToolExecutions[0]
	if execution.ModelCallID != "mc-1" || execution.CallID != "call_1" || execution.ResultContent != "tool result" || execution.Status != StatusSuccess {
		t.Fatalf("tool execution link wrong: %+v", execution)
	}
	if !strings.Contains(string(execution.ArgumentsJSON), `"q"`) || !strings.Contains(string(execution.ResultJSON), `"value"`) {
		t.Fatalf("arguments/result not structured: %+v", execution)
	}
}

func TestReasoningTraceHonestlyMarksMissingPartialAndDeletes(t *testing.T) {
	ctx := context.Background()
	store := openTraceStore(t, filepath.Join(t.TempDir(), "traces.db"))
	defer store.Close()
	started := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	if err := store.RecordModelCall(ctx, ModelCallRecord{
		ID: "missing", CorrelationID: "corr-missing", StartedAt: started, EndedAt: started.Add(time.Second), Status: StatusSuccess,
		ThinkingEnabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordModelCall(ctx, ModelCallRecord{
		ID: "partial", CorrelationID: "corr-partial", StartedAt: started, EndedAt: started.Add(time.Second), Status: StatusPartial,
		ThinkingEnabled: true, ReasoningContent: "半截推理",
	}); err != nil {
		t.Fatal(err)
	}
	missing, err := store.Trace(ctx, "corr-missing")
	if err != nil {
		t.Fatal(err)
	}
	if missing.ModelCalls[0].ReasoningState != CompletenessMissing || missing.ModelCalls[0].ReasoningOrigin != OriginNone {
		t.Fatalf("missing reasoning state wrong: %+v", missing.ModelCalls[0])
	}
	partial, err := store.Trace(ctx, "corr-partial")
	if err != nil {
		t.Fatal(err)
	}
	if partial.ModelCalls[0].ReasoningState != CompletenessPartial {
		t.Fatalf("partial reasoning state wrong: %+v", partial.ModelCalls[0])
	}
	calls, _, err := store.DeleteCorrelation(ctx, "corr-missing")
	if err != nil || calls != 1 {
		t.Fatalf("delete correlation calls=%d err=%v", calls, err)
	}
	replay, err := store.Trace(ctx, "corr-missing")
	if err != nil || len(replay.ModelCalls) != 0 {
		t.Fatalf("correlation trace not deleted: %+v err=%v", replay, err)
	}
	calls, _, err = store.DeleteBefore(ctx, started.Add(time.Hour))
	if err != nil || calls != 1 {
		t.Fatalf("delete before calls=%d err=%v", calls, err)
	}
}

func TestTraceDoesNotPretendRedactionWhenNothingChanged(t *testing.T) {
	ctx := context.Background()
	store := openTraceStore(t, filepath.Join(t.TempDir(), "traces.db"))
	defer store.Close()
	if err := store.RecordModelCall(ctx, ModelCallRecord{ID: "plain", CorrelationID: "corr", StartedAt: time.Now(), EndedAt: time.Now(), Content: "ordinary"}); err != nil {
		t.Fatal(err)
	}
	replay, err := store.Trace(ctx, "corr")
	if err != nil {
		t.Fatal(err)
	}
	if replay.ModelCalls[0].Redacted || replay.ModelCalls[0].Truncated {
		t.Fatalf("false provenance flags: %+v", replay.ModelCalls[0])
	}
}

type sequenceBrainModel struct {
	responses []brain.ChatResponse
	requests  []brain.ChatRequest
}

func (m *sequenceBrainModel) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	m.requests = append(m.requests, req)
	if len(m.responses) == 0 {
		return brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, Content: "耗尽"}}, nil
	}
	response := m.responses[0]
	m.responses = m.responses[1:]
	return response, nil
}

func TestConversationTracePreservesMultiRoundToolReasoningAndHydratesNextTurn(t *testing.T) {
	ctx := context.Background()
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	traceStore := openTraceStore(t, filepath.Join(t.TempDir(), "traces.db"))
	defer traceStore.Close()
	model := &sequenceBrainModel{responses: []brain.ChatResponse{
		{Message: brain.Message{Role: brain.RoleAssistant, Content: "我先查。", ReasoningContent: "第一轮provider推理", ToolCalls: []brain.ToolCall{{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)}}}, Provider: "deepseek", Model: "deepseek-flash", ThinkingEnabled: true, Complete: true},
		{Message: brain.Message{Role: brain.RoleAssistant, Content: "最终回答", ReasoningContent: "第二轮provider推理"}, Provider: "deepseek", Model: "deepseek-flash", ThinkingEnabled: true, Complete: true},
		{Message: brain.Message{Role: brain.RoleAssistant, Content: "第二轮回答", ReasoningContent: "下一轮推理"}, Provider: "deepseek", Model: "deepseek-flash", ThinkingEnabled: true, Complete: true},
	}}
	tracedModel := NewTracingModel(model, traceStore)
	executor := &stubToolExecutor{result: tools.Result{OK: true, Content: "工具真实结果"}}
	tracedExecutor := NewTracingToolExecutor(executor, traceStore)
	spec := tools.Spec{Name: "lookup", Description: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}
	service := brain.NewConversationService(events, tracedModel, brain.PromptBuilder{}, memory.NewLexicalRecaller(events), tracedExecutor, nil, []tools.Spec{spec}, &brain.FakeChannel{Receipts: []brain.DeliveryReceipt{{State: brain.ChannelDeliverySent}, {State: brain.ChannelDeliverySent}}}, kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)), brain.ConversationConfig{InstanceID: "littly", Identity: brain.StaticIdentity{Name: "Littly", Nature: "一个连续存在的数字人"}, MaxContextChars: 12000})
	service.SetReasoningHydrator(traceStore)

	first, err := service.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "req-1", PersonID: "littly", ConversationID: "conv", ActorID: "owner", PeerID: "owner", Content: "查一下"})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 2 {
		t.Fatalf("model rounds: %d", len(model.requests))
	}
	var sawAssistantReasoning, sawToolResult bool
	for _, message := range model.requests[1].Messages {
		if message.Role == brain.RoleAssistant && message.ReasoningContent == "第一轮provider推理" && len(message.ToolCalls) == 1 {
			sawAssistantReasoning = true
		}
		if message.Role == brain.RoleTool && message.ToolCallID == "call_1" && message.Content == "工具真实结果" {
			sawToolResult = true
		}
	}
	if !sawAssistantReasoning || !sawToolResult {
		t.Fatalf("second round missing reasoning/tool continuity: %+v", model.requests[1].Messages)
	}
	replay, err := traceStore.Trace(ctx, first.Turn.CorrelationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.ModelCalls) != 2 || len(replay.ToolExecutions) != 1 {
		t.Fatalf("multi-round trace incomplete: %+v", replay)
	}
	if replay.ModelCalls[0].ReasoningContent != "第一轮provider推理" || replay.ModelCalls[1].ReasoningContent != "第二轮provider推理" {
		t.Fatalf("model call reasoning rounds wrong: %+v", replay.ModelCalls)
	}
	if replay.ToolExecutions[0].ModelCallID != replay.ModelCalls[0].ID || replay.ToolExecutions[0].ResultContent != "工具真实结果" {
		t.Fatalf("tool execution not linked to originating model call: %+v", replay.ToolExecutions[0])
	}

	_, err = service.HandleMessage(ctx, brain.IncomingMessage{RequestKey: "req-2", PersonID: "littly", ConversationID: "conv", ActorID: "owner", PeerID: "owner", Content: "继续"})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 3 {
		t.Fatalf("next-turn model calls: %d", len(model.requests))
	}
	var sawReplayedToolRound, sawReplayedFinalReasoning bool
	for _, message := range model.requests[2].Messages {
		if message.Role == brain.RoleTool && message.ToolCallID == "call_1" && message.Content == "工具真实结果" {
			sawReplayedToolRound = true
		}
		if message.Role == brain.RoleAssistant && message.Content == "最终回答" && message.ReasoningContent == "第二轮provider推理" {
			sawReplayedFinalReasoning = true
		}
	}
	if !sawReplayedToolRound || !sawReplayedFinalReasoning {
		t.Fatalf("next turn did not hydrate full prior tool trace: %+v", model.requests[2].Messages)
	}
}

func TestTraceDatabaseIsOwnerReadableOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces.db")
	store := openTraceStore(t, path)
	defer store.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("trace db mode=%o", got)
	}
}
