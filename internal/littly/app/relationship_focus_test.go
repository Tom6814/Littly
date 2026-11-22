package app

import (
	"context"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

// addPerson is a helper for focus tests.
func addPerson(t *testing.T, s *Service, id, name string) {
	t.Helper()
	if err := s.st.Mutate(func(st *store.State) error {
		st.People = append(st.People, store.Person{ID: id, DisplayName: name, Tier: TierFriend, Channel: "web"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestPrimaryIsTheExistingFavouriteAndCannotBeClaimed
// The fixed position is the person already configured as the favourite. The
// agent flow cannot take it, and it does not consume a priority slot.
func TestPrimaryIsTheExistingFavouriteAndCannotBeClaimed(t *testing.T) {
	s := newTestService(t)
	primary := s.PrimaryFocus()
	if primary.PersonID == "" {
		t.Fatal("no primary resolved from the existing configuration")
	}
	if primary.Category != FocusPrimary {
		t.Fatalf("category %q", primary.Category)
	}
	receipt, err := s.ProposeFocusChange(context.Background(), primary.PersonID, "想放前面", []string{"evt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != "primary_is_fixed" {
		t.Fatalf("primary was claimable: %+v", receipt)
	}
}

// TestPriorityCapacityIsThree
// A fourth concurrent placement is refused, and the refusals happen inside the
// write, not by asking the model.
func TestPriorityCapacityIsThree(t *testing.T) {
	s := newTestService(t)
	for _, id := range []string{"p1", "p2", "p3", "p4"} {
		addPerson(t, s, id, id)
	}
	for _, id := range []string{"p1", "p2", "p3"} {
		receipt, err := s.SetPriorityFocus(context.Background(), id, "manual", "觉得亲近", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.ResultKind != FocusChanged {
			t.Fatalf("%s: %+v", id, receipt)
		}
	}
	receipt, err := s.SetPriorityFocus(context.Background(), "p4", "manual", "也想加", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != "capacity_reached" {
		t.Fatalf("fourth priority accepted: %+v", receipt)
	}
	active := 0
	for _, f := range s.RelationshipFocusList() {
		if f.Category == FocusPriority && f.State != FocusDormant {
			active++
		}
	}
	if active != 3 {
		t.Fatalf("active priorities %d", active)
	}
}

// TestPrimaryDoesNotConsumeAPrioritySlot
// The favourite is the fixed position; it must not use one of the three.
func TestPrimaryDoesNotConsumeAPrioritySlot(t *testing.T) {
	s := newTestService(t)
	primary := s.PrimaryFocus()
	for _, id := range []string{"q1", "q2", "q3"} {
		addPerson(t, s, id, id)
	}
	// Placing the primary explicitly must be refused, leaving three slots.
	if receipt, err := s.SetPriorityFocus(context.Background(), primary.PersonID, "manual", "", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusRefused {
		t.Fatalf("primary entered the adjustable slots: %+v", receipt)
	}
	for _, id := range []string{"q1", "q2", "q3"} {
		if receipt, err := s.SetPriorityFocus(context.Background(), id, "manual", "", nil, false); err != nil {
			t.Fatal(err)
		} else if receipt.ResultKind != FocusChanged {
			t.Fatalf("%s refused although the primary should not count: %+v", id, receipt)
		}
	}
}

// TestLockedPositionCannotBeMovedByTheAgent
// A lock protects the slot from the agent; an operator can still change it.
func TestLockedPositionCannotBeMovedByTheAgent(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "locked-person", "锁住的人")
	if receipt, err := s.SetPriorityFocus(context.Background(), "locked-person", "manual", "手动指定", nil, true); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	receipt, err := s.ProposeFocusChange(context.Background(), "locked-person", "想调整", []string{"evt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != "locked" {
		t.Fatalf("agent moved a locked position: %+v", receipt)
	}
	// An operator action still works, and the unlock is explicit.
	if receipt, err := s.SetFocusLock(context.Background(), "locked-person", false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("unlock failed: %+v", receipt)
	}
}

// TestAgentChangeNeedsEvidenceAndRespectsCooldown
// The agent cannot change a position without evidence, and cannot churn one
// back and forth inside the cooldown window.
func TestAgentChangeNeedsEvidenceAndRespectsCooldown(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "near", "近的人")
	receipt, err := s.ProposeFocusChange(context.Background(), "near", "感觉更近了", nil)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != ReasonNoEvidence {
		t.Fatalf("evidence-free change accepted: %+v", receipt)
	}
	if receipt, err := s.ProposeFocusChange(context.Background(), "near", "感觉更近了", []string{"evt-1"}); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	// A second agent change inside the cooldown is refused.
	receipt, err = s.ProposeFocusChange(context.Background(), "near", "又变了", []string{"evt-2"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != "cooldown" {
		t.Fatalf("cooldown not enforced: %+v", receipt)
	}
}

// TestReleasingAPositionKeepsTheRelationship
// Leaving the positions is not a deletion: the person, the history and the
// promise stay.
func TestReleasingAPositionKeepsTheRelationship(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "old-friend", "老朋友")
	if receipt, err := s.SetPriorityFocus(context.Background(), "old-friend", "manual", "", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	if _, err := s.SubmitMemory(context.Background(), MemoryCommand{
		Intent: IntentObserve, Title: "一起吃饭", Body: "和 old-friend 一起吃了饭。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "old-friend", PeopleIDs: []string{"old-friend"},
		EventTime: s.Now(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
		RequestKey: "meal-1",
	}); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.ReleasePriorityFocus(context.Background(), "old-friend", "很久没联系"); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	// The person still exists, and so does the shared event.
	snapshot := s.st.Snapshot()
	if _, ok := snapshot.GetPerson("old-friend"); !ok {
		t.Fatal("releasing a position deleted the person")
	}
	found := false
	for _, m := range s.st.Snapshot().Memories {
		if memoryActive(m) && m.Body == "和 old-friend 一起吃了饭。" {
			found = true
		}
	}
	if !found {
		t.Fatal("releasing a position dropped the shared history")
	}
	// The position is dormant and no longer grants priority context.
	if _, ok := s.FocusForPerson("old-friend"); ok {
		t.Fatal("dormant position still grants priority")
	}
	// A released person keeps one dormant row, which is how the earlier
	// closeness stays visible without occupying a live slot.
	dormant := 0
	for _, f := range s.RelationshipFocusList() {
		if f.PersonID == "old-friend" && f.State == FocusDormant {
			dormant++
		}
	}
	if dormant != 1 {
		t.Fatalf("dormant rows %d", dormant)
	}
}

// TestDormantPositionFreesACapacitySlot
// A dormant position does not count against the three live slots.
func TestDormantPositionFreesACapacitySlot(t *testing.T) {
	s := newTestService(t)
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		addPerson(t, s, id, id)
	}
	for _, id := range []string{"a1", "a2", "a3"} {
		if receipt, err := s.SetPriorityFocus(context.Background(), id, "manual", "", nil, false); err != nil {
			t.Fatal(err)
		} else if receipt.ResultKind != FocusChanged {
			t.Fatalf("%s: %+v", id, receipt)
		}
	}
	if _, err := s.ReleasePriorityFocus(context.Background(), "a2", "淡了"); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.SetPriorityFocus(context.Background(), "a4", "manual", "", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("freed slot not reused: %+v", receipt)
	}
}

// TestFocusIsNeverAnnouncedToContacts
// A position is maintenance priority, not a rank to broadcast. The assembled
// relationship context must not contain the slot name.
func TestFocusIsNeverAnnouncedToContacts(t *testing.T) {
	s := newTestService(t)
	primary := s.PrimaryFocus()
	scope := scopeForChat(primary.PersonID, primary.PersonID, "web", "web:owner", "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	for _, forbidden := range []string{"primary", "priority", "前三", "排名", "重点关系位置"} {
		if contains([]string{forbidden}, prompt) {
			t.Fatalf("slot vocabulary leaked into the prompt: %q", forbidden)
		}
	}
}
