package app

import (
	"encoding/json"

	"github.com/labstack/echo/v4"
)

func consoleSocialResult(c echo.Context, text string) error {
	var result map[string]any
	if json.Unmarshal([]byte(text), &result) == nil {
		if ok, present := result["ok"].(bool); present {
			result["output"] = text
			if !ok {
				return c.JSON(502, map[string]any{"data": result})
			}
			return consoleOK(c, result)
		}
	}
	return consoleOK(c, map[string]any{"ok": true, "dryRun": false, "output": text, "data": text})
}
