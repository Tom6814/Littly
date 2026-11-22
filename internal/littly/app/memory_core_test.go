package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestMemoryBridgeScopeAndDeletionRecovery(t *testing.T) {
	s := newTestService(t)
	ctx := WithMemoryViewer(context.Background(), "alice")
	m, err := s.addMemory(store.Memory{Title: "secret", Body: "alice secret", PeopleIDs: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Visibility != "relationship" || m.VisibilityPeopleID != "alice" {
		t.Fatalf("scope missing: %+v", m)
	}
	for _, viewer := range []string{"", "bob"} {
		hits, err := s.MemoryList(WithMemoryViewer(context.Background(), viewer), 10)
		if err != nil || len(hits) != 0 {
			t.Fatalf("scope leaked to %q: %+v %v", viewer, hits, err)
		}
	}
	if _, err := s.MemoryUpdate(WithMemoryViewer(context.Background(), "bob"), m.ID, "leak", ""); err == nil {
		t.Fatal("cross-person update allowed")
	}
	if _, err := s.MemoryUpdate(ctx, m.ID, "updated", "new body"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error { st.Memories = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	if got := s.st.Snapshot().Memories; len(got) != 1 || got[0].Title != "updated" || got[0].Body != "new body" {
		t.Fatalf("recovery failed: %+v", got)
	}
	if err := s.MemoryDelete(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.VaultPath); !os.IsNotExist(err) {
		t.Fatalf("deleted Markdown remains: %v", err)
	}
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.st.Snapshot().Memories) != 0 {
		t.Fatal("deleted memory resurrected")
	}
}

func TestVaultRejectsTraversalAndSymlinks(t *testing.T) {
	v, err := NewVault(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../outside.md", "/absolute.md"} {
		if _, err := v.write(p, "secret"); err == nil {
			t.Fatalf("unsafe path accepted: %s", p)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(v.Dir(), "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.write("escape/secret.md", "secret"); err == nil {
		t.Fatal("symlink write escaped")
	}
}

func TestMemoryConcurrentUpdatesRemainConsistent(t *testing.T) {
	s := newTestService(t)
	ctx := WithMemoryViewer(context.Background(), "alice")
	m, err := s.addMemory(store.Memory{Title: "initial", Body: "body", PeopleIDs: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, _ = s.MemoryUpdate(ctx, m.ID, fmt.Sprintf("version-%d", i), "") }(i)
	}
	wg.Wait()
	expected := s.st.Snapshot().Memories[0].Title
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	if got := s.st.Snapshot().Memories[0].Title; got != expected {
		t.Fatalf("file/index diverged: %s != %s", got, expected)
	}
}

func TestMemoryDeleteFailureRestoresOriginal(t *testing.T) {
	s := newTestService(t)
	m, err := s.addMemory(store.Memory{Title: "keep", Body: "original", PeopleIDs: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := s.st.Snapshot()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	broken, err := store.OpenWithHooks(t.TempDir(), func() ([]byte, error) { return raw, nil }, func([]byte) error { return errors.New("offline") })
	if err != nil {
		t.Fatal(err)
	}
	s.st = broken
	if err := s.MemoryDelete(WithMemoryViewer(context.Background(), "alice"), m.ID); err == nil {
		t.Fatal("delete swallowed commit failure")
	}
	if _, err := os.Stat(m.VaultPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.VaultPath + ".deleted"); !os.IsNotExist(err) {
		t.Fatalf("failed delete left tombstone: %v", err)
	}
	if len(s.st.Snapshot().Memories) != 1 {
		t.Fatal("failed delete changed state")
	}
}

func TestMemoryFileRollsBackOnStoreFailure(t *testing.T) {
	s := newTestService(t)
	broken, err := store.OpenWithHooks(t.TempDir(), nil, func([]byte) error { return errors.New("offline") })
	if err != nil {
		t.Fatal(err)
	}
	s.st = broken
	if _, err := s.addMemory(store.Memory{ID: "failed", Domain: "life", Title: "secret", Visibility: "private"}); err == nil {
		t.Fatal("failed write succeeded")
	}
	path, err := s.vault.safePath("domains/life/failed.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("orphan remains: %v", err)
	}
}

type dreamRecorder struct{ requests []llm.Request }

func (f *dreamRecorder) Model() string { return "dream-test" }
func (f *dreamRecorder) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	f.requests = append(f.requests, req)
	return llm.Response{Content: `{"memories":[{"domain":"life","title":"derived","body":"secret","visibility":"public"}]}`}, nil
}
func TestDreamFailureDoesNotAdvanceCursor(t *testing.T) {
	s := newTestService(t)
	s.llm = &fakeLLM{err: errors.New("provider down")}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "source", PeopleID: "alice", Channel: "web", ConversationID: "one", Role: "user", Content: "remember me"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDream(context.Background()); err == nil {
		t.Fatal("provider failure swallowed")
	}
	snapshot := s.st.Snapshot()
	if snapshot.Dreams[len(snapshot.Dreams)-1].Status != "failed" {
		t.Fatal("failed dream marked successful")
	}
	if snapshot.Meta["dream_processed"] != nil {
		t.Fatal("failed source consumed")
	}
	recorder := &dreamRecorder{}
	s.llm = recorder
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(recorder.requests) != 1 {
		t.Fatal("failed source was not retried")
	}
}

func TestDreamKeepsConversationProvenanceAndDoesNotRepeat(t *testing.T) {
	s := newTestService(t)
	fake := &dreamRecorder{}
	s.llm = fake
	for _, m := range []store.Message{
		{ID: "a", PeopleID: "alice", Channel: "web", ConversationID: "a-private", Role: "user", Content: "ALICE_ONLY"},
		{ID: "b", PeopleID: "bob", Channel: "other", ConversationID: "b-private", Role: "user", Content: "BOB_ONLY"},
	} {
		if _, err := s.st.AppendMessage(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("got %d requests", len(fake.requests))
	}
	for _, req := range fake.requests {
		body := req.Messages[1].Content
		if strings.Contains(body, "ALICE_ONLY") && strings.Contains(body, "BOB_ONLY") {
			t.Fatal("mixed transcripts")
		}
		if !strings.Contains(body, "conversation=") {
			t.Fatal("provenance absent")
		}
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.Visibility != "relationship" || m.VisibilityPeopleID == "" || !strings.HasPrefix(m.Source, "dream:") {
			t.Fatalf("lost provenance: %+v", m)
		}
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 2 {
		t.Fatal("processed source sent again")
	}
	if got := s.recentMemoryTitles(10); got != "" {
		t.Fatalf("autonomous activity consumed relationship titles: %s", got)
	}
}
