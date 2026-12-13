package life

import (
	"sync"
	"time"
)

// GapTracker turns a long clock jump into one catch-up signal. Observing the
// gap advances the baseline, so a ten-hour machine sleep produces one signal,
// not a backlog of stale reactions.
type GapTracker struct {
	mu        sync.Mutex
	last      time.Time
	threshold time.Duration
}

func NewGapTracker(start time.Time, threshold time.Duration) *GapTracker {
	return &GapTracker{last: start, threshold: threshold}
}

func (g *GapTracker) Observe(now time.Time) (gap time.Duration, detected bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	gap = now.Sub(g.last)
	if gap < 0 {
		gap = 0
	}
	detected = g.threshold > 0 && gap >= g.threshold
	g.last = now
	return gap, detected
}
