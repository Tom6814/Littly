package app

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) activityStats(c echo.Context) error {
	result, err := h.svc.activitySummary(c.Request().Context())
	if err != nil {
		return consoleInternal(err)
	}
	return c.JSON(200, result)
}
func (h *Handler) consoleActivityStats(c echo.Context) error {
	result, err := h.svc.activitySummary(c.Request().Context())
	if err != nil {
		return consoleInternal(err)
	}
	return consoleOK(c, result)
}

// Count the archive authority in bounded pages. An archive read failure is an
// error, never a fabricated zero. Calendar days follow the persona's zone and
// occurrence timestamps; total messages are lifetime, not the trend window.
func (s *Service) activitySummary(ctx context.Context) (map[string]any, error) {
	st := s.st.Snapshot()
	console, err := readConsole(&st)
	if err != nil {
		return nil, err
	}
	now := s.LocalNow()
	loc := now.Location()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -13)
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	daily := map[string]int{}
	total := 0
	cursor := int64(0)
	for {
		events, err := s.st.Archive().Events(ctx, store.ArchiveQuery{Roles: []string{"user", "assistant"}, Ascending: true, AfterSeq: cursor, Limit: 1000})
		if err != nil {
			return nil, err
		}
		if len(events) == 0 {
			break
		}
		for _, ev := range events {
			if ev.Seq <= cursor {
				return nil, fmt.Errorf("archive sequence did not advance")
			}
			cursor = ev.Seq
			if console.DeletedMessages[ev.ID] || ev.LifecycleStatus == store.EventDeleted {
				continue
			}
			total++
			at := ev.OccurredAt.In(loc)
			if !at.Before(start) && at.Before(end) {
				daily[at.Format("2006-01-02")]++
			}
		}
		if len(events) < 1000 {
			break
		}
	}
	days := make([]map[string]any, 0, 14)
	for i := 0; i < 14; i++ {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		days = append(days, map[string]any{"date": date, "messages": daily[date]})
	}
	tools := []map[string]any{}
	toolTotal := 0
	if raw, ok := st.Meta["stats.tool_usage.v1"].(map[string]any); ok {
		for name, value := range raw {
			n := 0
			switch v := value.(type) {
			case float64:
				n = int(v)
			case int:
				n = v
			case int64:
				n = int(v)
			}
			if n > 0 {
				tools = append(tools, map[string]any{"name": name, "count": n})
				toolTotal += n
			}
		}
	}
	sort.Slice(tools, func(i, j int) bool {
		a, b := tools[i]["count"].(int), tools[j]["count"].(int)
		if a == b {
			return tools[i]["name"].(string) < tools[j]["name"].(string)
		}
		return a > b
	})
	contacts := 0
	for _, person := range st.People {
		if person.ID != OwnerID {
			contacts++
		}
	}
	return map[string]any{
		"daily": days, "toolCalls": tools, "timezone": loc.String(), "health": s.Health(),
		"totals": map[string]any{"messages": total, "memories": len(st.Memories), "diaries": len(st.Diaries), "people": len(st.People), "contacts": contacts, "activities": len(st.Activities), "artifacts": len(st.Artifacts), "toolCalls": toolTotal},
	}, nil
}
