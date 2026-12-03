package app

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleWorldEntry struct {
	ID          string   `json:"id"`
	BotID       string   `json:"botId"`
	CharacterID string   `json:"characterId"`
	Keys        []string `json:"keys"`
	SecondKeys  []string `json:"secondKeys"`
	Logic       string   `json:"logic"`
	Constant    bool     `json:"constant"`
	Probability int      `json:"probability"`
	Priority    int      `json:"priority"`
	Position    string   `json:"position"`
	Enabled     bool     `json:"enabled"`
	Content     string   `json:"content"`
	Comment     string   `json:"comment"`
	InvalidKeys []string `json:"invalidKeys,omitempty"`
}

type worldScope struct {
	Current string // explicit current user message / focus
	Recent  string // bounded recent turns
	Focus   string // explicit test or tool focus
}

type worldEvaluation struct {
	Active      bool     `json:"active"`
	HitKeys     []string `json:"hitKeys,omitempty"`
	InvalidKeys []string `json:"invalidKeys,omitempty"`
}

type worldDecision struct {
	ID             string   `json:"id"`
	Comment        string   `json:"comment"`
	KeywordMatched bool     `json:"keywordMatched"`
	Explicit       bool     `json:"explicit"`
	Probability    int      `json:"probability"`
	WouldInject    bool     `json:"wouldInject"`
	Injected       bool     `json:"injected"`
	Position       string   `json:"position"`
	HitKeys        []string `json:"hitKeys,omitempty"`
	InvalidKeys    []string `json:"invalidKeys,omitempty"`
	SkipReason     string   `json:"skipReason,omitempty"`
	ContentChars   int      `json:"contentChars"`
}

func compileWorldKey(key string) (*regexp.Regexp, error) {
	if !strings.HasPrefix(key, "/") {
		return nil, nil
	}
	end := strings.LastIndex(key, "/")
	if end <= 0 {
		return nil, fmt.Errorf("正则缺少结束斜杠")
	}
	expr := key[1:end]
	flags := key[end+1:]
	// Only i/m/s/u are meaningful and Go-compatible. g/y are not.
	for _, r := range flags {
		if !strings.ContainsRune("imsu", r) {
			return nil, fmt.Errorf("不支持的正则标志 %q", string(r))
		}
	}
	if strings.Contains(flags, "i") {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, err
	}
	return re, nil
}

func consoleWorldKey(key, text string) (bool, string) {
	if key == "" {
		return false, ""
	}
	if strings.HasPrefix(key, "/") {
		re, err := compileWorldKey(key)
		if err != nil {
			return false, err.Error()
		}
		if re == nil {
			return false, "正则格式不合法"
		}
		return re.MatchString(text), ""
	}
	return strings.Contains(strings.ToLower(text), strings.ToLower(key)), ""
}

func evaluateWorldEntry(entry consoleWorldEntry, text string) worldEvaluation {
	out := worldEvaluation{}
	if !entry.Enabled {
		return out
	}
	if entry.Constant {
		out.Active = true
		return out
	}
	primaries := entry.Keys
	secondaries := entry.SecondKeys
	if len(primaries) == 0 && len(secondaries) == 0 {
		return out
	}
	primHits := []string{}
	for _, key := range primaries {
		if hit, invalid := consoleWorldKey(key, text); hit {
			primHits = append(primHits, key)
		} else if invalid != "" {
			out.InvalidKeys = append(out.InvalidKeys, key+": "+invalid)
		}
	}
	secHits := []string{}
	for _, key := range secondaries {
		if hit, invalid := consoleWorldKey(key, text); hit {
			secHits = append(secHits, key)
		} else if invalid != "" {
			out.InvalidKeys = append(out.InvalidKeys, key+": "+invalid)
		}
	}
	primaryOk := false
	if len(primaries) == 0 {
		primaryOk = true
	} else if entry.Logic == "AND_ALL" {
		primaryOk = len(primHits) == len(primaries)
	} else {
		primaryOk = len(primHits) > 0
	}
	if !primaryOk {
		out.HitKeys = append(primHits, secHits...)
		return out
	}
	secondaryOk := true
	if len(secondaries) > 0 {
		switch entry.Logic {
		case "AND_ALL":
			secondaryOk = len(secHits) == len(secondaries)
		case "NOT_ANY":
			secondaryOk = len(secHits) == 0
		case "NOT_ALL":
			secondaryOk = len(secHits) < len(secondaries)
		default: // AND_ANY: a secondary is optional, but if supplied, any one is enough.
			secondaryOk = len(secHits) > 0
		}
	}
	if !secondaryOk {
		out.HitKeys = append(primHits, secHits...)
		return out
	}
	out.Active = true
	out.HitKeys = append(primHits, secHits...)
	return out
}

func consoleWorldMatch(e consoleWorldEntry, text string) (bool, []string) {
	evaluation := evaluateWorldEntry(e, text)
	return evaluation.Active, evaluation.HitKeys
}

func entryMatchesText(entry consoleWorldEntry, text string) worldEvaluation {
	return evaluateWorldEntry(entry, text)
}

func (s *Service) worldRollValue() float64 {
	if s.worldRoll != nil {
		return s.worldRoll()
	}
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return 1
	}
	return float64(n.Int64()) / 10000
}

// matchWorldEntries is the single matcher shared by prompt injection and the
// console test endpoint. It separates keyword satisfaction from probability
// sampling and enforces count/per-entry/total budgets.
func (s *Service) matchWorldEntries(scope worldScope, sample bool) ([]worldDecision, string, string) {
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return nil, "", ""
	}
	entries := append([]consoleWorldEntry(nil), d.WorldEntries...)
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Priority == entries[j].Priority {
			return entries[i].ID < entries[j].ID
		}
		return entries[i].Priority > entries[j].Priority
	})
	cfg := s.Config().Memory
	maxEntries := 16
	maxChars := cfg.WorldbookMaxChars
	if maxChars <= 0 {
		maxChars = 3000
	}
	maxEntry := cfg.WorldbookMaxEntry
	if maxEntry <= 0 {
		maxEntry = 1200
	}
	combined := strings.TrimSpace(strings.Join([]string{scope.Recent, scope.Current, scope.Focus}, "\n"))
	explicitText := strings.TrimSpace(strings.Join([]string{scope.Current, scope.Focus}, "\n"))
	decisions := make([]worldDecision, 0, len(entries))
	var before, after []string
	used := 0
	injectedCount := 0
	for _, entry := range entries {
		ev := entryMatchesText(entry, combined)
		decision := worldDecision{ID: entry.ID, Comment: entry.Comment, KeywordMatched: ev.Active, HitKeys: ev.HitKeys, InvalidKeys: ev.InvalidKeys, Probability: entry.Probability, Position: entry.Position, ContentChars: len([]rune(entry.Content))}
		if len(ev.InvalidKeys) > 0 {
			decision.SkipReason = "invalid_regex"
		}
		if entry.Constant {
			decision.KeywordMatched = true
			ev.Active = true
		}
		if ev.Active && explicitText != "" {
			decision.Explicit = entryMatchesText(entry, explicitText).Active
		}
		if ev.Active {
			decision.WouldInject = entry.Constant || decision.Explicit || entry.Probability > 0
		}
		if !entry.Enabled {
			decision.KeywordMatched = false
			decision.WouldInject = false
			decision.SkipReason = "disabled"
		} else if !ev.Active {
			if decision.SkipReason == "" {
				decision.SkipReason = "keyword_miss"
			}
		} else if strings.TrimSpace(entry.Content) == "" {
			decision.SkipReason = "empty"
		} else if len([]rune(entry.Content)) > maxEntry {
			decision.SkipReason = "entry_too_long"
			decision.WouldInject = false
		} else if injectedCount >= maxEntries {
			decision.SkipReason = "max_entries"
			decision.WouldInject = false
		} else if used+len([]rune(entry.Content)) > maxChars {
			decision.SkipReason = "budget"
			decision.WouldInject = false
		} else {
			roll := 1.0
			if sample && !entry.Constant && !decision.Explicit && entry.Probability < 100 {
				roll = s.worldRollValue() * 100
			}
			if sample && !entry.Constant && !decision.Explicit && entry.Probability < 100 && roll >= float64(entry.Probability) {
				decision.SkipReason = "probability"
				// WouldInject stays true: keyword matched and the roll, not a
				// hard filter, decided this turn.
			} else {
				decision.Injected = sample
				if decision.Injected {
					injectedCount++
					used += len([]rune(entry.Content))
					if entry.Position == "before" {
						before = append(before, strings.TrimSpace(entry.Content))
					} else {
						after = append(after, strings.TrimSpace(entry.Content))
					}
				}
			}
		}
		decisions = append(decisions, decision)
	}
	return decisions, strings.Join(before, "\n\n"), strings.Join(after, "\n\n")
}

// ConsoleWorldLayers is the prompt integration; it never returns policy text.
func (s *Service) ConsoleWorldLayers(scope worldScope) (string, string) {
	_, before, after := s.matchWorldEntries(scope, true)
	return before, after
}

// recordWorldbookInjection stores observable IDs and skip reasons, never the
// user's raw message, so "matched" is not confused with "model used it".
func (s *Service) recordWorldbookInjection(decisions []worldDecision, beforeChars, afterChars int) {
	rows := make([]map[string]any, 0, len(decisions))
	injected := []string{}
	for _, d := range decisions {
		if d.Injected {
			injected = append(injected, d.ID)
		}
		rows = append(rows, map[string]any{
			"id": d.ID, "keywordMatched": d.KeywordMatched, "explicit": d.Explicit,
			"probability": d.Probability, "wouldInject": d.WouldInject,
			"injected": d.Injected, "skipReason": d.SkipReason,
		})
	}
	_ = s.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		st.Meta["worldbook.last"] = map[string]any{
			"at": nowUTC(), "injectedIds": injected, "decisions": rows,
			"beforeChars": beforeChars, "afterChars": afterChars,
		}
		return nil
	})
}

func (s *Service) ConsoleWorldContext(text string) string {
	before, after := s.ConsoleWorldLayers(worldScope{Current: text, Focus: text})
	joined := strings.TrimSpace(strings.TrimSpace(before) + "\n\n" + strings.TrimSpace(after))
	if joined == "" {
		return ""
	}
	return renderWorldbookReference(joined)
}

func (h *Handler) consoleCharacter() map[string]any {
	cfg := h.svc.Config()
	firstMessage := ""
	if cfg.Person.FirstMessage != nil {
		firstMessage = *cfg.Person.FirstMessage
	}
	card := map[string]any{"spec": "chara_card_v2", "spec_version": "2.0", "name": cfg.Person.Name, "description": cfg.Person.Bio, "personality": cfg.Person.Self, "scenario": cfg.Person.Style, "first_mes": firstMessage}
	return map[string]any{"id": "owner", "name": cfg.Person.Name, "description": cfg.Person.Bio, "persona": cfg.Person.Self, "scenario": cfg.Person.Style, "firstMes": firstMessage, "card": card, "createdAt": h.svc.Person().CreatedAt}
}
func (h *Handler) consoleContent(c echo.Context, path string) error {
	if path == "characters" || strings.HasPrefix(path, "characters/") {
		return h.characterHTTP(c, path, true)
	}

	if path == "world-entries" || strings.HasPrefix(path, "world-entries/") {
		return h.worldbookHTTP(c, path, true)
	}

	return consoleError(501)
}
func validWorld(e consoleWorldEntry) bool {
	return worldValidationError(e, 0) == nil
}

func worldValidationError(e consoleWorldEntry, maxEntry int) error {
	if e.Probability < 0 || e.Probability > 100 {
		return fmt.Errorf("概率必须在 0-100 之间")
	}
	if e.Position != "before" && e.Position != "after" {
		return fmt.Errorf("注入位置只能是 before/after")
	}
	switch e.Logic {
	case "AND_ANY", "AND_ALL", "NOT_ANY", "NOT_ALL":
	default:
		return fmt.Errorf("不支持的命中逻辑 %q", e.Logic)
	}
	if !e.Constant && len(e.Keys) == 0 && len(e.SecondKeys) == 0 {
		return fmt.Errorf("至少需要一个关键词，或设为常驻")
	}
	if maxEntry > 0 && len([]rune(e.Content)) > maxEntry {
		return fmt.Errorf("单条内容超过 %d 字", maxEntry)
	}
	for _, key := range append(append([]string{}, e.Keys...), e.SecondKeys...) {
		if strings.HasPrefix(key, "/") {
			if _, err := compileWorldKey(key); err != nil {
				return fmt.Errorf("关键词正则不合法 %q: %w", key, err)
			}
		}
	}
	return nil
}
