package app

import (
	"github.com/labstack/echo/v4"
	"os"
)

// Secrets are exposed only to the authenticated internal voice bridge. Browser
// settings return masked values through the console contract instead.
func (h *Handler) callConfig(c echo.Context) error {
	if !secureEqual(c.Request().Header.Get("X-Littly-Bridge-Token"), os.Getenv("LITTLY_BRIDGE_TOKEN")) {
		return c.JSON(403, map[string]string{"error": "bridge_identity_required"})
	}
	state := h.svc.st.Snapshot()
	value, ok := state.Meta["voice.runtime"].(map[string]any)
	if !ok {
		value = map[string]any{}
	}
	return c.JSON(200, value)
}
