package app

import (
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// seedSchedule puts one pending promise into the console state.
func seedSchedule(t *testing.T, s *Service, row consoleSchedule) {
	t.Helper()
	if err := s.st.Mutate(func(st *store.State) error {
		doc, err := readConsole(st)
		if err != nil {
			return err
		}
		doc.Schedules = append(doc.Schedules, row)
		writeConsole(st, doc)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func scheduleStatus(t *testing.T, s *Service, id string) consoleSchedule {
	t.Helper()
	st := s.st.Snapshot()
	doc, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range doc.Schedules {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("schedule %s not found", id)
	return consoleSchedule{}
}

// TestStrictnessLevelsBehaveDifferently
// Three levels must be three behaviours. Before this, level 1 and level 2 were
// identical: both dropped the message as soon as the window passed.
func TestStrictnessLevelsBehaveDifferently(t *testing.T) {
	cases := []struct {
		name       string
		strictness int
		tolerance  int
		lateness   time.Duration
		wantStatus string
		wantLate   bool
	}{
		{"strict inside window", 1, 600, 2 * time.Minute, "running", false},
		{"strict past window", 1, 60, 5 * time.Minute, "missed", false},
		{"strict no window, slightly late", 1, 0, time.Minute, "running", false},
		{"strict no window, well past", 1, 0, 30 * time.Minute, "missed", false},
		{"medium past window is late but sent", 2, 60, 10 * time.Minute, "running", true},
		{"medium no window is sent", 2, 0, time.Hour, "running", false},
		// Loose still sends, but six hours past the moment is late and she is
		// told so; only the delivery decision is lenient, not the honesty.
		{"loose is always sent and admits lateness", 3, 60, 6 * time.Hour, "running", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestService(t)
			id := "sch-" + tc.name
			seedSchedule(t, s, consoleSchedule{
				ID: id, BotID: "owner", Sender: "owner", Channel: "web",
				FireAt: s.Now().Add(-tc.lateness), Prompt: "提醒她喝水",
				Strictness: tc.strictness, Tolerance: tc.tolerance, Status: "pending",
			})
			// No model configured: the item is claimed and then fails to
			// generate, which is enough to observe the claiming decision.
			_ = s.RunConsoleSchedules(t.Context())
			row := scheduleStatus(t, s, id)
			if tc.wantStatus == "missed" {
				if row.Status != "missed" || row.FailureReason != "delivery_window_expired" {
					t.Fatalf("want missed, got status=%q reason=%q", row.Status, row.FailureReason)
				}
				return
			}
			if row.Status == "missed" {
				t.Fatalf("a %d-level promise was dropped as expired", tc.strictness)
			}
			if row.LateDelivery != tc.wantLate {
				t.Fatalf("late flag %v, want %v", row.LateDelivery, tc.wantLate)
			}
		})
	}
}

// TestWindowExceededIsPure
// The decision is a function of the row and the clock, so it can be reasoned
// about without firing anything.
func TestWindowExceededIsPure(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		row  consoleSchedule
		want bool
	}{
		{consoleSchedule{FireAt: now.Add(time.Minute), Strictness: 1}, false},
		{consoleSchedule{FireAt: now.Add(-time.Second), Strictness: 3}, false},
		{consoleSchedule{FireAt: now.Add(-10 * time.Second), Strictness: 1, Tolerance: 60}, false},
		{consoleSchedule{FireAt: now.Add(-120 * time.Second), Strictness: 1, Tolerance: 60}, true},
		{consoleSchedule{FireAt: now.Add(-120 * time.Second), Strictness: 2, Tolerance: 60}, true},
		{consoleSchedule{FireAt: now.Add(-time.Hour), Strictness: 2}, false},
	}
	for i, tc := range cases {
		if got := windowExceeded(tc.row, now); got != tc.want {
			t.Fatalf("case %d: got %v want %v", i, got, tc.want)
		}
	}
}
