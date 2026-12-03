package app

import (
	"encoding/json"
	"github.com/labstack/echo/v4"
)

func (h *Handler) hostApprovals(c echo.Context) error {
	if h.svc.hostTools == nil {
		return echo.NewHTTPError(503, "host capabilities are unavailable in local development mode")
	}
	if c.Request().Method == "GET" {
		rows, err := h.svc.hostTools.Approvals(c.Request().Context())
		if err != nil {
			return consoleInternal(err)
		}
		return c.JSON(200, map[string]any{"approvals": rows})
	}
	var body struct {
		Approve *bool `json:"approve"`
	}
	if err := consoleBody(c, &body); err != nil || body.Approve == nil {
		return echo.ErrBadRequest
	}
	if err := h.svc.hostTools.Resolve(c.Request().Context(), c.Param("id"), *body.Approve); err != nil {
		return consoleInternal(err)
	}
	return c.JSON(200, map[string]any{"ok": true})
}

func (h *Handler) hostMCPConnections(c echo.Context) error {
	if h.svc.hostTools == nil {
		return echo.NewHTTPError(503, "host capabilities unavailable in local development mode")
	}
	output, err := h.svc.hostTools.Execute(c.Request().Context(), "mcp_manage", json.RawMessage(`{"action":"list","limit":50}`), "background")
	if err != nil {
		return consoleInternal(err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return consoleInternal(err)
	}
	if ok, exists := result["ok"].(bool); exists && !ok {
		return c.Blob(502, "application/json", []byte(output))
	}
	return c.Blob(200, "application/json", []byte(output))
}
