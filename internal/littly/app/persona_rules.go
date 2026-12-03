package app

import (
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/labstack/echo/v4"
)

type personaRulesView struct {
	Content string `json:"content"`
	Enabled bool   `json:"enabled"`
}
type personaRulesInput struct {
	Content string `json:"content"`
	Enabled *bool  `json:"enabled"`
}

// Adopt the legacy toggle once. Rules and their enabled flag then live in the
// same atomic config file, including the native runtime's persona reader.
func (s *Service) adoptLegacyRules() error {
	if s.Config().Person.RulesEnabled != nil {
		return nil
	}
	st := s.st.Snapshot()
	legacy, err := readConsole(&st)
	if err != nil {
		return err
	}
	enabled := true
	if value, ok := legacy.Settings["rules.enabled"].(bool); ok {
		enabled = value
	}
	return s.UpdateConfig(func(cfg *config.Config) { cfg.Person.RulesEnabled = &enabled })
}

func (s *Service) personaRules() personaRulesView {
	cfg := s.Config()
	enabled := true
	if cfg.Person.RulesEnabled != nil {
		enabled = *cfg.Person.RulesEnabled
	} else {
		st := s.st.Snapshot()
		enabled = consoleRulesEnabled(&st)
	}
	return personaRulesView{Content: cfg.Person.Boundaries, Enabled: enabled}
}

func (s *Service) savePersonaRules(in personaRulesInput) error {
	return s.UpdateConfig(func(cfg *config.Config) {
		cfg.Person.Boundaries = in.Content
		if in.Enabled != nil {
			enabled := *in.Enabled
			cfg.Person.RulesEnabled = &enabled
		}
	})
}

func (h *Handler) personaRulesGet(c echo.Context) error { return c.JSON(200, h.svc.personaRules()) }
func (h *Handler) personaRulesPut(c echo.Context) error {
	var in personaRulesInput
	if err := consoleBody(c, &in); err != nil {
		return err
	}
	if err := h.svc.savePersonaRules(in); err != nil {
		return consoleInternal(err)
	}
	return c.JSON(200, h.svc.personaRules())
}
