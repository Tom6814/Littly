package app

import (
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
	"strings"
)

func (h *Handler) scheduleRoute(c echo.Context) error {
	path := "scheduled-messages"
	if id := c.Param("id"); id != "" {
		path += "/" + id
	}
	return h.scheduleHTTP(c, path, false)
}
func (h *Handler) scheduleHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	if path == "scheduled-messages" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		out := d.Schedules
		if out == nil {
			out = []consoleSchedule{}
		}
		return respond(map[string]any{"scheduledMessages": out})
	}
	if path == "scheduled-messages" && method == "POST" {
		row := consoleSchedule{BotID: "owner", Sender: "owner", Strictness: 3, Channel: "web", Origin: "console"}
		if err := consoleBody(c, &row); err != nil {
			return err
		}
		if row.BotID != "owner" || row.Sender != "owner" {
			return consoleError(403)
		}
		if row.Channel != "web" {
			return consoleError(501)
		}
		if row.FireAt.IsZero() || !row.FireAt.After(h.svc.Now()) || strings.TrimSpace(row.Prompt) == "" || row.Strictness < 1 || row.Strictness > 3 || row.Tolerance < 0 {
			return consoleError(400)
		}
		row.ID = store.NewID("schedule")
		row.CreatedAt = h.svc.Now()
		row.Status = "pending"
		row.FailureReason = ""
		row.FiredAt = nil
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Schedules = append(d.Schedules, row); return nil }); err != nil {
			return consoleInternal(err)
		}
		return respond(map[string]any{"scheduledMessage": row})
	}
	if strings.HasPrefix(path, "scheduled-messages/") {
		id := strings.TrimPrefix(path, "scheduled-messages/")
		var patch map[string]any
		if method == "PATCH" {
			if err := consoleBody(c, &patch); err != nil {
				return err
			}
		} else if method != "DELETE" {
			return consoleError(405)
		}
		var out consoleSchedule
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			for i, row := range d.Schedules {
				if row.ID != id {
					continue
				}
				if row.Status != "pending" && row.Status != "cancelled" {
					return consoleError(409)
				}
				if method == "DELETE" {
					row.Status = "cancelled"
				} else {
					for key := range patch {
						if key != "fireAt" && key != "prompt" && key != "strictness" && key != "tolerance" && key != "status" {
							return consoleError(400)
						}
					}
					if err := mergeConsole(&row, patch); err != nil {
						return consoleError(400)
					}
					if row.Status != "pending" && row.Status != "cancelled" {
						return consoleError(400)
					}
					if row.FireAt.IsZero() || row.Strictness < 1 || row.Strictness > 3 || row.Tolerance < 0 || strings.TrimSpace(row.Prompt) == "" || (row.Status == "pending" && !row.FireAt.After(h.svc.Now())) {
						return consoleError(400)
					}
				}
				d.Schedules[i] = row
				out = row
				return nil
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return respond(map[string]any{"scheduledMessage": out})
	}
	return consoleError(501)
}
