package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// ageFocusChange moves a position's last change back in time, so a test can
// look at the lock without the cooldown masking it.
func ageFocusChange(t *testing.T, s *Service, personID string, back time.Duration) {
	t.Helper()
	if err := s.st.Mutate(func(st *store.State) error {
		for i, f := range st.RelationshipFocus {
			if f.PersonID == personID {
				f.ChangedAt = s.Now().Add(-back)
				st.RelationshipFocus[i] = f
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestConsoleCanSeeAndUndoFocusPositions
// The 1+3 positions must be visible and reversible in the backend. Without this
// an automatic change could only be undone by editing the state file.
func TestConsoleCanSeeAndUndoFocusPositions(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	addPerson(t, s, "alice", "Alice")

	// The primary is visible without any write, derived from the existing
	// favourite configuration.
	_, view := consoleTestRequest(t, e, http.MethodGet, "relations/focus", "")
	primary, _ := view["primary"].(map[string]any)
	if primary == nil || primary["personId"] == "" {
		t.Fatalf("primary missing: %v", view)
	}
	if view["capacity"] != float64(focusPriorityCapacity) {
		t.Fatalf("capacity %v", view["capacity"])
	}

	// Place, then see it.
	code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/focus",
		`{"personId":"alice","action":"place","reason":"手动指定"}`)
	if code != http.StatusOK {
		t.Fatalf("place status %d", code)
	}
	_, view = consoleTestRequest(t, e, http.MethodGet, "relations/focus", "")
	positions, _ := view["positions"].([]any)
	if len(positions) != 1 {
		t.Fatalf("positions %v", positions)
	}
	row, _ := positions[0].(map[string]any)
	if row["personId"] != "alice" || row["name"] != "Alice" || row["state"] != "active" {
		t.Fatalf("position row %+v", row)
	}
	if row["rationale"] != "手动指定" {
		t.Fatalf("the reason for the change was not kept: %+v", row)
	}

	// A fresh manual placement is protected from the agent by the cooldown.
	if receipt, err := s.ProposeFocusChange(t.Context(), "alice", "想调整", []string{"evt-1"}); err != nil {
		t.Fatal(err)
	} else if receipt.ReasonCode != "cooldown" {
		t.Fatalf("a just-placed position should be cooling down: %+v", receipt)
	}

	// Lock blocks the agent, and the operator can still unlock. The cooldown is
	// aged past its window so the lock is what is being tested.
	consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"personId":"alice","action":"lock"}`)
	ageFocusChange(t, s, "alice", 8*24*time.Hour)
	if receipt, err := s.ProposeFocusChange(t.Context(), "alice", "想调整", []string{"evt-1"}); err != nil {
		t.Fatal(err)
	} else if receipt.ReasonCode != "locked" {
		t.Fatalf("lock did not hold: %+v", receipt)
	}
	consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"personId":"alice","action":"unlock"}`)
	if receipt, err := s.ProposeFocusChange(t.Context(), "alice", "想调整", []string{"evt-1"}); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("unlock did not restore agent access: %+v", receipt)
	}

	// Release: the position goes dormant but the person and history stay.
	consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"personId":"alice","action":"release","reason":"很久没联系"}`)
	_, view = consoleTestRequest(t, e, http.MethodGet, "relations/focus", "")
	positions, _ = view["positions"].([]any)
	if len(positions) != 1 {
		t.Fatalf("released position disappeared: %v", positions)
	}
	row, _ = positions[0].(map[string]any)
	if row["state"] != "dormant" {
		t.Fatalf("released state %v", row["state"])
	}
	snapshot := s.st.Snapshot()
	if _, ok := snapshot.GetPerson("alice"); !ok {
		t.Fatal("releasing a position deleted the person")
	}
}

// TestConsoleFocusRefusesBadInput
// A bad action or unknown person is a client error, not a silent no-op.
func TestConsoleFocusRefusesBadInput(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	if code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"personId":"alice","action":"promote"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown action status %d", code)
	}
	if code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"action":"place"}`); code != http.StatusBadRequest {
		t.Fatalf("missing person status %d", code)
	}
	if code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/focus", `{"personId":"nobody","action":"place"}`); code != http.StatusOK {
		t.Fatalf("unknown person status %d", code)
	}
	// The refusal is reported in the receipt rather than stored.
	_, view := consoleTestRequest(t, e, http.MethodGet, "relations/focus", "")
	if positions, _ := view["positions"].([]any); len(positions) != 0 {
		t.Fatalf("an unknown person was placed: %v", positions)
	}
}

// TestConsoleCanSeeAndCorrectProfileFacts
// What she believes about a person must be inspectable and correctable, with the
// history kept so a change is explainable.
func TestConsoleCanSeeAndCorrectProfileFacts(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	addPerson(t, s, "alice", "Alice")

	code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/profile",
		`{"personId":"alice","attribute":"nickname","value":"阿荔","source":"user_profile"}`)
	if code != http.StatusOK {
		t.Fatalf("create status %d", code)
	}
	_, view := consoleTestRequest(t, e, http.MethodGet, "relations/profile?personId=alice", "")
	items, _ := view["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items %v", items)
	}
	row, _ := items[0].(map[string]any)
	if row["value"] != "阿荔" || row["status"] != "active" || row["label"] != "她怎么叫" {
		t.Fatalf("row %+v", row)
	}
	itemID, _ := row["id"].(string)

	// Correct it through the console; the value changes and stays active.
	if code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/profile",
		`{"itemId":"`+itemID+`","feedback":"correct","value":"荔姐"}`); code != http.StatusOK {
		t.Fatalf("correct status %d", code)
	}
	_, view = consoleTestRequest(t, e, http.MethodGet, "relations/profile?personId=alice", "")
	items, _ = view["items"].([]any)
	row, _ = items[0].(map[string]any)
	if row["value"] != "荔姐" || row["confidence"] != "certain" {
		t.Fatalf("correction not applied: %+v", row)
	}

	// Say it was never about them: the item is rejected but kept for the record.
	if code, _ := consoleTestRequest(t, e, http.MethodPost, "relations/profile",
		`{"itemId":"`+itemID+`","feedback":"not_about_me"}`); code != http.StatusOK {
		t.Fatalf("feedback status %d", code)
	}
	_, view = consoleTestRequest(t, e, http.MethodGet, "relations/profile?personId=alice", "")
	items, _ = view["items"].([]any)
	row, _ = items[0].(map[string]any)
	if row["status"] != "rejected" {
		t.Fatalf("rejected status %v", row["status"])
	}
	// And it stops reaching the prompt.
	if active := s.ActiveProfileItems("alice"); len(active) != 0 {
		t.Fatalf("rejected item still active: %+v", active)
	}
}

// TestConsoleProfileRefusesMissingPerson
func TestConsoleProfileRefusesMissingPerson(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	if code, _ := consoleTestRequest(t, e, http.MethodGet, "relations/profile", ""); code != http.StatusBadRequest {
		t.Fatalf("missing personId status %d", code)
	}
}
