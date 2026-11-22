package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type summaryRecorder struct {
	requests []llm.Request
	err      error
	content  string
}

func (f *summaryRecorder) Model() string { return "summary-test" }
func (f *summaryRecorder) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	f.requests = append(f.requests, req)
	if f.err != nil {
		return llm.Response{}, f.err
	}
	return llm.Response{Content: f.content}, nil
}
func seedHistory(t *testing.T, s *Service, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: fmt.Sprintf("source-%03d", i), PeopleID: "alice", ConversationID: "private", Channel: "web", Role: "user", Content: fmt.Sprintf("MESSAGE-%03d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []store.Message{
		{ID: "bob", PeopleID: "bob", ConversationID: "private", Role: "user", Content: "BOB_SECRET"},
		{ID: "group", PeopleID: "alice", ConversationID: "group", Role: "user", Content: "GROUP_SECRET"},
	} {
		if _, err := s.st.AppendMessage(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistorySummaryRollsForwardWithSourcesAndScope(t *testing.T) {
	s := newTestService(t)
	seedHistory(t, s, 40)
	fake := &summaryRecorder{content: `{"summary":"Alice prefers tea. An earlier request is pending."}`}
	s.llm = fake
	history, err := s.prepareHistory(context.Background(), "alice", "private", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests %d", len(fake.requests))
	}
	input := fake.requests[0].Messages[1].Content
	if strings.Contains(input, "BOB_SECRET") || strings.Contains(input, "GROUP_SECRET") || strings.Contains(input, "MESSAGE-039") {
		t.Fatalf("included unrelated/recent messages: %s", input)
	}
	if !strings.Contains(input, "MESSAGE-000") || !strings.Contains(input, "MESSAGE-007") {
		t.Fatal("older segment missing")
	}
	if len(history) != 33 || !strings.Contains(history[0].Content, "Alice prefers tea") || !strings.HasSuffix(history[32].Content, "MESSAGE-039") {
		t.Fatalf("unexpected history: %+v", history)
	}
	// Every history entry carries its absolute time, so an old turn can never
	// read as if it had just been said.
	if !strings.Contains(history[32].Content, "[") {
		t.Fatalf("history entry lost its time label: %+v", history[32])
	}
	st := s.st.Snapshot()
	summary := historySummaryValue(st.Meta[historySummaryKey("alice", "private")])
	if len(summary.Sources) != 8 || summary.Watermark != "source-007" {
		t.Fatalf("missing cursor: %+v", summary)
	}
	if _, err := s.prepareHistory(context.Background(), "alice", "private", ""); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatal("summarized same sources twice")
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "next", PeopleID: "alice", ConversationID: "private", Role: "assistant", Content: "new reply"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.prepareHistory(context.Background(), "alice", "private", ""); err != nil {
		t.Fatal(err)
	}
	input = fake.requests[1].Messages[1].Content
	if strings.Contains(input, "MESSAGE-000") || !strings.Contains(input, "MESSAGE-008") || !strings.Contains(input, "Alice prefers tea") {
		t.Fatalf("not incremental: %s", input)
	}
}

func TestHistorySummaryFailurePreservesOriginalFallback(t *testing.T) {
	for _, kind := range []string{"provider", "invalid", "empty", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			s := newTestService(t)
			seedHistory(t, s, 40)
			fake := &summaryRecorder{content: "not json"}
			switch kind {
			case "provider":
				fake.err = errors.New("offline")
			case "empty":
				fake.content = `{"summary":""}`
			case "oversized":
				raw, _ := json.Marshal(map[string]string{"summary": strings.Repeat("x", 4001)})
				fake.content = string(raw)
			}
			s.llm = fake
			got, err := s.prepareHistory(context.Background(), "alice", "private", "")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 32 || !strings.HasSuffix(got[0].Content, "MESSAGE-008") || !strings.HasSuffix(got[31].Content, "MESSAGE-039") {
				t.Fatalf("fallback changed: %+v", got)
			}
			if s.st.Snapshot().Meta[historySummaryKey("alice", "private")] != nil {
				t.Fatal("failure advanced cursor")
			}
		})
	}
}

func TestHistorySummarySurvivesStoreReload(t *testing.T) {
	s := newTestService(t)
	seedHistory(t, s, 40)
	fake := &summaryRecorder{content: `{"summary":"persisted context"}`}
	s.llm = fake
	if _, err := s.prepareHistory(context.Background(), "alice", "private", ""); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(s.st.Dir())
	if err != nil {
		t.Fatal(err)
	}
	s.st = reopened
	got, err := s.prepareHistory(context.Background(), "alice", "private", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || !strings.Contains(got[0].Content, "persisted context") {
		t.Fatal("durable summary was not reused")
	}
}

func TestHistorySummaryEditedSourceInvalidatesOldSummary(t *testing.T) {
	s := newTestService(t)
	seedHistory(t, s, 40)
	fake := &summaryRecorder{content: `{"summary":"STALE_FACT"}`}
	s.llm = fake
	if _, err := s.prepareHistory(context.Background(), "alice", "private", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Archive().UpdateEvent(t.Context(), "source-000", "corrected"); err != nil {
		t.Fatal(err)
	}
	fake.err = errors.New("offline")
	got, err := s.prepareHistory(context.Background(), "alice", "private", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range got {
		if strings.Contains(m.Content, "STALE_FACT") {
			t.Fatal("invalidated summary was reused")
		}
	}
}

func TestHistorySummaryPersistenceFailurePropagates(t *testing.T) {
	s := newTestService(t)
	seedHistory(t, s, 40)
	s.llm = &summaryRecorder{content: `{"summary":"factual"}`}
	raw, err := json.Marshal(s.st.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	// The state blob becomes unwritable, but the source archive survives: a
	// failed commit must not look like an empty conversation.
	s.st, err = store.OpenWithArchive(t.TempDir(), func() ([]byte, error) { return raw, nil }, func([]byte) error { return errors.New("offline") }, s.st.Archive())
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.prepareHistory(context.Background(), "alice", "private", "")
	if err == nil || len(got) != 32 {
		t.Fatalf("commit failure hidden: %v", err)
	}
	if s.st.Snapshot().Meta[historySummaryKey("alice", "private")] != nil {
		t.Fatal("failed cursor published")
	}
}

func TestHistorySummaryCharacterBudget(t *testing.T) {
	s := newTestService(t)
	seedHistory(t, s, 40)
	s.llm = &summaryRecorder{content: `{"summary":"earlier facts"}`}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "huge", PeopleID: "alice", ConversationID: "private", Role: "user", Content: strings.Repeat("长", 50000)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.prepareHistory(context.Background(), "alice", "private", "")
	if err != nil {
		t.Fatal(err)
	}
	size := 0
	for _, m := range got {
		size += len([]rune(m.Content))
	}
	if size > historyBudget {
		t.Fatalf("history size=%d", size)
	}
}

func TestGroupHistoryIsScopedByConversationNotAuthor(t *testing.T) {
	s := newTestService(t)
	for i := 0; i < 40; i++ {
		author := "alice"
		if i%2 == 0 {
			author = "bob"
		}
		m := store.Message{ID: fmt.Sprintf("g-%03d", i), PeopleID: author, ConversationID: "group:9", ConversationType: "group", Channel: "telegram", Role: "user", Content: fmt.Sprintf("GROUP-%03d from %s", i, author)}
		if _, err := s.st.AppendMessage(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	fake := &summaryRecorder{content: `{"summary":"group facts"}`}
	s.llm = fake
	if _, err := s.prepareHistory(context.Background(), "alice", "group:9", ""); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests = %d", len(fake.requests))
	}
	input := fake.requests[0].Messages[1].Content
	if !strings.Contains(input, "GROUP-000 from bob") || !strings.Contains(input, "GROUP-001 from alice") {
		t.Fatalf("group history lost an author: %s", input)
	}
	if _, err := s.prepareHistory(context.Background(), "bob", "group:9", ""); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatal("group history summarized twice by author")
	}
	if s.st.Snapshot().Meta[historySummaryKey("group", "group:9")] == nil {
		t.Fatal("group summary was not scoped to the conversation")
	}
}
