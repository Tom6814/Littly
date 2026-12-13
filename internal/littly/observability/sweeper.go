package observability

import (
	"context"
	"sync"
	"time"
)

// RetentionSweeper is deliberately small: one ticker, one store method, and a
// health callback. It is not a task framework or agent.
type RetentionSweeper struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func StartRetentionSweeper(store *Store, tracker *HealthTracker, retentionDays int, interval time.Duration) *RetentionSweeper {
	if store == nil || retentionDays < 0 {
		return nil
	}
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	s := &RetentionSweeper{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
				_, _, err := store.DeleteBefore(context.Background(), cutoff)
				if tracker != nil {
					tracker.RecordRetention(err)
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s
}

func (s *RetentionSweeper) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() { close(s.stop) })
	<-s.done
	return nil
}
