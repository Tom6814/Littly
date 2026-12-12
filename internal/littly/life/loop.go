package life

import (
	"context"
	"strings"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

// ActRequest is the single committed action for one tick. InterruptAllowed is
// the output of Gate 2; an actuator must not upgrade it by itself.
type ActRequest struct {
	Intention        Intention
	Activity         Activity
	InterruptAllowed bool
	CorrelationID    string
}

type ActResult struct {
	Acted     bool
	Delivered bool
	Tokens    int64
	Summary   string
}

type Actuator interface {
	Act(ctx context.Context, request ActRequest) (ActResult, error)
}

type TickResult struct {
	Activity   Activity
	Decision   Decision
	Gate       InterruptDecision
	Acted      bool
	Delivered  bool
	RestReason string
	EventID    string
}

// Loop is the deterministic always-on scheduler. It never calls a model while
// appraising; model use belongs inside the one committed Act implementation.
type Loop struct {
	clock     kernel.Clock
	activity  *ActivityController
	gate      InterruptGate
	tracker   *InterruptTracker
	budget    *BudgetLedger
	actuator  Actuator
	store     store.EventStore
	threshold float64
	instance  string
}

func NewLoop(clock kernel.Clock, activity *ActivityController, gate InterruptGate, tracker *InterruptTracker, budget *BudgetLedger, actuator Actuator, eventStore store.EventStore, actThreshold float64) *Loop {
	if clock == nil || activity == nil || tracker == nil || budget == nil {
		panic("life: loop requires clock, activity, tracker and budget")
	}
	if actThreshold <= 0 {
		actThreshold = 0.5
	}
	return &Loop{
		clock: clock, activity: activity, gate: gate, tracker: tracker, budget: budget,
		actuator: actuator, store: eventStore, threshold: actThreshold, instance: "littly",
	}
}

func (l *Loop) Tick(ctx context.Context, candidates []Intention) (TickResult, error) {
	activity := l.activity.Current()
	filtered := l.appraise(candidates, activity)
	decision := Decide(filtered, l.threshold)
	result := TickResult{Activity: activity, Decision: decision}
	if !decision.Act {
		result.RestReason = decision.Reason
		return result, nil
	}

	interruptAllowed := true
	if decision.Intention.RequiresInterrupt {
		gate := l.gate.Evaluate(decision.Intention.Score, l.tracker.Count())
		result.Gate = gate
		interruptAllowed = gate.Allowed
		if !gate.Allowed && !decision.Intention.CanActSilently {
			result.RestReason = strings.Join(gate.Reasons, ",")
			return result, nil
		}
	}
	if l.actuator == nil {
		result.RestReason = "no_actuator"
		return result, nil
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	acted, err := l.actuator.Act(ctx, ActRequest{
		Intention: decision.Intention, Activity: activity,
		InterruptAllowed: interruptAllowed, CorrelationID: corrID,
	})
	if err != nil {
		return result, err
	}
	result.Acted = acted.Acted
	result.Delivered = acted.Delivered
	if acted.Tokens > 0 {
		l.budget.Charge(acted.Tokens)
	}
	if acted.Delivered && decision.Intention.RequiresInterrupt && interruptAllowed {
		l.tracker.Record()
	}
	if l.store != nil && acted.Acted {
		eventID, err := l.appendHeartbeat(ctx, decision.Intention, activity, acted, corrID)
		if err != nil {
			return result, err
		}
		result.EventID = eventID
	}
	return result, nil
}

// appraise is deliberately cheap and deterministic. Activity suitability and
// budget pressure are policy filters, not model reasoning (SPEC §7.3).
func (l *Loop) appraise(candidates []Intention, activity Activity) []Intention {
	out := []Intention{}
	pressure := l.budget.Pressure()
	for _, candidate := range candidates {
		if candidate.ID == "" {
			continue
		}
		if len(candidate.AllowedActivities) > 0 && !activityAllowed(candidate.AllowedActivities, activity) {
			continue
		}
		if pressure >= 1 && !candidate.Essential {
			continue
		}
		if pressure > 0.8 && !candidate.Essential {
			candidate.Score *= 0.5
		}
		out = append(out, candidate)
	}
	return out
}

func activityAllowed(allowed []Activity, current Activity) bool {
	for _, activity := range allowed {
		if activity == current {
			return true
		}
	}
	return false
}

func (l *Loop) appendHeartbeat(ctx context.Context, intention Intention, activity Activity, acted ActResult, corrID string) (string, error) {
	now := l.clock.Now()
	id := "heartbeat_" + kernel.NewCorrelationID()
	content := intention.Kind
	if content == "" {
		content = intention.ID
	}
	if acted.Summary != "" {
		content += ": " + acted.Summary
	}
	event := store.SourceEvent{
		ID: id, PersonID: l.instance, ConversationID: "internal", ConversationType: "internal",
		ActorID: l.instance, AudienceScope: store.AudienceAgentPrivate, Role: "system", Kind: store.EventKindHeartbeat,
		Content: content, Payload: map[string]any{
			"intention": intention.ID, "activity": string(activity), "delivered": acted.Delivered,
			"tokens": acted.Tokens,
		},
		OccurredAt: now, RecordedAt: now, CorrelationID: corrID,
	}
	events, err := l.store.AppendEvents(ctx, event)
	if err != nil {
		return "", err
	}
	if len(events) > 0 {
		return events[0].ID, nil
	}
	return id, nil
}
