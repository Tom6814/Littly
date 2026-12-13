package server

import (
	"context"
	"testing"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/llm"
)

type reasoningCaptureLLM struct {
	supports bool
	request  llm.Request
}

func (c *reasoningCaptureLLM) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	c.request = req
	return llm.Response{Content: "ok"}, nil
}
func (c *reasoningCaptureLLM) Model() string { return "capture" }
func (c *reasoningCaptureLLM) SupportsReasoningPassback() bool {
	return c.supports
}

func TestLLMAdapterOnlyPassesReasoningWhenProviderRequiresIt(t *testing.T) {
	messages := []brain.Message{{Role: brain.RoleAssistant, Content: "a", ReasoningContent: "provider reasoning"}}
	supported := &reasoningCaptureLLM{supports: true}
	if _, err := (LLMAdapter{Client: supported}).Chat(context.Background(), brain.ChatRequest{Messages: messages}); err != nil {
		t.Fatal(err)
	}
	if supported.request.Messages[0].ReasoningContent != "provider reasoning" {
		t.Fatalf("deepseek-style provider did not receive reasoning: %+v", supported.request.Messages[0])
	}
	stripped := &reasoningCaptureLLM{supports: false}
	if _, err := (LLMAdapter{Client: stripped}).Chat(context.Background(), brain.ChatRequest{Messages: messages}); err != nil {
		t.Fatal(err)
	}
	if stripped.request.Messages[0].ReasoningContent != "" {
		t.Fatalf("generic provider received deepseek reasoning protocol: %+v", stripped.request.Messages[0])
	}
}
