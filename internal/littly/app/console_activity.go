package app

import (
	"sort"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// consoleActivityStats backs the overview page. It reports only observable
// local activity; it never invents model usage.
func (h *Handler) consoleActivityStats(c echo.Context) error {
	st := h.svc.st.Snapshot()
	now := time.Now().UTC()
	start := now.AddDate(0, 0, -6).Truncate(24 * time.Hour)
	daily := map[string]int{}
	archived := h.svc.archiveMessages(store.ArchiveQuery{Since: start, Ascending: true})
	for _, m := range archived {
		daily[m.At.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")]++
	}
	days := make([]map[string]any, 0, 7)
	for i := 0; i < 7; i++ {
		d := start.AddDate(0, 0, i).In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
		days = append(days, map[string]any{"date": d, "messages": daily[d]})
	}
	sort.Slice(days, func(i, j int) bool { return days[i]["date"].(string) < days[j]["date"].(string) })
	toolCalls := []map[string]any{}
	if raw, ok := st.Meta["stats.tool_usage.v1"].(map[string]any); ok {
		for name, count := range raw {
			if n, ok := count.(float64); ok && n > 0 {
				toolCalls = append(toolCalls, map[string]any{"name": name, "count": int(n)})
			}
		}
	}
	return consoleOK(c, map[string]any{
		"daily": days, "toolCalls": toolCalls,
		"totals": map[string]any{"messages": len(archived), "memories": len(st.Memories), "diaries": len(st.Diaries), "people": len(st.People)},
	})
}
