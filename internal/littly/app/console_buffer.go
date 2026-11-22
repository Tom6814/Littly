package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

type consoleBufferedMessage struct {
	ID   string    `json:"id"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}
type consoleChatBuffer struct {
	Pending    []consoleBufferedMessage `json:"pending"`
	Flushing   []consoleBufferedMessage `json:"flushing"`
	FlushingID string                   `json:"flushingId"`
	FireAt     time.Time                `json:"fireAt"`
	ExpiresAt  time.Time                `json:"expiresAt"`
	LastError  string                   `json:"lastError,omitempty"`
	Failed []consoleBufferedMessage `json:"failed,omitempty"`
}

const consoleBufferKey = "console.chat_buffers.v1"
const consoleBufferDelay = 15 * time.Second
const consoleBufferTTL = 5 * time.Minute
const consoleBufferMaxMessages = 10
const consoleBufferMaxRunes = 4000

var errConsoleBufferInvalid = errors.New("invalid chat buffer request")
var errConsoleBufferLimit = errors.New("chat buffer limit reached")

func consoleReadBuffers(st *store.State) map[string]consoleChatBuffer {
	out := map[string]consoleChatBuffer{}
	raw, ok := st.Meta[consoleBufferKey]
	if !ok {
		return out
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(encoded, &out)
	return out
}
func consoleWriteBuffers(st *store.State, buffers map[string]consoleChatBuffer) {
	if st.Meta == nil {
		st.Meta = map[string]any{}
	}
	st.Meta[consoleBufferKey] = buffers
}
func consoleBufferScope(convID string) string { return "owner|" + convID }

func (s *Service) EnqueueConsoleBuffer(ctx context.Context, convID, text string) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	convID = strings.TrimSpace(convID)
	text = strings.TrimSpace(text)
	if convID == "" || convID != "web:owner" {
		return nil, errConsoleBufferInvalid
	}
	if text == "" {
		return nil, errConsoleBufferInvalid
	}
	if len([]rune(text)) > consoleBufferMaxRunes {
		return nil, errConsoleBufferLimit
	}
	now := nowUTC()
	id := store.NewID("buffer")
	fireAt := now.Add(consoleBufferDelay)
	err := s.st.Mutate(func(st *store.State) error {
		buffers := consoleReadBuffers(st)
		key := consoleBufferScope(convID)
		b := buffers[key]
		if len(b.Pending) >= consoleBufferMaxMessages {
			return errConsoleBufferLimit
		}
		count := len([]rune(text))
		for _, m := range b.Pending {
			count += len([]rune(m.Text))
		}
		if count > consoleBufferMaxRunes {
			return errConsoleBufferLimit
		}
		if b.ExpiresAt.IsZero() {
			b.ExpiresAt = now.Add(consoleBufferTTL)
		} else if now.After(b.ExpiresAt) {
			b.Pending = nil
			b.ExpiresAt = now.Add(consoleBufferTTL)
		}
		b.Pending = append(b.Pending, consoleBufferedMessage{ID: id, Text: text, At: now})
		b.FireAt = fireAt
		b.LastError = ""
		buffers[key] = b
		consoleWriteBuffers(st, buffers)
		return nil
	})
	if err != nil {
		return nil, err
	}
	status := s.ConsoleBufferStatus(convID)
	status["messageId"] = id
	return status, nil
}
func (s *Service) ConsoleBufferStatus(convID string) map[string]any {
	st := s.st.Snapshot()
	buffers := consoleReadBuffers(&st)
	b := buffers[consoleBufferScope(convID)]
	messages := append(append([]consoleBufferedMessage{}, b.Flushing...), b.Pending...)
	fire := any(nil)
	if !b.FireAt.IsZero() {
		fire = b.FireAt.Format(time.RFC3339Nano)
	}
	return map[string]any{"buffered": len(messages) > 0, "count": len(messages), "fireAt": fire, "flushing": len(b.Flushing) > 0, "lastError": b.LastError}
}
func (s *Service) FlushConsoleBuffer(ctx context.Context, convID string, wait time.Duration) (map[string]any, error) {
	if convID != "web:owner" {
		return nil, fmt.Errorf("buffer scope unavailable")
	}
	deadline := time.Now().Add(wait)
	for {
		st := s.st.Snapshot()
		b := consoleReadBuffers(&st)[consoleBufferScope(convID)]
		if !b.FireAt.IsZero() && time.Now().Before(b.FireAt) {
			if wait == 0 || time.Now().After(deadline) {
				return map[string]any{"flushed": false, "messages": []any{}, "reply": ""}, nil
			}
			timer := time.NewTimer(min(250*time.Millisecond, time.Until(b.FireAt)))
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		break
	}
	claim := store.NewID("flush")
	var batch []consoleBufferedMessage
	err := s.st.Mutate(func(st *store.State) error {
		buffers := consoleReadBuffers(st)
		key := consoleBufferScope(convID)
		b := buffers[key]
		now := nowUTC()
		if !b.ExpiresAt.IsZero() && !b.ExpiresAt.After(now) {
			b.Pending = nil
			b.FireAt = time.Time{}
			b.LastError = "buffer_expired"
		}
		if len(b.Flushing) > 0 || len(b.Pending) == 0 || b.FireAt.After(now) {
			buffers[key] = b
			consoleWriteBuffers(st, buffers)
			return nil
		}
		batch = append([]consoleBufferedMessage{}, b.Pending...)
		b.Pending = nil
		b.Flushing = batch
		b.FlushingID = claim
		b.FireAt = time.Time{}
		buffers[key] = b
		consoleWriteBuffers(st, buffers)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(batch) == 0 {
		return map[string]any{"flushed": false, "messages": []any{}, "reply": ""}, nil
	}
	texts := make([]string, 0, len(batch))
	for _, m := range batch {
		texts = append(texts, m.Text)
	}
	// The batch is anchored to the moment its first message arrived, so a
	// buffered burst that sat for a minute is not read as if it had just
	// been typed.
	opts := chatOptionsFrom(store.MessageOriginHuman)
	if len(batch) > 0 && !batch[0].At.IsZero() {
		opts.ReceivedAt = batch[0].At.UTC()
	}
	result, runErr := s.HandleChatWithOptions(ctx, strings.Join(texts, "\n"), opts)
	persistErr := s.st.Mutate(func(st *store.State) error {
		buffers := consoleReadBuffers(st)
		key := consoleBufferScope(convID)
		b := buffers[key]
		if b.FlushingID != claim {
			return fmt.Errorf("buffer claim lost")
		}
		b.Flushing = nil
		b.FlushingID = ""
		if len(b.Pending) > 0 {
			b.ExpiresAt = nowUTC().Add(consoleBufferTTL)
		} else {
			b.ExpiresAt = time.Time{}
		}
		if runErr != nil {
			b.LastError = "flush_failed"
		}
		buffers[key] = b
		consoleWriteBuffers(st, buffers)
		return nil
	})
	if runErr != nil {
		return nil, runErr
	}
	if persistErr != nil {
		return nil, persistErr
	}
	st := s.st.Snapshot()
	rows := []map[string]any{}
	for _, m := range s.archiveMessages(store.ArchiveQuery{ConversationID: convID, Since: batch[0].At.Add(-time.Millisecond), Ascending: true}) {
		rows = append(rows, consoleMessageState(m, &st))
	}
	return map[string]any{"flushed": true, "messages": rows, "reply": result.Reply, "action": result.Action, "lastError": ""}, nil
}
func (s *Service) RunConsoleBuffers(ctx context.Context) error {
	status := s.ConsoleBufferStatus("web:owner")
	if status["buffered"] != true {
		return nil
	}
	fire, _ := status["fireAt"].(string)
	if fire != "" {
		at, err := time.Parse(time.RFC3339Nano, fire)
		if err != nil {
			return err
		}
		if at.After(time.Now()) {
			return nil
		}
	}
	_, err := s.FlushConsoleBuffer(ctx, "web:owner", 0)
	return err
}
