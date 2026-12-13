package life

import (
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

type QuietHours struct {
	Enabled   bool
	StartHour int
	EndHour   int
}

func (q QuietHours) Contains(t time.Time) bool {
	if !q.Enabled {
		return false
	}
	if q.StartHour == q.EndHour {
		return true
	}
	return inHourWindow(t.Hour(), q.StartHour, q.EndHour)
}

const (
	InterruptQuietHours     = "quiet_hours"
	InterruptDailyCap       = "daily_cap"
	InterruptBelowThreshold = "below_interrupt_threshold"
)

type InterruptGate struct {
	clock     kernel.Clock
	Threshold float64
	MaxPerDay int
	Quiet     QuietHours
}

func NewInterruptGate(clock kernel.Clock, threshold float64, maxPerDay int, quiet QuietHours) InterruptGate {
	if clock == nil {
		panic("life: nil clock")
	}
	return InterruptGate{clock: clock, Threshold: threshold, MaxPerDay: maxPerDay, Quiet: quiet}
}

type InterruptDecision struct {
	Allowed   bool
	Score     float64
	Threshold float64
	Reasons   []string
}

// Evaluate is Gate 2 (SPEC §8.2): an intention has already been worth doing; this decides
// whether it may spend a person's attention. Hard gates are never probabilities.
func (g InterruptGate) Evaluate(score float64, usedToday int) InterruptDecision {
	decision := InterruptDecision{
		Score:     score,
		Threshold: g.Threshold,
	}
	if g.Quiet.Contains(g.clock.Now()) {
		decision.Reasons = append(decision.Reasons, InterruptQuietHours)
	}
	if g.MaxPerDay > 0 && usedToday >= g.MaxPerDay {
		decision.Reasons = append(decision.Reasons, InterruptDailyCap)
	}
	if score < g.Threshold {
		decision.Reasons = append(decision.Reasons, InterruptBelowThreshold)
	}
	decision.Allowed = len(decision.Reasons) == 0
	return decision
}

// InterruptTracker counts actual interruptions per local day. It records only
// delivered attempts; gate refusals must not consume the person's attention budget.
type InterruptTracker struct {
	clock kernel.Clock

	mu    sync.RWMutex
	day   string
	count int
}

func NewInterruptTracker(clock kernel.Clock) *InterruptTracker {
	if clock == nil {
		panic("life: nil clock")
	}
	return &InterruptTracker{clock: clock}
}

func (t *InterruptTracker) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetIfNewDayLocked(t.clock.Now())
	return t.count
}

// Restore seeds the counter after restart. The day rollover rule still owns
// resetting it; persistence may restore attention already spent today, but it
// must never borrow against tomorrow.
func (t *InterruptTracker) Restore(count int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetIfNewDayLocked(t.clock.Now())
	if count < 0 {
		count = 0
	}
	t.count = count
}

func (t *InterruptTracker) Record() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetIfNewDayLocked(t.clock.Now())
	t.count++
	return t.count
}

func (t *InterruptTracker) resetIfNewDayLocked(now time.Time) {
	day := now.Format("2006-01-02")
	if t.day != day {
		t.day = day
		t.count = 0
	}
}
