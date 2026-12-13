package brain

import "encoding/json"

// compactConversation is a non-destructive context assembly optimization. It
// only omits older rendered turns from this invocation; SourceEvent history,
// recall and seq/turn lookup remain intact. The current user message is never
// compacted away.
//
// Tool-using providers require each assistant tool-call message to be followed (SPEC §15.4)
// by its tool results. Cutting at an arbitrary character boundary can therefore
// create a syntactically invalid provider transcript even though the underlying
// life history is intact. Compaction happens only at user-turn boundaries: a
// user message plus every assistant/tool subround until the next user message
// is one atomic context unit.
func compactConversation(messages []Message, maxChars int) ([]Message, int) {
	if maxChars <= 0 || len(messages) == 0 {
		return append([]Message(nil), messages...), 0
	}
	sizes := make([]int, len(messages))
	for i, message := range messages {
		sizes[i] = len(message.Content) + len(message.ReasoningContent) + len(message.Name) + len(message.ToolCallID) + 16
		for _, call := range message.ToolCalls {
			arguments, _ := json.Marshal(call.Arguments)
			sizes[i] += len(call.ID) + len(call.Name) + len(arguments) + 16
		}
	}
	total := 0
	keepFrom := 0
	for i := len(messages) - 1; i >= 0; i-- {
		total += sizes[i]
		if messages[i].Role == RoleUser {
			if i < len(messages)-1 && total > maxChars {
				break
			}
			keepFrom = i
		}
	}
	if keepFrom == 0 {
		return append([]Message(nil), messages...), 0
	}
	out := append([]Message(nil), messages[keepFrom:]...)
	return out, keepFrom
}
