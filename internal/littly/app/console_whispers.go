package app

import (
	"errors"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
)

// consoleWhispers exposes the private whisper log for her owner. It is not a
// long-term memory endpoint: deleting here never touches memories.
func (h *Handler) consoleWhispers(c echo.Context, path string) error {
	if id := c.QueryParam("botId"); id != "" && id != OwnerID {
		return consoleError(404)
	}
	method := c.Request().Method
	if path == "whispers" && method == "GET" {
		limit, _ := strconv.Atoi(c.QueryParam("limit"))
		before, _ := strconv.Atoi(c.QueryParam("before"))
		entries, more, err := h.svc.ListWhispers(limit, before, c.QueryParam("q"))
		if err != nil {
			return consoleInternal(err)
		}
		idx, _ := h.svc.whisperIndex()
		warnings := []string{}
		if idx.CorruptTail {
			warnings = append(warnings, "日志尾部有一条未写完的记录，已忽略")
		}
		if len(idx.DuplicateIDs) > 0 {
			warnings = append(warnings, "日志里有重复 id，已保留第一条")
		}
		nextBefore := 0
		if len(entries) > 0 {
			nextBefore = entries[len(entries)-1].Seq
		}
		return consoleOK(c, map[string]any{
			"entries": entries, "hasMore": more, "nextBefore": nextBefore,
			"warnings": warnings, "path": h.svc.vault.WhisperPath(),
		})
	}
	if strings.HasPrefix(path, "whispers/") && method == "DELETE" {
		id := strings.TrimPrefix(path, "whispers/")
		if id == "" || strings.Contains(id, "/") {
			return consoleError(404)
		}
		var body struct {
			Reason string `json:"reason"`
		}
		_ = consoleBody(c, &body)
		reason := strings.TrimSpace(body.Reason)
		if reason == "" {
			reason = "owner_deleted"
		}
		if err := h.svc.DeleteWhisper(id, reason); err != nil {
			if errors.Is(err, ErrWhisperNotFound) {
				return consoleError(404)
			}
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "id": id})
	}
	return consoleError(405)
}
