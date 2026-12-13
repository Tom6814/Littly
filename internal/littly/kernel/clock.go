// Package kernel contains small runtime primitives shared by every Littly
// layer. It must stay dependency-free inside the project.
package kernel

import (
	"sync"
	"time"
)

// Clock is the only time source life, memory and scheduling logic may use.
type Clock interface {
	Now() time.Time
}

// RealClock is the production clock.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

// VirtualClock is deterministic test time. Tests advance it explicitly instead
// of sleeping or depending on the machine wall clock.
type VirtualClock struct {
	mu  sync.RWMutex
	now time.Time
}

func NewVirtualClock(start time.Time) *VirtualClock {
	return &VirtualClock{now: start}
}

func (c *VirtualClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *VirtualClock) Set(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

func (c *VirtualClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// LocationClock preserves the absolute instant while presenting scheduling
// time in the person's configured civil timezone. Quiet hours, budget days and
// dream windows are social time, not server-machine time.
type LocationClock struct {
	base Clock
	loc  *time.Location
}

func NewLocationClock(base Clock, loc *time.Location) Clock {
	if base == nil {
		base = RealClock{}
	}
	if loc == nil {
		loc = time.Local
	}
	return LocationClock{base: base, loc: loc}
}

func (c LocationClock) Now() time.Time { return c.base.Now().In(c.loc) }
