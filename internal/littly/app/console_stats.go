package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleToolUsage struct {
	Calls    int       `json:"calls"`
	Failures int       `json:"failures"`
	LastAt   time.Time `json:"lastAt"`
}

func (s *Service) recordToolUsage(name, actorID, convID string, elapsed time.Duration, failed bool) error {
	if len(name) > 128 {
		name = "invalid_tool_name"
	}
	return s.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		usage := map[string]consoleToolUsage{}
		if raw, ok := st.Meta["stats.tool_usage.v1"]; ok {
			b, err := json.Marshal(raw)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(b, &usage); err != nil {
				return fmt.Errorf("invalid tool usage counters")
			}
		}
		row := usage[name]
		row.Calls++
		if failed {
			row.Failures++
		}
		row.LastAt = s.Now()
		usage[name] = row
		st.Meta["stats.tool_usage.v1"] = usage
		// Tool activity is background activity. It is tracked separately and
		// never counts as human contact.
		toolAt := s.Now()
		st.Runtime.LastToolActivityAt = &toolAt
		outcome := "completed"
		if failed {
			outcome = "failed"
		}
		s.st.AppendEvent(st, "tool_call", name, fmt.Sprintf("%s duration_ms=%d", outcome, elapsed.Milliseconds()), actorID, convID)
		return nil
	})
}
func (h *Handler) consoleActivity(c echo.Context) error {
	if c.Request().Method != "GET" {
		return consoleError(405)
	}
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	loc := h.svc.LocalNow().Location()
	today := h.svc.LocalNow()
	daily := make([]map[string]any, 0, 14)
	dates := map[string]int{}
	for i := 13; i >= 0; i-- {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		dates[day] = len(daily)
		daily = append(daily, map[string]any{"date": day, "messages": 0})
	}
	messages := 0
	for _, m := range h.svc.archiveMessages(store.ArchiveQuery{Limit: 20000}) {
		if d.DeletedMessages[m.ID] || strings.HasPrefix(m.ConversationID, "call:") {
			continue
		}
		messages++
		day := m.At.In(loc).Format("2006-01-02")
		if i, ok := dates[day]; ok {
			daily[i]["messages"] = daily[i]["messages"].(int) + 1
		}
	}
	usage := map[string]consoleToolUsage{}
	if raw, ok := st.Meta["stats.tool_usage.v1"]; ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return consoleInternal(err)
		}
		if err = json.Unmarshal(b, &usage); err != nil {
			return consoleInternal(err)
		}
	}
	tools := []map[string]any{}
	calls := 0
	for name, row := range usage {
		calls += row.Calls
		tools = append(tools, map[string]any{"name": name, "count": row.Calls, "failures": row.Failures})
	}
	sort.Slice(tools, func(i, j int) bool {
		a, b := tools[i]["count"].(int), tools[j]["count"].(int)
		if a == b {
			return tools[i]["name"].(string) < tools[j]["name"].(string)
		}
		return a > b
	})
	memories := 0
	for _, m := range st.Memories {
		if memoryVisible(m, "owner") {
			memories++
		}
	}
	return consoleOK(c, map[string]any{"daily": daily, "toolCalls": tools, "totals": map[string]int{"messages": messages, "memories": memories, "contacts": len(st.People), "tools": calls}, "health": h.svc.Health()})
}
func (h *Handler) consoleDebug(c echo.Context, path string) error {
	if c.Request().Method != "GET" {
		return consoleError(405)
	}
	switch path {
	case "debug/system-prompt":
		return consoleOK(c, map[string]any{"systemPrompt": h.svc.PromptForTurn(h.svc.PreviewContext(scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), nil, "", ""), "model": h.svc.Config().Brain.Model})
	case "debug/audit":
		st := h.svc.st.Snapshot()
		start := len(st.Events) - 200
		if start < 0 {
			start = 0
		}
		rows := []map[string]any{}
		for i := len(st.Events) - 1; i >= start; i-- {
			e := st.Events[i]
			rows = append(rows, map[string]any{"id": e.ID, "category": e.Kind, "action": e.Title, "detail": e.Detail, "createdAt": e.At})
		}
		return consoleOK(c, map[string]any{"audit": rows, "logs": rows})
	case "debug/events":
		st := h.svc.st.Snapshot()
		return consoleOK(c, map[string]any{"events": st.Events})
	default:
		return consoleError(404)
	}
}
