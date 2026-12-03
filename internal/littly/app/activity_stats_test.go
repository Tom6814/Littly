package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestActivitySummaryFourteenCalendarDaysAndLifetimeArchive(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) { c.Person.Timezone = "Asia/Tokyo" }); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 0, 30, 0, 0, time.FixedZone("JST", 9*3600))
	s.SetClock(FixedClock{T: now})
	start := time.Date(2026, 11, 17, 0, 0, 0, 0, now.Location())
	err := s.st.Archive().WithTx(t.Context(), func(tx store.ArchiveTx) error {
		add := func(id string, at time.Time) error {
			return tx.AppendEvent(store.SourceEvent{ID: id, PersonID: OwnerID, ActorID: OwnerID, PeerID: OwnerID, Role: "user", Kind: store.EventKindMessage, ConversationID: "web:owner", Channel: "web", Content: "fixture", OccurredAt: at, RecordedAt: now})
		}
		for i := 0; i < 1001; i++ {
			if err := add(fmt.Sprintf("old-%d", i), start.AddDate(0, 0, -20)); err != nil {
				return err
			}
		}
		for id, at := range map[string]time.Time{"today": now, "first-day": start, "before-window": start.Add(-time.Second), "deleted": now} {
			if err := add(id, at); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewHandler(s).mutateConsole(func(d *consoleState, st *store.State) error {
		d.DeletedMessages["deleted"] = true
		st.Meta["stats.tool_usage.v1"] = map[string]any{"low": float64(2), "high": float64(7)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	result, err := s.activitySummary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	days := result["daily"].([]map[string]any)
	if len(days) != 14 || days[0]["date"] != "2026-11-17" || days[13]["date"] != "2026-11-30" {
		t.Fatalf("calendar window=%+v", days)
	}
	sum := 0
	for _, day := range days {
		sum += day["messages"].(int)
	}
	if sum != 2 {
		t.Fatalf("trend counted recorded_at rather than occurrence timestamps: %d", sum)
	}
	totals := result["totals"].(map[string]any)
	if totals["messages"] != 1004 {
		t.Fatalf("lifetime total=%v want 1004", totals["messages"])
	}
	if totals["contacts"] != 0 || totals["toolCalls"] != 9 {
		t.Fatalf("totals=%+v", totals)
	}
	tools := result["toolCalls"].([]map[string]any)
	if tools[0]["name"] != "high" {
		t.Fatalf("tools not sorted: %+v", tools)
	}
	if result["timezone"] != "Asia/Tokyo" {
		t.Fatalf("timezone=%v", result["timezone"])
	}
	health := result["health"].(map[string]any)
	if health["status"] != "degraded" {
		t.Fatalf("unconfigured model looks healthy: %+v", health)
	}
}

func TestActivitySummaryArchiveErrorDoesNotReportZero(t *testing.T) {
	s := newTestService(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.activitySummary(ctx); err == nil {
		t.Fatal("failed archive read reported successful statistics")
	}
}
