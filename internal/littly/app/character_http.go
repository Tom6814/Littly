package app

import (
	"github.com/labstack/echo/v4"
	"strings"
)

func (h *Handler) characterRoute(c echo.Context) error {
	path := "characters"
	if id := c.Param("id"); id != "" {
		path += "/" + id
	}
	return h.characterHTTP(c, path, false)
}
func (h *Handler) characterExport(c echo.Context) error {
	return h.characterPNGHTTP(c, "characters/owner/export-png", false)
}
func (h *Handler) characterImport(c echo.Context) error {
	return h.characterPNGHTTP(c, "characters/import-png", false)
}

func (h *Handler) characterHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	if path == "characters" && method == "GET" {
		return respond(map[string]any{"characters": []any{h.consoleCharacter()}})
	}
	if path == "characters/owner" {
		if method == "GET" {
			return respond(map[string]any{"character": h.consoleCharacter()})
		}
		if method != "PATCH" && method != "PUT" {
			return consoleError(501)
		}
		var body struct {
			Name     *string        `json:"name"`
			Card     map[string]any `json:"card"`
			FirstMes *string        `json:"firstMes"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.Name != nil && strings.TrimSpace(*body.Name) == "" {
			return consoleError(400)
		}
		if err := h.svc.saveCharacter(body.Name, body.Card, body.FirstMes); err != nil {
			return consoleInternal(err)
		}

		return respond(map[string]any{"character": h.consoleCharacter()})
	}
	if strings.HasPrefix(path, "characters") {
		return consoleError(501)
	}
	return consoleError(405)
}
