package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// The source archive is the append-only record of what actually happened:
// messages, tool results, whispers and the events a heartbeat produced. It is
// separate from the runtime state blob because the blob is rewritten in full
// on every write, and a lifetime of conversation must not make every ordinary
// write cost the size of the whole history.
//
// The archive is the online authority for source events and turn lifecycle.
// Derived records (memories, person cards, summaries) keep pointing at the
// stable event ids stored here.

// Audience scopes describe who may hear a source event. They are deliberately
// separate from the person identity: a private chat and a group chat can hold
// the same person, and the difference decides whether the content may ever be
// repeated to somebody else.
const (
	// AudienceAgentPrivate is Littly's own inner material: whispers, unshared
	// reflections. It is never disclosed outward.
	AudienceAgentPrivate = "agent_private"
	// AudienceDyadPrivate is what one person entrusted to her in private.
	AudienceDyadPrivate = "dyad_private"
	// AudienceGroupShared happened inside one group and stays inside it.
	AudienceGroupShared = "group_shared"
	// AudienceAgentPublic is public knowledge or content she published.
	AudienceAgentPublic = "agent_public"
	// AudienceUnknownScope is legacy material with no reliable audience. It
	// stays internal; nothing is upgraded to public on a guess.
	AudienceUnknownScope = "unknown_scope"
)

// Source event kinds.
const (
	// EventKindMessage is a human or assistant message.
	EventKindMessage = "message"
	// EventKindToolResult is an executed tool call with its receipt.
	EventKindToolResult = "tool_result"
	// EventKindWhisper is one of her own private thoughts.
	EventKindWhisper = "whisper"
	// EventKindDiary is a first-person daily projection derived from source events.
	EventKindDiary = "diary"
	// EventKindHeartbeat is a wake decision and what it did.
	EventKindHeartbeat = "heartbeat"
	// EventKindActivity is an activity she started or finished.
	EventKindActivity = "activity"
	// EventKindAudit is an explicit privileged-access audit record.
	EventKindAudit = "audit"
	// EventKindMemoryProjection records one validated derived memory artifact.
	// The memory still cites its original evidence; this event makes the derived
	// index itself replayable instead of a second undocumented truth.
	EventKindMemoryProjection = "memory_projection"
	// EventKindKnowledgeIngest records an external knowledge document/span intake.
	EventKindKnowledgeIngest = "knowledge_ingest"
	// EventKindGrowthObservation records reflective evidence that did not yet
	// become stable self-understanding.
	EventKindGrowthObservation = "growth_observation"
)

// Source event lifecycle states.
const (
	// EventActive is the normal state.
	EventActive = "active"
	// EventEdited means the content changed; dependents must be re-derived.
	EventEdited = "edited"
	// EventRetracted means the author withdrew it; the content stays for
	// history but is no longer evidence.
	EventRetracted = "retracted"
	// EventDeleted means the payload was erased.
	EventDeleted = "deleted"
)

// Turn statuses describe one response lifecycle.
const (
	// TurnProcessing means the request was accepted and the answer is not
	// finished yet.
	TurnProcessing = "processing"
	// TurnCompleted means an answer was generated and recorded.
	TurnCompleted = "completed"
	// TurnNoReply means she decided not to answer. It is a valid outcome.
	TurnNoReply = "no_reply"
	// TurnFailed means generation failed. No answer exists.
	TurnFailed = "failed"
	// TurnInterrupted means the process stopped while the turn was open.
	TurnInterrupted = "interrupted"
)

// Delivery states separate "she produced an answer" from "the platform
// accepted it". A generated reply that never reached anybody is a delivered
// reply only once a receipt says so.
const (
	// DeliveryNotAttempted means no send was tried yet.
	DeliveryNotAttempted = "not_attempted"
	// DeliverySent means the platform accepted the message.
	DeliverySent = "sent"
	// DeliveryFailed means the send was attempted and rejected.
	DeliveryFailed = "failed"
	// DeliveryUnknown means the platform gave no usable receipt.
	DeliveryUnknown = "unknown"
)

// Failure classes recorded on a failed turn.
const (
	FailureModel       = "model_error"
	FailureTool        = "tool_error"
	FailurePersistence = "persistence_error"
	FailureContext     = "context_error"
	FailureCancelled   = "cancelled"
	FailureUnknown     = "unknown_error"
)

// SourceEvent is one immutable observation with its provenance.
type SourceEvent struct {
	ID       string `json:"id"`
	PersonID string `json:"person_id"`
	// ConversationID groups events that belong to one conversation.
	ConversationID string `json:"conversation_id"`
	// ConversationType is private|group|thread|web|internal.
	ConversationType string `json:"conversation_type,omitempty"`
	Channel          string `json:"channel,omitempty"`
	// ActorID is who produced the event. It is never the same field as the
	// people the event is about.
	ActorID string `json:"actor_id,omitempty"`
	// SubjectIDs are the people the event talks about.
	SubjectIDs []string `json:"subject_ids,omitempty"`
	// ParticipantIDs are everyone who was present.
	ParticipantIDs []string `json:"participant_ids,omitempty"`
	// AudienceScope decides who the event may be repeated to.
	AudienceScope string `json:"audience_scope,omitempty"`
	// AudiencePeopleIDs names the specific dyad for a dyad_private event.
	AudiencePeopleIDs []string `json:"audience_people_ids,omitempty"`
	// Role is user|assistant|system|tool.
	Role string `json:"role,omitempty"`
	// Kind is one of the EventKind* values.
	Kind string `json:"kind,omitempty"`
	// Content is the original text. It is never rewritten in place.
	Content string `json:"content,omitempty"`
	// Payload carries structured results for non-text events.
	Payload map[string]any `json:"payload,omitempty"`
	// OccurredAt is when it happened. RecordedAt is when we learned it.
	OccurredAt time.Time `json:"occurred_at"`
	RecordedAt time.Time `json:"recorded_at"`
	// TimePrecision states how exact OccurredAt is.
	TimePrecision string `json:"time_precision,omitempty"`
	// SourceVersion is the content hash of the event body.
	SourceVersion string `json:"source_version,omitempty"`
	// LifecycleStatus is one of the Event* values.
	LifecycleStatus string `json:"lifecycle_status,omitempty"`
	// TurnID links the event to the turn lifecycle it belongs to.
	TurnID string `json:"turn_id,omitempty"`
	// ReplyTo links a reply to the event it answers.
	ReplyTo string `json:"reply_to,omitempty"`
	// ExternalID is the platform's own message id, when it has one.
	ExternalID string `json:"external_id,omitempty"`
	// Seq is the archive-assigned write order of the original observation. It
	// never changes when a later revision is appended.
	Seq int64 `json:"seq,omitempty"`
	// ChangeSeq is the archive sequence of the newest original/revision record
	// affecting the current projection. Incremental consumers use it as their
	// cursor so edits and tombstones cannot be missed.
	ChangeSeq int64 `json:"change_seq,omitempty"`
	// RequestKey is the stable idempotency key supplied by the inbound transport
	// or work unit. Empty means no request-level deduplication was requested.
	RequestKey string `json:"request_key,omitempty"`
	// CorrelationID joins this event to prompts, tool calls, delivery attempts
	// and job receipts. It is operational metadata and must not be rendered as
	// part of her first-person experience.
	CorrelationID string `json:"correlation_id,omitempty"`
	// PeerID is the conversation partner the event belongs to: the person
	// who spoke, or the person she was talking to. It is not the actor.
	PeerID string `json:"peer_id,omitempty"`
}

// ConversationTurn is the lifecycle of one response.
type ConversationTurn struct {
	TurnID string `json:"turn_id"`
	// PersonID scopes the turn to one instance.
	PersonID         string `json:"person_id,omitempty"`
	ConversationID   string `json:"conversation_id"`
	ConversationType string `json:"conversation_type,omitempty"`
	Channel          string `json:"channel,omitempty"`
	// ActorID is who spoke.
	ActorID string `json:"actor_id,omitempty"`
	// AudienceID is who she was talking to. Empty for a group.
	AudienceID string `json:"audience_id,omitempty"`
	// RequestEventID is the source event that started this turn. A retry
	// points at the same request event so the human input is never appended
	// twice.
	RequestEventID string `json:"request_event_id,omitempty"`
	// AssistantEventID is the answer, once one exists.
	AssistantEventID string `json:"assistant_event_id,omitempty"`
	// Status is one of the Turn* values.
	Status string `json:"status"`
	// StartedAt and FinishedAt bound the turn.
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// RetryOf points at the turn this one retries.
	RetryOf string `json:"retry_of,omitempty"`
	// Attempt counts retries of the same request event.
	Attempt int `json:"attempt,omitempty"`
	// FailureClass and FailureMessage explain a failed turn.
	FailureClass   string `json:"failure_class,omitempty"`
	FailureMessage string `json:"failure_message,omitempty"`
	// DeliveryState separates generation from delivery.
	DeliveryState string `json:"delivery_state,omitempty"`
	// DeliveryError explains a failed delivery.
	DeliveryError string `json:"delivery_error,omitempty"`
	// DeliveryAttempts counts channel attempts separately from model retries.
	DeliveryAttempts int `json:"delivery_attempts,omitempty"`
	// NextDeliveryAt is the durable backoff cursor for retryable delivery states.
	NextDeliveryAt *time.Time `json:"next_delivery_at,omitempty"`
	// DecisionID links the reply decision that produced this turn.
	DecisionID string `json:"decision_id,omitempty"`
	// CorrelationID joins the turn to prompts, tool calls, delivery attempts
	// and receipts. It is operational metadata, not model-facing narrative.
	CorrelationID string `json:"correlation_id,omitempty"`
}

// ArchiveQuery selects source events.
type ArchiveQuery struct {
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
	// AfterSeq returns only events written after this archive sequence. It is
	// the incremental cursor for background passes; zero means from the start.
	AfterSeq int64
	// Limit caps the number of returned rows. Zero means no cap.
	Limit int
	// Ascending returns the oldest rows first.
	Ascending bool
}

// TurnQuery selects turns.
type TurnQuery struct {
	PersonID       string
	ConversationID string
	// RequestEventID selects every attempt at one request.
	RequestEventID string
	Status         string
	Since          time.Time
	Until          time.Time
	Limit          int
	Ascending      bool
}

// ArchiveTx is the write side of one archive transaction.
type ArchiveTx interface {
	// AppendEvent adds one source event. The id must be unique.
	AppendEvent(ev SourceEvent) error
	// PutTurn writes a turn, replacing any earlier version of the same id.
	PutTurn(t ConversationTurn) error
}

// Archive is the durable source-event and turn-lifecycle store.
type Archive interface {
	// WithTx runs fn inside one transaction. Either every write in fn lands
	// or none of them do.
	WithTx(ctx context.Context, fn func(ArchiveTx) error) error
	// Events returns the matching source events.
	Events(ctx context.Context, q ArchiveQuery) ([]SourceEvent, error)
	// Event returns one source event.
	Event(ctx context.Context, id string) (SourceEvent, bool, error)
	// Turn returns one turn.
	Turn(ctx context.Context, id string) (ConversationTurn, bool, error)
	// Turns returns the matching turns.
	Turns(ctx context.Context, q TurnQuery) ([]ConversationTurn, error)
	// ConversationType reports the type of a conversation, so a group is
	// never mistaken for a private chat just because nobody said so.
	ConversationType(ctx context.Context, personID, conversationID string) (string, bool, error)
	// UpdateEvent rewrites the content of one source event and recomputes
	// its source version. The previous version is not kept: the event is the
	// record of what was said, and an edit replaces it. Dependents detect
	// the change through the new source version.
	UpdateEvent(ctx context.Context, id, content string) (SourceEvent, error)
	// SetEventStatus changes the lifecycle of one source event: edited,
	// retracted or deleted. A retracted event stays readable for history but
	// is no longer evidence.
	SetEventStatus(ctx context.Context, id, status string) error
}

// SourceVersion computes the content hash of a source event. Two events with
// the same version carry the same content; a changed body changes the hash,
// which is what makes dependents detectable as stale.
//
// The field list matches MessageSourceVersion so a message and the source
// event it produced agree on one hash and can never drift apart.
func SourceVersion(ev SourceEvent) string {
	raw, _ := json.Marshal([]any{
		ev.ID, ev.ActorID, ev.PeerID, ev.Channel, ev.ConversationID, ev.Role, ev.Content,
		ev.OccurredAt.UTC().Format(time.RFC3339Nano),
	})
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

// MessageSourceVersion computes the source hash of a message the way the
// archive and the Dream checkpoint agree on. It lives here so both sides use
// one function and can never drift apart.
func MessageSourceVersion(m Message) string {
	raw, _ := json.Marshal([]any{
		m.ID, m.PeopleID, m.Channel, m.ConversationID, m.Role, m.Content,
		m.At.UTC().Format(time.RFC3339Nano),
	})
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

// AudienceScopeFor decides the audience scope of a conversation event. A group
// stays inside the group; a private chat is a dyad secret; the agent's own
// inner material is agent private.
func AudienceScopeFor(conversationType string, audiencePeopleIDs []string) string {
	switch strings.ToLower(strings.TrimSpace(conversationType)) {
	case "group", "thread":
		return AudienceGroupShared
	case "private", "web", "":
		if len(audiencePeopleIDs) == 1 {
			return AudienceDyadPrivate
		}
		return AudienceUnknownScope
	default:
		return AudienceUnknownScope
	}
}

// AsMessage projects a source event back onto the message shape the prompt
// and the console already understand.
//
// PeopleID is the conversation peer, not the actor. The assistant's own
// replies belong to the conversation she had with that person, and the
// history windows filter by that peer.
//
// The projection is faithful: an origin, a time precision or a source version
// that was never set stays unset. A projection that invents a default would
// change the hash of a message and make a valid history summary look stale.
func (ev SourceEvent) AsMessage() Message {
	people := ev.PeerID
	if people == "" {
		people = ev.ActorID
	}
	origin, ok := payloadString(ev.Payload, "origin")
	if !ok {
		origin = MessageOriginUnknown
	}
	precision, ok := payloadString(ev.Payload, "time_precision")
	if !ok {
		precision = ev.TimePrecision
	}
	return Message{
		ID:               ev.ID,
		Seq:              ev.Seq,
		ConversationID:   ev.ConversationID,
		ConversationType: ev.ConversationType,
		Channel:          ev.Channel,
		PeopleID:         people,
		Role:             ev.Role,
		Content:          ev.Content,
		At:               ev.OccurredAt,
		Origin:           origin,
		OriginTimezone:   payloadStringOr(ev.Payload, "origin_timezone", ""),
		TimePrecision:    precision,
		SourceVersion:    ev.SourceVersion,
		ExternalID:       ev.ExternalID,
		ReplyTo:          ev.ReplyTo,
		Direction:        directionFor(ev.Role),
	}
}

// payloadString reads a string from an event payload and reports whether the
// key was present at all.
func payloadString(payload map[string]any, key string) (string, bool) {
	if payload == nil {
		return "", false
	}
	v, ok := payload[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func payloadStringOr(payload map[string]any, key, fallback string) string {
	if s, ok := payloadString(payload, key); ok {
		return s
	}
	return fallback
}

func directionFor(role string) string {
	switch role {
	case "user":
		return "inbound"
	case "assistant", "system", "tool":
		return "outbound"
	default:
		return ""
	}
}

func stringOr(v any, fallback string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}

// ---------------------------------------------------------------------------
// File archive
// ---------------------------------------------------------------------------

// FileArchive keeps the source archive in an append-only JSON-lines file. It
// is the local, database-free mode: the file is the authority, writes append
// instead of rewriting, and a torn trailing line is ignored on load.
type FileArchive struct {
	mu     sync.RWMutex
	dir    string
	path   string
	events map[string]SourceEvent
	order  []string
	turns  map[string]ConversationTurn
	// seq is the monotonic write counter. It is the archive's own ordering,
	// not something the caller supplies, so two events written in the same
	// instant still have a defined order.
	seq int64
}

type archiveRecord struct {
	Type string          `json:"t"`
	Body json.RawMessage `json:"v"`
}

// NewFileArchive opens or creates the archive in dir.
func NewFileArchive(dir string) (*FileArchive, error) {
	if dir == "" {
		return nil, fmt.Errorf("archive dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	a := &FileArchive{
		dir:    dir,
		path:   filepath.Join(dir, "log.jsonl"),
		events: map[string]SourceEvent{},
		turns:  map[string]ConversationTurn{},
	}
	if err := a.load(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *FileArchive) load() error {
	raw, err := os.ReadFile(a.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec archiveRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// A torn trailing line is expected after a crash mid-append.
			continue
		}
		switch rec.Type {
		case "e":
			var ev SourceEvent
			if err := json.Unmarshal(rec.Body, &ev); err != nil || ev.ID == "" {
				continue
			}
			a.seq++
			ev.Seq = a.seq
			a.putEvent(ev)
		case "r":
			var t ConversationTurn
			if err := json.Unmarshal(rec.Body, &t); err != nil || t.TurnID == "" {
				continue
			}
			a.turns[t.TurnID] = t
		}
	}
	return nil
}

func (a *FileArchive) putEvent(ev SourceEvent) {
	if _, ok := a.events[ev.ID]; !ok {
		a.order = append(a.order, ev.ID)
	}
	a.events[ev.ID] = ev
	// The write order is the archive's own sequence. Two events written in
	// the same instant still have a defined order, and an event that is
	// rewritten keeps its place.
	sort.SliceStable(a.order, func(i, j int) bool {
		li, lj := a.events[a.order[i]], a.events[a.order[j]]
		if li.Seq != lj.Seq {
			return li.Seq < lj.Seq
		}
		return li.ID < lj.ID
	})
}

// WithTx appends every record of fn in one write, then syncs. A crash before
// the sync leaves the previous log intact.
func (a *FileArchive) WithTx(ctx context.Context, fn func(ArchiveTx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.RLock()
	base := a.seq
	a.mu.RUnlock()
	tx := &fileArchiveTx{base: base}
	if err := fn(tx); err != nil {
		return err
	}
	if len(tx.events) == 0 && len(tx.turns) == 0 {
		return nil
	}
	var buf strings.Builder
	for _, ev := range tx.events {
		body, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		rec, err := json.Marshal(archiveRecord{Type: "e", Body: body})
		if err != nil {
			return err
		}
		buf.Write(rec)
		buf.WriteByte('\n')
	}
	for _, t := range tx.turns {
		body, err := json.Marshal(t)
		if err != nil {
			return err
		}
		rec, err := json.Marshal(archiveRecord{Type: "r", Body: body})
		if err != nil {
			return err
		}
		buf.Write(rec)
		buf.WriteByte('\n')
	}
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(buf.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	a.mu.Lock()
	for _, ev := range tx.events {
		a.putEvent(ev)
	}
	for _, t := range tx.turns {
		a.turns[t.TurnID] = t
	}
	if tx.next > a.seq {
		a.seq = tx.next
	}
	a.mu.Unlock()
	return nil
}

type fileArchiveTx struct {
	events []SourceEvent
	turns  []ConversationTurn
	// base is the sequence the transaction continues from.
	base int64
	// next is the sequence the next written event receives.
	next int64
}

func (t *fileArchiveTx) AppendEvent(ev SourceEvent) error {
	if strings.TrimSpace(ev.ID) == "" {
		return errors.New("source event id is required")
	}
	// The archive owns the source version and the lifecycle default. A caller
	// that forgets them would store an event no dependent could validate.
	if ev.LifecycleStatus == "" {
		ev.LifecycleStatus = EventActive
	}
	ev.SourceVersion = SourceVersion(ev)
	if t.next == 0 {
		t.next = t.base
	}
	t.next++
	ev.Seq = t.next
	t.events = append(t.events, ev)
	return nil
}
func (t *fileArchiveTx) PutTurn(turn ConversationTurn) error {
	if strings.TrimSpace(turn.TurnID) == "" {
		return errors.New("turn id is required")
	}
	t.turns = append(t.turns, turn)
	return nil
}

// Events returns the matching source events, newest first unless the query
// asks for ascending order.
func (a *FileArchive) Events(ctx context.Context, q ArchiveQuery) ([]SourceEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]SourceEvent, 0, len(a.order))
	for _, id := range a.order {
		ev := a.events[id]
		if !matchEvent(ev, q) {
			continue
		}
		out = append(out, ev)
	}
	if q.Ascending {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Seq != out[j].Seq {
				return out[i].Seq < out[j].Seq
			}
			return out[i].ID < out[j].ID
		})
	} else {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Seq != out[j].Seq {
				return out[i].Seq > out[j].Seq
			}
			return out[i].ID > out[j].ID
		})
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

// Event returns one source event.
func (a *FileArchive) Event(ctx context.Context, id string) (SourceEvent, bool, error) {
	if err := ctx.Err(); err != nil {
		return SourceEvent{}, false, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	ev, ok := a.events[id]
	return ev, ok, nil
}

// Turn returns one turn.
func (a *FileArchive) Turn(ctx context.Context, id string) (ConversationTurn, bool, error) {
	if err := ctx.Err(); err != nil {
		return ConversationTurn{}, false, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.turns[id]
	return t, ok, nil
}

// Turns returns the matching turns.
func (a *FileArchive) Turns(ctx context.Context, q TurnQuery) ([]ConversationTurn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]ConversationTurn, 0, len(a.turns))
	for _, t := range a.turns {
		if !matchTurn(t, q) {
			continue
		}
		out = append(out, t)
	}
	if q.Ascending {
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	} else {
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func matchEvent(ev SourceEvent, q ArchiveQuery) bool {
	if q.PersonID != "" && ev.PersonID != q.PersonID {
		return false
	}
	if q.ConversationID != "" && ev.ConversationID != q.ConversationID {
		return false
	}
	if q.ConversationType != "" && ev.ConversationType != q.ConversationType {
		return false
	}
	if q.Channel != "" && ev.Channel != q.Channel {
		return false
	}
	if q.ActorID != "" && ev.ActorID != q.ActorID && ev.PeerID != q.ActorID {
		return false
	}
	if q.ParticipantID != "" && !containsString(ev.ParticipantIDs, q.ParticipantID) {
		return false
	}
	if len(q.Roles) > 0 && !containsString(q.Roles, ev.Role) {
		return false
	}
	if len(q.Kinds) > 0 && !containsString(q.Kinds, ev.Kind) {
		return false
	}
	if q.AfterSeq > 0 && ev.Seq <= q.AfterSeq {
		return false
	}
	if !q.Since.IsZero() && ev.RecordedAt.Before(q.Since) {
		return false
	}
	if !q.Until.IsZero() && ev.RecordedAt.After(q.Until) {
		return false
	}
	return true
}

func matchTurn(t ConversationTurn, q TurnQuery) bool {
	if q.PersonID != "" && t.PersonID != q.PersonID {
		return false
	}
	if q.ConversationID != "" && t.ConversationID != q.ConversationID {
		return false
	}
	if q.RequestEventID != "" && t.RequestEventID != q.RequestEventID {
		return false
	}
	if q.Status != "" && t.Status != q.Status {
		return false
	}
	if !q.Since.IsZero() && t.StartedAt.Before(q.Since) {
		return false
	}
	if !q.Until.IsZero() && t.StartedAt.After(q.Until) {
		return false
	}
	return true
}

func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// ConversationType reports the type of a conversation.
func (a *FileArchive) ConversationType(ctx context.Context, personID, conversationID string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, id := range a.order {
		ev := a.events[id]
		if ev.ConversationID != conversationID {
			continue
		}
		if personID != "" && ev.PersonID != personID {
			continue
		}
		if ev.ConversationType == "" {
			continue
		}
		return ev.ConversationType, true, nil
	}
	return "", false, nil
}

// UpdateEvent rewrites the content of one source event.
//
// Callers must re-derive dependents: the event's source version changes but its
// archive position does not, so background passes that scan incrementally will
// only see the edit after the derivation state is invalidated.
func (a *FileArchive) UpdateEvent(ctx context.Context, id, content string) (SourceEvent, error) {
	if err := ctx.Err(); err != nil {
		return SourceEvent{}, err
	}
	a.mu.Lock()
	ev, ok := a.events[id]
	if !ok {
		a.mu.Unlock()
		return SourceEvent{}, fmt.Errorf("source event %s not found", id)
	}
	ev.Content = content
	ev.SourceVersion = SourceVersion(ev)
	ev.LifecycleStatus = EventEdited
	a.events[id] = ev
	a.mu.Unlock()
	if err := a.appendRecords([]archiveRecord{{Type: "e", Body: mustJSON(ev)}}); err != nil {
		return SourceEvent{}, err
	}
	return ev, nil
}

// SetEventStatus changes the lifecycle of one source event.
func (a *FileArchive) SetEventStatus(ctx context.Context, id, status string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	ev, ok := a.events[id]
	if !ok {
		a.mu.Unlock()
		return fmt.Errorf("source event %s not found", id)
	}
	ev.LifecycleStatus = status
	a.events[id] = ev
	a.mu.Unlock()
	return a.appendRecords([]archiveRecord{{Type: "e", Body: mustJSON(ev)}})
}

// appendRecords writes one or more records to the log and syncs.
func (a *FileArchive) appendRecords(records []archiveRecord) error {
	if len(records) == 0 {
		return nil
	}
	var buf strings.Builder
	for _, rec := range records {
		line, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(buf.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// SourceVersionOfIDs hashes a set of source event ids into one stable version.
// It is used where the evidence is a group of events rather than one.
func SourceVersionOfIDs(ids []string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	raw, _ := json.Marshal(sorted)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}
