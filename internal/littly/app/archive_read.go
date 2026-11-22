package app

import (
	"context"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// The conversation history lives in the source archive, not in the runtime
// blob. These helpers give the rest of the app one small surface over it.

// archiveMessages returns the archived messages matching a query.
func (s *Service) archiveMessages(q store.ArchiveQuery) []store.Message {
	msgs, err := s.st.Messages(context.Background(), q)
	if err != nil {
		s.log.Warn("littly: read source archive", "err", err)
		return nil
	}
	return msgs
}

// allArchiveMessages returns every archived message, oldest first.
func (s *Service) allArchiveMessages() []store.Message {
	return s.archiveMessages(store.ArchiveQuery{Ascending: true})
}

// conversationMessages returns the messages of one conversation, oldest first.
// The limit keeps the newest ones when the conversation is long.
func (s *Service) conversationMessages(convID string, limit int) []store.Message {
	q := store.ArchiveQuery{ConversationID: convID, Ascending: true}
	if limit > 0 {
		q.Limit = limit
	}
	return s.archiveMessages(q)
}

// recentMessagesFor returns the newest messages of one conversation.
func (s *Service) recentMessagesFor(convID string, limit int) []store.Message {
	if limit <= 0 {
		limit = 8
	}
	msgs := s.archiveMessages(store.ArchiveQuery{ConversationID: convID, Limit: limit})
	// The archive returns newest first; callers that walk the history want
	// the oldest first.
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs
}

// messagesForPerson returns the newest messages of one conversation partner.
func (s *Service) messagesForPerson(peopleID string, limit int) []store.Message {
	if limit <= 0 {
		limit = 20
	}
	return s.archiveMessages(store.ArchiveQuery{ActorID: peopleID, Limit: limit})
}

// messagesSince returns every message recorded after a moment.
func (s *Service) messagesSince(since time.Time) []store.Message {
	return s.archiveMessages(store.ArchiveQuery{Since: since, Ascending: true})
}
