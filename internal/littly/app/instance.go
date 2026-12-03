package app

import "github.com/labstack/echo/v4"

// The shell needs one persona identity, not a list of selectable agents or all
// of the legacy bot settings. Keep this projection separate from configuration
// so secrets, private text and provider credentials never reach the selector.
func (h *Handler) instance(c echo.Context) error {
	cfg := h.svc.Config()
	return c.JSON(200, map[string]any{
		"mode": "single-person",
		"person": map[string]any{
			"id": OwnerID, "name": cfg.Person.Name, "nickname": cfg.Person.Nickname,
			"timezone": cfg.Person.Timezone, "createdAt": h.svc.Person().CreatedAt,
		},
	})
}
