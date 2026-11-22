package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLegacyStateUpgradesWithoutLosingHistory
// An existing installation keeps its conversation. The old state blob carried
// the messages inline; on open they move into the archive once, and the blob
// stops carrying them.
func TestLegacyStateUpgradesWithoutLosingHistory(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)
	legacy := map[string]any{
		"schema": SchemaVersion,
		"person": map[string]any{"id": "owner", "name": "主人"},
		"messages": []map[string]any{
			{"id": "old-1", "people_id": "alice", "conversation_id": "web:owner", "channel": "web",
				"role": "user", "content": "很早以前说的话", "at": at.Format(time.RFC3339Nano),
				"direction": "inbound", "origin": "human", "time_precision": "exact"},
			{"id": "old-2", "people_id": "alice", "conversation_id": "web:owner", "channel": "web",
				"role": "assistant", "content": "很早以前的回答", "at": at.Add(time.Minute).Format(time.RFC3339Nano),
				"direction": "outbound", "origin": "human", "time_precision": "exact"},
		},
		"meta": map[string]any{},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := st.Messages(context.Background(), ArchiveQuery{ConversationID: "web:owner", Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("legacy history lost: %d messages", len(msgs))
	}
	if msgs[0].Content != "很早以前说的话" || msgs[0].Role != "user" {
		t.Fatalf("first legacy message wrong: %+v", msgs[0])
	}
	if msgs[1].Content != "很早以前的回答" || msgs[1].Role != "assistant" {
		t.Fatalf("second legacy message wrong: %+v", msgs[1])
	}
	// The occurrence time survives, so "then" is still distinguishable from
	// "now" after the upgrade.
	if !msgs[0].At.Equal(at) {
		t.Fatalf("occurrence time changed: %v", msgs[0].At)
	}

	// Reopening must not import the same history twice.
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := st2.Messages(context.Background(), ArchiveQuery{ConversationID: "web:owner"})
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 2 {
		t.Fatalf("reopen duplicated the legacy history: %d", len(again))
	}
}

// TestLegacyImportPreservesSourceVersion
// An imported message must hash the same way a message written directly does,
// so a summary or Dream checkpoint built before the upgrade stays valid.
func TestLegacyImportPreservesSourceVersion(t *testing.T) {
	at := time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)
	m := Message{
		ID: "match-1", PeopleID: "alice", ConversationID: "web:owner", Channel: "web",
		Role: "user", Content: "同一句话", At: at,
		Origin: MessageOriginHuman, TimePrecision: PrecisionExact,
	}
	ev := eventFromMessage(m)
	if ev.SourceVersion != MessageSourceVersion(m) {
		t.Fatalf("legacy import hashes differently:\n event %q\n message %q", ev.SourceVersion, MessageSourceVersion(m))
	}
	if ev.PeerID != m.PeopleID {
		t.Fatalf("legacy import lost the conversation peer: %q", ev.PeerID)
	}
	if got := ev.AsMessage(); got.Content != m.Content || !got.At.Equal(m.At) || got.Origin != m.Origin {
		t.Fatalf("legacy round trip changed the message: %+v", got)
	}
}
