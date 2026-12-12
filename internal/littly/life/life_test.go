package life

import (
	"slices"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

func TestActivityLadderDriftsDownAndUserPreempts(t *testing.T) {
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(start)
	controller := NewActivityController(clock, ActivityConfig{
		EngagedTimeout: 3 * time.Minute,
		IdleTimeout:    time.Hour,
		DreamStartHour: 2,
		DreamEndHour:   6,
	})

	if got := controller.Current(); got != ActivityDormant {
		t.Fatalf("no-contact activity = %s, want %s", got, ActivityDormant)
	}
	controller.OnUserActivity()
	if got := controller.Current(); got != ActivityEngaged {
		t.Fatalf("initial activity = %s, want %s", got, ActivityEngaged)
	}
	clock.Advance(4 * time.Minute)
	if got := controller.Current(); got != ActivityIdle {
		t.Fatalf("after engaged timeout activity = %s, want %s", got, ActivityIdle)
	}
	clock.Advance(57 * time.Minute)
	if got := controller.Current(); got != ActivityDormant {
		t.Fatalf("after idle timeout activity = %s, want %s", got, ActivityDormant)
	}

	controller.OnUserActivity()
	if got := controller.Current(); got != ActivityEngaged {
		t.Fatalf("user activity = %s, want %s", got, ActivityEngaged)
	}
}

func TestDreamWindowOnlyAfterDormancy(t *testing.T) {
	start := time.Date(2026, 3, 8, 23, 0, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(start)
	controller := NewActivityController(clock, ActivityConfig{
		EngagedTimeout: 3 * time.Minute,
		IdleTimeout:    time.Hour,
		DreamStartHour: 2,
		DreamEndHour:   6,
	})

	controller.OnUserActivity()
	clock.Advance(2 * time.Hour) // 01:00, already long quiet but outside the dream window
	if got := controller.Current(); got != ActivityDormant {
		t.Fatalf("01:00 activity = %s, want %s", got, ActivityDormant)
	}
	clock.Advance(time.Hour) // 02:00
	if got := controller.Current(); got != ActivityDream {
		t.Fatalf("02:00 activity = %s, want %s", got, ActivityDream)
	}
	clock.Advance(4 * time.Hour) // 06:00
	if got := controller.Current(); got != ActivityDormant {
		t.Fatalf("06:00 activity = %s, want %s", got, ActivityDormant)
	}
}

func TestDecideCommitsToAtMostOneIntention(t *testing.T) {
	decision := Decide([]Intention{
		{ID: "clean", Score: 0.7},
		{ID: "reach-out", Score: 0.9, RequiresInterrupt: true},
		{ID: "restless", Score: 0.1},
	}, 0.4)
	if !decision.Act {
		t.Fatal("expected one act")
	}
	if decision.Intention.ID != "reach-out" {
		t.Fatalf("chosen intention = %q, want reach-out", decision.Intention.ID)
	}

	rest := Decide([]Intention{{ID: "weak", Score: 0.39}}, 0.4)
	if rest.Act {
		t.Fatal("weak intention should not act")
	}
	if rest.Reason != ReasonBelowActThreshold {
		t.Fatalf("rest reason = %q, want %q", rest.Reason, ReasonBelowActThreshold)
	}
}

func TestInterruptGateHardGates(t *testing.T) {
	start := time.Date(2026, 3, 8, 23, 0, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(start)
	gate := NewInterruptGate(clock, 0.6, 3, QuietHours{Enabled: true, StartHour: 22, EndHour: 9})

	quiet := gate.Evaluate(0.9, 0)
	if quiet.Allowed || !slices.Contains(quiet.Reasons, InterruptQuietHours) {
		t.Fatalf("quiet decision = %+v", quiet)
	}

	clock.Advance(11 * time.Hour) // 10:00
	below := gate.Evaluate(0.59, 0)
	if below.Allowed || !slices.Contains(below.Reasons, InterruptBelowThreshold) {
		t.Fatalf("below-threshold decision = %+v", below)
	}

	capped := gate.Evaluate(0.9, 3)
	if capped.Allowed || !slices.Contains(capped.Reasons, InterruptDailyCap) {
		t.Fatalf("capped decision = %+v", capped)
	}

	allowed := gate.Evaluate(0.9, 0)
	if !allowed.Allowed || len(allowed.Reasons) != 0 {
		t.Fatalf("allowed decision = %+v", allowed)
	}
}

func TestInterruptTrackerRollsAtLocalMidnight(t *testing.T) {
	start := time.Date(2026, 3, 8, 23, 30, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(start)
	tracker := NewInterruptTracker(clock)
	if got := tracker.Record(); got != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
	clock.Advance(time.Hour)
	if got := tracker.Count(); got != 0 {
		t.Fatalf("count after midnight = %d, want 0", got)
	}
}

func TestBudgetLedgerPressureAndDailyReset(t *testing.T) {
	start := time.Date(2026, 3, 8, 22, 0, 0, 0, time.UTC)
	clock := kernel.NewVirtualClock(start)
	ledger := NewBudgetLedger(clock, 1000)
	ledger.Charge(250)
	if got := ledger.Pressure(); got != 0.25 {
		t.Fatalf("pressure = %v, want 0.25", got)
	}
	clock.Advance(3 * time.Hour)
	if got := ledger.Spent(); got != 0 {
		t.Fatalf("spent after midnight = %d, want 0", got)
	}
}

func TestGapTrackerReportsLongSleepOnce(t *testing.T) {
	start := time.Date(2026, 3, 8, 22, 0, 0, 0, time.UTC)
	tracker := NewGapTracker(start, 30*time.Minute)
	gap, detected := tracker.Observe(start.Add(10 * time.Hour))
	if !detected || gap != 10*time.Hour {
		t.Fatalf("gap observation = (%v, %v)", gap, detected)
	}
	gap, detected = tracker.Observe(start.Add(10*time.Hour + time.Second))
	if detected {
		t.Fatalf("second observation repeated gap: (%v, %v)", gap, detected)
	}
}
