package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *stepClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// emptyDreamLLM answers anything with a valid, empty Dream extraction. The
// solo-activity planner then falls back to its deterministic note, so the
// simulation never depends on model wording.
type emptyDreamLLM struct{}

func (emptyDreamLLM) Model() string { return "sim" }
func (emptyDreamLLM) Chat(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{Content: `{"memories":[],"threads":[],"reflections":[]}`}, nil
}

func newServiceAt(t *testing.T, dir string) *Service {
	t.Helper()
	t.Setenv("LITTLY_ADMIN_TOKEN", "test-admin-token")
	t.Setenv("VOICE_TOKEN_SECRET", "test-voice-secret")
	t.Setenv("LITTLY_DATA_DIR", dir)
	t.Setenv("LITTLY_CONFIG", "")
	t.Setenv("LITTLY_API_KEY", "")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := New(log)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func markRunning(s *Service) {
	s.mu.Lock()
	s.running = true
	s.stop = make(chan struct{})
	s.mu.Unlock()
}

// Forty-eight hours with no inbound message: she should keep living, leave
// real artifacts, never fabricate a human message, and survive a restart with
// her records intact.
func TestFortyEightHoursWithoutInbound(t *testing.T) {
	dir := t.TempDir()
	s := newServiceAt(t, dir)
	s.SetLLM(emptyDreamLLM{})
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Workbench.AutoActivityMinutes = 180
		c.Memory.DreamHour = 3
		c.Memory.DreamPaused = false
	}); err != nil {
		t.Fatal(err)
	}
	markRunning(s)
	loc := s.LocalNow().Location()
	clock := &stepClock{t: time.Date(2026, 11, 28, 0, 0, 0, 0, loc)}
	s.SetClock(clock)
	local := clock.Now().In(loc)

	for i := 0; i < 48*2; i++ {
		local = local.Add(30 * time.Minute)
		clock.Set(local)
		s.tickLife(local)
		s.wg.Wait()
	}

	st := s.st.Snapshot()
	if len(st.Activities) < 3 {
		t.Fatalf("activities=%d after 48h with no inbound", len(st.Activities))
	}
	for _, a := range st.Activities {
		if a.Status != "done" {
			t.Fatalf("activity %s status=%q", a.Title, a.Status)
		}
	}
	if len(st.Artifacts) == 0 {
		t.Fatal("no artifacts despite completed activities")
	}
	for _, art := range st.Artifacts {
		if _, err := os.Stat(filepath.Join(s.Config().Workbench.Dir, art.Path)); err != nil {
			t.Fatalf("artifact %s missing on disk: %v", art.Path, err)
		}
	}
	// Silence must not become a fake conversation.
	msgs, err := s.st.Messages(context.Background(), store.ArchiveQuery{Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("invented %d messages while nobody spoke", len(msgs))
	}
	if len(st.Outbox) != 0 {
		t.Fatalf("unsolicited outbox entries: %+v", st.Outbox)
	}

	activities := len(st.Activities)
	artifacts := len(st.Artifacts)
	s.Stop()

	// Restart on the same data directory: the day is still there, and the next
	// tick continues rather than starting over.
	restarted := newServiceAt(t, dir)
	restarted.SetLLM(emptyDreamLLM{})
	markRunning(restarted)
	// Ten hours later is daytime, so the idle rule is what decides, not the hour.
	clock2 := &stepClock{t: local.Add(10 * time.Hour)}
	restarted.SetClock(clock2)
	restarted.tickLife(clock2.Now().In(loc))
	restarted.wg.Wait()
	st2 := restarted.st.Snapshot()
	if len(st2.Activities) < activities || len(st2.Artifacts) < artifacts {
		t.Fatalf("restart lost records: activities %d->%d artifacts %d->%d",
			activities, len(st2.Activities), artifacts, len(st2.Artifacts))
	}
	if len(st2.Activities) == activities {
		t.Fatal("a day later, nothing new happened")
	}
	restarted.Stop()
}
