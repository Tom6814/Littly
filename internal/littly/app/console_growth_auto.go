package app

import (
	"context"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// RunConsoleGrowth checks the persisted daily review window. It only creates a
// proposal; personality traits change exclusively through an approval request.
func (s *Service) RunConsoleGrowth(ctx context.Context) error {
	if s.LLM() == nil {
		return nil
	}
	h := NewHandler(s)
	now := nowUTC()
	claimed := false
	err := h.mutateConsole(func(d *consoleState, st *store.State) error {
		last := time.Time{}
		if raw, ok := d.Settings["growth.lastReviewAt"].(string); ok {
			last, _ = time.Parse(time.RFC3339Nano, raw)
		}
		if !last.IsZero() && now.Sub(last) < 24*time.Hour {
			return nil
		}
		for i, p := range d.Growth.Proposals {
			if p.Status == "pending" {
				if now.After(p.ExpiresAt) {
					d.Growth.Proposals[i].Status = "expired"
				} else {
					return nil
				}
			}
		}
		count := 0
		for _, m := range st.Memories {
			if m.RecordTime.After(last) && memoryVisible(m, "owner") {
				count++
			}
		}
		if count < 2 {
			return nil
		}
		d.Settings["growth.lastReviewAt"] = now.Format(time.RFC3339Nano)
		d.Settings["growth.nextReviewAt"] = now.Add(24 * time.Hour).Format(time.RFC3339Nano)
		claimed = true
		return nil
	})
	if err != nil || !claimed {
		return err
	}
	_, err = h.evaluateConsoleGrowth(ctx, "automatic")
	if err != nil {
		_ = h.mutateConsole(func(d *consoleState, _ *store.State) error {
			d.Settings["growth.lastError"] = "evaluation_failed"
			return nil
		})
		return err
	}
	return nil
}
