package observability

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TraceHealth is a compact operational view of observability persistence. It
// is diagnostic state, not a fabricated substitute for missing trace rows.
type TraceHealth struct {
	StartedAt                      time.Time `json:"started_at"`
	ModelWriteFailures             int64     `json:"model_write_failures"`
	ToolWriteFailures              int64     `json:"tool_write_failures"`
	RetentionFailures              int64     `json:"retention_failures"`
	LastModelWriteSuccessAt        time.Time `json:"last_model_write_success_at,omitempty"`
	LastToolWriteSuccessAt         time.Time `json:"last_tool_write_success_at,omitempty"`
	LastRetentionSuccessAt         time.Time `json:"last_retention_success_at,omitempty"`
	LastError                      string    `json:"last_error,omitempty"`
	LastErrorAt                    time.Time `json:"last_error_at,omitempty"`
	LastModelErrorAt               time.Time `json:"last_model_error_at,omitempty"`
	LastToolErrorAt                time.Time `json:"last_tool_error_at,omitempty"`
	LastRetentionErrorAt           time.Time `json:"last_retention_error_at,omitempty"`
	PersistedModelCalls            int64     `json:"persisted_model_calls"`
	PersistedToolExecutions        int64     `json:"persisted_tool_executions"`
	LatestPersistedModelCallAt     time.Time `json:"latest_persisted_model_call_at,omitempty"`
	LatestPersistedToolExecutionAt time.Time `json:"latest_persisted_tool_execution_at,omitempty"`
	StoreStatsError                string    `json:"store_stats_error,omitempty"`
	ModelWriteDegraded             bool      `json:"model_write_degraded"`
	ToolWriteDegraded              bool      `json:"tool_write_degraded"`
	RetentionDegraded              bool      `json:"retention_degraded"`
	Degraded                       bool      `json:"degraded"`
}

// HealthTracker records persistence health since process start. It never
// writes synthetic trace rows; it only reports whether persistence succeeded.
type HealthTracker struct {
	mu      sync.Mutex
	started time.Time
	health  TraceHealth
	persist func(TraceHealth)
}

func NewHealthTracker() *HealthTracker {
	now := time.Now().UTC()
	return &HealthTracker{started: now, health: TraceHealth{StartedAt: now}}
}

// NewFilePersistentHealthTracker best-effort persists degradation state in a
// small sidecar file rather than the SQLite trace database itself. This keeps
// a SQLite write failure visible after restart whenever the filesystem is still
// writable. It writes only after failures or recovery from a failure, so
// healthy tracing does not double its storage cost.
func NewFilePersistentHealthTracker(path string) *HealthTracker {
	tracker := NewHealthTracker()
	if path == "" {
		return tracker
	}
	if raw, err := os.ReadFile(path); err == nil {
		var stored TraceHealth
		if err := json.Unmarshal(raw, &stored); err == nil {
			if !stored.StartedAt.IsZero() {
				tracker.health.StartedAt = stored.StartedAt
				tracker.started = stored.StartedAt
			}
			tracker.health.ModelWriteFailures = stored.ModelWriteFailures
			tracker.health.ToolWriteFailures = stored.ToolWriteFailures
			tracker.health.RetentionFailures = stored.RetentionFailures
			tracker.health.LastModelWriteSuccessAt = stored.LastModelWriteSuccessAt
			tracker.health.LastToolWriteSuccessAt = stored.LastToolWriteSuccessAt
			tracker.health.LastRetentionSuccessAt = stored.LastRetentionSuccessAt
			tracker.health.LastError = stored.LastError
			tracker.health.LastErrorAt = stored.LastErrorAt
			tracker.health.LastModelErrorAt = stored.LastModelErrorAt
			tracker.health.LastToolErrorAt = stored.LastToolErrorAt
			tracker.health.LastRetentionErrorAt = stored.LastRetentionErrorAt
		}
	}
	tracker.persist = func(health TraceHealth) {
		raw, err := json.Marshal(health)
		if err != nil {
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return
		}
		_ = os.Chmod(tmp, 0o600)
		_ = os.Rename(tmp, path)
	}
	return tracker
}

func (h *HealthTracker) record(err error, model, tool, retention bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	if err != nil {
		switch {
		case model:
			h.health.ModelWriteFailures++
			h.health.LastModelErrorAt = now
		case tool:
			h.health.ToolWriteFailures++
			h.health.LastToolErrorAt = now
		case retention:
			h.health.RetentionFailures++
			h.health.LastRetentionErrorAt = now
		}
		h.health.LastError, _ = redactSecretShapes(err.Error())
		h.health.LastErrorAt = now
		if h.persist != nil {
			h.persist(h.health)
		}
		return
	}
	switch {
	case model:
		h.health.LastModelWriteSuccessAt = now
	case tool:
		h.health.LastToolWriteSuccessAt = now
	case retention:
		h.health.LastRetentionSuccessAt = now
	}
	if h.persist != nil && (h.health.ModelWriteFailures+h.health.ToolWriteFailures+h.health.RetentionFailures) > 0 {
		h.persist(h.health)
	}
}

func (h *HealthTracker) RecordModelWrite(err error) { h.record(err, true, false, false) }
func (h *HealthTracker) RecordToolWrite(err error)  { h.record(err, false, true, false) }
func (h *HealthTracker) RecordRetention(err error)  { h.record(err, false, false, true) }

// StoreStats is durable evidence already present in the controlled trace DB.
type StoreStats struct {
	ModelCalls            int64     `json:"model_calls"`
	ToolExecutions        int64     `json:"tool_executions"`
	LatestModelCallAt     time.Time `json:"latest_model_call_at,omitempty"`
	LatestToolExecutionAt time.Time `json:"latest_tool_execution_at,omitempty"`
}

func (s *Store) Stats(ctx context.Context) (StoreStats, error) {
	var stats StoreStats
	var latestModel, latestTool sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(started_at),0) FROM reasoning_model_calls`).Scan(&stats.ModelCalls, &latestModel); err != nil {
		return stats, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(started_at),0) FROM reasoning_tool_executions`).Scan(&stats.ToolExecutions, &latestTool); err != nil {
		return stats, err
	}
	stats.LatestModelCallAt = timeFromNano(latestModel.Int64)
	stats.LatestToolExecutionAt = timeFromNano(latestTool.Int64)
	return stats, nil
}

func (h *HealthTracker) Snapshot(stats StoreStats) TraceHealth {
	if h == nil {
		return TraceHealth{PersistedModelCalls: stats.ModelCalls, PersistedToolExecutions: stats.ToolExecutions, LatestPersistedModelCallAt: stats.LatestModelCallAt, LatestPersistedToolExecutionAt: stats.LatestToolExecutionAt, Degraded: true}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.health
	out.PersistedModelCalls = stats.ModelCalls
	out.PersistedToolExecutions = stats.ToolExecutions
	out.LatestPersistedModelCallAt = stats.LatestModelCallAt
	out.LatestPersistedToolExecutionAt = stats.LatestToolExecutionAt
	out.ModelWriteDegraded = !out.LastModelErrorAt.IsZero() && out.LastModelErrorAt.After(out.LastModelWriteSuccessAt)
	out.ToolWriteDegraded = !out.LastToolErrorAt.IsZero() && out.LastToolErrorAt.After(out.LastToolWriteSuccessAt)
	out.RetentionDegraded = !out.LastRetentionErrorAt.IsZero() && out.LastRetentionErrorAt.After(out.LastRetentionSuccessAt)
	out.Degraded = out.StoreStatsError != "" || out.ModelWriteDegraded || out.ToolWriteDegraded || out.RetentionDegraded
	return out
}
