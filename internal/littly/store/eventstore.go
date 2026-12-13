package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrEventConflict means an idempotency key or event id was reused with a
	// different semantic payload. The store never resolves that conflict by
	// overwriting the original observation.
	ErrEventConflict = errors.New("source event conflict")
	// ErrEventNotFound means a revision targets an event that does not exist.
	ErrEventNotFound = errors.New("source event not found")
)

const (
	// RevisionEdit replaces the projected content/payload while preserving the
	// original immutable observation for audit.
	RevisionEdit = "edit"
	// RevisionRetract keeps the record visible for audit but removes it as
	// evidence from normal projections.
	RevisionRetract = "retract"
	// RevisionTombstone hides and blanks the projected content. The immutable
	// record remains in the append-only audit log.
	RevisionTombstone = "tombstone"
)

// EventRevision is one append-only revision event (SPEC §4.1). It is
// deliberately not an update: the original SourceEvent row remains
// byte-for-byte unchanged, and current projections are derived by replaying
// originals plus revisions.
type EventRevision struct {
	ID string `json:"id"`
	// EventID is the immutable source event this revision affects.
	EventID string `json:"event_id"`
	// RevisionSeq is the per-event revision order assigned by the store.
	RevisionSeq int64 `json:"revision_seq,omitempty"`
	// Kind is edit|retract|tombstone.
	Kind string `json:"kind"`
	// Content and Payload are full replacements for edit revisions. A
	// tombstone blanks both in the projection.
	Content string         `json:"content,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
	// Reason explains why the revision exists without requiring the reader to
	// inspect operational logs.
	Reason        string    `json:"reason,omitempty"`
	ActorID       string    `json:"actor_id,omitempty"`
	CorrelationID string    `json:"correlation_id,omitempty"`
	RecordedAt    time.Time `json:"recorded_at"`
	// SourceVersion is the projected event hash after this revision.
	SourceVersion string `json:"source_version,omitempty"`
	// Seq is the global append-only log sequence assigned by the store.
	Seq int64 `json:"seq,omitempty"`
}

// EventQuery selects current source-event projections. AfterChangeSeq is the
// incremental cursor for background jobs: it observes original appends and
// later revisions in one monotonic order.
type EventQuery struct {
	PersonID         string
	ConversationID   string
	ConversationType string
	Channel          string
	ActorID          string
	ParticipantID    string
	Roles            []string
	Kinds            []string
	Since            time.Time
	Until            time.Time
	AfterChangeSeq   int64
	Limit            int
	Ascending        bool
	// IncludeInactive includes retracted and deleted projections. Normal
	// memory/recall callers must leave this false; audit tooling may enable it.
	IncludeInactive bool
}

const (
	WorkPending   = "pending"
	WorkRunning   = "running"
	WorkSucceeded = "succeeded"
	WorkFailed    = "failed"
	WorkAborted   = "aborted"
	WorkEscalated = "escalated"
)

// WorkContract is the bounded execution contract for a long-running or
// externally acting unit of work (SPEC §2). It protects the task from silent
// redefinition: the model may repair a local gap, but only the harness may
// decide whether another attempt is allowed.
type WorkContract struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"`
	Goal           string         `json:"goal"`
	Inputs         []string       `json:"inputs,omitempty"`
	OutputArtifact string         `json:"output_artifact,omitempty"`
	Constraints    []string       `json:"constraints,omitempty"`
	DoneWhen       []string       `json:"done_when,omitempty"`
	BudgetTokens   int64          `json:"budget_tokens,omitempty"`
	RetryCap       int            `json:"retry_cap,omitempty"`
	Retries        int            `json:"retries,omitempty"`
	Escalation     string         `json:"escalation,omitempty"`
	Status         string         `json:"status"`
	CorrelationID  string         `json:"correlation_id,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	CompletedAt    *time.Time     `json:"completed_at,omitempty"`
}

// WorkQuery selects operational work contracts.
type WorkQuery struct {
	Kind   string
	Status string
	Limit  int
}

// ChangeReceipt is the compact, immutable receipt explaining how one work
// attempt produced its artifact (SPEC §15). Sensitive source material should
// be stored by reference/hash rather than copied here.
type ChangeReceipt struct {
	ID             string         `json:"id"`
	WorkUnitID     string         `json:"work_unit_id"`
	CorrelationID  string         `json:"correlation_id,omitempty"`
	ContextSources []string       `json:"context_sources,omitempty"`
	PolicyVersion  string         `json:"policy_version,omitempty"`
	ModelRoute     string         `json:"model_route,omitempty"`
	ToolsUsed      []string       `json:"tools_used,omitempty"`
	Verification   map[string]any `json:"verification,omitempty"`
	Retries        int            `json:"retries,omitempty"`
	CostTokens     int64          `json:"cost_tokens,omitempty"`
	ArtifactRef    string         `json:"artifact_ref,omitempty"`
	RollbackPoint  string         `json:"rollback_point,omitempty"`
	FailureReason  string         `json:"failure_reason,omitempty"`
	Outcome        string         `json:"outcome"`
	CreatedAt      time.Time      `json:"created_at"`
	Seq            int64          `json:"seq,omitempty"`
}

// StoreTx is the write side of one atomic store transaction.
type StoreTx interface {
	// AppendEvents atomically appends original observations inside the
	// surrounding transaction.
	AppendEvents(events ...SourceEvent) ([]SourceEvent, error)
	// AppendRevision atomically appends one revision/tombstone event inside
	// the surrounding transaction.
	AppendRevision(revision EventRevision) (EventRevision, error)
	// PutTurn writes the current operational projection of a conversation turn.
	// Unlike source events, a turn is mutable runtime state; its important
	// facts must still be represented as source events when they become part
	// of what she actually said or did.
	PutTurn(turn ConversationTurn) error
	// PutWorkContract writes the current operational projection of a bounded
	// long-running work unit. The contract itself is mutable state; receipts
	// are append-only history.
	PutWorkContract(contract WorkContract) error
	// AppendWorkReceipt appends one immutable change receipt for a work unit.
	AppendWorkReceipt(receipt ChangeReceipt) error
}

// EventStore is the v3 append-only source-of-truth contract (SPEC §3-§4). Implementations
// may add derived indexes or projections, but they must never expose a write
// path that rewrites an original source event in place.
type EventStore interface {
	// WithTx runs one atomic write transaction across events, revisions and
	// operational turn projections.
	WithTx(ctx context.Context, fn func(StoreTx) error) error
	// AppendEvents atomically appends original observations. Reusing an event
	// id or request key with identical semantics is idempotent; reusing either
	// with different semantics returns ErrEventConflict and writes nothing.
	AppendEvents(ctx context.Context, events ...SourceEvent) ([]SourceEvent, error)
	// AppendRevision atomically appends one revision/tombstone event.
	AppendRevision(ctx context.Context, revision EventRevision) (EventRevision, error)
	// CurrentEvents returns the latest visible projections.
	CurrentEvents(ctx context.Context, q EventQuery) ([]SourceEvent, error)
	// CurrentEvent returns one latest projection, including inactive states.
	CurrentEvent(ctx context.Context, id string) (SourceEvent, bool, error)
	// RawEvent returns the original immutable observation, before revisions.
	RawEvent(ctx context.Context, id string) (SourceEvent, bool, error)
	// Revisions returns the append-only revision history for one event.
	Revisions(ctx context.Context, eventID string) ([]EventRevision, error)
	// LatestChangeSeq returns the greatest global append-only log sequence.
	LatestChangeSeq(ctx context.Context) (int64, error)
	// Turn returns one operational conversation-turn projection.
	Turn(ctx context.Context, id string) (ConversationTurn, bool, error)
	// Turns returns matching operational conversation-turn projections.
	Turns(ctx context.Context, q TurnQuery) ([]ConversationTurn, error)
	// WorkContract returns one operational work contract.
	WorkContract(ctx context.Context, id string) (WorkContract, bool, error)
	// WorkContracts returns matching operational work contracts.
	WorkContracts(ctx context.Context, q WorkQuery) ([]WorkContract, error)
	// WorkReceipts returns the immutable receipt history for one work unit.
	WorkReceipts(ctx context.Context, workUnitID string) ([]ChangeReceipt, error)
}

func validateSourceEvent(ev SourceEvent) error {
	if ev.ID == "" {
		return fmt.Errorf("source event id is required")
	}
	if ev.PersonID == "" {
		return fmt.Errorf("source event %q person id is required", ev.ID)
	}
	if ev.Kind == "" {
		return fmt.Errorf("source event %q kind is required", ev.ID)
	}
	if ev.Role == "" {
		return fmt.Errorf("source event %q role is required", ev.ID)
	}
	if ev.RecordedAt.IsZero() {
		return fmt.Errorf("source event %q recorded_at is required", ev.ID)
	}
	switch ev.TimePrecision {
	case PrecisionExact, PrecisionMinute, PrecisionHour, PrecisionDay, PrecisionUnknown:
	default:
		return fmt.Errorf("source event %q time precision %q is invalid", ev.ID, ev.TimePrecision)
	}
	if ev.OccurredAt.IsZero() && ev.TimePrecision != PrecisionUnknown {
		return fmt.Errorf("source event %q occurred_at is required unless time precision is unknown", ev.ID)
	}
	return nil
}

func normalizeSourceEvent(ev SourceEvent) SourceEvent {
	if ev.LifecycleStatus == "" {
		ev.LifecycleStatus = EventActive
	}
	if ev.AudienceScope == "" {
		ev.AudienceScope = AudienceUnknownScope
	}
	if ev.TimePrecision == "" {
		ev.TimePrecision = "exact"
	}
	if ev.Payload == nil {
		ev.Payload = map[string]any{}
	}
	if ev.SubjectIDs == nil {
		ev.SubjectIDs = []string{}
	}
	if ev.ParticipantIDs == nil {
		ev.ParticipantIDs = []string{}
	}
	if ev.AudiencePeopleIDs == nil {
		ev.AudiencePeopleIDs = []string{}
	}
	ev.SourceVersion = SourceVersion(ev)
	return ev
}

func validateRevision(rev EventRevision) error {
	if rev.ID == "" {
		return fmt.Errorf("revision id is required")
	}
	if rev.EventID == "" {
		return fmt.Errorf("revision %q event id is required", rev.ID)
	}
	switch rev.Kind {
	case RevisionEdit, RevisionRetract, RevisionTombstone:
	default:
		return fmt.Errorf("revision %q kind %q is invalid", rev.ID, rev.Kind)
	}
	if rev.RecordedAt.IsZero() {
		return fmt.Errorf("revision %q recorded_at is required", rev.ID)
	}
	return nil
}
