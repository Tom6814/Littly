package app

import (
	"github.com/felinics/memoh/internal/littly/store"
	"testing"
)

func TestTodayKeepsResolvedApprovalResults(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Approvals = []store.Approval{
			{ID: "pending", Status: "pending"},
			{ID: "running", Status: "executing"},
			{ID: "success", Status: "approved", Command: "echo result", Output: "result"},
			{ID: "denied", Status: "denied"},
			{ID: "failure", Status: "failed", Output: "exit status 1"},
			{ID: "unknown", Status: "unknown", Output: "process interrupted"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	payload := NewHandler(s).todayPayload()
	history := payload["approval_history"].([]store.Approval)
	if len(history) != 5 {
		t.Fatalf("history=%+v", history)
	}
	if history[0].ID != "unknown" {
		t.Fatalf("latest result is not first: %+v", history)
	}
	for _, a := range history {
		if a.Status == "pending" {
			t.Fatal("pending approval duplicated as result")
		}
		if a.ID == "success" && a.Output != "result" {
			t.Fatal("command output missing")
		}
	}
	if pending := payload["approvals"].([]store.Approval); len(pending) != 1 {
		t.Fatalf("pending=%+v", pending)
	}
	if bounded := recentApprovalResults(s.st.Snapshot().Approvals, 2); len(bounded) != 2 {
		t.Fatalf("unbounded history: %+v", bounded)
	}
}
