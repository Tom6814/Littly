package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleMemoryHistory struct {
	Memory    store.Memory `json:"memory"`
	DeletedAt time.Time    `json:"deletedAt"`
	Reason    string       `json:"reason"`
	Tags      []string     `json:"tags"`
}
type consoleMemoryMetadata struct {
	Tags []string `json:"tags"`
}

func consoleMemoryRecords(st *store.State) (map[string]consoleMemoryHistory, map[string]consoleMemoryMetadata, error) {
	history := map[string]consoleMemoryHistory{}
	metadata := map[string]consoleMemoryMetadata{}
	for key, out := range map[string]any{"console.memory_history": &history, "console.memory_metadata": &metadata} {
		if raw, ok := st.Meta[key]; ok {
			b, err := json.Marshal(raw)
			if err != nil {
				return nil, nil, err
			}
			if err = json.Unmarshal(b, out); err != nil {
				return nil, nil, err
			}
		}
	}
	return history, metadata, nil
}
func consoleMemoryView(m store.Memory, st *store.State, deleted *consoleMemoryHistory) map[string]any {
	out := consoleMemory(m)
	_, metadata, err := consoleMemoryRecords(st)
	if err == nil {
		if meta, ok := metadata[m.ID]; ok {
			out["tags"] = meta.Tags
		}
	}
	if deleted != nil {
		out["originalDomain"] = m.Domain
		out["domain"] = "history"
		out["valid"] = false
		out["deleted"] = true
		out["deletedAt"] = deleted.DeletedAt
		out["tombstone"] = true
		out["tombstoneReason"] = deleted.Reason
		out["tags"] = deleted.Tags
	}
	return out
}
func (h *Handler) consoleMemoryVersions(c echo.Context, id string) error {
	versions, err := h.svc.MemoryVersions(id)
	if err != nil {
		return consoleInternal(err)
	}
	return consoleOK(c, map[string]any{"versions": versions})
}

func (h *Handler) consoleMemoryMutation(c echo.Context, path string) error {
	rest := strings.TrimPrefix(strings.TrimPrefix(path, "memory/entries/"), "memories/")
	parts := strings.Split(rest, "/")
	id := parts[0]
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	history, metadata, err := consoleMemoryRecords(&st)
	if err != nil {
		return consoleInternal(err)
	}
	var current *store.Memory
	for _, m := range st.Memories {
		if m.ID == id && memoryVisible(m, "owner") {
			copy := m
			current = &copy
			break
		}
	}
	tomb, hasTomb := history[id]
	hasTomb = hasTomb && memoryVisible(tomb.Memory, "owner")
	if current == nil && !hasTomb {
		return consoleError(404)
	}
	if method == "GET" {
		if len(parts) > 1 && parts[1] != "explain" {
			return consoleError(404)
		}
		if current != nil {
			return consoleOK(c, map[string]any{"available": true, "entry": consoleMemoryView(*current, &st, nil), "memory": consoleMemoryView(*current, &st, nil)})
		}
		view := consoleMemoryView(tomb.Memory, &st, &tomb)
		return consoleOK(c, map[string]any{"available": true, "entry": view, "memory": view, "tombstone": map[string]any{"deleted": true, "reason": tomb.Reason, "deletedAt": tomb.DeletedAt}})
	}
	if len(parts) == 2 && parts[1] == "restore" && method == "POST" {
		if !hasTomb || current != nil {
			return consoleError(409)
		}
		restored := tomb.Memory
		restored.RecordTime = nowUTC()
		err = h.svc.persistMemory(restored, false, func(st *store.State) error {
			records, meta, err := consoleMemoryRecords(st)
			if err != nil {
				return err
			}
			existing, ok := records[id]
			if !ok || !reflect.DeepEqual(existing, tomb) {
				return consoleError(409)
			}
			for _, m := range st.Memories {
				if m.ID == id {
					return consoleError(409)
				}
			}
			st.Memories = append(st.Memories, restored)
			delete(records, id)
			meta[id] = consoleMemoryMetadata{Tags: tomb.Tags}
			st.Meta["console.memory_history"] = records
			st.Meta["console.memory_metadata"] = meta
			h.svc.st.AppendEvent(st, "memory_restore", "Memory restored", id, "owner", "")
			return nil
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "memory": consoleMemoryView(restored, &st, nil)})
	}
	if current == nil {
		return consoleError(409)
	}
	deleting := method == "DELETE" || (method == "POST" && len(parts) == 2 && parts[1] == "forget")
	var body struct {
		Title      *string    `json:"title"`
		Body       *string    `json:"body"`
		Content    *string    `json:"content"`
		Tags       *[]string  `json:"tags"`
		Importance *int       `json:"importance"`
		EventTime  *time.Time `json:"eventTime"`
		Invalid    bool       `json:"invalid"`
		Valid      *bool      `json:"valid"`
		ValidUntil *time.Time `json:"validUntil"`
		Reason     string     `json:"reason"`
	}
	if method == "PUT" || method == "PATCH" {
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		deleting = body.Invalid || (body.Valid != nil && !*body.Valid)
	} else if !deleting {
		return consoleError(405)
	}
	original := *current
	updated := original
	tags := metadata[id].Tags
	if body.Title != nil {
		updated.Title = *body.Title
	}
	if body.Body != nil {
		updated.Body = *body.Body
	}
	if body.Content != nil {
		updated.Body = *body.Content
	}
	if body.Importance != nil {
		if *body.Importance < 1 || *body.Importance > 5 {
			return consoleError(400)
		}
		updated.Importance = *body.Importance
	}
	if body.EventTime != nil {
		updated.EventTime = *body.EventTime
	}
	if body.Tags != nil {
		tags = *body.Tags
	}
	if !deleting && strings.TrimSpace(updated.Body) == "" {
		return consoleError(400)
	}
	updated.RecordTime = nowUTC()
	updated.UpdatedAt = nowUTC()
	if updated.Version <= 0 {
		updated.Version = original.Version
	}
	updated.Version++
	if deleting {
		updated = original
	}
	err = h.svc.persistMemory(updated, deleting, func(st *store.State) error {
		records, meta, err := consoleMemoryRecords(st)
		if err != nil {
			return err
		}
		for i, m := range st.Memories {
			if m.ID != id {
				continue
			}
			if !reflect.DeepEqual(m, original) {
				return consoleError(409)
			}
			if deleting {
				reason := strings.TrimSpace(body.Reason)
				if reason == "" {
					reason = "Manually invalidated"
				}
				records[id] = consoleMemoryHistory{Memory: original, DeletedAt: nowUTC(), Reason: reason, Tags: tags}
				st.Memories = append(st.Memories[:i], st.Memories[i+1:]...)
				h.svc.st.AppendEvent(st, "memory_invalidate", "Memory invalidated", id, "owner", "")
			} else {
				st.Memories[i] = updated
				meta[id] = consoleMemoryMetadata{Tags: tags}
				h.svc.st.AppendEvent(st, "memory_edit", "Memory edited", id, "owner", "")
			}
			if st.Meta == nil {
				st.Meta = map[string]any{}
			}
			st.Meta["console.memory_history"] = records
			st.Meta["console.memory_metadata"] = meta
			return nil
		}
		return consoleError(404)
	})
	if err != nil {
		return consoleInternal(err)
	}
	fresh := h.svc.st.Snapshot()
	records, _, err := consoleMemoryRecords(&fresh)
	if err != nil {
		return consoleInternal(err)
	}
	if deleting {
		record := records[id]
		return consoleOK(c, map[string]any{"ok": true, "entry": consoleMemoryView(original, &fresh, &record)})
	}
	return consoleOK(c, map[string]any{"ok": true, "entry": consoleMemoryView(updated, &fresh, nil)})
}
