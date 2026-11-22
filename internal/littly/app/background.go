package app

import (
	"context"
	"time"
)

func (s *Service) launchHeartbeat() {
	s.mu.Lock()
	if !s.running || s.heartRunning {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() { defer s.wg.Done(); s.tickHeartbeat() }()
}
func (s *Service) launchSchedules() {
	s.mu.Lock()
	if !s.running || s.scheduleRunning {
		s.mu.Unlock()
		return
	}
	s.scheduleRunning = true
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() { s.mu.Lock(); s.scheduleRunning = false; s.mu.Unlock() }()
		ctx, cancel := s.backgroundContext(3 * time.Minute)
		defer cancel()
		if err := s.RunConsoleBuffers(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("chat buffer", "err", err)
		}
		if err := s.RunConsoleSchedules(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("scheduled messages", "err", err)
		}
		if ctx.Err() == nil {
			if err := s.RunConsoleGrowth(ctx); err != nil {
				s.log.Error("growth evaluation", "err", err)
			}
		}
	}()
}
func (s *Service) backgroundContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	go func() {
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
