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

func TestLocationClockConvertsInstantsAcrossDST(t *testing.T) {
	base := NewVirtualClock(time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC))
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	clock := NewLocationClock(base, loc)
	before := clock.Now()
	if before.Hour() != 1 || before.Format("MST") != "EST" {
		t.Fatalf("pre-DST conversion wrong: %s %s", before, before.Format("MST"))
	}
	base.Set(time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC))
	after := clock.Now()
	if after.Hour() != 3 || after.Format("MST") != "EDT" {
		t.Fatalf("post-DST conversion wrong: %s %s", after, after.Format("MST"))
	}
	if !before.Add(time.Hour).Equal(after) {
		t.Fatalf("timezone conversion changed the instant: before=%s after=%s", before, after)
	}
}
