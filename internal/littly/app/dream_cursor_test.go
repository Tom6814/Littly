package app

import (
	"context"
	"sync"
	"testing"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type oneMemoryDreamLLM struct {
	mu    sync.Mutex
	calls int
}

func (d *oneMemoryDreamLLM) Model() string { return "dream-cursor" }
func (d *oneMemoryDreamLLM) Chat(_ context.Context, _ llm.Request) (llm.Response, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return llm.Response{Content: `{"memories":[{"domain":"life","title":"一件小事","body":"她把这件事记了下来"}]}`}, nil
}

func appendDreamSource(t *testing.T, s *Service, id, conv string) {
	t.Helper()
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: id, PeopleID: "alice", Channel: "web", ConversationID: conv,
		Role: "user", Content: "source " + id,
	}); err != nil {
		t.Fatal(err)
	}
}

// A long archive must be scanned in pages. With a page size smaller than the
// number of sources, every source has to be consumed and the cursor must end
// at the last one — not after an arbitrary row cap.
func TestDreamScansEveryPageAndAdvancesCursor(t *testing.T) {
	s := newTestService(t)
	s.dreamPageSize = 2
	s.llm = &oneMemoryDreamLLM{}
	for _, conv := range []string{"c1", "c2", "c3", "c4", "c5"} {
		appendDreamSource(t, s, "m-"+conv, conv)
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	sources := dreamSourceMap(&st)
	if len(sources) != 5 {
		t.Fatalf("consumed %d of 5 sources across pages", len(sources))
	}
	msgs, err := s.st.Messages(t.Context(), store.ArchiveQuery{Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 {
		t.Fatal("no archived messages")
	}
	if got, want := dreamScanSeq(&st), msgs[len(msgs)-1].Seq; got != want {
		t.Fatalf("cursor=%d, want last seq %d", got, want)
	}
}

// A source appended after a completed pass is read on the next pass without
// re-consuming the earlier ones.
func TestDreamReadsOnlyAfterCursor(t *testing.T) {
	s := newTestService(t)
	s.dreamPageSize = 2
	first := &oneMemoryDreamLLM{}
	s.llm = first
	for _, conv := range []string{"c1", "c2", "c3"} {
		appendDreamSource(t, s, "m-"+conv, conv)
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	appendDreamSource(t, s, "m-late", "c-late")
	second := &oneMemoryDreamLLM{}
	s.llm = second
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	second.mu.Lock()
	calls := second.calls
	second.mu.Unlock()
	if calls != 1 {
		t.Fatalf("second pass issued %d requests, want 1 (only the new source)", calls)
	}
	if got := len(dreamSourceMap2(s)); got != 4 {
		t.Fatalf("consumed %d sources, want 4", got)
	}
}

// When the group budget defers work, the cursor stops before the first
// unprocessed source so a later pass can still reach it.
func TestDreamCursorPinsBeforeDeferredWork(t *testing.T) {
	s := newTestService(t)
	s.dreamPageSize = 1
	s.llm = &oneMemoryDreamLLM{}
	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.DreamMaxGroups = 2 }); err != nil {
		t.Fatal(err)
	}
	for _, conv := range []string{"c1", "c2", "c3", "c4", "c5"} {
		appendDreamSource(t, s, "m-"+conv, conv)
	}
	for _, want := range []int{2, 4, 5} {
		if _, err := s.RunDream(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := len(dreamSourceMap2(s)); got != want {
			t.Fatalf("after pass consumed %d sources, want %d", got, want)
		}
	}
}

func dreamSourceMap2(s *Service) map[string]any {
	st := s.st.Snapshot()
	out := map[string]any{}
	for k, v := range dreamSourceMap(&st) {
		out[k] = v
	}
	return out
}
