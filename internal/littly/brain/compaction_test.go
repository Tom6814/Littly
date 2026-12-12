package brain

import "testing"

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
