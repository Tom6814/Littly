package app

import "github.com/felinics/memoh/internal/littly/store"

func consoleRulesEnabled(st *store.State) bool {
	d, err := readConsole(st)
	if err != nil {
		return true
	}
	enabled, ok := d.Settings["rules.enabled"].(bool)
	return !ok || enabled
}
func (s *Service) ConsoleRulesEnabled() bool { st := s.st.Snapshot(); return consoleRulesEnabled(&st) }
