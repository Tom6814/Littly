package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleGrowthVersion struct {
	Version   int            `json:"version"`
	Traits    map[string]int `json:"traits"`
	CreatedAt time.Time      `json:"createdAt"`
	Summary   string         `json:"summary"`
}
type consoleGrowthChange struct {
	Name        string   `json:"name"`
	From        int      `json:"from"`
	To          int      `json:"to"`
	Reason      string   `json:"reason"`
	EvidenceIDs []string `json:"evidenceIds"`
}
type consoleGrowthProposal struct {
	ID           string                `json:"id"`
	Status       string                `json:"status"`
	Summary      string                `json:"summary"`
	Changes      []consoleGrowthChange `json:"changesParsed"`
	BasedVersion int                   `json:"basedVersion"`
	CreatedAt    time.Time             `json:"createdAt"`
	ExpiresAt    time.Time             `json:"expiresAt"`
	DecidedAt    *time.Time            `json:"decidedAt,omitempty"`
	Report       string                `json:"report"`
}
type consoleGrowth struct {
	Versions   []consoleGrowthVersion  `json:"versions"`
	Proposals  []consoleGrowthProposal `json:"proposals"`
	Exclusions []string                `json:"exclusions"`
}

func (h *Handler) consoleGrowthRoute(c echo.Context, path string) error {
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	g := d.Growth
	cfg := h.svc.Config()
	if path == "growth" && method == "GET" {
		dims := []map[string]any{}
		for name, value := range cfg.Person.Traits {
			dims = append(dims, map[string]any{"name": name, "level": value, "max": 100})
		}
		pending := []consoleGrowthProposal{}
		for _, p := range g.Proposals {
			if p.Status == "pending" {
				pending = append(pending, p)
			}
		}
		versions := g.Versions
		if versions == nil {
			versions = []consoleGrowthVersion{}
		}
		version := 0
		if len(versions) > 0 {
			version = versions[len(versions)-1].Version
		}
		return consoleOK(c, map[string]any{"profile": map[string]any{"version": version, "dimensions": dims, "summary": "Current personality traits"}, "dimensions": dims, "versions": versions, "proposals": pending, "history": g.Proposals, "reviewWindowOpen": func() bool {
			next, _ := d.Settings["growth.nextReviewAt"].(string)
			t, _ := time.Parse(time.RFC3339Nano, next)
			return t.IsZero() || nowUTC().After(t)
		}(), "nextReviewAt": d.Settings["growth.nextReviewAt"], "window": map[string]any{"lastAt": d.Settings["growth.lastReviewAt"], "nextAt": d.Settings["growth.nextReviewAt"]}, "valueExclusions": g.Exclusions})
	}
	if path == "growth/value-exclusions" && method == "PUT" {
		var body struct {
			Exclusions      []string `json:"exclusions"`
			ValueExclusions []string `json:"valueExclusions"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.Exclusions == nil {
			body.Exclusions = body.ValueExclusions
		}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Growth.Exclusions = body.Exclusions; return nil }); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"botId": "owner", "valueExclusions": body.Exclusions})
	}
	if path == "growth" && method == "POST" {
		var body struct {
			Action  string `json:"action"`
			Version int    `json:"version"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.Action == "rollback" {
			var target *consoleGrowthVersion
			for _, v := range g.Versions {
				if v.Version == body.Version {
					x := v
					target = &x
				}
			}
			if target == nil {
				return consoleError(404)
			}
			if err := h.svc.UpdateConfig(func(c *config.Config) { c.Person.Traits = target.Traits }); err != nil {
				return consoleInternal(err)
			}
			if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
				d.Growth.Versions = append(d.Growth.Versions, consoleGrowthVersion{Version: len(d.Growth.Versions) + 1, Traits: target.Traits, CreatedAt: nowUTC(), Summary: "Rollback"})
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true})
		}
		if body.Action == "seed" {
			if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
				if len(d.Growth.Versions) == 0 {
					d.Growth.Versions = append(d.Growth.Versions, consoleGrowthVersion{Version: 1, Traits: cfg.Person.Traits, CreatedAt: nowUTC(), Summary: "Initial traits"})
				}
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true})
		}
		if body.Action != "evaluate" && body.Action != "repropose" {
			return consoleError(400)
		}
		p, err := h.evaluateConsoleGrowth(c.Request().Context(), body.Action)
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"outcome": "proposed", "proposal": p})
	}
	if strings.HasPrefix(path, "growth/proposals/") && method == "POST" {
		id := strings.TrimPrefix(path, "growth/proposals/")
		var body struct {
			Decision string                `json:"decision"`
			Changes  []consoleGrowthChange `json:"changes"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		var p *consoleGrowthProposal
		for _, row := range g.Proposals {
			if row.ID == id {
				x := row
				p = &x
			}
		}
		if p == nil {
			return consoleError(404)
		}
		if p.Status != "pending" || nowUTC().After(p.ExpiresAt) {
			return consoleError(409)
		}
		switch body.Decision {
		case "reject", "cancel":
		case "approve", "approve_edited":
			if body.Decision == "approve_edited" {
				p.Changes = body.Changes
			}
			if !validGrowthChanges(p.Changes, cfg.Person.Traits, g.Exclusions, st.Memories) {
				return consoleError(422)
			}
			if len(g.Versions) > 0 && p.BasedVersion != g.Versions[len(g.Versions)-1].Version {
				return consoleError(409)
			}
			traits := map[string]int{}
			for k, v := range cfg.Person.Traits {
				traits[k] = v
			}
			for _, change := range p.Changes {
				if traits[change.Name] != change.From {
					return consoleError(409)
				}
				traits[change.Name] = change.To
			}
			if err := h.svc.UpdateConfig(func(cfg *config.Config) { cfg.Person.Traits = traits }); err != nil {
				return consoleInternal(err)
			}
			cfg = h.svc.Config()
		default:
			return consoleError(400)
		}
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			for i := range d.Growth.Proposals {
				if d.Growth.Proposals[i].ID == id {
					at := nowUTC()
					status := map[string]string{"approve": "approved", "approve_edited": "approved", "reject": "rejected", "cancel": "cancelled"}[body.Decision]
					p.Status = status
					p.DecidedAt = &at
					d.Growth.Proposals[i] = *p
					if status == "approved" {
						d.Growth.Versions = append(d.Growth.Versions, consoleGrowthVersion{Version: len(d.Growth.Versions) + 1, Traits: cfg.Person.Traits, CreatedAt: at, Summary: p.Summary})
					}
					return nil
				}
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	return consoleError(501)
}
func validGrowthChanges(changes []consoleGrowthChange, traits map[string]int, exclusions []string, memories []store.Memory) bool {
	total := 0
	seen := map[string]bool{}
	for _, change := range changes {
		if seen[change.Name] {
			return false
		}
		seen[change.Name] = true
		delta := change.To - change.From
		if delta < 0 {
			delta = -delta
		}
		total += delta
		if total > 6 {
			return false
		}
		evidence := map[string]bool{}
		for _, id := range change.EvidenceIDs {
			evidence[id] = true
		}
		current, ok := traits[change.Name]
		if !ok || current != change.From || change.To < 0 || change.To > 100 || delta > 1 || len(evidence) < 2 {
			return false
		}
		for _, exclude := range exclusions {
			if strings.EqualFold(strings.TrimSpace(exclude), change.Name) {
				return false
			}
		}
		for _, id := range change.EvidenceIDs {
			found := false
			for _, m := range memories {
				if m.ID == id {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func (h *Handler) evaluateConsoleGrowth(ctx context.Context, action string) (consoleGrowthProposal, error) {
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleGrowthProposal{}, err
	}
	g := d.Growth
	cfg := h.svc.Config()
	if h.svc.LLM() == nil {
		return consoleGrowthProposal{}, consoleError(503)
	}
	evidence := []map[string]any{}
	for i := len(st.Memories) - 1; i >= 0 && len(evidence) < 30; i-- {
		m := st.Memories[i]
		if !memoryVisible(m, "owner") {
			continue
		}
		evidence = append(evidence, map[string]any{"id": m.ID, "title": m.Title, "body": m.Body})
	}
	promptBytes, err := json.Marshal(map[string]any{"traits": cfg.Person.Traits, "exclusions": g.Exclusions, "memories": evidence})
	if err != nil {
		return consoleGrowthProposal{}, consoleInternal(err)
	}
	prompt := string(promptBytes)
	client, err := h.svc.consoleGrowthClient()
	if err != nil {
		return consoleGrowthProposal{}, consoleInternal(err)
	}
	if client == nil {
		return consoleGrowthProposal{}, consoleError(503)
	}
	result, err := client.Chat(ctx, llm.Request{Messages: []llm.Message{{Role: llm.RoleSystem, Content: `Review personality growth using only supplied memories. Never change excluded values. Return JSON {"summary":"...","changes":[{"name":"existing trait name","from":0,"to":0,"reason":"...","evidenceIds":["existing memory id"]}]}. Keep changes within 0..100, at most 1 point per dimension, total absolute movement at most 6, at least 2 distinct existing memory evidence IDs per change. If evidence is insufficient return changes: [].`}, {Role: llm.RoleUser, Content: prompt}}, MaxTokens: 1600, Temperature: 0.2})
	if err != nil {
		return consoleGrowthProposal{}, consoleInternal(err)
	}
	var proposal struct {
		Summary string                `json:"summary"`
		Changes []consoleGrowthChange `json:"changes"`
	}
	if err := llm.ParseJSONInto(result.Content, &proposal); err != nil {
		return consoleGrowthProposal{}, consoleInternal(err)
	}
	if !validGrowthChanges(proposal.Changes, cfg.Person.Traits, g.Exclusions, st.Memories) {
		return consoleGrowthProposal{}, consoleError(422)
	}
	p := consoleGrowthProposal{ID: store.NewID("growth"), Status: "pending", Summary: proposal.Summary, Changes: proposal.Changes, BasedVersion: len(g.Versions), CreatedAt: nowUTC(), ExpiresAt: nowUTC().Add(7 * 24 * time.Hour), Report: proposal.Summary}
	err = h.mutateConsole(func(d *consoleState, _ *store.State) error {
		if len(d.Growth.Versions) == 0 {
			d.Growth.Versions = append(d.Growth.Versions, consoleGrowthVersion{Version: 1, Traits: cfg.Person.Traits, CreatedAt: nowUTC(), Summary: "Initial traits"})
		}
		p.BasedVersion = d.Growth.Versions[len(d.Growth.Versions)-1].Version
		if action == "repropose" {
			for i := range d.Growth.Proposals {
				if d.Growth.Proposals[i].Status == "pending" {
					d.Growth.Proposals[i].Status = "cancelled"
				}
			}
		}
		d.Growth.Proposals = append(d.Growth.Proposals, p)
		return nil
	})
	if err != nil {
		return consoleGrowthProposal{}, consoleInternal(err)
	}
	return p, nil
}
