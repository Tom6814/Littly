package app

import "testing"

// TestLockedPositionCannotBeReleased
// A locked position refuses release. The UI has to reflect that instead of
// offering a button that always fails.
func TestLockedPositionCannotBeReleased(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p1", "P1")
	if receipt, err := s.SetPriorityFocus(t.Context(), "p1", "manual", "", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	if receipt, err := s.SetFocusLock(t.Context(), "p1", true); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("lock: %+v", receipt)
	}
	receipt, err := s.ReleasePriorityFocus(t.Context(), "p1", "想移出")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != FocusRefused || receipt.ReasonCode != "locked" {
		t.Fatalf("a locked position was released: %+v", receipt)
	}
	// After unlocking it can be released.
	if _, err := s.SetFocusLock(t.Context(), "p1", false); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.ReleasePriorityFocus(t.Context(), "p1", "想移出"); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("release after unlock: %+v", receipt)
	}
	var state FocusState
	for _, f := range s.RelationshipFocusList() {
		if f.PersonID == "p1" {
			state = f.State
		}
	}
	if state != FocusDormant {
		t.Fatalf("released position state %q", state)
	}
}
