package app

import (
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

// The SSE cursor must page the archive, not keep a bounded in-memory window.
// This exercises the reader the handler uses on connect and on every tick.
func TestConsoleEventsAfterPagesByArchiveSequence(t *testing.T) {
	s := newTestService(t)
	h := NewHandler(s)
	for _, id := range []string{"s1", "s2", "s3"} {
		if _, err := s.st.AppendMessage(t.Context(), store.Message{
			ID: id, PeopleID: OwnerID, Channel: "web", ConversationID: "web:owner",
			Role: "user", Content: id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	first, cursor := h.consoleEventsAfter(0, 2)
	if len(first) != 2 {
		t.Fatalf("first page=%d, want 2", len(first))
	}
	if cursor <= 0 {
		t.Fatalf("cursor did not advance: %d", cursor)
	}
	second, next := h.consoleEventsAfter(cursor, 2)
	if len(second) != 1 || second[0].ID != "s3" {
		t.Fatalf("second page=%+v, want s3", second)
	}
	if next <= cursor {
		t.Fatalf("cursor=%d did not advance past %d", next, cursor)
	}
	empty, same := h.consoleEventsAfter(next, 2)
	if len(empty) != 0 || same != next {
		t.Fatalf("exhausted page=%d cursor=%d want 0/%d", len(empty), same, next)
	}
}
