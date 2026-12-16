package llm

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/config"
)

// TestDeepSeekLiveThinkingProtocol is opt-in because it spends real provider
// tokens. It verifies the current API shape rather than a remembered fixture.
func TestDeepSeekLiveThinkingProtocol(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if key == "" {
		t.Skip("DEEPSEEK_API_KEY not configured")
	}
	client, err := New(config.Brain{
		Format: "openai", BaseURL: "https://api.deepseek.com", Model: "deepseek-flash", APIKey: key,
		TimeoutSeconds: 60, Thinking: "enabled", ReasoningEffort: "low", MaxTokens: 160,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := client.Chat(ctx, Request{Messages: []Message{{Role: RoleUser, Content: "9.11 和 9.8 哪个更大？只回答结果。"}}, MaxTokens: 160})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Streaming || !res.Complete || res.Provider != "deepseek" || !res.ThinkingEnabled {
		t.Fatalf("live metadata wrong: %+v", res)
	}
	if strings.TrimSpace(res.ReasoningContent) == "" || strings.TrimSpace(res.Content) == "" {
		t.Fatalf("live reasoning/content missing: %+v", res)
	}
	if res.Usage.CompletionDetails.ReasoningTokens <= 0 {
		t.Fatalf("live reasoning tokens missing: %+v", res.Usage)
	}
}

// TestDeepSeekLiveToolCallingPassback is opt-in because it spends real provider
// tokens. The exact request serialization is covered by fake-provider tests;
// this proves the current DeepSeek API accepts that continuation shape.
func TestDeepSeekLiveToolCallingPassback(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if key == "" {
		t.Skip("DEEPSEEK_API_KEY not configured")
	}
	client, err := New(config.Brain{
		Format: "openai", BaseURL: "https://api.deepseek.com", Model: "deepseek-flash", APIKey: key,
		TimeoutSeconds: 60, Thinking: "enabled", ReasoningEffort: "high", MaxTokens: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	tool := Tool{Type: "function", Function: FunctionDef{Name: "get_date", Description: "Get current date", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	first, err := client.Chat(ctx, Request{
		Messages: []Message{{Role: RoleUser, Content: "请调用 get_date 工具获取今天日期，然后回答。"}}, Tools: []Tool{tool}, MaxTokens: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.ToolCalls) != 1 || strings.TrimSpace(first.ReasoningContent) == "" {
		t.Fatalf("live first tool round did not expose expected reasoning/tool call: %+v", first)
	}
	messages := []Message{
		{Role: RoleUser, Content: "请调用 get_date 工具获取今天日期，然后回答。"},
		{Role: RoleAssistant, Content: first.Content, ReasoningContent: first.ReasoningContent, ToolCalls: first.ToolCalls},
		{Role: RoleTool, ToolCallID: first.ToolCalls[0].ID, Content: "2026-12-13"},
	}
	second, err := client.Chat(ctx, Request{Messages: messages, Tools: []Tool{tool}, MaxTokens: 256})
	if err != nil {
		t.Fatalf("deepseek rejected reasoning/tool continuation: %v", err)
	}
	if !second.Complete || strings.TrimSpace(second.Content) == "" {
		t.Fatalf("live second tool round incomplete: %+v", second)
	}
}
