package life

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/persona"
)

// SignalType is the typed vocabulary by which outside facts may wake the
// slow life loop. Model output never writes directly into the loop; facts are
// first normalized into these signals.
type SignalType string

const (
	SignalTurnCommitted      SignalType = "turn_committed"
	SignalGoalDue            SignalType = "goal_due"
	SignalSelfProjectOpen    SignalType = "self_project_open"
	SignalSocialOutreachOpen SignalType = "social_outreach_open"
	SignalOutboxDelivered    SignalType = "outbox_delivered"
	SignalDreamWindowEntered SignalType = "dream_window_entered"
	SignalSuspendGap         SignalType = "suspend_gap"
)

// Signal is a small typed fact. It is not memory and it is not an order; the
// deterministic loop still appraises whether anything is worth doing.
type Signal struct {
	Type       SignalType        `json:"type"`
	SubjectID  string            `json:"subject_id,omitempty"`
	DedupKey   string            `json:"dedup_key,omitempty"`
	OccurredAt time.Time         `json:"occurred_at"`
	Payload    map[string]string `json:"payload,omitempty"`
}

// SignalBus is the process-local pending edge of the signal plane. Durable
// facts remain in their stores; the bus only prevents duplicate pending wakeups
// and makes loop inputs explicit. Signals that are not acted on can be derived
// again from durable state on the next tick.
type SignalBus struct {
	mu      sync.Mutex
	pending map[string]Signal
	order   []string
}

func NewSignalBus() *SignalBus {
	return &SignalBus{pending: map[string]Signal{}}
}

func (b *SignalBus) Emit(signal Signal) {
	if b == nil || signal.Type == "" {
		return
	}
	key := signal.DedupKey
	if key == "" {
		key = string(signal.Type) + "\x00" + signal.SubjectID
	}
	b.mu.Lock()
	if _, exists := b.pending[key]; !exists {
		b.order = append(b.order, key)
	}
	b.pending[key] = signal
	b.mu.Unlock()
}

func (b *SignalBus) Drain(limit int) []Signal {
	if b == nil {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []Signal{}
	for _, key := range b.order {
		if len(out) >= limit {
			break
		}
		if signal, ok := b.pending[key]; ok {
			out = append(out, signal)
			delete(b.pending, key)
		}
	}
	if len(out) >= len(b.order) {
		b.order = nil
	} else {
		b.order = append([]string(nil), b.order[len(out):]...)
	}
	return out
}

func (b *SignalBus) Pending() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending)
}

func GoalSignal(goalID, kind string, dueAt time.Time, now time.Time) Signal {
	signalType := SignalGoalDue
	if kind == "self_project" {
		signalType = SignalSelfProjectOpen
	}
	if kind == "social_outreach" {
		signalType = SignalSocialOutreachOpen
	}
	return Signal{
		Type: signalType, SubjectID: goalID, OccurredAt: now,
		Payload: map[string]string{"goal_kind": kind, "due_at": dueAt.UTC().Format(time.RFC3339Nano)},
	}
}

// IntentionsFromSignals converts typed goal wakeups into intentions. Other
// signal types are deliberately ignored here: they may explain activity or
// future behavior, but do not themselves authorize work.
func IntentionsFromSignals(signals []Signal, goalsByID map[string]persona.Goal, now time.Time) []Intention {
	out := []Intention{}
	seen := map[string]bool{}
	for _, signal := range signals {
		if signal.Type != SignalGoalDue && signal.Type != SignalSelfProjectOpen && signal.Type != SignalSocialOutreachOpen {
			continue
		}
		goal, ok := goalsByID[signal.SubjectID]
		if !ok || seen[signal.SubjectID] {
			continue
		}
		seen[signal.SubjectID] = true
		out = append(out, IntentionsFromGoals([]persona.Goal{goal}, now)...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return strings.Compare(out[i].ID, out[j].ID) < 0
		}
		return out[i].Score > out[j].Score
	})
	return out
}
