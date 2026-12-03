package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type recordingLLM struct {
	mu        sync.Mutex
	responses []llm.Response
	requests  []llm.Request
}

func (r *recordingLLM) Model() string { return "recording" }
func (r *recordingLLM) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, req)
	if len(r.responses) == 0 {
		return llm.Response{Content: `{}`}, nil
	}
	out := r.responses[0]
	r.responses = r.responses[1:]
	return out, nil
}

func allRequestText(req llm.Request) string {
	var b strings.Builder
	for _, m := range req.Messages {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}

func TestDreamQueriesWhispersOnDemandAndRecordsDerivation(t *testing.T) {
	s := newTestService(t)
	whisper, err := s.AppendWhisper("SECRET_WHISPER_42", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "m1", PeopleID: "alice", Channel: "web", ConversationID: "c1", Role: "user", Content: "今天聊到了雨"}); err != nil {
		t.Fatal(err)
	}
	tool := llm.ToolCall{ID: "t1", Type: "function"}
	tool.Function.Name = "whisper_search"
	tool.Function.Arguments = `{"query":"SECRET_WHISPER_42"}`
	body, _ := json.Marshal(map[string]any{"memories": []any{map[string]any{
		"domain": "thoughts", "kind": "reflection", "title": "雨声", "body": "我好像被雨声打动了",
		"importance": 2, "derived_from": []string{whisper.ID}, "assertion": "inference",
	}}, "threads": []any{map[string]any{"title": "等雨停", "summary": "还没停", "next_step": "再看一眼"}}, "reflections": []any{map[string]any{"title": "我最近有点软", "body": "说不清", "importance": 1}}})
	fake := &recordingLLM{responses: []llm.Response{{ToolCalls: []llm.ToolCall{tool}, Content: ""}, {Content: string(body)}}}
	s.SetLLM(fake)
	d, err := s.RunDream(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	requests := append([]llm.Request(nil), fake.requests...)
	fake.mu.Unlock()
	if len(requests) < 2 {
		t.Fatalf("dream did not issue a tool round: %d", len(requests))
	}
	if strings.Contains(allRequestText(requests[0]), "SECRET_WHISPER_42") {
		t.Fatal("whisper body was auto-injected into the Dream prompt")
	}
	if !strings.Contains(allRequestText(requests[1]), "SECRET_WHISPER_42") {
		t.Fatal("whisper tool result was not returned to the model")
	}
	var derived *store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if contains(m.DerivedFrom, whisper.ID) {
			copy := m
			derived = &copy
		}
	}
	if derived == nil {
		t.Fatal("no dream memory recorded its whisper source")
	}
	if derived.Visibility != "private" || derived.Importance > 2 || derived.Assertion != "agent_feeling" || derived.Confidence > 0.5 {
		t.Fatalf("whisper-derived memory not demoted: %+v", *derived)
	}
	refs, _ := d.Stats["whisper_refs"].([]string)
	if len(refs) != 1 || refs[0] != whisper.ID {
		t.Fatalf("dream report lost whisper refs: %+v", d.Stats)
	}
	if len(s.st.Snapshot().Threads) != 1 {
		t.Fatal("dream did not record the unfinished thread")
	}
	self, err := s.vault.ReadSelf()
	if err != nil || !strings.Contains(self, "## 最近的变化") {
		t.Fatalf("dream did not append a derived SELF note: %q %v", self, err)
	}
	if err := s.DeleteWhisper(whisper.ID, "owner_deleted"); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == derived.ID && m.Status != "invalidated" {
			t.Fatalf("deleting whisper did not invalidate derivation: %+v", m)
		}
	}
}

func TestDreamCheckpointSkipsUnchangedAndRetriesEditedSource(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "m1", PeopleID: "alice", Channel: "web", ConversationID: "c1", Role: "user", Content: "original fact", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	memoryJSON := `{"memories":[{"domain":"life","title":"一条事实","body":"original fact","importance":3}]}`
	editedJSON := `{"memories":[{"domain":"life","title":"一条事实","body":"edited fact","importance":3}]}`
	fake := &recordingLLM{responses: []llm.Response{{Content: memoryJSON}, {Content: editedJSON}}}
	s.SetLLM(fake)
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	first := len(fake.requests)
	fake.mu.Unlock()
	if first != 1 {
		t.Fatalf("unchanged source was sent again: %d", first)
	}
	// The archive's edit contract is "dependents must be re-derived": the
	// product's edit route calls invalidateMessages, which also rewinds the
	// incremental scan cursor so an old source is reachable again.
	if _, err := s.st.Archive().UpdateEvent(t.Context(), "m1", "edited fact"); err != nil {
		t.Fatal(err)
	}
	if err := s.invalidateMessages([]string{"m1"}, "message_revised"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	second := len(fake.requests)
	fake.mu.Unlock()
	if second != 2 {
		t.Fatalf("edited source was not retried: %d", second)
	}
	var old, fresh int
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "一条事实" && strings.Contains(m.Body, "original") {
			if m.Status != "invalidated" {
				t.Fatalf("old derivation not invalidated: %+v", m)
			}
			old++
		}
		if strings.Contains(m.Body, "edited") {
			fresh++
		}
	}
	if old != 1 || fresh != 1 {
		t.Fatalf("source revision did not produce a replacement: old=%d fresh=%d", old, fresh)
	}
}

func TestDreamNeverPromotesGroupContentToRelationshipMemory(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "g1", PeopleID: "group:1", ConversationID: "snowluma:group:1", ConversationType: "group", Channel: "snowluma", Role: "user", Content: "群里说的私事"}); err != nil {
		t.Fatal(err)
	}
	s.SetLLM(&recordingLLM{responses: []llm.Response{{Content: `{"memories":[{"domain":"life","title":"群聊片段","body":"群里的私事","importance":4,"visibility":"relationship"}]}`}}})
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "群聊片段" {
			if m.Visibility != "private" || m.VisibilityPeopleID != "" {
				t.Fatalf("group content became relationship memory: %+v", m)
			}
			return
		}
	}
	t.Fatal("group memory not created")
}

func TestDreamPublicKnowledgeCanUpdateSelf(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "m1", PeopleID: "owner", Channel: "web", ConversationID: "web:owner", ConversationType: "private", Role: "user", Content: "我们决定项目代号叫海鸥"}); err != nil {
		t.Fatal(err)
	}
	s.SetLLM(&recordingLLM{responses: []llm.Response{{Content: `{"memories":[{"domain":"knowledge","title":"项目代号海鸥","body":"项目代号定为海鸥。","importance":3,"visibility":"public","assertion":"user_statement","source_ids":["m1"]}]}`}}})
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	var pub *store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "项目代号海鸥" {
			copy := m
			pub = &copy
		}
	}
	if pub == nil || pub.Visibility != "public" {
		t.Fatalf("public knowledge not preserved: %+v", pub)
	}
	self, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(self, "项目代号海鸥") {
		t.Fatalf("SELF did not receive public knowledge: %q", self)
	}
}

func TestDreamDoesNotPublishAnotherContactsKnowledge(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "a1", PeopleID: "alice", Channel: "telegram", ConversationID: "private:alice", ConversationType: "private", Role: "user", Content: "Alice 说她公司在做保密项目"}); err != nil {
		t.Fatal(err)
	}
	s.SetLLM(&recordingLLM{responses: []llm.Response{{Content: `{"memories":[{"domain":"knowledge","title":"Alice 的保密项目","body":"Alice 公司的项目","importance":4,"visibility":"public","assertion":"other_statement"}]}`}}})
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "Alice 的保密项目" {
			if m.Visibility == "public" {
				t.Fatalf("other contact's knowledge became public: %+v", m)
			}
			return
		}
	}
	t.Fatal("dream memory missing")
}

func TestInvalidDreamCandidateDoesNotPoisonTheBatch(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "m1", PeopleID: "alice", Channel: "web", ConversationID: "c1", Role: "user", Content: "a valid event"}); err != nil {
		t.Fatal(err)
	}
	fake := &recordingLLM{responses: []llm.Response{{Content: `{"memories":[
		{"domain":"social","title":"bad domain","body":"ignored"},
		{"domain":"life","title":"good","body":"kept","importance":3}
	]}`}}}
	s.SetLLM(fake)
	d, err := s.RunDream(context.Background())
	if err != nil {
		t.Fatalf("one invalid candidate poisoned the batch: %v", err)
	}
	if d.Status != "ok" {
		t.Fatalf("dream status = %s", d.Status)
	}
	if d.Stats["failed_candidates"] != 1 {
		t.Fatalf("failed candidate not reported: %+v", d.Stats)
	}
	found := false
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "good" {
			found = true
		}
	}
	if !found {
		t.Fatal("valid candidate was not stored")
	}
	if sources, _ := s.st.Snapshot().Meta["dream_sources"].(map[string]any); len(sources) != 1 {
		t.Fatalf("checkpoint did not advance after valid candidate: %+v", sources)
	}
}

func TestDreamFailureDoesNotAdvanceCheckpoint(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "m1", PeopleID: "alice", Channel: "web", ConversationID: "c1", Role: "user", Content: "remember me"}); err != nil {
		t.Fatal(err)
	}
	s.llm = &fakeLLM{err: context.DeadlineExceeded}
	if _, err := s.RunDream(context.Background()); err == nil {
		t.Fatal("provider failure swallowed")
	}
	st := s.st.Snapshot()
	if sources, _ := st.Meta["dream_sources"].(map[string]any); len(sources) != 0 {
		t.Fatal("failed group advanced its source checkpoint")
	}
	if st.Dreams[len(st.Dreams)-1].Status != "failed" {
		t.Fatal("failure not recorded")
	}
}
