package app

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// consoleMemoryDreamStatus backs the memory page's "整理" panel. The v2 Dream
// runs as a batch job; there is no per-contact staging queue.
func (h *Handler) consoleMemoryDreamStatus(c echo.Context) error {
	return h.memoryDreamStatusHTTP(c, true)
}
func (h *Handler) memoryDreamStatusHTTP(c echo.Context, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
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
	now := h.svc.LocalNow()
	next := time.Date(now.Year(), now.Month(), now.Day(), cfg.Memory.DreamHour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	enabled := !cfg.Memory.DreamPaused && os.Getenv("LITTLY_AUTO_DREAM") != "0"
	out["automaticEnabled"] = enabled
	if enabled {
		out["nextRunAt"] = next
	}
	return respond(out)
}

func (h *Handler) consoleMemoryStaging(c echo.Context) error { return h.memoryStagingHTTP(c, true) }
func (h *Handler) memoryStagingHTTP(c echo.Context, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	return respond(map[string]any{"available": false, "mode": "archive", "items": []any{}, "total": 0, "note": "Dream 从归档增量整理；此实例没有独立的逐联系人暂存区。"})
}

func (h *Handler) consoleMemoryConsolidate(c echo.Context) error {
	return h.memoryConsolidateHTTP(c, true)
}
func (h *Handler) memoryConsolidateHTTP(c echo.Context, compat bool) error {
	if c.Request().Method != "POST" {
		return consoleError(405)
	}
	if err := h.svc.acceptManualDream(); err != nil {
		return c.JSON(409, map[string]any{"error": map[string]any{"code": "dream_unavailable", "message": "整理尚未开始：请检查模型是否已配置，或等待当前整理结束。"}})
	}
	// Admission is acknowledged without inventing a completion report.
	payload := map[string]any{"ok": true, "accepted": true, "status": "queued"}
	if compat {
		return c.JSON(202, map[string]any{"data": payload})
	}
	return c.JSON(202, payload)
}

func (s *Service) acceptManualDream() error {
	s.mu.Lock()
	if s.llm == nil || !s.running || s.manualDreamPending {
		s.mu.Unlock()
		return fmt.Errorf("Dream is unavailable or already queued")
	}
	st := s.st.Snapshot()
	for _, d := range st.Dreams {
		if d.Status == "running" {
			s.mu.Unlock()
			return fmt.Errorf("Dream is already running")
		}
	}
	s.manualDreamPending = true
	s.wg.Add(1)
	stop := s.stop
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() { s.mu.Lock(); s.manualDreamPending = false; s.mu.Unlock() }()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() {
			select {
			case <-stop:
				cancel()
			case <-done:
			}
		}()
		defer close(done)
		if _, err := s.RunDream(ctx); err != nil {
			s.log.Warn("littly: manual dream failed", "err", err)
		}
	}()
	return nil
}
