package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/config"
)

// recorder captures one request for assertions.
type recorder struct {
	path    string
	query   string
	headers http.Header
	body    map[string]any
}

func newRecorder(t *testing.T, response map[string]any) (*recorder, *httptest.Server) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.path = r.URL.Path
		rec.query = r.URL.RawQuery
		rec.headers = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&rec.body)
		_ = json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(srv.Close)
	return rec, srv
}

func chatRequestFixture() Request {
	return Request{
		Messages: []Message{
			{Role: RoleSystem, Content: "you are her"},
			{Role: RoleUser, Content: "hello"},
			{Role: RoleAssistant, Content: "", ToolCalls: []ToolCall{
				newToolCall("call_1", "memory_search", `{"query":"tea"}`),
			}},
			{Role: RoleTool, ToolCallID: "call_1", Content: `{"ok":true}`},
			{Role: RoleUser, Content: "and then?"},
		},
		Tools: []Tool{
			{Type: "function", Function: FunctionDef{
				Name: "memory_search", Description: "search",
				Parameters: map[string]any{
					"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}},
					"required": []any{"query"}, "additionalProperties": false,
				},
			}},
		},
		Temperature: 0.3,
		MaxTokens:   128,
	}
}

// TestOpenAIChatKeepsItsShape
// The default protocol must not change while the other protocols are added.
func TestOpenAIChatKeepsItsShape(t *testing.T) {
	rec, srv := newRecorder(t, map[string]any{
		"model": "m1",
		"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant", "content": "hi",
			"tool_calls": []any{map[string]any{"id": "call_9", "type": "function",
				"function": map[string]any{"name": "memory_search", "arguments": `{"query":"x"}`}}},
		}}},
		"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7},
	})
	c, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "m1", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Chat(context.Background(), chatRequestFixture())
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/chat/completions" {
		t.Fatalf("path %q", rec.path)
	}
	if got := rec.headers.Get("Authorization"); got != "Bearer k" {
		t.Fatalf("auth %q", got)
	}
	if _, ok := rec.body["messages"]; !ok {
		t.Fatal("messages missing")
	}
	if res.Content != "hi" || len(res.ToolCalls) != 1 || res.Usage.TotalTokens != 7 {
		t.Fatalf("response %+v", res)
	}
}

// TestResponsesProtocolShape
// The Responses API takes an input item list, puts a tool result in its own item
// type, and returns tool calls as output items with call_id.
func TestResponsesProtocolShape(t *testing.T) {
	rec, srv := newRecorder(t, map[string]any{
		"model": "gpt-x",
		"output": []any{
			map[string]any{"type": "function_call", "call_id": "call_a", "name": "memory_search", "arguments": `{"query":"tea"}`},
			map[string]any{"type": "message", "role": "assistant", "content": []any{
				map[string]any{"type": "output_text", "text": "here"},
			}},
		},
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 6, "total_tokens": 11},
	})
	c, err := New(config.Brain{Format: "responses", BaseURL: srv.URL, Model: "gpt-x", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Chat(context.Background(), chatRequestFixture())
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/responses" {
		t.Fatalf("path %q", rec.path)
	}
	// The system prompt is lifted out of the conversation.
	if rec.body["instructions"] != "you are her" {
		t.Fatalf("instructions %v", rec.body["instructions"])
	}
	items, _ := rec.body["input"].([]any)
	var sawSystemRole, sawFunctionCall, sawFunctionOutput bool
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if item["role"] == "system" {
			sawSystemRole = true
		}
		switch item["type"] {
		case "function_call":
			sawFunctionCall = true
			if item["call_id"] != "call_1" || item["name"] != "memory_search" {
				t.Fatalf("function_call item %+v", item)
			}
		case "function_call_output":
			sawFunctionOutput = true
			if item["call_id"] != "call_1" || item["output"] != `{"ok":true}` {
				t.Fatalf("function_call_output item %+v", item)
			}
		}
	}
	if sawSystemRole {
		t.Fatal("system prompt left inside the input list")
	}
	if !sawFunctionCall || !sawFunctionOutput {
		t.Fatalf("tool items missing: call=%v output=%v", sawFunctionCall, sawFunctionOutput)
	}
	// Tools use the flat Responses shape, not the chat wrapper shape.
	tools, _ := rec.body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools %v", tools)
	}
	tool, _ := tools[0].(map[string]any)
	if tool["type"] != "function" || tool["name"] != "memory_search" || tool["function"] != nil {
		t.Fatalf("tool shape %+v", tool)
	}
	if res.Content != "here" || len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_a" {
		t.Fatalf("response %+v", res)
	}
	if res.Usage.PromptTokens != 5 || res.Usage.CompletionTokens != 6 || res.Usage.TotalTokens != 11 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

// TestAnthropicProtocolShape
// Anthropic carries the system prompt at the top level, a tool call as a
// tool_use block, and a tool result as a tool_result block on a user message.
func TestAnthropicProtocolShape(t *testing.T) {
	rec, srv := newRecorder(t, map[string]any{
		"model": "claude-x",
		"content": []any{
			map[string]any{"type": "text", "text": "sure"},
			map[string]any{"type": "tool_use", "id": "toolu_1", "name": "memory_search", "input": map[string]any{"query": "tea"}},
		},
		"stop_reason": "tool_use",
		"usage":       map[string]any{"input_tokens": 9, "output_tokens": 2},
	})
	c, err := New(config.Brain{Format: "anthropic", BaseURL: srv.URL, Model: "claude-x", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Chat(context.Background(), chatRequestFixture())
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/v1/messages" {
		t.Fatalf("path %q", rec.path)
	}
	if got := rec.headers.Get("x-api-key"); got != "k" {
		t.Fatalf("x-api-key %q", got)
	}
	if got := rec.headers.Get("anthropic-version"); got == "" {
		t.Fatal("anthropic-version header missing")
	}
	if rec.body["system"] != "you are her" {
		t.Fatalf("system %v", rec.body["system"])
	}
	if rec.body["max_tokens"] == nil {
		t.Fatal("max_tokens is required by this API")
	}
	messages, _ := rec.body["messages"].([]any)
	for _, raw := range messages {
		msg, _ := raw.(map[string]any)
		if msg["role"] == "system" || msg["role"] == "tool" {
			t.Fatalf("anthropic has no %q role: %+v", msg["role"], msg)
		}
	}
	// The tool_use block is on the assistant turn and the result is on a user
	// turn, both as blocks.
	var sawToolUse, sawToolResult bool
	for _, raw := range messages {
		msg, _ := raw.(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, braw := range blocks {
			block, _ := braw.(map[string]any)
			switch block["type"] {
			case "tool_use":
				sawToolUse = true
				if msg["role"] != "assistant" || block["id"] != "call_1" {
					t.Fatalf("tool_use block %+v on %v", block, msg["role"])
				}
				if _, ok := block["input"].(map[string]any); !ok {
					t.Fatalf("tool_use input must be an object: %+v", block["input"])
				}
			case "tool_result":
				sawToolResult = true
				if msg["role"] != "user" || block["tool_use_id"] != "call_1" {
					t.Fatalf("tool_result block %+v on %v", block, msg["role"])
				}
			}
		}
	}
	if !sawToolUse || !sawToolResult {
		t.Fatalf("tool blocks missing: use=%v result=%v", sawToolUse, sawToolResult)
	}
	// input_schema, and additionalProperties removed from the schema.
	tools, _ := rec.body["tools"].([]any)
	tool, _ := tools[0].(map[string]any)
	if tool["name"] != "memory_search" || tool["input_schema"] == nil {
		t.Fatalf("tool shape %+v", tool)
	}
	if schema, _ := tool["input_schema"].(map[string]any); schema["additionalProperties"] != nil {
		t.Fatalf("additionalProperties should be dropped: %+v", schema)
	}
	if res.Content != "sure" || len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "toolu_1" {
		t.Fatalf("response %+v", res)
	}
	if res.ToolCalls[0].Function.Arguments != `{"query":"tea"}` {
		t.Fatalf("arguments were not re-serialized: %q", res.ToolCalls[0].Function.Arguments)
	}
}

// TestGoogleProtocolShape
// Gemini has no system message, uses user/model roles, and matches a tool result
// by function name rather than by id.
func TestGoogleProtocolShape(t *testing.T) {
	rec, srv := newRecorder(t, map[string]any{
		"candidates": []any{map[string]any{
			"content": map[string]any{"role": "model", "parts": []any{
				map[string]any{"text": "ok"},
				map[string]any{"functionCall": map[string]any{"name": "memory_search", "args": map[string]any{"query": "tea"}}},
			}},
			"finishReason": "STOP",
		}},
		"usageMetadata": map[string]any{"promptTokenCount": 4, "candidatesTokenCount": 2, "totalTokenCount": 6},
	})
	c, err := New(config.Brain{Format: "google", BaseURL: srv.URL, Model: "gemini-x", APIKey: "gk"})
	if err != nil {
		t.Fatal(err)
	}
	// A tool result must resolve its function name from the call id.
	res, err := c.Chat(context.Background(), chatRequestFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.path, "/v1beta/models/gemini-x:generateContent") {
		t.Fatalf("path %q", rec.path)
	}
	if !strings.Contains(rec.query, "key=gk") {
		t.Fatalf("key must be a query parameter: %q", rec.query)
	}
	sys, _ := rec.body["systemInstruction"].(map[string]any)
	if sys == nil {
		t.Fatal("systemInstruction missing")
	}
	contents, _ := rec.body["contents"].([]any)
	var sawModelRole, sawFunctionResponse, sawSystemRole bool
	for _, raw := range contents {
		content, _ := raw.(map[string]any)
		role, _ := content["role"].(string)
		if role == "system" || role == "assistant" || role == "tool" {
			sawSystemRole = true
			t.Fatalf("google role %q is not valid here", role)
		}
		if role == "model" {
			sawModelRole = true
		}
		parts, _ := content["parts"].([]any)
		for _, praw := range parts {
			part, _ := praw.(map[string]any)
			if fr, ok := part["functionResponse"].(map[string]any); ok {
				sawFunctionResponse = true
				if fr["name"] != "memory_search" {
					t.Fatalf("functionResponse must be keyed by name: %+v", fr)
				}
			}
		}
	}
	if !sawModelRole || !sawFunctionResponse || sawSystemRole {
		t.Fatalf("roles/functions wrong: model=%v response=%v badRole=%v", sawModelRole, sawFunctionResponse, sawSystemRole)
	}
	tools, _ := rec.body["tools"].([]any)
	tool, _ := tools[0].(map[string]any)
	decls, _ := tool["functionDeclarations"].([]any)
	if len(decls) != 1 {
		t.Fatalf("functionDeclarations %v", decls)
	}
	if res.Content != "ok" || len(res.ToolCalls) != 1 {
		t.Fatalf("response %+v", res)
	}
	if res.ToolCalls[0].Function.Name != "memory_search" || res.ToolCalls[0].ID == "" {
		t.Fatalf("tool call %+v", res.ToolCalls[0])
	}
	if res.ToolCalls[0].Function.Arguments != `{"query":"tea"}` {
		t.Fatalf("arguments %q", res.ToolCalls[0].Function.Arguments)
	}
	if res.Usage.TotalTokens != 6 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

// TestFormatValidationAndDefaults
// An unknown format is refused with a message naming the accepted values, and a
// known one gets its own default endpoint.
func TestFormatValidationAndDefaults(t *testing.T) {
	if _, err := NormalizeFormat("nope"); err == nil {
		t.Fatal("unknown format accepted")
	} else if !strings.Contains(err.Error(), "openai") || !strings.Contains(err.Error(), "google") {
		t.Fatalf("error does not list the accepted values: %v", err)
	}
	for _, alias := range []string{"", "openai", "compatible", "chat"} {
		if got, err := NormalizeFormat(alias); err != nil || got != FormatOpenAI {
			t.Fatalf("alias %q -> %q %v", alias, got, err)
		}
	}
	for alias, want := range map[string]string{
		"responses": FormatResponses, "openai-responses": FormatResponses,
		"anthropic": FormatAnthropic, "claude": FormatAnthropic,
		"google": FormatGoogle, "gemini": FormatGoogle,
	} {
		if got, err := NormalizeFormat(alias); err != nil || got != want {
			t.Fatalf("alias %q -> %q %v", alias, got, err)
		}
	}
	if DefaultBaseURL(FormatAnthropic) == DefaultBaseURL(FormatGoogle) {
		t.Fatal("each protocol needs its own default endpoint")
	}
}

// TestGoogleToolResultWithoutNameFailsLoudly
// Dropping a tool result silently would make her answer from missing evidence,
// so an unresolvable result is an error.
func TestGoogleToolResultWithoutNameFailsLoudly(t *testing.T) {
	_, srv := newRecorder(t, map[string]any{"candidates": []any{}})
	c, err := New(config.Brain{Format: "google", BaseURL: srv.URL, Model: "g", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Chat(context.Background(), Request{Messages: []Message{
		{Role: RoleUser, Content: "x"},
		{Role: RoleTool, ToolCallID: "unknown", Content: "r"},
	}})
	if err == nil || !strings.Contains(err.Error(), "no function name") {
		t.Fatalf("expected a loud failure, got %v", err)
	}
}
