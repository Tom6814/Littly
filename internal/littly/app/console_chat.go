package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func consoleMessage(m store.Message) map[string]any {
	return map[string]any{"id": m.ID, "role": m.Role, "sender": m.PeopleID, "botId": "owner", "createdAt": m.At.Format(time.RFC3339Nano), "text": m.Content, "pieces": []map[string]any{{"type": "text", "text": m.Content}}, "channel": m.Channel}
}

func consoleRenderableMessage(m store.Message) bool {
	return (m.Role == "user" || m.Role == "assistant") && !isScheduledControlText(m.Content)
}
func consoleScope(c echo.Context, m store.Message) bool {
	if strings.HasPrefix(m.ConversationID, "call:") {
		return false
	}
	sender := c.QueryParam("sender")
	return sender == "" || m.PeopleID == sender
}
func consoleLimit(c echo.Context, fallback int) int {
	n, err := strconv.Atoi(c.QueryParam("limit"))
	if err != nil {
		return fallback
	}
	if n < 1 {
		return 1
	}
	if n > 2000 {
		return 2000
	}
	return n
}
func (h *Handler) consoleMessages(c echo.Context) error {
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	before := c.QueryParam("before")
	beforeID := c.QueryParam("beforeId")
	var cutoff time.Time
	if before != "" {
		cutoff, err = time.Parse(time.RFC3339Nano, before)
		if err != nil {
			return consoleError(400)
		}
	}
	limit := consoleLimit(c, 200)
	// The archive answers newest first; the console shows oldest first.
	msgs := h.svc.archiveMessages(store.ArchiveQuery{
		Until:     cutoff,
		Limit:     limit*4 + 64,
		Ascending: false,
	})
	list := []store.Message{}
	for _, m := range msgs {
		if d.DeletedMessages[m.ID] || !consoleScope(c, m) || !consoleRenderableMessage(m) {
			continue
		}
		if !cutoff.IsZero() && (m.At.After(cutoff) || (m.At.Equal(cutoff) && (beforeID == "" || m.ID >= beforeID))) {
			continue
		}
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].At.Equal(list[j].At) {
			return list[i].ID < list[j].ID
		}
		return list[i].At.Before(list[j].At)
	})
	more := len(list) > limit
	if more {
		list = list[len(list)-limit:]
	}
	out := []map[string]any{}
	for _, m := range list {
		out = append(out, consoleMessageState(m, &st))
	}
	return consoleOK(c, map[string]any{"messages": out, "hasMore": more})
}
func (h *Handler) consoleChat(c echo.Context, path string) error {
	method := c.Request().Method
	if path == "messages" && method == "GET" {
		return h.consoleMessages(c)
	}
	if strings.HasPrefix(path, "messages/") {
		parts := strings.Split(path, "/")
		id := parts[1]
		deleting := len(parts) == 2 && method == "DELETE"
		restoring := len(parts) == 3 && parts[2] == "restore" && method == "POST"
		if !deleting && !restoring {
			return consoleError(405)
		}
		// The archive is the authority for the message. A message that is not
		// there cannot be deleted again.
		ev, ok, err := h.svc.st.Archive().Event(c.Request().Context(), id)
		if err != nil {
			return consoleInternal(err)
		}
		if !ok {
			return consoleError(404)
		}
		out := ev.AsMessage()
		if err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			d.DeletedMessages[id] = deleting
			return nil
		}); err != nil {
			return err
		}
		reason := "message_deleted"
		if restoring {
			reason = "message_restored"
		}
		if err := h.svc.invalidateMessages([]string{id}, reason); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"message": consoleMessage(out)})
	}
	if path == "conversations" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		rows := map[string]map[string]any{}
		for _, p := range h.svc.st.Snapshot().People {
			latest := h.svc.archiveMessages(store.ArchiveQuery{ActorID: p.ID, Limit: 1})
			if len(latest) == 0 {
				continue
			}
			m := latest[0]
			if !consoleRenderableMessage(m) {
				for _, candidate := range h.svc.archiveMessages(store.ArchiveQuery{ActorID: p.ID, Limit: 200}) {
					if consoleRenderableMessage(candidate) && !d.DeletedMessages[candidate.ID] {
						m = candidate
						break
					}
				}
				if !consoleRenderableMessage(m) {
					continue
				}
			}
			if d.DeletedMessages[m.ID] || !consoleScope(c, m) {
				continue
			}
			count := 0
			for _, n := range h.svc.archiveMessages(store.ArchiveQuery{ActorID: p.ID}) {
				if !d.DeletedMessages[n.ID] && consoleRenderableMessage(n) {
					count++
				}
			}
			rows[m.PeopleID] = map[string]any{"id": m.ConversationID, "sender": m.PeopleID, "botId": "owner", "channel": m.Channel, "lastMessage": consoleMessageState(m, &st), "lastAt": m.At.Format(time.RFC3339Nano), "isOwner": m.PeopleID == "owner", "lastMessageAt": m.At.Format(time.RFC3339Nano), "lastActiveAt": m.At.Format(time.RFC3339Nano), "messageCount": count}
		}
		out := []map[string]any{}
		for _, row := range rows {
			out = append(out, row)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["lastMessageAt"].(string) > out[j]["lastMessageAt"].(string) })
		return consoleOK(c, map[string]any{"conversations": out})
	}
	if path == "chat/buffer" && method == "GET" {
		sender := c.QueryParam("sender")
		if sender != "" && sender != "owner" {
			return consoleError(403)
		}
		return consoleOK(c, h.svc.ConsoleBufferStatus("web:owner"))
	}
	if path == "chat/buffer" && method == "POST" {
		var body struct {
			BotID   string `json:"botId"`
			Sender  string `json:"sender"`
			Text    string `json:"text"`
			Content string `json:"content"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.BotID != "" && body.BotID != "owner" {
			return consoleError(404)
		}
		if body.Sender != "" && body.Sender != "owner" {
			return consoleError(403)
		}
		if body.Text == "" {
			body.Text = body.Content
		}
		out, err := h.svc.EnqueueConsoleBuffer(c.Request().Context(), "web:owner", body.Text)
		if err != nil {
			if errors.Is(err, errConsoleBufferInvalid) {
				return consoleError(400)
			}
			if errors.Is(err, errConsoleBufferLimit) {
				return consoleError(413)
			}
			return consoleInternal(err)
		}
		return consoleOK(c, out)
	}
	if path == "chat/buffer/flush" && method == "POST" {
		var body struct {
			BotID  string `json:"botId"`
			Sender string `json:"sender"`
			WaitMs int    `json:"waitMs"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.BotID != "" && body.BotID != "owner" {
			return consoleError(404)
		}
		if body.Sender != "" && body.Sender != "owner" {
			return consoleError(403)
		}
		if body.WaitMs < 0 {
			body.WaitMs = 0
		}
		if body.WaitMs == 0 {
			body.WaitMs = 90000
		}
		if body.WaitMs > 120000 {
			body.WaitMs = 120000
		}
		out, err := h.svc.FlushConsoleBuffer(c.Request().Context(), "web:owner", time.Duration(body.WaitMs)*time.Millisecond)
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, out)
	}
	if method != "POST" {
		return consoleError(405)
	}
	if path != "chat" && path != "chat/edit" && path != "chat/regenerate" {
		return consoleError(501)
	}
	var body struct {
		BotID     string `json:"botId"`
		Sender    string `json:"sender"`
		Text      string `json:"text"`
		Content   string `json:"content"`
		MessageID string `json:"messageId"`
		// ClientTimezone is the browser's own IANA zone. It only affects how
		// the human timeline is rendered.
		ClientTimezone string `json:"clientTimezone,omitempty"`
	}
	if err := consoleBody(c, &body); err != nil {
		return err
	}
	if body.BotID != "" && body.BotID != "owner" {
		return consoleError(404)
	}
	// Management may read contact conversations; sending through the web remains
	// scoped to the authenticated owner rather than impersonating a contact.
	if body.Sender != "" && body.Sender != "owner" {
		return consoleError(403)
	}
	if body.Text == "" {
		body.Text = body.Content
	}
	if h.svc.LLM() == nil {
		return consoleError(503)
	}
	since := time.Now().UTC()
	if path != "chat" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		var target *store.Message
		for _, m := range h.svc.archiveMessages(store.ArchiveQuery{ConversationID: "web:owner", ActorID: "owner", Limit: 400}) {
			if d.DeletedMessages[m.ID] {
				continue
			}
			if (path == "chat/regenerate" && m.Role == "user") || (path == "chat/edit" && m.ID == body.MessageID && m.Role == "user") {
				candidate := m
				target = &candidate
				break
			}
		}
		if target == nil {
			return consoleError(404)
		}
		if path == "chat/regenerate" {
			body.Text = target.Content
		}
		if strings.TrimSpace(body.Text) == "" {
			return consoleError(400)
		}
		// Hide the replaced turn, preserving restore semantics and unrelated senders.
		var replaced []string
		for _, m := range h.svc.archiveMessages(store.ArchiveQuery{ConversationID: target.ConversationID, Limit: 2000}) {
			if m.At.Before(target.At) {
				continue
			}
			replaced = append(replaced, m.ID)
		}
		if len(replaced) > 0 {
			err = h.mutateConsole(func(d *consoleState, st *store.State) error {
				for _, id := range replaced {
					d.DeletedMessages[id] = true
				}
				return nil
			})
			if err != nil {
				return consoleInternal(err)
			}
		}
		if err := h.svc.invalidateMessages(replaced, "message_edited"); err != nil {
			return consoleInternal(err)
		}
	}
	if strings.TrimSpace(body.Text) == "" {
		return consoleError(400)
	}
	opts := chatOptionsFrom(store.MessageOriginHuman)
	opts.ClientZone = strings.TrimSpace(body.ClientTimezone)
	result, err := h.svc.HandleChatWithOptions(c.Request().Context(), body.Text, opts)
	if err != nil {
		return consoleInternal(err)
	}
	st := h.svc.st.Snapshot()
	out := []map[string]any{}
	for _, m := range h.svc.archiveMessages(store.ArchiveQuery{ActorID: "owner", Since: since, Ascending: true}) {
		out = append(out, consoleMessageState(m, &st))
	}
	return consoleOK(c, map[string]any{"messages": out, "reply": result.Reply, "toolCalls": []any{}, "thinkingLength": 0, "silent": !result.Replied})
}
func (h *Handler) consoleStream(c echo.Context) error {
	if c.Request().Method != http.MethodGet {
		return consoleError(405)
	}
	res := c.Response()
	res.Header().Set("Content-Type", "text/event-stream")
	res.Header().Set("Cache-Control", "no-cache")
	res.Header().Set("X-Accel-Buffering", "no")
	res.WriteHeader(200)
	flusher, ok := res.Writer.(http.Flusher)
	if !ok {
		return nil
	}
	// The archive sequence is the durable cursor. A reconnecting client sends
	// Last-Event-ID (or ?after=) and receives exactly the messages written since,
	// instead of relying on a growing in-memory window that silently drops
	// anything beyond its last two hundred rows.
	cursor := int64(0)
	if raw := strings.TrimSpace(c.Request().Header.Get("Last-Event-ID")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			cursor = n
		}
	}
	if raw := strings.TrimSpace(c.QueryParam("after")); raw != "" && cursor == 0 {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			cursor = n
		}
	}
	send := func(msgs []store.Message, st *store.State, deleted map[string]bool) bool {
		for _, m := range msgs {
			if deleted[m.ID] || !consoleScope(c, m) || !consoleRenderableMessage(m) {
				continue
			}
			b, err := json.Marshal(consoleMessageState(m, st))
			if err != nil {
				return false
			}
			if _, err = fmt.Fprintf(res, "id: %d\nevent: message\ndata: %s\n\n", m.Seq, b); err != nil {
				return false
			}
		}
		return true
	}
	if cursor > 0 {
		st := h.svc.st.Snapshot()
		d, _ := readConsole(&st)
		msgs, next := h.consoleEventsAfter(cursor, 500)
		if !send(msgs, &st, d.DeletedMessages) {
			return nil
		}
		cursor = next
	}
	if _, err := fmt.Fprint(res, ": connected\n\n"); err != nil {
		return nil
	}
	flusher.Flush()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-c.Request().Context().Done():
			return nil
		case <-tick.C:
			st := h.svc.st.Snapshot()
			d, err := readConsole(&st)
			if err != nil {
				return nil
			}
			msgs, next := h.consoleEventsAfter(cursor, 500)
			if !send(msgs, &st, d.DeletedMessages) {
				return nil
			}
			cursor = next
			if _, err := fmt.Fprint(res, ": heartbeat\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		}
	}
}

// consoleEventsAfter reads one page of source events after an archive cursor and
// returns the cursor to use next. The cursor advances over filtered rows too, so
// a deleted or out-of-scope message is not re-read on every tick.
func (h *Handler) consoleEventsAfter(cursor int64, limit int) ([]store.Message, int64) {
	msgs := h.svc.archiveMessages(store.ArchiveQuery{Ascending: true, AfterSeq: cursor, Limit: limit})
	next := cursor
	for _, m := range msgs {
		if m.Seq > next {
			next = m.Seq
		}
	}
	return msgs, next
}
