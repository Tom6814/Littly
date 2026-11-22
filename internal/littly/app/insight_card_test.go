package app

import (
	"strings"
	"testing"
)

// TestSavingAnInsightSendsNothing
// Drawing a conclusion must not talk to anyone. The save path has no delivery
// call at all, and this guards that it stays that way.
func TestSavingAnInsightSendsNothing(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "91001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.SaveInsight(t.Context(), "她最近在准备面试", "连着一周都在提同一件事。", []string{alice.ID}, []string{"evt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "saved" || card.SharedAt != nil {
		t.Fatalf("a new card is not silent: %+v", card)
	}
	// No message was written to anyone's conversation.
	st := s.st.Snapshot()
	for _, m := range st.Messages {
		if strings.Contains(m.Content, "面试") {
			t.Fatalf("saving an insight produced a message: %+v", m)
		}
	}
	// And it is listed for reading.
	if got := s.InsightCards(); len(got) != 1 {
		t.Fatalf("cards %+v", got)
	}
}

// TestSharingIsSeparateFromSaving
// Sharing records the decision; it does not deliver. A caller that wants to send
// has to do it as its own action.
func TestSharingIsSeparateFromSaving(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "91002", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.SaveInsight(t.Context(), "标题", "正文", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.ShareInsight(t.Context(), card.ID, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if shared.Status != "shared" || shared.SharedAt == nil {
		t.Fatalf("share not recorded: %+v", shared)
	}
	if !containsString(shared.PeopleIDs, alice.ID) {
		t.Fatalf("share did not name the person: %+v", shared.PeopleIDs)
	}
	// Still no message.
	for _, m := range s.st.Snapshot().Messages {
		if strings.Contains(m.Content, "正文") {
			t.Fatalf("sharing delivered a message: %+v", m)
		}
	}
}

// TestInsightValidationAndDismiss
func TestInsightValidationAndDismiss(t *testing.T) {
	s := newTestService(t)
	if _, err := s.SaveInsight(t.Context(), "", "body", nil, nil); err == nil {
		t.Fatal("empty title accepted")
	}
	if _, err := s.SaveInsight(t.Context(), "title", "   ", nil, nil); err == nil {
		t.Fatal("empty body accepted")
	}
	card, err := s.SaveInsight(t.Context(), "t", "b", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ShareInsight(t.Context(), card.ID, "nobody"); err == nil {
		t.Fatal("share with an unknown person succeeded")
	}
	if err := s.DismissInsight(card.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ShareInsight(t.Context(), card.ID, ""); err == nil {
		t.Fatal("a dismissed card can still be shared")
	}
	if err := s.DismissInsight("missing"); err == nil {
		t.Fatal("dismissing a missing card succeeded")
	}
}
