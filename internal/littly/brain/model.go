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
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	Name       string     `json:"name,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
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
	InputTokens  int64 `json:"input_tokens,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
	TotalTokens  int64 `json:"total_tokens,omitempty"`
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
}

// ChatModel is the replaceable model seam. Tests must be able to use a fake
// without network, credentials, a real model or wall-clock sleeps.
type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
}
