package brain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompactConversationPreservesTailAndReportsOmission(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: "很早以前的一段很长很长的内容"},
		{Role: RoleAssistant, Content: "很早以前的回答"},
		{Role: RoleUser, Content: "最近"},
		{Role: RoleAssistant, Content: "回应"},
		{Role: RoleUser, Content: "现在"},
	}
	compacted, omitted := compactConversation(messages, 50)
	if omitted == 0 || len(compacted) == len(messages) {
		t.Fatalf("expected compaction: compacted=%+v omitted=%d", compacted, omitted)
	}
	if compacted[len(compacted)-1].Content != "现在" {
		t.Fatalf("current user message lost: %+v", compacted)
	}
	original, omitted := compactConversation(messages, 0)
	if omitted != 0 || len(original) != len(messages) {
		t.Fatalf("zero budget should disable compaction")
	}
}

func TestCompactConversationDoesNotSplitToolProtocolRound(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: "first"},
		{Role: RoleAssistant, Content: "", ReasoningContent: strings.Repeat("r", 30), ToolCalls: []ToolCall{{ID: "call-1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)}}},
		{Role: RoleTool, ToolCallID: "call-1", Name: "lookup", Content: strings.Repeat("tool", 20)},
		{Role: RoleAssistant, Content: strings.Repeat("answer", 20)},
		{Role: RoleUser, Content: "current"},
	}
	compacted, omitted := compactConversation(messages, 80)
	if omitted == 0 || len(compacted) != 1 || compacted[0].Role != RoleUser {
		t.Fatalf("compaction split a tool protocol round: omitted=%d messages=%+v", omitted, compacted)
	}
}
