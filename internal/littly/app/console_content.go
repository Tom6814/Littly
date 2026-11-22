package app

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/felinics/memoh/internal/littly/config"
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
	st := h.svc.st.Snapshot()
	d, _ := readConsole(&st)
	card := map[string]any{"spec": "chara_card_v2", "spec_version": "2.0", "name": cfg.Person.Name, "description": cfg.Person.Bio, "personality": cfg.Person.Self, "scenario": cfg.Person.Style, "first_mes": d.FirstMessage}
	return map[string]any{"id": "owner", "name": cfg.Person.Name, "description": cfg.Person.Bio, "persona": cfg.Person.Self, "scenario": cfg.Person.Style, "firstMes": d.FirstMessage, "card": card, "createdAt": h.svc.Person().CreatedAt}
}
func (h *Handler) consoleContent(c echo.Context, path string) error {
	method := c.Request().Method
	if path == "characters" && method == "GET" {
		return consoleOK(c, map[string]any{"characters": []any{h.consoleCharacter()}})
	}
	if path == "characters/owner" {
		if method == "GET" {
			return consoleOK(c, map[string]any{"character": h.consoleCharacter()})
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
		err := h.svc.UpdateConfig(func(cfg *config.Config) {
			if body.Name != nil {
				cfg.Person.Name = *body.Name
			}
			if v, ok := body.Card["description"].(string); ok {
				cfg.Person.Bio = v
			}
			if v, ok := body.Card["personality"].(string); ok {
				cfg.Person.Self = v
			}
			if v, ok := body.Card["scenario"].(string); ok {
				cfg.Person.Style = v
			}
		})
		if err != nil {
			return consoleInternal(err)
		}
		err = h.mutateConsole(func(d *consoleState, _ *store.State) error {
			if body.FirstMes != nil {
				d.FirstMessage = *body.FirstMes
			}
			if v, ok := body.Card["first_mes"].(string); ok {
				d.FirstMessage = v
			}
			return nil
		})
		if err != nil {
			return consoleInternal(err)
		}
		if err = h.svc.vault.WriteSelf(h.svc.Config().Person.Self); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"character": h.consoleCharacter()})
	}
	if strings.HasPrefix(path, "characters") {
		return consoleError(501)
	}
	if path == "world-entries" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		entries := append([]consoleWorldEntry(nil), d.WorldEntries...)
		if entries == nil {
			entries = []consoleWorldEntry{}
		}
		for i := range entries {
			for _, key := range append(append([]string{}, entries[i].Keys...), entries[i].SecondKeys...) {
				if _, invalid := consoleWorldKey(key, ""); invalid != "" {
					entries[i].InvalidKeys = append(entries[i].InvalidKeys, key+": "+invalid)
				}
			}
		}
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].Priority > entries[j].Priority })
		last := h.svc.st.Snapshot().Meta["worldbook.last"]
		return consoleOK(c, map[string]any{"entries": entries, "lastInjection": last, "limits": map[string]any{"maxEntries": 16, "maxChars": h.svc.Config().Memory.WorldbookMaxChars, "maxEntryChars": h.svc.Config().Memory.WorldbookMaxEntry}})
	}
	if path == "world-entries/test" && method == "POST" {
		var body struct {
			Text    string `json:"text"`
			Current string `json:"current"`
			Recent  string `json:"recent"`
			Focus   string `json:"focus"`
			Sample  *bool  `json:"sample"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		current := strings.TrimSpace(body.Current)
		if current == "" {
			current = strings.TrimSpace(body.Text)
		}
		focus := strings.TrimSpace(body.Focus)
		if focus == "" {
			focus = current
		}
		sample := true
		if body.Sample != nil {
			sample = *body.Sample
		}
		decisions, before, after := h.svc.matchWorldEntries(worldScope{Current: current, Recent: body.Recent, Focus: focus}, sample)
		matches := []map[string]any{}
		matchedIDs := []string{}
		injectedIDs := []string{}
		for _, d := range decisions {
			if d.KeywordMatched {
				matches = append(matches, map[string]any{"id": d.ID, "comment": d.Comment, "hitKeys": d.HitKeys, "invalidKeys": d.InvalidKeys})
				matchedIDs = append(matchedIDs, d.ID)
			}
			if d.Injected {
				injectedIDs = append(injectedIDs, d.ID)
			}
		}
		return consoleOK(c, map[string]any{
			"matches": matches, "matchedIds": matchedIDs, "decisions": decisions,
			"injectedIds": injectedIDs, "sampled": sample,
			"beforeChars": len([]rune(before)), "afterChars": len([]rune(after)),
		})
	}
	if path == "world-entries" && method == "POST" {
		entry := consoleWorldEntry{ID: store.NewID("world"), BotID: "owner", Keys: []string{}, SecondKeys: []string{}, Logic: "AND_ANY", Probability: 85, Priority: 100, Position: "after", Enabled: true}
		if err := consoleBody(c, &entry); err != nil {
			return err
		}
		entry.ID = store.NewID("world")
		entry.BotID = "owner"
		if err := worldValidationError(entry, h.svc.Config().Memory.WorldbookMaxEntry); err != nil {
			return echo.NewHTTPError(400, err.Error())
		}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			d.WorldEntries = append(d.WorldEntries, entry)
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"entry": entry})
	}
	if strings.HasPrefix(path, "world-entries/") {
		id := strings.TrimPrefix(path, "world-entries/")
		var patch map[string]any
		if method == "PATCH" {
			if err := consoleBody(c, &patch); err != nil {
				return err
			}
		} else if method != "DELETE" {
			return consoleError(405)
		}
		var out consoleWorldEntry
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			for i, e := range d.WorldEntries {
				if e.ID != id {
					continue
				}
				if method == "DELETE" {
					out = e
					d.WorldEntries = append(d.WorldEntries[:i], d.WorldEntries[i+1:]...)
					return nil
				}
				if err := mergeConsole(&e, patch); err != nil {
					return consoleError(400)
				}
				e.ID = id
				e.BotID = "owner"
				if err := worldValidationError(e, h.svc.Config().Memory.WorldbookMaxEntry); err != nil {
					return echo.NewHTTPError(400, err.Error())
				}
				d.WorldEntries[i] = e
				out = e
				return nil
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"entry": out})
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
