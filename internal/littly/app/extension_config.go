package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func rssConfiguredLimit(e store.Extension) int {
	if e.RSS != nil && e.RSS.MaxItems >= 1 && e.RSS.MaxItems <= rssMaxItems {
		return e.RSS.MaxItems
	}
	return rssMaxItems
}
func (s *Service) rssItemLimit() int {
	st := s.st.Snapshot()
	return rssConfiguredLimit(extensionStateMap(&st)["rss"])
}

// A capability's configuration cannot change its identity or permissions.
// Saving options while disabled is allowed and does not enable the extension.
func (s *Service) configureRSS(cfg store.RSSConfig) error {
	if cfg.MaxItems < 1 || cfg.MaxItems > rssMaxItems {
		return fmt.Errorf("max_items must be between 1 and %d", rssMaxItems)
	}
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	return s.st.Mutate(func(st *store.State) error {
		now := s.Now()
		for i := range st.Extensions {
			if st.Extensions[i].ID == "rss" {
				st.Extensions[i].RSS = &cfg
				st.Extensions[i].UpdatedAt = now
				return nil
			}
		}
		st.Extensions = append(st.Extensions, store.Extension{ID: "rss", Version: "1", RSS: &cfg, UpdatedAt: now})
		return nil
	})
}

func (h *Handler) extensionConfig(c echo.Context) error {
	if c.Param("id") != "rss" {
		return echo.NewHTTPError(http.StatusNotFound, "extension configuration not available")
	}
	var cfg store.RSSConfig
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid extension configuration")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return echo.NewHTTPError(http.StatusBadRequest, "expected one configuration document")
	}
	if err := h.svc.configureRSS(cfg); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"config": cfg})
}
