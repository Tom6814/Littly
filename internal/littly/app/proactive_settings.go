package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/labstack/echo/v4"
)

type proactivePatch struct {
	Enabled          *bool `json:"enabled"`
	HeartbeatEnabled *bool `json:"heartbeatEnabled"`
	QuietStart       *int  `json:"quietStart"`
	QuietEnd         *int  `json:"quietEnd"`
	DailyLimit       *int  `json:"dailyLimit"`
	MinInterval      *int  `json:"minInterval"`
}

func proactiveNotificationsEnabled(c config.Config) bool {
	if c.Heartbeat.NotifyEnabled != nil {
		return *c.Heartbeat.NotifyEnabled
	}
	return c.Heartbeat.Enabled // Legacy configuration had a single switch.
}
func proactiveView(c config.Config) map[string]any {
	return map[string]any{"enabled": proactiveNotificationsEnabled(c), "heartbeatEnabled": c.Heartbeat.Enabled, "quietStart": consoleHour(c.Security.QuietStart), "quietEnd": consoleHour(c.Security.QuietEnd), "dailyLimit": c.Heartbeat.MaxTurnsPerDay, "minInterval": c.Heartbeat.SpacingSeconds}
}
func decodeProactivePatch(raw []byte) (proactivePatch, error) {
	var p proactivePatch
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return p, fmt.Errorf("expected one settings object")
	}
	for _, hour := range []*int{p.QuietStart, p.QuietEnd} {
		if hour != nil && (*hour < 0 || *hour > 23) {
			return p, fmt.Errorf("quiet hours must be 0..23")
		}
	}
	if p.DailyLimit != nil && (*p.DailyLimit < 1 || *p.DailyLimit > 1000) {
		return p, fmt.Errorf("dailyLimit must be 1..1000")
	}
	if p.MinInterval != nil && (*p.MinInterval < 1 || *p.MinInterval > 86400) {
		return p, fmt.Errorf("minInterval must be 1..86400 seconds")
	}
	return p, nil
}
func applyProactivePatch(c *config.Config, p proactivePatch) {
	// Resolve the old combined flag before changing either new independent flag.
	if c.Heartbeat.NotifyEnabled == nil {
		value := c.Heartbeat.Enabled
		c.Heartbeat.NotifyEnabled = &value
	}
	if p.Enabled != nil {
		value := *p.Enabled
		c.Heartbeat.NotifyEnabled = &value
	}
	if p.HeartbeatEnabled != nil {
		c.Heartbeat.Enabled = *p.HeartbeatEnabled
	}
	if p.QuietStart != nil {
		c.Security.QuietStart = fmt.Sprintf("%02d:00", *p.QuietStart)
	}
	if p.QuietEnd != nil {
		c.Security.QuietEnd = fmt.Sprintf("%02d:00", *p.QuietEnd)
	}
	if p.DailyLimit != nil {
		c.Heartbeat.MaxTurnsPerDay = *p.DailyLimit
	}
	if p.MinInterval != nil {
		c.Heartbeat.SpacingSeconds = *p.MinInterval
	}
}
func (h *Handler) proactiveSettings(c echo.Context) error {
	if c.Request().Method == http.MethodGet {
		return c.JSON(200, proactiveView(h.svc.Config()))
	}
	if c.Request().Method != http.MethodPatch && c.Request().Method != http.MethodPut {
		return echo.ErrMethodNotAllowed
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, 4096))
	if err != nil {
		return echo.ErrBadRequest
	}
	patch, err := decodeProactivePatch(raw)
	if err != nil {
		return echo.NewHTTPError(400, err.Error())
	}
	if err := h.svc.UpdateConfig(func(cfg *config.Config) { applyProactivePatch(cfg, patch) }); err != nil {
		return consoleInternal(err)
	}
	return c.JSON(200, proactiveView(h.svc.Config()))
}
