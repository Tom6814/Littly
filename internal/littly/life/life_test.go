package life

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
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

type fakeActuator struct {
	calls  []ActRequest
	result ActResult
	err    error
}

func (f *fakeActuator) Act(ctx context.Context, request ActRequest) (ActResult, error) {
	f.calls = append(f.calls, request)
	if f.err != nil {
		return ActResult{}, f.err
	}
	return f.result, nil
}

func testLoopClock() (*kernel.VirtualClock, *ActivityController) {
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 15, 0, 0, 0, time.UTC))
	activity := NewActivityController(clock, DefaultActivityConfig())
	activity.RestoreLastUserActivity(clock.Now().Add(-time.Minute))
	return clock, activity
}

func TestLoopCommitsAtMostOneIntentionPerTick(t *testing.T) {
	clock, activity := testLoopClock()
	tracker := NewInterruptTracker(clock)
	budget := NewBudgetLedger(clock, 1000)
	gate := NewInterruptGate(clock, 0.8, 3, QuietHours{})
	actuator := &fakeActuator{result: ActResult{Acted: true, Tokens: 20, Summary: "完成了一件事"}}
	loop := NewLoop(clock, activity, gate, tracker, budget, actuator, nil, 0.4)
	result, err := loop.Tick(context.Background(), []Intention{
		{ID: "low", Kind: "restless", Score: 0.5},
		{ID: "high", Kind: "goal", Score: 0.9},
	})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if !result.Acted || len(actuator.calls) != 1 || actuator.calls[0].Intention.ID != "high" {
		t.Fatalf("loop did not commit exactly one best intention: result=%+v calls=%+v", result, actuator.calls)
	}
	if budget.Spent() != 20 {
		t.Fatalf("budget not charged once: %d", budget.Spent())
	}
}

func TestLoopQuietHoursSuppressInterruptionButNotSilentWork(t *testing.T) {
	clock, activity := testLoopClock()
	clock.Set(time.Date(2026, 3, 8, 23, 30, 0, 0, time.UTC))
	activity.RestoreLastUserActivity(clock.Now().Add(-time.Minute))
	tracker := NewInterruptTracker(clock)
	budget := NewBudgetLedger(clock, 1000)
	gate := NewInterruptGate(clock, 0.8, 3, QuietHours{Enabled: true, StartHour: 22, EndHour: 8})
	actuator := &fakeActuator{result: ActResult{Acted: true, Delivered: false, Summary: "安静地做完"}}
	loop := NewLoop(clock, activity, gate, tracker, budget, actuator, nil, 0.4)
	result, err := loop.Tick(context.Background(), []Intention{{
		ID: "reach", Kind: "reach_out", Score: 0.95, RequiresInterrupt: true, CanActSilently: true,
	}})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if result.Gate.Allowed {
		t.Fatalf("quiet hours allowed interruption: %+v", result.Gate)
	}
	if len(actuator.calls) != 1 || actuator.calls[0].InterruptAllowed {
		t.Fatalf("silent work did not respect gate: %+v", actuator.calls)
	}
	if tracker.Count() != 0 {
		t.Fatalf("suppressed interruption consumed daily attention: %d", tracker.Count())
	}
}

func TestLoopRefusesInterruptOnlyIntentionDuringQuietHours(t *testing.T) {
	clock, activity := testLoopClock()
	clock.Set(time.Date(2026, 3, 8, 23, 30, 0, 0, time.UTC))
	activity.RestoreLastUserActivity(clock.Now().Add(-time.Minute))
	tracker := NewInterruptTracker(clock)
	budget := NewBudgetLedger(clock, 1000)
	gate := NewInterruptGate(clock, 0.8, 3, QuietHours{Enabled: true, StartHour: 22, EndHour: 8})
	actuator := &fakeActuator{result: ActResult{Acted: true}}
	loop := NewLoop(clock, activity, gate, tracker, budget, actuator, nil, 0.4)
	result, err := loop.Tick(context.Background(), []Intention{{
		ID: "reach", Kind: "reach_out", Score: 0.95, RequiresInterrupt: true,
	}})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if result.Acted || len(actuator.calls) != 0 {
		t.Fatalf("interrupt-only work reached actuator during quiet hours: %+v", actuator.calls)
	}
}

func TestLoopBudgetPressureSuppressesNonessentialBackgroundWork(t *testing.T) {
	clock, activity := testLoopClock()
	tracker := NewInterruptTracker(clock)
	budget := NewBudgetLedger(clock, 100)
	budget.Charge(100)
	gate := NewInterruptGate(clock, 0.8, 3, QuietHours{})
	actuator := &fakeActuator{result: ActResult{Acted: true}}
	loop := NewLoop(clock, activity, gate, tracker, budget, actuator, nil, 0.4)
	result, err := loop.Tick(context.Background(), []Intention{{ID: "optional", Score: 0.99}})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if result.Acted || len(actuator.calls) != 0 {
		t.Fatalf("nonessential work ran despite exhausted budget: %+v", result)
	}
}

func TestLoopRecordsActedHeartbeatAsPrivateFact(t *testing.T) {
	clock, activity := testLoopClock()
	tracker := NewInterruptTracker(clock)
	budget := NewBudgetLedger(clock, 1000)
	gate := NewInterruptGate(clock, 0.8, 3, QuietHours{})
	actuator := &fakeActuator{result: ActResult{Acted: true, Tokens: 3, Summary: "整理了记忆"}}
	eventStore := openLifeEventStore(t)
	loop := NewLoop(clock, activity, gate, tracker, budget, actuator, eventStore, 0.4)
	result, err := loop.Tick(context.Background(), []Intention{{ID: "dreamish", Kind: "dream", Score: 0.8}})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if result.EventID == "" {
		t.Fatalf("acted tick did not record heartbeat: %+v", result)
	}
	event, found, err := eventStore.CurrentEvent(context.Background(), result.EventID)
	if err != nil || !found {
		t.Fatalf("heartbeat missing: found=%v err=%v", found, err)
	}
	if event.AudienceScope != store.AudienceAgentPrivate || event.Kind != store.EventKindHeartbeat || event.CorrelationID == "" {
		t.Fatalf("heartbeat is not private traceable fact: %+v", event)
	}
}

func openLifeEventStore(t *testing.T) *store.SQLiteEventStore {
	t.Helper()
	eventStore, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "life.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = eventStore.Close() })
	return eventStore
}

func TestIntentionsFromGoalsOnlySurfaceDueOpenCommitments(t *testing.T) {
	now := time.Date(2026, 3, 9, 10, 0, 0, 0, time.UTC)
	goals := []persona.Goal{
		{ID: "future", Status: persona.GoalOpen, DueAt: now.Add(time.Hour)},
		{ID: "due", Status: persona.GoalOpen, DueAt: now.Add(-time.Hour)},
		{ID: "done", Status: persona.GoalDone, DueAt: now.Add(-time.Hour)},
		{ID: "vague", Status: persona.GoalOpen, DueText: "稍后", CreatedAt: now.Add(-3 * time.Hour)},
	}
	intentions := IntentionsFromGoals(goals, now)
	if len(intentions) != 2 {
		t.Fatalf("unexpected due intentions: %+v", intentions)
	}
	for _, intention := range intentions {
		if !intention.RequiresInterrupt || !intention.Essential {
			t.Fatalf("commitment intention does not preserve importance/interrupt semantics: %+v", intention)
		}
	}
}
