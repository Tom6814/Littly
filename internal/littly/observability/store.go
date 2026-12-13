// Package observability owns controlled reasoning/harness traces. These records
// are diagnostic evidence, not life memories, and never enter the model-facing
// prompt unless a future experience compiler explicitly summarizes them.
package observability

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	_ "modernc.org/sqlite"
)

const (
	OriginProvider = "provider"
	OriginNone     = "none"

	CompletenessComplete      = "complete"
	CompletenessPartial       = "partial"
	CompletenessMissing       = "missing"
	CompletenessNotApplicable = "not_applicable"

	StatusSuccess = "success"
	StatusError   = "error"
	StatusPartial = "partial"
)

// ModelCallRecord is the controlled, structured trace of one model invocation (SPEC §15.4).
// ReasoningContent, final content, tool calls and tool results are deliberately
// separate fields; they must not be collapsed into one opaque transcript.
type ModelCallRecord struct {
	ID                 string           `json:"id"`
	Provider           string           `json:"provider,omitempty"`
	Model              string           `json:"model,omitempty"`
	ProviderResponseID string           `json:"provider_response_id,omitempty"`
	ProviderRequestID  string           `json:"provider_request_id,omitempty"`
	Route              string           `json:"route,omitempty"`
	CorrelationID      string           `json:"correlation_id,omitempty"`
	TurnID             string           `json:"turn_id,omitempty"`
	Round              int              `json:"round"`
	ThinkingEnabled    bool             `json:"thinking_enabled"`
	ReasoningEffort    string           `json:"reasoning_effort,omitempty"`
	Streaming          bool             `json:"streaming"`
	StartedAt          time.Time        `json:"started_at"`
	EndedAt            time.Time        `json:"ended_at"`
	Status             string           `json:"status"`
	ErrorMessage       string           `json:"error_message,omitempty"`
	ReasoningContent   string           `json:"reasoning_content,omitempty"`
	Content            string           `json:"content,omitempty"`
	ToolCalls          []brain.ToolCall `json:"tool_calls,omitempty"`
	Usage              brain.Usage      `json:"usage,omitempty"`
	StreamEventsJSON   json.RawMessage  `json:"stream_events_json,omitempty"`
	RequestJSON        json.RawMessage  `json:"request_json,omitempty"`
	ContextVersion     string           `json:"context_version,omitempty"`
	PromptStaticHash   string           `json:"prompt_static_hash,omitempty"`
	MemoryRefs         []string         `json:"memory_refs,omitempty"`
	ReasoningOrigin    string           `json:"reasoning_origin"`
	ReasoningState     string           `json:"reasoning_state"`
	ContentState       string           `json:"content_state"`
	Redacted           bool             `json:"redacted"`
	Truncated          bool             `json:"truncated"`
	Persisted          bool             `json:"persisted"`
}

// ToolExecutionRecord is the harness-side execution fact corresponding to one (SPEC §15.4)
// model-proposed call. It is stored in the controlled trace rather than ordinary
// logs because arguments/results may contain private context.
type ToolExecutionRecord struct {
	ID            string          `json:"id"`
	ModelCallID   string          `json:"model_call_id,omitempty"`
	CorrelationID string          `json:"correlation_id,omitempty"`
	TurnID        string          `json:"turn_id,omitempty"`
	Round         int             `json:"round"`
	CallID        string          `json:"call_id,omitempty"`
	ToolName      string          `json:"tool_name"`
	ArgumentsJSON json.RawMessage `json:"arguments_json,omitempty"`
	Status        string          `json:"status"`
	ResultContent string          `json:"result_content,omitempty"`
	ResultJSON    json.RawMessage `json:"result_json,omitempty"`
	ErrorClass    string          `json:"error_class,omitempty"`
	ErrorMessage  string          `json:"error_message,omitempty"`
	Untrusted     bool            `json:"untrusted"`
	StartedAt     time.Time       `json:"started_at"`
	EndedAt       time.Time       `json:"ended_at"`
	Redacted      bool            `json:"redacted"`
	Truncated     bool            `json:"truncated"`
	Persisted     bool            `json:"persisted"`
}

type TraceReplay struct {
	CorrelationID  string                `json:"correlation_id"`
	ModelCalls     []ModelCallRecord     `json:"model_calls"`
	ToolExecutions []ToolExecutionRecord `json:"tool_executions"`
}

type Store struct {
	db *sql.DB
}

func OpenSQLiteStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("observability trace path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	// The trace can contain private prompts and provider reasoning. Keep the
	// database and SQLite sidecars owner-readable even on a permissive shared
	// machine. Chmod after migration too because the file may be created lazily.
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(candidate, 0o600); err != nil && !os.IsNotExist(err) {
			_ = db.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS reasoning_model_calls (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			provider_response_id TEXT NOT NULL DEFAULT '',
			provider_request_id TEXT NOT NULL DEFAULT '',
			route TEXT NOT NULL DEFAULT '',
			correlation_id TEXT NOT NULL DEFAULT '',
			turn_id TEXT NOT NULL DEFAULT '',
			round INTEGER NOT NULL DEFAULT 0,
			thinking_enabled INTEGER NOT NULL DEFAULT 0,
			reasoning_effort TEXT NOT NULL DEFAULT '',
			streaming INTEGER NOT NULL DEFAULT 0,
			started_at INTEGER NOT NULL,
			ended_at INTEGER NOT NULL,
			status TEXT NOT NULL,
			error_message TEXT NOT NULL DEFAULT '',
			reasoning_content TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			tool_calls_json TEXT NOT NULL DEFAULT '[]',
			usage_json TEXT NOT NULL DEFAULT '{}',
			stream_events_json TEXT NOT NULL DEFAULT '[]',
			request_json TEXT NOT NULL DEFAULT '{}',
			context_version TEXT NOT NULL DEFAULT '',
			prompt_static_hash TEXT NOT NULL DEFAULT '',
			memory_refs_json TEXT NOT NULL DEFAULT '[]',
			reasoning_origin TEXT NOT NULL,
			reasoning_state TEXT NOT NULL,
			content_state TEXT NOT NULL,
			redacted INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			persisted INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reasoning_model_calls_corr ON reasoning_model_calls(correlation_id, started_at, round)`,
		`CREATE INDEX IF NOT EXISTS idx_reasoning_model_calls_turn ON reasoning_model_calls(turn_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS reasoning_tool_executions (
			id TEXT PRIMARY KEY,
			model_call_id TEXT NOT NULL DEFAULT '',
			correlation_id TEXT NOT NULL DEFAULT '',
			turn_id TEXT NOT NULL DEFAULT '',
			round INTEGER NOT NULL DEFAULT 0,
			call_id TEXT NOT NULL DEFAULT '',
			tool_name TEXT NOT NULL,
			arguments_json TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL,
			result_content TEXT NOT NULL DEFAULT '',
			result_json TEXT NOT NULL DEFAULT '{}',
			error_class TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			untrusted INTEGER NOT NULL DEFAULT 0,
			started_at INTEGER NOT NULL,
			ended_at INTEGER NOT NULL,
			redacted INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			persisted INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reasoning_tool_corr ON reasoning_tool_executions(correlation_id, started_at)`,
		`CREATE INDEX IF NOT EXISTS idx_reasoning_tool_model_call ON reasoning_tool_executions(model_call_id)`,
	}
	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	// trace.db may already have been created by an early v3 build. SQLite has no
	// portable ADD COLUMN IF NOT EXISTS, so duplicate-column is the successful
	// migration case and every other error is real.
	for _, migration := range []string{
		`ALTER TABLE reasoning_model_calls ADD COLUMN provider_request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE reasoning_model_calls ADD COLUMN stream_events_json TEXT NOT NULL DEFAULT '[]'`,
	} {
		if _, err := s.db.ExecContext(ctx, migration); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	return nil
}

func nano(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixNano()
}

func timeFromNano(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v).UTC()
}

const maxTraceFieldBytes = 256 * 1024

func truncateField(value string) (string, bool) {
	if len(value) <= maxTraceFieldBytes {
		return value, false
	}
	return value[:maxTraceFieldBytes], true
}

// truncateJSONField keeps replay JSON decodable even when the original payload
// crossed the controlled-storage ceiling. The truncated flag is the integrity
// signal; this wrapper only prevents a cut string from masquerading as valid
// provider/request JSON.
func truncateJSONField(value string) (string, bool) {
	if len(value) <= maxTraceFieldBytes {
		return value, false
	}
	wrapped, _ := json.Marshal(map[string]string{"truncated_prefix": value[:maxTraceFieldBytes]})
	return string(wrapped), true
}

var bearerSecretPattern = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{12,}`)
var jsonSecretPattern = regexp.MustCompile(`(?i)("(?:[^"]*(?:password|secret|private_key|api_key|apikey|authorization)[^"]*|token|[^"]*_token)"\s*:\s*")(?:\\.|[^"\\])*`)
var keyValueSecretPattern = regexp.MustCompile(`(?i)\b(client_secret|private_key|access_token|refresh_token|password|api_key|apikey|authorization|token|secret)\b(\s*[=:]\s*)(["']?)([^\s,"';&}]+)(["']?)`)
var privateKeyBlockPattern = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`)

func redactSecretShapes(value string) (string, bool) {
	redacted := bearerSecretPattern.ReplaceAllString(value, `<redacted-bearer>`)
	redacted = privateKeyBlockPattern.ReplaceAllString(redacted, `<redacted-private-key>`)
	redacted = jsonSecretPattern.ReplaceAllString(redacted, `${1}<redacted>`)
	redacted = keyValueSecretPattern.ReplaceAllString(redacted, `${1}${2}${3}<redacted>${5}`)
	return redacted, redacted != value
}

func sensitiveJSONKey(key string) bool {
	key = strings.ToLower(key)
	if strings.Contains(key, "password") || strings.Contains(key, "secret") || strings.Contains(key, "private_key") || strings.Contains(key, "api_key") || strings.Contains(key, "apikey") || strings.Contains(key, "authorization") {
		return true
	}
	return key == "token" || strings.HasSuffix(key, "_token")
}

func redactJSONValue(value any, key string) (any, bool) {
	if sensitiveJSONKey(key) {
		return "<redacted>", true
	}
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		for childKey, child := range typed {
			updated, childChanged := redactJSONValue(child, childKey)
			if childChanged {
				typed[childKey] = updated
				changed = true
			}
		}
		return typed, changed
	case []any:
		changed := false
		for index, child := range typed {
			updated, childChanged := redactJSONValue(child, "")
			if childChanged {
				typed[index] = updated
				changed = true
			}
		}
		return typed, changed
	case string:
		redacted, changed := redactSecretShapes(typed)
		if changed {
			return redacted, true
		}
		if nested := strings.TrimSpace(redacted); strings.HasPrefix(nested, "{") || strings.HasPrefix(nested, "[") {
			var decoded any
			if err := json.Unmarshal([]byte(nested), &decoded); err == nil {
				if updated, nestedChanged := redactJSONValue(decoded, ""); nestedChanged {
					encoded, err := marshalJSONNoHTMLEscape(updated)
					if err == nil {
						return encoded, true
					}
				}
			}
		}
		return redacted, changed
	default:
		return value, false
	}
}

func marshalJSONNoHTMLEscape(value any) (string, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// redactJSONSecretShapes preserves valid JSON structure while redacting both
// sensitive key/value pairs and secrets embedded inside string-encoded nested
// JSON copies. Invalid or truncated JSON falls back to textual redaction.
func redactJSONSecretShapes(value string) (string, bool) {
	redacted, changed := redactSecretShapes(value)
	var decoded any
	if err := json.Unmarshal([]byte(redacted), &decoded); err != nil {
		return redacted, changed
	}
	updated, jsonChanged := redactJSONValue(decoded, "")
	if !jsonChanged {
		return redacted, changed
	}
	encoded, err := marshalJSONNoHTMLEscape(updated)
	if err != nil {
		return redacted, changed
	}
	return encoded, true
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func secureTextField(value string) (string, bool, bool) {
	redacted, wasRedacted := redactSecretShapes(value)
	truncatedValue, wasTruncated := truncateField(redacted)
	redactedAgain, redactedAfterTruncation := redactSecretShapes(truncatedValue)
	return redactedAgain, wasTruncated, wasRedacted || redactedAfterTruncation
}

func secureJSONField(value string) (string, bool, bool) {
	redacted, wasRedacted := redactJSONSecretShapes(value)
	truncatedValue, wasTruncated := truncateJSONField(redacted)
	redactedAgain, redactedAfterTruncation := redactJSONSecretShapes(truncatedValue)
	return redactedAgain, wasTruncated, wasRedacted || redactedAfterTruncation
}

// RecordModelCall persists one complete or partial invocation. The caller owns
// honest status classification; this method only stores what it is given.
func (s *Store) RecordModelCall(ctx context.Context, record ModelCallRecord) error {
	if record.ID == "" {
		return fmt.Errorf("model call trace id is required")
	}
	if record.Status == "" {
		record.Status = StatusSuccess
	}
	if record.ReasoningOrigin == "" {
		if record.ReasoningContent != "" {
			record.ReasoningOrigin = OriginProvider
		} else {
			record.ReasoningOrigin = OriginNone
		}
	}
	if record.ReasoningState == "" {
		switch {
		case !record.ThinkingEnabled:
			record.ReasoningState = CompletenessNotApplicable
		case record.Status == StatusPartial:
			record.ReasoningState = CompletenessPartial
		case record.ReasoningContent == "":
			record.ReasoningState = CompletenessMissing
		default:
			record.ReasoningState = CompletenessComplete
		}
	}
	if record.ContentState == "" {
		switch {
		case record.Status == StatusPartial:
			record.ContentState = CompletenessPartial
		case record.Content == "" && record.Status != StatusSuccess:
			record.ContentState = CompletenessMissing
		default:
			record.ContentState = CompletenessComplete
		}
	}
	var truncated, redacted bool
	record.ReasoningContent, truncated, redacted = secureTextField(record.ReasoningContent)
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	record.Content, truncated, redacted = secureTextField(record.Content)
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	record.ErrorMessage, truncated, redacted = secureTextField(record.ErrorMessage)
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	requestText, truncated, redacted := secureJSONField(string(record.RequestJSON))
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	record.RequestJSON = json.RawMessage(requestText)
	streamEventsText, truncated, redacted := secureJSONField(string(record.StreamEventsJSON))
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	if strings.TrimSpace(streamEventsText) == "" {
		streamEventsText = "[]"
	}
	record.StreamEventsJSON = json.RawMessage(streamEventsText)

	toolCalls, _ := json.Marshal(record.ToolCalls)
	if record.ToolCalls == nil {
		toolCalls = []byte(`[]`)
	}
	toolCallsText, truncated, redacted := secureJSONField(string(toolCalls))
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	toolCalls = []byte(toolCallsText)
	usage, _ := json.Marshal(record.Usage)
	memoryRefs, _ := json.Marshal(record.MemoryRefs)
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `INSERT INTO reasoning_model_calls(
		id, provider, model, provider_response_id, provider_request_id, route, correlation_id, turn_id, round,
		thinking_enabled, reasoning_effort, streaming, started_at, ended_at, status, error_message,
		reasoning_content, content, tool_calls_json, usage_json, stream_events_json, request_json, context_version,
		prompt_static_hash, memory_refs_json, reasoning_origin, reasoning_state, content_state,
		redacted, truncated, persisted, created_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		record.ID, record.Provider, record.Model, record.ProviderResponseID, record.ProviderRequestID, record.Route, record.CorrelationID, record.TurnID, record.Round,
		boolInt(record.ThinkingEnabled), record.ReasoningEffort, boolInt(record.Streaming), nano(record.StartedAt), nano(record.EndedAt), record.Status, record.ErrorMessage,
		record.ReasoningContent, record.Content, string(toolCalls), string(usage), string(record.StreamEventsJSON), string(record.RequestJSON), record.ContextVersion,
		record.PromptStaticHash, string(memoryRefs), record.ReasoningOrigin, record.ReasoningState, record.ContentState,
		boolInt(record.Redacted), boolInt(record.Truncated), 1, nano(now))
	return err
}

func (s *Store) RecordToolExecution(ctx context.Context, record ToolExecutionRecord) error {
	if record.ID == "" {
		return fmt.Errorf("tool execution trace id is required")
	}
	if record.Status == "" {
		record.Status = StatusSuccess
	}
	var truncated, redacted bool
	record.ResultContent, truncated, redacted = secureTextField(record.ResultContent)
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	record.ErrorMessage, truncated, redacted = secureTextField(record.ErrorMessage)
	record.Truncated = record.Truncated || truncated
	record.Redacted = record.Redacted || redacted
	arguments, truncatedArgs, redactedArgs := secureJSONField(string(record.ArgumentsJSON))
	record.Truncated = record.Truncated || truncatedArgs
	record.Redacted = record.Redacted || redactedArgs
	record.ArgumentsJSON = json.RawMessage(arguments)
	resultJSON, truncatedResult, redactedResult := secureJSONField(string(record.ResultJSON))
	record.Truncated = record.Truncated || truncatedResult
	record.Redacted = record.Redacted || redactedResult
	record.ResultJSON = json.RawMessage(resultJSON)
	_, err := s.db.ExecContext(ctx, `INSERT INTO reasoning_tool_executions(
		id, model_call_id, correlation_id, turn_id, round, call_id, tool_name, arguments_json,
		status, result_content, result_json, error_class, error_message, untrusted,
		started_at, ended_at, redacted, truncated, persisted, created_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		record.ID, record.ModelCallID, record.CorrelationID, record.TurnID, record.Round, record.CallID, record.ToolName, string(record.ArgumentsJSON),
		record.Status, record.ResultContent, string(record.ResultJSON), record.ErrorClass, record.ErrorMessage, boolInt(record.Untrusted),
		nano(record.StartedAt), nano(record.EndedAt), boolInt(record.Redacted), boolInt(record.Truncated), 1, nano(time.Now().UTC()))
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) ReasoningForTurnContent(ctx context.Context, turnID, content string) (string, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT reasoning_content FROM reasoning_model_calls
		WHERE turn_id=? AND trim(content)=trim(?) AND reasoning_state IN (?,?)
		ORDER BY started_at DESC LIMIT 1`, turnID, content, CompletenessComplete, CompletenessPartial)
	var reasoning string
	if err := row.Scan(&reasoning); err == sql.ErrNoRows {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	return reasoning, reasoning != "", nil
}

func (s *Store) Trace(ctx context.Context, correlationID string) (TraceReplay, error) {
	replay := TraceReplay{CorrelationID: correlationID}
	rows, err := s.db.QueryContext(ctx, `SELECT id, provider, model, provider_response_id, provider_request_id, route, correlation_id, turn_id, round,
		thinking_enabled, reasoning_effort, streaming, started_at, ended_at, status, error_message,
		reasoning_content, content, tool_calls_json, usage_json, stream_events_json, request_json, context_version,
		prompt_static_hash, memory_refs_json, reasoning_origin, reasoning_state, content_state,
		redacted, truncated, persisted
		FROM reasoning_model_calls WHERE correlation_id=? ORDER BY started_at, round, id`, correlationID)
	if err != nil {
		return replay, err
	}
	defer rows.Close()
	for rows.Next() {
		var record ModelCallRecord
		var thinking, streaming, redacted, truncated, persisted int
		var started, ended int64
		var toolCalls, usage, streamEvents, request, memoryRefs string
		if err := rows.Scan(&record.ID, &record.Provider, &record.Model, &record.ProviderResponseID, &record.ProviderRequestID, &record.Route, &record.CorrelationID, &record.TurnID, &record.Round,
			&thinking, &record.ReasoningEffort, &streaming, &started, &ended, &record.Status, &record.ErrorMessage,
			&record.ReasoningContent, &record.Content, &toolCalls, &usage, &streamEvents, &request, &record.ContextVersion,
			&record.PromptStaticHash, &memoryRefs, &record.ReasoningOrigin, &record.ReasoningState, &record.ContentState,
			&redacted, &truncated, &persisted); err != nil {
			return replay, err
		}
		record.ThinkingEnabled = thinking != 0
		record.Streaming = streaming != 0
		record.StartedAt = timeFromNano(started)
		record.EndedAt = timeFromNano(ended)
		record.Redacted = redacted != 0
		record.Truncated = truncated != 0
		record.Persisted = persisted != 0
		_ = json.Unmarshal([]byte(toolCalls), &record.ToolCalls)
		_ = json.Unmarshal([]byte(usage), &record.Usage)
		record.StreamEventsJSON = json.RawMessage(streamEvents)
		record.RequestJSON = json.RawMessage(request)
		_ = json.Unmarshal([]byte(memoryRefs), &record.MemoryRefs)
		replay.ModelCalls = append(replay.ModelCalls, record)
	}
	if err := rows.Err(); err != nil {
		return replay, err
	}

	toolRows, err := s.db.QueryContext(ctx, `SELECT id, model_call_id, correlation_id, turn_id, round, call_id, tool_name, arguments_json,
		status, result_content, result_json, error_class, error_message, untrusted, started_at, ended_at,
		redacted, truncated, persisted
		FROM reasoning_tool_executions WHERE correlation_id=? ORDER BY started_at, id`, correlationID)
	if err != nil {
		return replay, err
	}
	defer toolRows.Close()
	for toolRows.Next() {
		var record ToolExecutionRecord
		var untrusted, redacted, truncated, persisted int
		var started, ended int64
		var arguments, resultJSON string
		if err := toolRows.Scan(&record.ID, &record.ModelCallID, &record.CorrelationID, &record.TurnID, &record.Round, &record.CallID, &record.ToolName, &arguments,
			&record.Status, &record.ResultContent, &resultJSON, &record.ErrorClass, &record.ErrorMessage, &untrusted, &started, &ended,
			&redacted, &truncated, &persisted); err != nil {
			return replay, err
		}
		record.Untrusted = untrusted != 0
		record.StartedAt = timeFromNano(started)
		record.EndedAt = timeFromNano(ended)
		record.Redacted = redacted != 0
		record.Truncated = truncated != 0
		record.Persisted = persisted != 0
		record.ArgumentsJSON = json.RawMessage(arguments)
		record.ResultJSON = json.RawMessage(resultJSON)
		replay.ToolExecutions = append(replay.ToolExecutions, record)
	}
	return replay, toolRows.Err()
}

type TraceSummary struct {
	CorrelationID string    `json:"correlation_id"`
	TurnID        string    `json:"turn_id"`
	Route         string    `json:"route"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	Status        string    `json:"status"`
	Rounds        int       `json:"rounds"`
	ToolCount     int       `json:"tool_count"`
	StartedAt     time.Time `json:"started_at"`
	EndedAt       time.Time `json:"ended_at"`
	Redacted      bool      `json:"redacted"`
	Truncated     bool      `json:"truncated"`
}

func (s *Store) RecentTraces(ctx context.Context, limit int) ([]TraceSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT
		mc.correlation_id,
		MAX(mc.turn_id),
		MAX(mc.route),
		MAX(mc.provider),
		MAX(mc.model),
		CASE
			WHEN SUM(CASE WHEN mc.status = 'error' THEN 1 ELSE 0 END) > 0 THEN 'error'
			WHEN SUM(CASE WHEN mc.status = 'partial' THEN 1 ELSE 0 END) > 0 THEN 'partial'
			ELSE 'success'
		END AS status,
		COUNT(*) AS rounds,
		(SELECT COUNT(*) FROM reasoning_tool_executions te WHERE te.correlation_id = mc.correlation_id) AS tool_count,
		MIN(mc.started_at),
		MAX(mc.ended_at),
		MAX(mc.redacted),
		MAX(mc.truncated)
		FROM reasoning_model_calls mc
		WHERE mc.correlation_id != ''
		GROUP BY mc.correlation_id
		ORDER BY MAX(mc.started_at) DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TraceSummary{}
	for rows.Next() {
		var item TraceSummary
		var started, ended int64
		var redacted, truncated int
		if err := rows.Scan(&item.CorrelationID, &item.TurnID, &item.Route, &item.Provider, &item.Model,
			&item.Status, &item.Rounds, &item.ToolCount, &started, &ended, &redacted, &truncated); err != nil {
			return nil, err
		}
		item.StartedAt = timeFromNano(started)
		item.EndedAt = timeFromNano(ended)
		item.Redacted = redacted != 0
		item.Truncated = truncated != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeleteBefore removes controlled trace rows older than cutoff. This is an
// explicit retention mechanism; it does not delete SourceEvents or life memory.
func (s *Store) DeleteBefore(ctx context.Context, cutoff time.Time) (int64, int64, error) {
	res1, err := s.db.ExecContext(ctx, `DELETE FROM reasoning_tool_executions WHERE started_at < ?`, nano(cutoff))
	if err != nil {
		return 0, 0, err
	}
	res2, err := s.db.ExecContext(ctx, `DELETE FROM reasoning_model_calls WHERE started_at < ?`, nano(cutoff))
	if err != nil {
		return 0, 0, err
	}
	toolsDeleted, _ := res1.RowsAffected()
	callsDeleted, _ := res2.RowsAffected()
	return callsDeleted, toolsDeleted, nil
}

// DeleteCorrelation deletes one controlled trace chain, including tool rows.
func (s *Store) DeleteCorrelation(ctx context.Context, correlationID string) (int64, int64, error) {
	res1, err := s.db.ExecContext(ctx, `DELETE FROM reasoning_tool_executions WHERE correlation_id=?`, correlationID)
	if err != nil {
		return 0, 0, err
	}
	res2, err := s.db.ExecContext(ctx, `DELETE FROM reasoning_model_calls WHERE correlation_id=?`, correlationID)
	if err != nil {
		return 0, 0, err
	}
	toolsDeleted, _ := res1.RowsAffected()
	callsDeleted, _ := res2.RowsAffected()
	return callsDeleted, toolsDeleted, nil
}

// ModelMessagesForTurn reconstructs the provider-visible assistant/tool (SPEC §15.5)
// subrounds of one completed turn from controlled trace rows. This is used only
// for provider protocol continuity; it does not turn tool machinery into life
// history or prompt prose.
func (s *Store) ModelMessagesForTurn(ctx context.Context, turnID string) ([]brain.Message, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, reasoning_content, content, tool_calls_json
		FROM reasoning_model_calls WHERE turn_id=? AND status=? ORDER BY round, started_at, id`, turnID, StatusSuccess)
	if err != nil {
		return nil, false, err
	}
	type callRow struct {
		id        string
		reasoning string
		content   string
		toolCalls string
	}
	calls := []callRow{}
	for rows.Next() {
		var row callRow
		if err := rows.Scan(&row.id, &row.reasoning, &row.content, &row.toolCalls); err != nil {
			rows.Close()
			return nil, false, err
		}
		calls = append(calls, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(calls) == 0 {
		return nil, false, nil
	}
	messages := []brain.Message{}
	for _, row := range calls {
		var toolCalls []brain.ToolCall
		_ = json.Unmarshal([]byte(row.toolCalls), &toolCalls)
		messages = append(messages, brain.Message{Role: brain.RoleAssistant, Content: row.content, ReasoningContent: row.reasoning, ToolCalls: toolCalls})
		if len(toolCalls) == 0 {
			continue
		}
		toolRows, err := s.db.QueryContext(ctx, `SELECT call_id, tool_name, result_content FROM reasoning_tool_executions WHERE model_call_id=? ORDER BY started_at, id`, row.id)
		if err != nil {
			return nil, false, err
		}
		for toolRows.Next() {
			var callID, name, content string
			if err := toolRows.Scan(&callID, &name, &content); err != nil {
				toolRows.Close()
				return nil, false, err
			}
			messages = append(messages, brain.Message{Role: brain.RoleTool, ToolCallID: callID, Name: name, Content: content})
		}
		toolRows.Close()
		if err := toolRows.Err(); err != nil {
			return nil, false, err
		}
	}
	return messages, true, nil
}
