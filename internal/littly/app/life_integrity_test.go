package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

// A solo activity whose note cannot be written must not be reported as done.
// The failed record keeps the reason and releases the running claim so the next
// tick may try again; no memory is written from work that did not happen.
func TestSoloActivityWriteFailureIsNotDone(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&fakeLLM{responses: []llm.Response{{
		Content: `{"kind":"write","title":"整理笔记","note":"写了一点点"}`,
	}}})
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.MaxFileBytes = 1 }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunSoloActivity(context.Background()); err == nil {
		t.Fatal("write failure was swallowed")
	}
	st := s.st.Snapshot()
	if len(st.Activities) != 1 {
		t.Fatalf("activities=%d", len(st.Activities))
	}
	if st.Activities[0].Status != "failed" {
		t.Fatalf("status=%q, want failed", st.Activities[0].Status)
	}
	if st.Runtime.CurrentActivityID != "" {
		t.Fatal("failed activity still owns the runtime")
	}
	if len(st.Memories) != 0 {
		t.Fatalf("failed activity wrote %d memories", len(st.Memories))
	}
}

type twoCandidateDreamLLM struct{}

func (twoCandidateDreamLLM) Model() string { return "dream-two" }
func (twoCandidateDreamLLM) Chat(_ context.Context, _ llm.Request) (llm.Response, error) {
	return llm.Response{Content: `{"memories":[
		{"domain":"life","title":"第一件事","body":"她注意到窗外的雨停了"},
		{"domain":"life","title":"第二件事","body":"她把那段话重新写了一遍"}
	]}`}, nil
}

// Two facts extracted from the same source batch are two records. They may not
// share a request key: a replayed key returns the first receipt, so the second
// candidate would be counted as extracted while nothing was stored.
func TestDreamStoresEveryCandidateInOneBatch(t *testing.T) {
	s := newTestService(t)
	s.llm = twoCandidateDreamLLM{}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "source", PeopleID: "alice", Channel: "web", ConversationID: "one",
		Role: "user", Content: "今天聊了不少",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDream(context.Background()); err != nil {
		t.Fatal(err)
	}
	var dreamMemories []store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if strings.HasPrefix(m.Source, "dream:") {
			dreamMemories = append(dreamMemories, m)
		}
	}
	if len(dreamMemories) != 2 {
		t.Fatalf("stored %d dream memories, want 2", len(dreamMemories))
	}
}

// Dream and daytime activity are separate switches. Turning off "do things by
// herself" must not stop consolidation of what already happened, and pausing
// Dream must not silence the rest of her day.
func TestDreamAndActivityAreSeparatelyControlled(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&fakeLLM{})
	noon := time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local)
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Memory.DreamHour = 12
		c.Workbench.AutoActivityMinutes = 0
	}); err != nil {
		t.Fatal(err)
	}
	if dream, activity := s.dueLifeWork(noon); !dream || activity {
		t.Fatalf("dream=%v activity=%v, want dream only", dream, activity)
	}

	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.DreamPaused = true }); err != nil {
		t.Fatal(err)
	}
	if dream, activity := s.dueLifeWork(noon); dream || activity {
		t.Fatalf("dream=%v activity=%v, want neither", dream, activity)
	}

	if err := s.UpdateConfig(func(c *config.Config) {
		c.Memory.DreamPaused = true
		c.Workbench.AutoActivityMinutes = 180
	}); err != nil {
		t.Fatal(err)
	}
	if dream, activity := s.dueLifeWork(noon); dream || !activity {
		t.Fatalf("dream=%v activity=%v, want activity only", dream, activity)
	}

	t.Setenv("LITTLY_AUTO_DREAM", "0")
	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.DreamPaused = false }); err != nil {
		t.Fatal(err)
	}
	if dream, _ := s.dueLifeWork(noon); dream {
		t.Fatal("LITTLY_AUTO_DREAM=0 did not disable Dream")
	}
}
