package app

import (
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) consoleCall(c echo.Context, path string) error {
	if path == "call/token" && c.Request().Method == "POST" {
		return h.callToken(c)
	}
	if path == "call/requests" && c.Request().Method == "GET" {
		return consoleOK(c, map[string]any{"calls": h.svc.PendingCalls()})
	}
	if strings.HasPrefix(path, "call/requests/") && strings.HasSuffix(path, "/accept") && c.Request().Method == "POST" {
		id := strings.TrimSuffix(strings.TrimPrefix(path, "call/requests/"), "/accept")
		call, err := h.svc.AcceptCall(id)
		if err != nil {
			return consoleError(409)
		}
		return consoleOK(c, map[string]any{"ok": true, "call": call})
	}
	return consoleError(501)
}
func consoleMessageState(m store.Message, st *store.State) map[string]any {
	out := consoleMessage(m)
	if raw, ok := st.Meta["voice_call_cards"]; ok {
		cards := map[string]any{}
		if err := mergeConsole(&cards, map[string]any{"cards": raw}); err == nil {
			if nested, ok := cards["cards"].(map[string]any); ok {
				if card, ok := nested[m.ID]; ok {
					out["replyType"] = "call"
					out["call"] = card
				}
			}
		}
	}
	if raw, ok := st.Meta["message_meta"]; ok {
		wrapper := map[string]any{}
		if err := mergeConsole(&wrapper, map[string]any{"messages": raw}); err == nil {
			if all, ok := wrapper["messages"].(map[string]any); ok {
				if meta, ok := all[m.ID].(map[string]any); ok {
					if media, ok := meta["pieces"].([]any); ok {
						pieces := []any{map[string]any{"type": "text", "text": m.Content}}
						out["pieces"] = append(pieces, media...)
					}
				}
			}
		}
	}
	return out
}
