package app

import "github.com/felinics/memoh/internal/littly/config"

func (s *Service) adoptLegacyFirstMessage() error {
	if s.Config().Person.FirstMessage != nil {
		return nil
	}
	st := s.st.Snapshot()
	legacy, err := readConsole(&st)
	if err != nil {
		return err
	}
	first := legacy.FirstMessage
	return s.UpdateConfig(func(c *config.Config) { c.Person.FirstMessage = &first })
}

// All persona-card fields now share the same configuration commit. UpdateConfig
// also owns SELF persistence and rollback; the card does not perform a second
// console-state write after that commit.
func (s *Service) saveCharacter(name *string, card map[string]any, first *string) error {
	return s.UpdateConfig(func(c *config.Config) {
		if name != nil {
			c.Person.Name = *name
		}
		if value, ok := card["description"].(string); ok {
			c.Person.Bio = value
		}
		if value, ok := card["personality"].(string); ok {
			c.Person.Self = value
		}
		if value, ok := card["scenario"].(string); ok {
			c.Person.Style = value
		}
		if first != nil {
			value := *first
			c.Person.FirstMessage = &value
		}
		if value, ok := card["first_mes"].(string); ok {
			c.Person.FirstMessage = &value
		}
	})
}
