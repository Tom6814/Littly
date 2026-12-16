package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tom6814/littly/internal/littly/config"
)

func TestDeepSeekNonStreamingCapturesReasoningAndPassesItBack(t *testing.T) {
	var firstBody, secondBody map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if calls == 1 {
			firstBody = body
		} else {
			secondBody = body
		}
		w.Header().Set("x-ds-trace-id", "trace-test-1")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "cmpl-test", "model": "deepseek-flash",
			"choices": []any{map[string]any{"message": map[string]any{
				"role": "assistant", "content": "答案", "reasoning_content": "先比较十分位。",
			}}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 8, "total_tokens": 18,
				"completion_tokens_details": map[string]any{"reasoning_tokens": 5}},
		})
	}))
	defer srv.Close()
	client, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "deepseek-flash", APIKey: "k", Stream: "never", Thinking: "enabled", ReasoningEffort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "9.11 和 9.8 哪个大？"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.ReasoningContent != "先比较十分位。" || res.Content != "答案" {
		t.Fatalf("reasoning/content not distinct: %+v", res)
	}
	if !res.ThinkingEnabled || res.ReasoningEffort != "low" || res.Streaming || !res.Complete {
		t.Fatalf("metadata wrong: %+v", res)
	}
	if res.Usage.CompletionDetails.ReasoningTokens != 5 || res.ProviderResponseID != "cmpl-test" || res.ProviderRequestID != "trace-test-1" || res.Provider != "deepseek" {
		t.Fatalf("usage/provider metadata wrong: %+v", res)
	}
	if firstBody["stream"] != false || firstBody["reasoning_effort"] != "low" {
		t.Fatalf("request controls wrong: %+v", firstBody)
	}
	thinking, _ := firstBody["thinking"].(map[string]any)
	if thinking["type"] != "enabled" {
		t.Fatalf("thinking control wrong: %+v", firstBody)
	}

	_, err = client.Chat(context.Background(), Request{Messages: []Message{
		{Role: RoleUser, Content: "q"},
		{Role: RoleAssistant, Content: "a", ReasoningContent: "provider reasoning", ToolCalls: []ToolCall{newToolCall("call_1", "lookup", `{}`)}},
		{Role: RoleTool, ToolCallID: "call_1", Content: "result"},
	}, Tools: []Tool{{Type: "function", Function: FunctionDef{Name: "lookup"}}}})
	if err != nil {
		t.Fatal(err)
	}
	messages, _ := secondBody["messages"].([]any)
	assistant, _ := messages[1].(map[string]any)
	if assistant["reasoning_content"] != "provider reasoning" {
		t.Fatalf("reasoning_content was not passed back: %+v", assistant)
	}
}

func TestDeepSeekStreamingAccumulatesReasoningContentAndToolCallsSeparately(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true {
			t.Errorf("expected streaming request: %+v", body)
		}
		w.Header().Set("content-type", "text/event-stream")
		write := func(chunk map[string]any) {
			raw, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "先想"}}}})
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "清楚。"}}}})
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{map[string]any{"delta": map[string]any{"content": " final-"}}}})
		toolDelta1 := map[string]any{"index": 0, "id": "call_1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": `{"q":"x`}}
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{map[string]any{"delta": map[string]any{"content": "answer", "tool_calls": []any{toolDelta1}}}}})
		toolDelta2 := map[string]any{"index": 0, "function": map[string]any{"arguments": `"}`}}
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{toolDelta2}}}}})
		write(map[string]any{"id": "stream-1", "model": "deepseek-flash", "choices": []any{}, "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 7, "total_tokens": 10, "completion_tokens_details": map[string]any{"reasoning_tokens": 4}}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	client, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "deepseek-flash", APIKey: "k", Thinking: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Streaming || !res.Complete || res.ReasoningContent != "先想清楚。" || res.Content != " final-answer" {
		t.Fatalf("stream accumulation wrong: %+v", res)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].Function.Name != "lookup" || res.ToolCalls[0].Function.Arguments != `{"q":"x"}` {
		t.Fatalf("stream tool calls wrong: %+v", res.ToolCalls)
	}
	if res.Usage.CompletionDetails.ReasoningTokens != 4 || res.ProviderResponseID != "stream-1" {
		t.Fatalf("stream usage/id wrong: %+v", res)
	}
	if len(res.StreamEvents) != 6 || !strings.Contains(string(res.StreamEvents[0]), "reasoning_content") || !strings.Contains(string(res.StreamEvents[3]), "tool_calls") {
		t.Fatalf("provider stream chunks not preserved independently: %+v", res.StreamEvents)
	}
}

func TestDeepSeekStreamingInterruptIsPartialNotComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"partial\",\"choices\":[{\"delta\":{\"reasoning_content\":\"还没想完\"}}]}\n\n")
	}))
	defer srv.Close()
	client, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "deepseek-flash", APIKey: "k", Thinking: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err == nil {
		t.Fatal("expected interrupted stream error")
	}
	partial := (*PartialResponseError)(nil)
	if !errors.As(err, &partial) {
		t.Fatalf("expected partial response error, got %T", err)
	}
	if res.Complete || partial.Response.ReasoningContent != "还没想完" || strings.Contains(err.Error(), "[DONE]") == false {
		t.Fatalf("partial state wrong: res=%+v partial=%+v err=%v", res, partial.Response, err)
	}
}

func TestNonDeepSeekProviderDoesNotReceiveDeepSeekThinkingControls(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}}})
	}))
	defer srv.Close()
	client, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "other-model", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if _, exists := body["thinking"]; exists {
		t.Fatalf("non-deepseek provider received thinking control: %+v", body)
	}
	if body["stream"] != false {
		t.Fatalf("non-deepseek provider unexpectedly streamed: %+v", body)
	}
}

func TestDeepSeekSharedTransportDefaultsThinkingDisabled(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}}})
	}))
	defer srv.Close()
	client, err := New(config.Brain{Format: "openai", BaseURL: srv.URL, Model: "deepseek-flash", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err != nil {
		t.Fatal(err)
	}
	thinking, _ := body["thinking"].(map[string]any)
	if thinking["type"] != "disabled" {
		t.Fatalf("legacy deepseek caller was silently opted into thinking: %+v", body)
	}
	if _, exists := body["reasoning_effort"]; exists {
		t.Fatalf("disabled thinking still sent reasoning effort: %+v", body)
	}
	if body["stream"] != false {
		t.Fatalf("legacy deepseek caller unexpectedly streamed: %+v", body)
	}
}
