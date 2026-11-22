package app

import (
	"context"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// consoleMemoryDreamStatus backs the memory page's "整理" panel. The v2 Dream
// runs as a batch job; there is no per-contact staging queue.
func (h *Handler) consoleMemoryDreamStatus(c echo.Context) error {
	st := h.svc.st.Snapshot()
	var latest *store.Dream
	running := false
	for i := range st.Dreams {
		d := st.Dreams[i]
		if d.Status == "running" {
			running = true
		}
		if latest == nil || d.StartedAt.After(latest.StartedAt) {
			latest = &d
		}
	}
	out := map[string]any{"running": running, "lastRunAt": "", "nextRunAt": "", "lastReport": nil, "lastError": ""}
	if latest != nil {
		out["lastRunAt"] = latest.StartedAt
		out["lastReport"] = map[string]any{
			"summary": latest.Summary, "stats": latest.Stats, "status": latest.Status,
			"startedAt": latest.StartedAt, "endedAt": latest.EndedAt,
		}
		if latest.Status == "failed" {
			out["lastError"] = latest.Summary
		}
	}
	// Next scheduled run: next occurrence of the configured dream hour.
	cfg := h.svc.Config()
	now := time.Now().In(time.FixedZone("CST", 8*3600))
	next := time.Date(now.Year(), now.Month(), now.Day(), cfg.Memory.DreamHour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	out["nextRunAt"] = next
	return consoleOK(c, out)
}

func (h *Handler) consoleMemoryStaging(c echo.Context) error {
	return consoleOK(c, map[string]any{"items": []any{}, "total": 0})
}

func (h *Handler) consoleMemoryConsolidate(c echo.Context) error {
	// Dream can take minutes. The UI polls dream/status; blocking this POST
	// makes a successful consolidation look like a failed request.
	go func() {
		if _, err := h.svc.RunDream(context.Background()); err != nil {
			h.svc.log.Warn("littly: manual dream failed", "err", err)
		}
	}()
	return consoleOK(c, map[string]any{"ok": true, "started": true})
}
