// Package life contains the deterministic scheduling policy for Littly's
// always-on loop. It deliberately has no model dependency: appraisal and
// gating must stay cheap enough to run forever (SPEC §6-§9).
package life

import (
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

type Activity string

const (
	ActivityEngaged Activity = "ENGAGED"
	ActivityIdle    Activity = "IDLE"
	ActivityDormant Activity = "DORMANT"
	ActivityDream   Activity = "DREAM"
)

type ActivityConfig struct {
	EngagedTimeout time.Duration
	IdleTimeout    time.Duration
	DreamStartHour int
	DreamEndHour   int
}

func DefaultActivityConfig() ActivityConfig {
	return ActivityConfig{
		EngagedTimeout: 3 * time.Minute,
		IdleTimeout:    time.Hour,
		DreamStartHour: 2,
		DreamEndHour:   6,
	}
}

// ActivityController derives the cost ladder from the last real user
// activity (SPEC §7.1).
// Deriving it keeps restart recovery simple: long absence is
// observable from time alone and cannot strand her in an expensive state.
type ActivityController struct {
	clock kernel.Clock
	cfg   ActivityConfig

	mu               sync.RWMutex
	lastUserActivity time.Time
}

func NewActivityController(clock kernel.Clock, cfg ActivityConfig) *ActivityController {
	if clock == nil {
		panic("life: nil clock")
	}
	defaults := DefaultActivityConfig()
	if cfg.EngagedTimeout <= 0 {
		cfg.EngagedTimeout = defaults.EngagedTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaults.IdleTimeout
	}
	if cfg.DreamStartHour == 0 && cfg.DreamEndHour == 0 {
		cfg.DreamStartHour = defaults.DreamStartHour
		cfg.DreamEndHour = defaults.DreamEndHour
	}
	return &ActivityController{clock: clock, cfg: cfg}
}

// RestoreLastUserActivity seeds the ladder from persisted runtime state after
// a restart. A zero value means there is no known contact, so the ladder starts
// low instead of pretending a user has just arrived.
func (c *ActivityController) RestoreLastUserActivity(at time.Time) {
	c.mu.Lock()
	c.lastUserActivity = at
	c.mu.Unlock()
}

func (c *ActivityController) OnUserActivity() {
	now := c.clock.Now()
	c.mu.Lock()
	c.lastUserActivity = now
	c.mu.Unlock()
}

func (c *ActivityController) Current() Activity {
	now := c.clock.Now()
	c.mu.RLock()
	lastUser := c.lastUserActivity
	c.mu.RUnlock()
	return activityAt(now, lastUser, c.cfg)
}

func activityAt(now, lastUser time.Time, cfg ActivityConfig) Activity {
	sinceUser := now.Sub(lastUser)
	if sinceUser < 0 {
		sinceUser = 0
	}
	if sinceUser <= cfg.EngagedTimeout {
		return ActivityEngaged
	}
	if sinceUser <= cfg.IdleTimeout {
		return ActivityIdle
	}
	if inHourWindow(now.Hour(), cfg.DreamStartHour, cfg.DreamEndHour) {
		return ActivityDream
	}
	return ActivityDormant
}

func inHourWindow(hour, start, end int) bool {
	if start == end {
		return false
	}
	if start < end {
		return hour >= start && hour < end
	}
	return hour >= start || hour < end
}
