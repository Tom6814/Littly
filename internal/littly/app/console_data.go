package app

import (
	"encoding/json"
	"strings"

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
	if path == "contacts" || strings.HasPrefix(path, "contacts/") {
		return h.contactsHTTP(c, path, true)
	}
	if path == "memory/entries" || path == "memory/search" || path == "memory/domains" || path == "memories" {
		return h.memoryRecordsHTTP(c, path, true)
	}
	if strings.HasPrefix(path, "memory/entries/") || strings.HasPrefix(path, "memories/") {
		return h.memoryMutationHTTP(c, path, true)
	}
	if path == "diaries" && method == "GET" {
		return consoleOK(c, map[string]any{"diaries": h.svc.diaries(0)})
	}
	if path == "diaries/write" && method == "POST" {
		if h.svc.LLM() == nil {
			return consoleError(503)
		}
		already, err := h.svc.writeDiary(c.Request().Context())
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"alreadyWritten": already})
	}
	if strings.HasPrefix(path, "diaries/") && method == "DELETE" {
		ok, err := h.svc.deleteDiary(strings.TrimPrefix(path, "diaries/"))
		if err != nil {
			return err
		}
		if !ok {
			return consoleError(404)
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	if path == "memories" || path == "memory/entries" || path == "memory/search" || path == "memory/domains" {
		return h.memoryRecordsHTTP(c, path, true)
	}
	if strings.HasPrefix(path, "memory/entries/") || strings.HasPrefix(path, "memories/") {
		return h.memoryMutationHTTP(c, path, true)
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
