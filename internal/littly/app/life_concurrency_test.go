package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
)

type barrierSoloLLM struct {
	entered chan struct{}
	release chan struct{}
}

func (f *barrierSoloLLM) Model() string { return "barrier" }
func (f *barrierSoloLLM) Chat(ctx context.Context, _ llm.Request) (llm.Response, error) {
	f.entered <- struct{}{}
	select {
	case <-f.release:
		return llm.Response{Content: `{"title":"concurrent note","kind":"write","note":"public activity"}`}, nil
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	}
}
func TestSoloActivityConcurrentClaim(t *testing.T) {
	s := newTestService(t)
	client := &barrierSoloLLM{entered: make(chan struct{}, 2), release: make(chan struct{})}
	s.SetLLM(client)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.RunSoloActivity(context.Background()) }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-client.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("activities did not reach planning")
		}
	}
	close(client.release)
	wg.Wait()
	// Once the first activity completes, another caller may legitimately start a
	// new activity. At no point may two activities claim running ownership.
	st := s.st.Snapshot()
	running := 0
	for _, a := range st.Activities {
		if a.Status == "running" {
			running++
		}
	}
	if running > 1 {
		t.Fatal("multiple activities own runtime")
	}
}
func TestSoloCancellationDoesNotPublishFallback(t *testing.T) {
	s := newTestService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.RunSoloActivity(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled activity err=%v", err)
	}
	st := s.st.Snapshot()
	if len(st.Activities) != 0 || len(st.Memories) != 0 {
		t.Fatal("cancelled task persisted fallback activity")
	}
}
func TestEnsureContactConcurrentIdentity(t *testing.T) {
	s := newTestService(t)
	var wg sync.WaitGroup
	ids := make(chan string, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := s.EnsureContact("telegram", "one-person", "Alice")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- p.ID
		}()
	}
	wg.Wait()
	close(ids)
	identity := ""
	for id := range ids {
		if identity == "" {
			identity = id
		}
		if id != identity {
			t.Fatal("same channel identity created multiple people")
		}
	}
	count := 0
	for _, p := range s.st.Snapshot().People {
		if p.Channel == "telegram" && p.ExternalID == "one-person" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("identity rows %d", count)
	}
}

func TestLifeConcurrentConfigurationReads(t *testing.T) {
	s := newTestService(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 25; i++ {
			if err := s.UpdateConfig(func(c *config.Config) { c.Memory.DreamHour = (c.Memory.DreamHour + 1) % 24 }); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 25; i++ {
			_ = s.dreamDue(time.Now())
			_ = s.autoActivityDue(time.Now())
			s.tickLife(time.Now())
		}
	}()
	wg.Wait()
}
