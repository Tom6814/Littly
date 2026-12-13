// Package brain contains the model-facing conversation seams and the prompt
// experience compiler. It owns how context becomes something she can inhabit;
// mechanical authorization, retries and audit stay in the surrounding harness.
package brain

import (
	"context"
	"encoding/json"
)

const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// ToolCall is one model-proposed tool invocation. The proposal has no
// authority by itself; the tools registry/policy layer decides whether it may
// execute.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Message is the provider-neutral chat message shape used by the v3 brain.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// ReasoningContent is provider-exposed reasoning for providers such as
	// DeepSeek thinking mode. It is not a harness-generated summary and must
	// never be invented when absent.
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	Name             string     `json:"name,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
}

// ToolSchema is the small amount of tool information a model may see. The
// executable implementation is intentionally absent from this structure.
type ToolSchema struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// Usage is the measured cost of one model invocation. Cost is a ledger fact,
// not something the model is asked to police itself.
type Usage struct {
	InputTokens     int64 `json:"input_tokens,omitempty"`
	OutputTokens    int64 `json:"output_tokens,omitempty"`
	TotalTokens     int64 `json:"total_tokens,omitempty"`
	ReasoningTokens int64 `json:"reasoning_tokens,omitempty"`
}

// ChatRequest is one bounded model invocation.
type ChatRequest struct {
	Route    string            `json:"route,omitempty"`
	Messages []Message         `json:"messages"`
	Tools    []ToolSchema      `json:"tools,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// ChatResponse is one complete model response. Streaming adapters may expose
// deltas elsewhere, but completion is the only semantic result the runtime
// may store as something she said.
type ChatResponse struct {
	Message      Message `json:"message"`
	Usage        Usage   `json:"usage,omitempty"`
	FinishReason string  `json:"finish_reason,omitempty"`

	// ModelCallID is assigned by the harness tracing wrapper. Provider* fields
	// are provider-reported metadata, not local summaries.
	ModelCallID        string `json:"model_call_id,omitempty"`
	Provider           string `json:"provider,omitempty"`
	Model              string `json:"model,omitempty"`
	ProviderResponseID string `json:"provider_response_id,omitempty"`
	ProviderRequestID  string `json:"provider_request_id,omitempty"`
	ThinkingEnabled    bool   `json:"thinking_enabled,omitempty"`
	ReasoningEffort    string `json:"reasoning_effort,omitempty"`
	Streaming          bool   `json:"streaming,omitempty"`
	Complete           bool   `json:"complete,omitempty"`
	// StreamEventsJSON is the ordered provider-original streaming chunk array
	// when the provider used SSE. It is empty for non-streaming calls.
	StreamEventsJSON json.RawMessage `json:"stream_events_json,omitempty"`
}

// PartialResponseError carries the incomplete provider response when a stream
// or transport fails before completion. Callers must still treat the turn as
// failed; the response exists only so observability can persist an honest
// partial trace instead of fabricating completion.
type PartialResponseError struct {
	Response ChatResponse
	Err      error
}

func (e *PartialResponseError) Error() string {
	if e == nil || e.Err == nil {
		return "partial model response"
	}
	return e.Err.Error()
}

func (e *PartialResponseError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ChatModel is the replaceable model seam. Tests must be able to use a fake
// without network, credentials, a real model or wall-clock sleeps.
type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
}
