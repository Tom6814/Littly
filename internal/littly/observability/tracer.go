package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/tools"
)

// TracingModel records every bounded model invocation without changing model
// behavior. Persistence failure is remembered as observability degradation and
// is not allowed to rewrite the outcome of the underlying life turn.
type ModelCallRecorder interface {
	RecordModelCall(context.Context, ModelCallRecord) error
}

type TracingModel struct {
	inner   brain.ChatModel
	store   ModelCallRecorder
	now     func() time.Time
	tracker *HealthTracker

	mu        sync.Mutex
	lastError error
}

func NewTracingModel(inner brain.ChatModel, store ModelCallRecorder, trackers ...*HealthTracker) *TracingModel {
	if inner == nil {
		panic("observability: nil chat model")
	}
	var tracker *HealthTracker
	if len(trackers) != 0 {
		tracker = trackers[0]
	}
	return &TracingModel{inner: inner, store: store, now: func() time.Time { return time.Now().UTC() }, tracker: tracker}
}

func (m *TracingModel) LastError() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastError
}

func (m *TracingModel) setLastError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastError = err
}

func traceID(prefix string) string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return prefix + "_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}

func metadataValue(metadata map[string]string, key string) string {
	if metadata == nil {
		return ""
	}
	return metadata[key]
}

func metadataInt(metadata map[string]string, key string) int {
	value, _ := strconv.Atoi(metadataValue(metadata, key))
	return value
}

func (m *TracingModel) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	started := m.now()
	callID := traceID("mc")
	response, err := m.inner.Chat(ctx, req)
	ended := m.now()
	status := StatusSuccess
	errorMessage := ""
	partial := (*brain.PartialResponseError)(nil)
	if err != nil {
		status = StatusError
		errorMessage = err.Error()
		if errors.As(err, &partial) {
			status = StatusPartial
			response = partial.Response
		}
	}
	response.ModelCallID = callID
	if m.store != nil {
		requestJSON, _ := json.Marshal(req)
		record := ModelCallRecord{
			ID: callID, Provider: response.Provider, Model: responseMessageModel(req, response), ProviderResponseID: response.ProviderResponseID, ProviderRequestID: response.ProviderRequestID,
			Route: req.Route, CorrelationID: metadataValue(req.Metadata, "correlation_id"), TurnID: metadataValue(req.Metadata, "turn_id"), Round: metadataInt(req.Metadata, "round"),
			ThinkingEnabled: response.ThinkingEnabled, ReasoningEffort: response.ReasoningEffort, Streaming: response.Streaming,
			StartedAt: started, EndedAt: ended, Status: status, ErrorMessage: errorMessage,
			ReasoningContent: response.Message.ReasoningContent, Content: response.Message.Content, ToolCalls: append([]brain.ToolCall(nil), response.Message.ToolCalls...),
			Usage: response.Usage, StreamEventsJSON: append(json.RawMessage(nil), response.StreamEventsJSON...), RequestJSON: requestJSON, ContextVersion: metadataValue(req.Metadata, "context_version"),
			PromptStaticHash: metadataValue(req.Metadata, "prompt_static_hash"), MemoryRefs: splitCSV(metadataValue(req.Metadata, "memory_refs")),
		}
		if response.Provider != "" {
			record.ReasoningOrigin = OriginProvider
		}
		// A cancelled/interrupted model call is exactly the record we most need.
		// Do not let the caller's cancelled context erase the evidence of that
		// interruption; observability gets a short bounded write budget instead.
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		persistErr := m.store.RecordModelCall(writeCtx, record)
		if persistErr != nil {
			m.setLastError(persistErr)
		}
		m.tracker.RecordModelWrite(persistErr)
		cancel()
	}
	if err != nil {
		return response, err
	}
	return response, nil
}

func responseMessageModel(req brain.ChatRequest, response brain.ChatResponse) string {
	if response.Model != "" {
		return response.Model
	}
	return metadataValue(req.Metadata, "model")
}

// TracingToolExecutor persists the harness-side execution fact for a model
// proposal. It deliberately stores after inner execution so a denied result is
// also visible as a denied harness result rather than as a successful action.
type ToolExecutionRecorder interface {
	RecordToolExecution(context.Context, ToolExecutionRecord) error
}

type TracingToolExecutor struct {
	inner   brain.ToolExecutor
	store   ToolExecutionRecorder
	now     func() time.Time
	tracker *HealthTracker

	mu        sync.Mutex
	lastError error
}

func NewTracingToolExecutor(inner brain.ToolExecutor, store ToolExecutionRecorder, trackers ...*HealthTracker) *TracingToolExecutor {
	if inner == nil {
		panic("observability: nil tool executor")
	}
	var tracker *HealthTracker
	if len(trackers) != 0 {
		tracker = trackers[0]
	}
	return &TracingToolExecutor{inner: inner, store: store, now: func() time.Time { return time.Now().UTC() }, tracker: tracker}
}

func (e *TracingToolExecutor) LastError() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastError
}

func (e *TracingToolExecutor) setLastError(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastError = err
}

func (e *TracingToolExecutor) Execute(ctx context.Context, call tools.Call) (tools.Result, error) {
	started := e.now()
	result, err := e.inner.Execute(ctx, call)
	ended := e.now()
	if e.store != nil {
		status := StatusSuccess
		errorMessage := ""
		if err != nil {
			status = StatusError
			errorMessage = err.Error()
		} else if !result.OK {
			status = StatusError
			errorMessage = result.ErrorMessage
		}
		resultJSON, _ := json.Marshal(result.Data)
		if result.Data == nil {
			resultJSON = []byte(`{}`)
		}
		record := ToolExecutionRecord{
			ID: traceID("te"), ModelCallID: call.ModelCallID, CorrelationID: call.CorrelationID, TurnID: call.TurnID, Round: call.Round,
			CallID: call.ID, ToolName: call.Name, ArgumentsJSON: append(json.RawMessage(nil), call.Arguments...),
			Status: status, ResultContent: result.Content, ResultJSON: resultJSON,
			ErrorClass: result.ErrorClass, ErrorMessage: errorMessage, Untrusted: result.Untrusted,
			StartedAt: started, EndedAt: ended,
		}
		if len(record.ArgumentsJSON) == 0 {
			record.ArgumentsJSON = []byte(`{}`)
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		persistErr := e.store.RecordToolExecution(writeCtx, record)
		if persistErr != nil {
			e.setLastError(persistErr)
		}
		e.tracker.RecordToolWrite(persistErr)
		cancel()
	}
	return result, err
}
