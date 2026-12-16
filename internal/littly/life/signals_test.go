package life

import (
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/persona"
)

func TestSignalBusDeduplicatesPendingWakeupsAndDrainsInOrder(t *testing.T) {
	bus := NewSignalBus()
	now := time.Date(2026, 4, 5, 8, 0, 0, 0, time.UTC)
	bus.Emit(Signal{Type: SignalGoalDue, SubjectID: "g1", OccurredAt: now})
	bus.Emit(Signal{Type: SignalGoalDue, SubjectID: "g1", OccurredAt: now.Add(time.Minute)})
	bus.Emit(Signal{Type: SignalTurnCommitted, SubjectID: "t1", OccurredAt: now})
	if bus.Pending() != 2 {
		t.Fatalf("duplicate pending wakeup was not coalesced: %d", bus.Pending())
	}
	drained := bus.Drain(10)
	if len(drained) != 2 || drained[0].SubjectID != "g1" || bus.Pending() != 0 {
		t.Fatalf("drain wrong: %+v pending=%d", drained, bus.Pending())
	}
}

func TestIntentionsComeOnlyFromGoalSignalsWithDurableGoalState(t *testing.T) {
	now := time.Date(2026, 4, 5, 8, 0, 0, 0, time.UTC)
	goal := persona.Goal{ID: "g1", InstanceID: "littly", Text: "整理笔记", Kind: "self_project", Status: persona.GoalOpen, CreatedAt: now.Add(-time.Hour)}
	signals := []Signal{
		{Type: SignalTurnCommitted, SubjectID: "turn"},
		{Type: SignalSelfProjectOpen, SubjectID: goal.ID},
		{Type: SignalSelfProjectOpen, SubjectID: "missing"},
	}
	intentions := IntentionsFromSignals(signals, map[string]persona.Goal{goal.ID: goal}, now)
	if len(intentions) != 1 || intentions[0].Kind != "self_project" {
		t.Fatalf("signal-derived intentions wrong: %+v", intentions)
	}
}
