package app

import (
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

// TestGroupHistoryNamesEachSpeaker
// A group turns "user" into a crowd. Without attribution one member's words get
// read as another's, so every group line carries its speaker.
func TestGroupHistoryNamesEachSpeaker(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "40001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.EnsureContact("snowluma", "40002", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	conv := "snowluma:group:7"
	for _, row := range []struct {
		id, person, content string
	}{
		{"g1", alice.ID, "周六去爬山吗"},
		{"g2", bob.ID, "我那天有事"},
	} {
		if _, err := s.st.AppendMessage(t.Context(), store.Message{
			ID: row.id, PeopleID: row.person, Channel: "snowluma", ConversationID: conv,
			ConversationType: "group", Role: "user", Content: row.content,
			At: s.Now(), Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
		}); err != nil {
			t.Fatal(err)
		}
	}
	history := s.chatHistoryFor(alice.ID, conv, 10)
	joined := ""
	for _, m := range history {
		joined += m.Content + "\n"
	}
	if !strings.Contains(joined, "Alice：周六去爬山吗") {
		t.Fatalf("alice's line is unattributed:\n%s", joined)
	}
	if !strings.Contains(joined, "Bob：我那天有事") {
		t.Fatalf("bob's line is unattributed:\n%s", joined)
	}
}

// TestGroupHistoryDisambiguatesSameNames
// Two people can share a display name; they must still be two voices.
func TestGroupHistoryDisambiguatesSameNames(t *testing.T) {
	s := newTestService(t)
	first, err := s.EnsureContact("snowluma", "40003", "同名")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.EnsureContact("snowluma", "40004", "同名")
	if err != nil {
		t.Fatal(err)
	}
	conv := "snowluma:group:8"
	for i, person := range []string{first.ID, second.ID} {
		if _, err := s.st.AppendMessage(t.Context(), store.Message{
			ID: "n" + string(rune('1'+i)), PeopleID: person, Channel: "snowluma",
			ConversationID: conv, ConversationType: "group", Role: "user",
			Content: "我说的", At: s.Now(), Origin: store.MessageOriginHuman,
			TimePrecision: store.PrecisionExact,
		}); err != nil {
			t.Fatal(err)
		}
	}
	labels := map[string]bool{}
	for _, m := range s.chatHistoryFor(first.ID, conv, 10) {
		if i := strings.Index(m.Content, "："); i > 0 {
			labels[m.Content[:i]] = true
		}
	}
	if len(labels) != 2 {
		t.Fatalf("two same-named people collapsed into %d labels: %v", len(labels), labels)
	}
}

// TestPrivateHistoryHasNoSpeakerPrefix
// A private chat has one other person; prefixing every line would be noise.
func TestPrivateHistoryHasNoSpeakerPrefix(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "40005", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	conv := "private:" + alice.ID
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "p1", PeopleID: alice.ID, Channel: "snowluma", ConversationID: conv,
		ConversationType: "private", Role: "user", Content: "悄悄说",
		At: s.Now(), Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.chatHistoryFor(alice.ID, conv, 10) {
		if strings.Contains(m.Content, "Alice：悄悄说") {
			t.Fatalf("private line was prefixed: %q", m.Content)
		}
	}
}
