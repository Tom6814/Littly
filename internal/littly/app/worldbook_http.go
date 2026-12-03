package app

import (
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
	"sort"
	"strings"
)

func (h *Handler) worldbookRoute(c echo.Context) error {
	path := "world-entries"
	if id := c.Param("id"); id != "" {
		path += "/" + id
	}
	return h.worldbookHTTP(c, path, false)
}

// One implementation for edits, preview and list reads. The old console route
// changes only the response envelope. Prompt injection uses the same persisted
// entries and the same matchWorldEntries matcher as the preview.
func (h *Handler) worldbookHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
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
		return respond(map[string]any{"entries": entries, "lastInjection": last, "limits": map[string]any{"maxEntries": 16, "maxChars": h.svc.Config().Memory.WorldbookMaxChars, "maxEntryChars": h.svc.Config().Memory.WorldbookMaxEntry}})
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
		return respond(map[string]any{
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
		return respond(map[string]any{"entry": entry})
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
		return respond(map[string]any{"entry": out})
	}
	return consoleError(405)
}
