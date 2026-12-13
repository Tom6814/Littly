// Package tools contains the machine-enforced side of tool use: registration,
// risk tiers, permission checks, rate limits and audit. Model-facing prompt
// text may be experiential, but execution authority lives here.
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

type RiskTier string

const (
	RiskRead     RiskTier = "read"
	RiskLow      RiskTier = "low"
	RiskHigh     RiskTier = "high"
	RiskCritical RiskTier = "critical"
)

type SideEffectClass string

const (
	SideEffectNone       SideEffectClass = "none"
	SideEffectRead       SideEffectClass = "read"
	SideEffectWrite      SideEffectClass = "write"
	SideEffectNetwork    SideEffectClass = "network"
	SideEffectPublish    SideEffectClass = "publish"
	SideEffectDelete     SideEffectClass = "delete"
	SideEffectCredential SideEffectClass = "credential"
)

// Spec is the complete machine contract for one tool. A tool without a risk
// tier, schema or explicit side-effect class must not be visible to a model.
type Spec struct {
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	Parameters        json.RawMessage `json:"parameters"`
	Risk              RiskTier        `json:"risk"`
	SideEffect        SideEffectClass `json:"side_effect"`
	Timeout           time.Duration   `json:"timeout,omitempty"`
	RateLimitPerMin   int             `json:"rate_limit_per_minute,omitempty"`
	RequiresApproval  bool            `json:"requires_approval,omitempty"`
	AuditResultLength int             `json:"audit_result_length,omitempty"`
}

// Registry is the authoritative list of tools the current runtime exposes.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Spec
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]Spec{}}
}

func (r *Registry) Register(spec Spec) error {
	if err := ValidateSpec(spec); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[spec.Name]; exists {
		return fmt.Errorf("tool %q already registered", spec.Name)
	}
	r.tools[spec.Name] = spec
	return nil
}

func ValidateSpec(spec Spec) error {
	if !validToolName(spec.Name) {
		return fmt.Errorf("tool name %q is invalid", spec.Name)
	}
	if strings.TrimSpace(spec.Description) == "" {
		return fmt.Errorf("tool %q description is required", spec.Name)
	}
	if len(spec.Parameters) == 0 || string(spec.Parameters) == "null" {
		return fmt.Errorf("tool %q parameter schema is required", spec.Name)
	}
	switch spec.Risk {
	case RiskRead, RiskLow, RiskHigh, RiskCritical:
	default:
		return fmt.Errorf("tool %q risk tier %q is invalid", spec.Name, spec.Risk)
	}
	switch spec.SideEffect {
	case SideEffectNone, SideEffectRead, SideEffectWrite, SideEffectNetwork, SideEffectPublish, SideEffectDelete, SideEffectCredential:
	default:
		return fmt.Errorf("tool %q side-effect class %q is invalid", spec.Name, spec.SideEffect)
	}
	return nil
}

func validToolName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.'
		if !ok || i == 0 && !(r >= 'a' && r <= 'z') {
			return false
		}
	}
	return true
}

func (r *Registry) Spec(name string) (Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	spec, ok := r.tools[name]
	return spec, ok
}

func (r *Registry) Specs() []Spec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Spec, 0, len(r.tools))
	for _, spec := range r.tools {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// CatalogEntry is the compact, cache-stable capability catalog form. It lets
// the harness reason about available abilities without paying every tool's
// full JSON schema cost on every turn.
type CatalogEntry struct {
	Name        string          `json:"name"`
	Summary     string          `json:"summary"`
	Risk        RiskTier        `json:"risk"`
	SideEffect  SideEffectClass `json:"side_effect"`
	SchemaBytes int             `json:"schema_bytes"`
}

func (r *Registry) Catalog() []CatalogEntry {
	specs := r.Specs()
	out := make([]CatalogEntry, 0, len(specs))
	for _, spec := range specs {
		out = append(out, CatalogEntry{
			Name: spec.Name, Summary: firstSentence(spec.Description), Risk: spec.Risk,
			SideEffect: spec.SideEffect, SchemaBytes: len(spec.Parameters),
		})
	}
	return out
}

// SpecsForNames materializes full schemas only after the harness has selected
// a small relevant subset. Unknown names are skipped; execution still fails
// closed if a model invents them.
func (r *Registry) SpecsForNames(names []string) []Spec {
	out := []Spec{}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if spec, ok := r.Spec(name); ok {
			out = append(out, spec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	if idx := strings.IndexAny(text, "。.;；"); idx >= 0 {
		return text[:idx+1]
	}
	if len([]rune(text)) > 80 {
		return string([]rune(text)[:80])
	}
	return text
}

// Call is one model-proposed tool invocation plus the harness facts needed to
// authorize and audit it. Arguments are never written to audit verbatim.
type Call struct {
	ID            string          `json:"id,omitempty"`
	Name          string          `json:"name"`
	Arguments     json.RawMessage `json:"arguments,omitempty"`
	PersonID      string          `json:"person_id,omitempty"`
	CorrelationID string          `json:"correlation_id,omitempty"`
	TurnID        string          `json:"turn_id,omitempty"`
	// ModelCallID, TurnID and Round are observability coordinates only. They never
	// participate in authorization.
	ModelCallID string `json:"model_call_id,omitempty"`
	Round       int    `json:"round,omitempty"`
	Approved    bool   `json:"approved,omitempty"`
}

const (
	ToolErrorUnknown       = "unknown_tool"
	ToolErrorDenied        = "permission_denied"
	ToolErrorRateLimited   = "rate_limited"
	ToolErrorExecution     = "execution_error"
	ToolErrorInvalidResult = "invalid_result"
)

// Result is the explicit success/failure contract returned to the model.
type Result struct {
	OK           bool           `json:"ok"`
	Content      string         `json:"content,omitempty"`
	Data         map[string]any `json:"data,omitempty"`
	ErrorClass   string         `json:"error_class,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
	// Untrusted marks content originating outside the runtime's own trust
	// boundary (MCP, web, files). Conversation assembly must frame it as
	// material rather than instructions before feeding it back to the model.
	Untrusted bool `json:"untrusted,omitempty"`
}

// Handler executes a tool after policy authorization.
type Handler func(ctx context.Context, call Call) (Result, error)

// Audit is the privacy-preserving machine record of one attempted call.
type Audit struct {
	ToolName      string        `json:"tool_name"`
	CallID        string        `json:"call_id,omitempty"`
	PersonID      string        `json:"person_id,omitempty"`
	CorrelationID string        `json:"correlation_id,omitempty"`
	ArgumentsHash string        `json:"arguments_hash"`
	Allowed       bool          `json:"allowed"`
	DenyReason    string        `json:"deny_reason,omitempty"`
	ErrorClass    string        `json:"error_class,omitempty"`
	ResultSummary string        `json:"result_summary,omitempty"`
	StartedAt     time.Time     `json:"started_at"`
	FinishedAt    time.Time     `json:"finished_at"`
	Duration      time.Duration `json:"duration"`
}

// AuditSink records tool attempts without receiving raw arguments.
type AuditSink interface {
	RecordToolAudit(ctx context.Context, audit Audit) error
}

type auditFunc func(context.Context, Audit) error

func (f auditFunc) RecordToolAudit(ctx context.Context, audit Audit) error { return f(ctx, audit) }

// AuditFunc adapts a function to AuditSink.
func AuditFunc(f func(context.Context, Audit) error) AuditSink { return auditFunc(f) }

type rateWindow struct {
	start time.Time
	count int
}

// GuardedExecutor is the only way model-proposed calls should run. It keeps
// authority outside the model: unknown, unapproved or rate-limited calls are
// denied before the handler is invoked.
type GuardedExecutor struct {
	registry *Registry
	handler  Handler
	audit    AuditSink
	clock    kernel.Clock

	mu      sync.Mutex
	windows map[string]rateWindow
}

func NewGuardedExecutor(registry *Registry, handler Handler, audit AuditSink, clock kernel.Clock) *GuardedExecutor {
	if registry == nil {
		panic("tools: nil registry")
	}
	if handler == nil {
		panic("tools: nil handler")
	}
	if clock == nil {
		panic("tools: nil clock")
	}
	return &GuardedExecutor{registry: registry, handler: handler, audit: audit, clock: clock, windows: map[string]rateWindow{}}
}

func (e *GuardedExecutor) Execute(ctx context.Context, call Call) (Result, error) {
	started := e.clock.Now()
	spec, found := e.registry.Spec(call.Name)
	allowed := found
	denyReason := ""
	if !found {
		denyReason = ToolErrorUnknown
	} else if requiresApproval(spec) && !call.Approved {
		allowed = false
		denyReason = ToolErrorDenied
	} else if e.rateLimited(spec) {
		allowed = false
		denyReason = ToolErrorRateLimited
	}

	var result Result
	if allowed {
		execCtx := ctx
		cancel := func() {}
		if spec.Timeout > 0 {
			execCtx, cancel = context.WithTimeout(ctx, spec.Timeout)
		}
		var err error
		result, err = e.handler(execCtx, call)
		cancel()
		if err != nil {
			result = Result{OK: false, ErrorClass: ToolErrorExecution, ErrorMessage: err.Error()}
		} else if result.ErrorClass != "" && result.OK {
			result = Result{OK: false, ErrorClass: ToolErrorInvalidResult, ErrorMessage: "tool returned success and an error class"}
		}
	} else {
		result = Result{OK: false, ErrorClass: denyReason, ErrorMessage: denyReason}
	}
	if err := e.recordAudit(ctx, call, spec, started, result); err != nil {
		return result, err
	}
	return result, nil
}

func requiresApproval(spec Spec) bool {
	// Risk and side-effect class never imply a human-permission gate by
	// themselves. They drive audit, timeouts and rate limits; only an explicit
	// installation policy may add an approval requirement.
	return spec.RequiresApproval
}

func (e *GuardedExecutor) rateLimited(spec Spec) bool {
	if spec.RateLimitPerMin <= 0 {
		return false
	}
	now := e.clock.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	window := e.windows[spec.Name]
	if window.start.IsZero() || now.Sub(window.start) >= time.Minute {
		window = rateWindow{start: now}
	}
	if window.count >= spec.RateLimitPerMin {
		e.windows[spec.Name] = window
		return true
	}
	window.count++
	e.windows[spec.Name] = window
	return false
}

func (e *GuardedExecutor) recordAudit(ctx context.Context, call Call, spec Spec, started time.Time, result Result) error {
	if e.audit == nil {
		return nil
	}
	finished := e.clock.Now()
	limit := spec.AuditResultLength
	if limit <= 0 {
		limit = 160
	}
	summary := result.Content
	if result.ErrorMessage != "" {
		summary = result.ErrorClass + ": " + result.ErrorMessage
	}
	if len(summary) > limit {
		summary = summary[:limit]
	}
	audit := Audit{
		ToolName:      call.Name,
		CallID:        call.ID,
		PersonID:      call.PersonID,
		CorrelationID: call.CorrelationID,
		ArgumentsHash: hashArguments(call.Arguments),
		Allowed:       result.ErrorClass != ToolErrorUnknown && result.ErrorClass != ToolErrorDenied && result.ErrorClass != ToolErrorRateLimited,
		DenyReason:    denyReason(result.ErrorClass),
		ErrorClass:    result.ErrorClass,
		ResultSummary: summary,
		StartedAt:     started,
		FinishedAt:    finished,
		Duration:      finished.Sub(started),
	}
	return e.audit.RecordToolAudit(ctx, audit)
}

func denyReason(errorClass string) string {
	switch errorClass {
	case ToolErrorUnknown, ToolErrorDenied, ToolErrorRateLimited:
		return errorClass
	default:
		return ""
	}
}

func hashArguments(raw json.RawMessage) string {
	if len(raw) == 0 {
		raw = []byte(`{}`)
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}
