package brain

// compactConversation is a non-destructive context assembly optimization. It
// only omits older rendered turns from this invocation; SourceEvent history,
// recall and seq/turn lookup remain intact. The current user message is never
// compacted away.
func compactConversation(messages []Message, maxChars int) ([]Message, int) {
	if maxChars <= 0 || len(messages) == 0 {
		return append([]Message(nil), messages...), 0
	}
	total := 0
	keepFrom := 0
	for i := len(messages) - 1; i >= 0; i-- {
		size := len(messages[i].Content) + len(messages[i].Name) + 16
		if i < len(messages)-1 && total+size > maxChars {
			break
		}
		total += size
		keepFrom = i
	}
	if keepFrom == 0 {
		return append([]Message(nil), messages...), 0
	}
	out := append([]Message(nil), messages[keepFrom:]...)
	return out, keepFrom
}
