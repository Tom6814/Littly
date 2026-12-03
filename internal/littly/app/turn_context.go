package app

import (
	"context"
	"strings"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

func memoryVisibility(value string) string {
	switch value {
	case "public", "private", "relationship":
		return value
	default:
		return "relationship"
	}
}

func (s *Service) resumeOnInbound() {
	s.mu.Lock()
	s.paused = false
	s.mu.Unlock()
}

// History is scoped to the conversation, bounded by messages and characters.
// A group and a private chat must never share an unlabelled context window.
func conversationIsGroup(st *store.State, personID, conversationID string) bool {
	return conversationTypeIsGroup(st, personID, conversationID)
}

// conversationTypeIsGroup decides from the recorded conversation type first
// and falls back to the identifier shape for conversations that were never
// typed.
// conversationKindIsGroup decides from the identifiers alone, for callers that
// hold a message rather than the runtime state.
func conversationKindIsGroup(conversationType, conversationID string) bool {
	if strings.EqualFold(conversationType, "group") || strings.EqualFold(conversationType, "thread") {
		return true
	}
	return strings.HasPrefix(conversationID, "group:") || strings.Contains(conversationID, ":group:")
}

func conversationTypeIsGroup(st *store.State, personID, conversationID string) bool {
	if personID == "group" || strings.HasPrefix(personID, "group:") {
		return true
	}
	lower := strings.ToLower(conversationID)
	return strings.HasPrefix(lower, "group") || strings.Contains(lower, ":group:") || strings.Contains(lower, ":group-")
}

// archivedConversationIsGroup uses the source archive to learn whether a
// conversation is a group.
func (s *Service) archivedConversationIsGroup(personID, conversationID string) bool {
	convType, ok, err := s.st.Archive().ConversationType(context.Background(), OwnerID, conversationID)
	if err == nil && ok {
		if strings.EqualFold(convType, "group") || strings.EqualFold(convType, "thread") {
			return true
		}
		return false
	}
	return conversationTypeIsGroup(nil, personID, conversationID)
}

func (s *Service) chatHistoryFor(personID, conversationID string, limit int) []llm.Message {
	snapshot := s.st.Snapshot()
	console, _ := readConsole(&snapshot)
	group := s.archivedConversationIsGroup(personID, conversationID)
	msgs := s.archiveMessages(store.ArchiveQuery{ConversationID: conversationID, Roles: []string{"user", "assistant"}, Limit: limit * 4})
	selected := make([]store.Message, 0, limit)
	remaining := 24000
	for i := len(msgs) - 1; i >= 0 && len(selected) < limit; i-- {
		m := msgs[i]
		if console.DeletedMessages[m.ID] || isScheduledControlText(m.Content) {
			continue
		}
		if !group && m.PeopleID != personID {
			continue
		}
		text := []rune(m.Content)
		if len(text) > remaining {
			if len(selected) > 0 {
				break
			}
			text = text[len(text)-remaining:]
		}
		m.Content = string(text)
		remaining -= len(text)
		selected = append(selected, m)
		if remaining <= 0 {
			break
		}
	}
	out := make([]llm.Message, 0, len(selected))
	loc := s.historyLocation(nil)
	blocks := s.renderHistoryBlocks(selected, loc)
	for _, b := range blocks {
		out = append(out, b.render())
	}
	return out
}

// recentConversationText is the human-readable recent-turn window used for
// worldbook keyword matching. It is not injected verbatim into the prompt.
func (s *Service) recentConversationText(personID, conversationID string, turns int, excludeID string) string {
	if turns <= 0 {
		return ""
	}
	snapshot := s.st.Snapshot()
	console, _ := readConsole(&snapshot)
	group := s.archivedConversationIsGroup(personID, conversationID)
	msgs := s.archiveMessages(store.ArchiveQuery{ConversationID: conversationID, Roles: []string{"user", "assistant"}, Limit: turns * 4})
	selected := make([]store.Message, 0, turns)
	for i := len(msgs) - 1; i >= 0 && len(selected) < turns; i-- {
		m := msgs[i]
		if m.ID == excludeID || console.DeletedMessages[m.ID] || isScheduledControlText(m.Content) {
			continue
		}
		if !group && m.PeopleID != personID {
			continue
		}
		selected = append(selected, m)
	}
	var out []string
	for i := len(selected) - 1; i >= 0; i-- {
		m := selected[i]
		who := "对方"
		if m.Role == "assistant" {
			who = "我"
		}
		label := ""
		if at, known := messageInstant(m); known {
			label = formatAbsoluteMoment(at, s.historyLocation(nil)) + " "
		}
		out = append(out, label+who+"："+truncate(m.Content, 500))
	}
	result := ""
	for i, line := range out {
		if i > 0 {
			result += "\n"
		}
		result += line
	}
	return result
}
