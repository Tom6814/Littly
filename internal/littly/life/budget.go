package life

import (
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
)

// BudgetLedger estimates model spend for background governance (SPEC §7.5).
// It is not a billing cap and must never gate a user-initiated conversation.
type BudgetLedger struct {
	clock      kernel.Clock
	DailyLimit int64

	mu    sync.RWMutex
	day   string
	spent int64
}

func NewBudgetLedger(clock kernel.Clock, dailyLimit int64) *BudgetLedger {
	if clock == nil {
		panic("life: nil clock")
	}
	return &BudgetLedger{clock: clock, DailyLimit: dailyLimit}
}

func (l *BudgetLedger) Charge(tokens int64) int64 {
	if tokens <= 0 {
		return l.Spent()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resetIfNewDayLocked(l.clock.Now())
	l.spent += tokens
	return l.spent
}

func (l *BudgetLedger) Spent() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resetIfNewDayLocked(l.clock.Now())
	return l.spent
}

func (l *BudgetLedger) Pressure() float64 {
	if l.DailyLimit <= 0 {
		return 0
	}
	return float64(l.Spent()) / float64(l.DailyLimit)
}

func (l *BudgetLedger) resetIfNewDayLocked(now time.Time) {
	day := now.Format("2006-01-02")
	if l.day != day {
		l.day = day
		l.spent = 0
	}
}
