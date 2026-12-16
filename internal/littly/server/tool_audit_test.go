package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

func TestRepeatedModelLocalToolCallIDsProduceDistinctAuditEvents(t *testing.T) {
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	now := time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)
	sink := newToolAuditSink(events, "littly", kernel.NewVirtualClock(now))
	for _, corrID := range []string{"corr-a", "corr-b"} {
		err := sink.RecordToolAudit(context.Background(), tools.Audit{
			ToolName: "update_now", CallID: "call_update_now", CorrelationID: corrID,
			StartedAt: now, FinishedAt: now, Allowed: true, ResultSummary: "状态已记录",
		})
		if err != nil {
			t.Fatalf("audit %s: %v", corrID, err)
		}
	}
	items, err := events.CurrentEvents(context.Background(), store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindAudit}, Limit: 10})
	if err != nil || len(items) != 2 {
		t.Fatalf("repeated call ids did not produce two distinct audit facts: %+v err=%v", items, err)
	}
}
