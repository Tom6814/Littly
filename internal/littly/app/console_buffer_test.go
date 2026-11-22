package app

import (
	"context"
	"github.com/felinics/memoh/internal/littly/store"
	"sync"
	"testing"
	"time"
)

func expireConsoleBuffer(t *testing.T, s *Service) {
	t.Helper()
	err := s.st.Mutate(func(st *store.State) error {
		buffers := consoleReadBuffers(st)
		b := buffers[consoleBufferScope("web:owner")]
		b.FireAt = time.Now().Add(-time.Second)
		buffers[consoleBufferScope("web:owner")] = b
		consoleWriteBuffers(st, buffers)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestConsoleBufferAccumulatesAndFlushesOneTurn(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	for _, text := range []string{"第一条", "第二条"} {
		if _, err := s.EnqueueConsoleBuffer(ctx, "web:owner", text); err != nil {
			t.Fatal(err)
		}
	}
	status := s.ConsoleBufferStatus("web:owner")
	if status["count"] != 2 || status["buffered"] != true {
		t.Fatalf("status=%v", status)
	}
	expireConsoleBuffer(t, s)
	result, err := s.FlushConsoleBuffer(ctx, "web:owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	if result["flushed"] != true {
		t.Fatalf("result=%v", result)
	}
	n := 0
	for _, m := range s.allArchiveMessages() {
		if m.Role == "user" && m.Content == "第一条\n第二条" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("joined input persisted %d times", n)
	}
	if s.ConsoleBufferStatus("web:owner")["buffered"] != false {
		t.Fatal("buffer retained after flush")
	}
}
func TestConsoleBufferConcurrentFlushClaimsExactlyOnce(t *testing.T) {
	s := newTestService(t)
	_, err := s.EnqueueConsoleBuffer(context.Background(), "web:owner", "一次")
	if err != nil {
		t.Fatal(err)
	}
	expireConsoleBuffer(t, s)
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			out, e := s.FlushConsoleBuffer(context.Background(), "web:owner", 0)
			results <- e == nil && out["flushed"] == true
		}()
	}
	wg.Wait()
	close(results)
	count := 0
	for ok := range results {
		if ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("successful flushes=%d", count)
	}
	users := 0
	for _, m := range s.allArchiveMessages() {
		if m.Role == "user" && m.Content == "一次" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("persisted user messages=%d", users)
	}
}
func TestConsoleBufferLimitsScopeAndExpiry(t *testing.T) {
	s := newTestService(t)
	if _, err := s.EnqueueConsoleBuffer(context.Background(), "other", "x"); err == nil {
		t.Fatal("other conversation admitted")
	}
	if _, err := s.EnqueueConsoleBuffer(context.Background(), "web:owner", string(make([]rune, consoleBufferMaxRunes+1))); err == nil {
		t.Fatal("oversize message admitted")
	}
	_, err := s.EnqueueConsoleBuffer(context.Background(), "web:owner", "expires")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.st.Mutate(func(st *store.State) error {
		buffers := consoleReadBuffers(st)
		b := buffers[consoleBufferScope("web:owner")]
		b.ExpiresAt = time.Now().Add(-time.Second)
		b.FireAt = time.Now().Add(-time.Second)
		buffers[consoleBufferScope("web:owner")] = b
		consoleWriteBuffers(st, buffers)
		return nil
	})
	out, err := s.FlushConsoleBuffer(context.Background(), "web:owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	if out["flushed"] == true {
		t.Fatal("expired buffer flushed")
	}
}
