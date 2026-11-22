package app

import "github.com/felinics/memoh/internal/littly/llm"

func consoleGrowthModel(s *Service) string {
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err == nil {
		if name, ok := d.Settings["growth.model"].(string); ok && name != "" {
			return name
		}
	}
	return s.Config().Brain.Model
}
func (s *Service) consoleGrowthClient() (llm.Client, error) {
	model := consoleGrowthModel(s)
	if model == s.Config().Brain.Model {
		return s.LLM(), nil
	}
	cfg := s.Config().Brain
	cfg.Model = model
	return llm.New(cfg)
}
