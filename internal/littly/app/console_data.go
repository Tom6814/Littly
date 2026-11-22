package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func mergeConsole(out any, patch map[string]any) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func consoleContact(p store.Person) map[string]any {
	return map[string]any{"id": p.ID, "rowId": p.ID, "botId": "owner", "name": p.DisplayName, "brief": p.Brief, "profile": map[string]any{"notes": p.Notes, "relationship": p.Relationship, "tier": p.Tier, "closeness": p.Closeness}, "isOwner": p.Relationship == "owner", "blocked": p.Tier == TierBlocked, "channel": p.Channel, "externalId": p.ExternalID, "createdAt": p.CreatedAt, "lastActiveAt": p.LastInteractionAt, "lastHumanActiveAt": p.LastHumanInteractionAt, "lastHumanChannel": p.LastHumanChannel, "timezone": p.Timezone, "timezoneExplicit": p.TimezoneExplicit}
}
func consoleMemory(m store.Memory) map[string]any {
	label := m.EventTime.Format("2006-01-02")
	if !memoryEventTimeKnown(m) {
		label = "时间未知"
	}
	row := map[string]any{"id": m.ID, "entryId": m.ID, "domain": m.Domain, "category": m.Domain, "title": m.Title, "body": m.Body, "content": m.Body, "sender": m.VisibilityPeopleID, "createdAt": m.RecordTime, "eventTime": m.EventTime, "recordTime": m.RecordTime, "importance": m.Importance, "visibility": m.Visibility, "kind": m.Kind, "tags": []any{}, "related": []any{}, "valid": true, "timeLabel": label, "timePrecision": m.TimePrecision, "eventTimeKnown": memoryEventTimeKnown(m), "provenance": m.Source}
	if m.TargetTime != nil && !m.TargetTime.IsZero() {
		row["targetTime"] = m.TargetTime.Format("2006-01-02")
	}
	return row
}
func (h *Handler) consoleData(c echo.Context, path string) error {
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	if path == "contacts" && method == "GET" {
		out := []any{}
		for _, p := range st.People {
			out = append(out, consoleContact(p))
		}
		return consoleOK(c, map[string]any{"contacts": out})
	}
	if strings.HasPrefix(path, "contacts/") {
		id := strings.TrimPrefix(path, "contacts/")
		p, ok := h.svc.st.GetPerson(id)
		if !ok {
			return consoleError(404)
		}
		if method == "GET" {
			return consoleOK(c, map[string]any{"contact": consoleContact(p)})
		}
		if method != "PATCH" {
			return consoleError(501)
		}
		var body struct {
			Name    *string         `json:"name"`
			Brief   *string         `json:"brief"`
			Profile json.RawMessage `json:"profile"`
			Blocked *bool           `json:"blocked"`
			IsOwner *bool           `json:"isOwner"`
			// Timezone is the contact's own IANA zone. It is only ever set
			// explicitly: a channel without a browser time zone needs this,
			// and nothing infers a location from an IP or a language.
			Timezone *string `json:"timezone"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.IsOwner != nil && *body.IsOwner != (p.Relationship == "owner") {
			return consoleError(501)
		}
		if body.Name != nil {
			p.DisplayName = *body.Name
		}
		if body.Brief != nil {
			p.Brief = *body.Brief
		}
		if len(body.Profile) > 0 {
			p.Notes = string(body.Profile)
		}
		if body.Timezone != nil {
			updated, err := h.svc.SetPersonTimezone(p.ID, *body.Timezone)
			if err != nil {
				return consoleError(400)
			}
			p = updated
		}
		if body.Blocked != nil {
			if p.Relationship == "owner" && *body.Blocked {
				return consoleError(400)
			}
			if *body.Blocked {
				p.Tier = TierBlocked
			} else if p.Tier == TierBlocked {
				p.Tier = TierAcquaintance
			}
		}
		p.UpdatedAt = nowUTC()
		if err := h.svc.st.Mutate(func(st *store.State) error {
			for i := range st.People {
				if st.People[i].ID == p.ID {
					st.People[i] = p
					if st.Person != nil && st.Person.ID == p.ID {
						*st.Person = p
					}
					return nil
				}
			}
			return consoleError(404)
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"contact": consoleContact(p)})
	}
	if path == "diaries" && method == "GET" {
		out := []any{}
		for i := len(st.Diaries) - 1; i >= 0; i-- {
			x := st.Diaries[i]
			out = append(out, map[string]any{"id": x.ID, "botId": "owner", "date": x.Day, "content": x.Content, "mood": x.Mood, "createdAt": x.At})
		}
		return consoleOK(c, map[string]any{"diaries": out})
	}
	if path == "diaries/write" && method == "POST" {
		if h.svc.LLM() == nil {
			return consoleError(503)
		}
		day := h.svc.LocalNow().Format("2006-01-02")
		for _, d := range st.Diaries {
			if d.Day == day {
				return consoleOK(c, map[string]any{"alreadyWritten": true})
			}
		}
		if _, err := h.svc.RunDream(c.Request().Context()); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"alreadyWritten": false})
	}
	if strings.HasPrefix(path, "diaries/") && method == "DELETE" {
		id := strings.TrimPrefix(path, "diaries/")
		err := h.svc.st.Mutate(func(st *store.State) error {
			for i, d := range st.Diaries {
				if d.ID == id {
					st.Diaries = append(st.Diaries[:i], st.Diaries[i+1:]...)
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
	if path == "memories" && method == "POST" {
		var body struct {
			Title      string `json:"title"`
			Content    string `json:"content"`
			Body       string `json:"body"`
			Domain     string `json:"domain"`
			Category   string `json:"category"`
			Sender     string `json:"sender"`
			Importance int    `json:"importance"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.Content == "" {
			body.Content = body.Body
		}
		if strings.TrimSpace(body.Content) == "" {
			return consoleError(400)
		}
		if body.Title == "" {
			body.Title = truncate(body.Content, 30)
		}
		if body.Domain == "" {
			body.Domain = body.Category
		}
		if body.Domain == "" {
			body.Domain = "life"
		}
		if body.Importance == 0 {
			body.Importance = 3
		}
		if body.Importance < 1 || body.Importance > 5 {
			return consoleError(400)
		}
		if body.Sender == "" {
			body.Sender = "owner"
		}
		if body.Sender != "owner" {
			return consoleError(403)
		}
		if body.Sender != "" {
			if _, ok := h.svc.st.GetPerson(body.Sender); !ok {
				return consoleError(404)
			}
		}
		receipt, err := h.svc.SubmitMemory(c.Request().Context(), MemoryCommand{
			Intent: IntentImport, Title: body.Title, Body: body.Content,
			Domain: body.Domain, Kind: "episodic", Assertion: "user_statement",
			Importance: body.Importance, Visibility: "relationship", VisibilityPeopleID: body.Sender,
			PeopleIDs: []string{body.Sender}, EventTime: nowUTC(), EventTimeKnown: true,
			TimePrecision: store.PrecisionMinute,
			RequestKey:    "console:create:" + body.Sender + ":" + body.Title + ":" + body.Content,
			Origin:        "console",
		})
		if err != nil {
			return consoleInternal(err)
		}
		for _, m := range h.svc.st.Snapshot().Memories {
			if m.ID == receipt.MemoryID {
				return consoleOK(c, map[string]any{"memory": consoleMemory(m), "receipt": receipt})
			}
		}
		return consoleOK(c, map[string]any{"memory": nil, "receipt": receipt})
	}
	if (path == "memories" || path == "memory/entries" || path == "memory/search" || path == "memory/domains") && method == "GET" {
		out := []any{}
		domains := map[string]int{}
		query := strings.ToLower(c.QueryParam("q"))
		sender := c.QueryParam("sender")
		domain := c.QueryParam("domain")
		history, _, historyErr := consoleMemoryRecords(&st)
		if historyErr != nil {
			return consoleInternal(historyErr)
		}
		for _, m := range st.Memories {
			if domain == "history" {
				continue
			}
			if !memoryVisible(m, "owner") {
				continue
			}
			if sender != "" && m.VisibilityPeopleID != sender && !consoleIncludes(m.PeopleIDs, sender) {
				continue
			}
			if domain != "" && domain != m.Domain {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(m.Title+" "+m.Body), query) {
				continue
			}
			domains[m.Domain]++
			out = append(out, consoleMemoryView(m, &st, nil))
		}
		if domain == "history" || c.QueryParam("includeDeleted") == "true" || path == "memory/domains" {
			for _, record := range history {
				m := record.Memory
				if !memoryVisible(m, "owner") {
					continue
				}
				if sender != "" && m.VisibilityPeopleID != sender && !consoleIncludes(m.PeopleIDs, sender) {
					continue
				}
				if query != "" && !strings.Contains(strings.ToLower(m.Title+" "+m.Body), query) {
					continue
				}
				domains["history"]++
				if domain == "history" || c.QueryParam("includeDeleted") == "true" {
					copy := record
					out = append(out, consoleMemoryView(m, &st, &copy))
				}
			}
		}
		total := len(out)
		offset := 0
		if v := c.QueryParam("offset"); v != "" {
			if _, err := time.ParseDuration(v + "ns"); err == nil {
				for _, ch := range v {
					if ch >= '0' && ch <= '9' {
						offset = offset*10 + int(ch-'0')
					}
				}
			}
		}
		if offset > len(out) {
			offset = len(out)
		}
		limit := consoleLimit(c, 200)
		end := offset + limit
		if end > len(out) {
			end = len(out)
		}
		out = out[offset:end]
		switch path {
		case "memories":
			return consoleOK(c, map[string]any{"memories": out})
		case "memory/search":
			return consoleOK(c, map[string]any{"available": true, "results": out})
		case "memory/domains":
			ds := []any{}
			for d, count := range domains {
				ds = append(ds, map[string]any{"domain": d, "label": d, "count": count})
			}
			return consoleOK(c, map[string]any{"available": true, "domains": ds})
		default:
			return consoleOK(c, map[string]any{"available": true, "entries": out, "total": total})
		}
	}
	if strings.HasPrefix(path, "memory/entries/") || strings.HasPrefix(path, "memories/") {
		rest := strings.TrimPrefix(strings.TrimPrefix(path, "memory/entries/"), "memories/")
		parts := strings.Split(rest, "/")
		id := parts[0]
		var target *store.Memory
		for _, m := range st.Memories {
			if m.ID == id && memoryVisible(m, "owner") {
				copy := m
				target = &copy
				break
			}
		}
		if target == nil {
			return consoleError(404)
		}
		if method == "GET" && len(parts) == 1 {
			return consoleOK(c, map[string]any{"available": true, "entry": consoleMemory(*target)})
		}
		if method == "DELETE" || (method == "POST" && len(parts) == 2 && parts[1] == "forget") {
			if err := h.svc.MemoryDelete(WithMemoryViewer(c.Request().Context(), "owner"), id); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true})
		}
		if method == "PUT" || method == "PATCH" {
			var body struct {
				Title   *string `json:"title"`
				Body    *string `json:"body"`
				Content *string `json:"content"`
			}
			if err := consoleBody(c, &body); err != nil {
				return err
			}
			if body.Title != nil {
				target.Title = *body.Title
			}
			if body.Body != nil {
				target.Body = *body.Body
			}
			if body.Content != nil {
				target.Body = *body.Content
			}
			if strings.TrimSpace(target.Body) == "" {
				return consoleError(400)
			}
			if _, err := h.svc.MemoryUpdate(WithMemoryViewer(c.Request().Context(), "owner"), id, target.Title, target.Body); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true, "entry": consoleMemory(*target)})
		}
	}
	return consoleError(501)
}
func consoleIncludes(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
