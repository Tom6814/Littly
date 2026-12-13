package kernel

import (
	"context"
	"testing"
	"time"
)

func TestVirtualClockIsDeterministic(t *testing.T) {
	start := time.Date(2026, 3, 8, 21, 30, 0, 0, time.UTC)
	clock := NewVirtualClock(start)
	if got := clock.Now(); !got.Equal(start) {
		t.Fatalf("initial time = %v, want %v", got, start)
	}
	if got := clock.Advance(90 * time.Minute); !got.Equal(start.Add(90 * time.Minute)) {
		t.Fatalf("advanced time = %v", got)
	}
	next := start.Add(2 * time.Hour)
	clock.Set(next)
	if got := clock.Now(); !got.Equal(next) {
		t.Fatalf("set time = %v, want %v", got, next)
	}
}

func TestEnsureCorrelationID(t *testing.T) {
	ctx, first := EnsureCorrelationID(context.Background())
	if first == "" {
		t.Fatal("expected generated correlation id")
	}
	ctx2, second := EnsureCorrelationID(ctx)
	if second != first {
		t.Fatalf("correlation id changed: %q -> %q", first, second)
	}
	if CorrelationID(ctx2) != first {
		t.Fatalf("context correlation id = %q, want %q", CorrelationID(ctx2), first)
	}
}
