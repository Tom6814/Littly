package store

import "time"

const SchemaVersion = 2

// Message origins classify where a message came from. The origin decides
// whether a message counts as a real human exchange. Background tasks, model
// turns, whispers and tool activity must never advance a human baseline.
const (
	// MessageOriginHuman is a message a person typed or sent in real time.
	MessageOriginHuman = "human"
	// MessageOriginImported is history imported from elsewhere. Its record
	// time is not the occurrence time unless OccurredAt is set.
	MessageOriginImported = "imported"
	// MessageOriginSynthetic is a system-composed message.
	MessageOriginSynthetic = "synthetic"
	// MessageOriginAuto is an automatic or proactive delivery.
	MessageOriginAuto = "auto"
	// MessageOriginBackground is output of a background task.
	MessageOriginBackground = "background"
	// MessageOriginUnknown is used when the origin cannot be established.
	MessageOriginUnknown = "unknown"
)

// Time precision describes how exact a stored instant is. It is never
// upgraded without evidence: a date-only fact stays date-only.
const (
	PrecisionExact   = "exact"
	PrecisionMinute  = "minute"
	PrecisionHour    = "hour"
	PrecisionDay     = "day"
	PrecisionUnknown = "unknown"
)

// NormalizeMessageOrigin maps a stored origin onto a known class. Legacy rows
// carry no origin: a user-authored inbound message is treated as human input,
// everything else is system output. Nothing is invented from a timestamp.
func NormalizeMessageOrigin(origin string) string {
	switch origin {
	case MessageOriginHuman, MessageOriginImported, MessageOriginSynthetic, MessageOriginAuto, MessageOriginBackground:
		return origin
	case MessageOriginUnknown:
		return MessageOriginUnknown
	case "":
		return MessageOriginUnknown
	default:
		return MessageOriginUnknown
	}
}

type Person struct {
	ID                string     `json:"id"`
	DisplayName       string     `json:"display_name"`
	Nickname          string     `json:"nickname"`
	Timezone          string     `json:"timezone"`
	Channel           string     `json:"channel"` // primary contact channel (web/snowluma)
	ExternalID        string     `json:"external_id"`
	Aliases           []string   `json:"aliases"`
	Tier              string     `json:"tier"` // stranger|acquaintance|friend|intimate|blocked|archived
	Relationship      string     `json:"relationship"`
	Closeness         int        `json:"closeness"`
	Important         bool       `json:"important"`
	Brief             string     `json:"brief"`
	CardPath          string     `json:"card_path"`
	CardMode          string     `json:"card_mode"` // full|summary|archived
	Notes             string     `json:"notes"`
	Boundaries        string     `json:"boundaries"`
	InteractionCount  int        `json:"interaction_count"`
	LastInteractionAt *time.Time `json:"last_interaction_at,omitempty"`
	// LastHumanInteractionAt is the last real human exchange with this
	// identity. Background tasks and system messages never advance it.
	LastHumanInteractionAt *time.Time `json:"last_human_interaction_at,omitempty"`
	// LastHumanChannel records where that human exchange happened.
	LastHumanChannel string `json:"last_human_channel,omitempty"`
	// Timezone is the identity's own zone when it is explicitly configured.
	// An empty value means "unknown", never "the server's zone".
	TimezoneExplicit bool       `json:"timezone_explicit,omitempty"`
	ArchivedAt       *time.Time `json:"archived_at,omitempty"`
	ArchiveReason    string     `json:"archive_reason"`
	RestoredAt       *time.Time `json:"restored_at,omitempty"`
	RestoreCount     int        `json:"restore_count"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type Memory struct {
	ID         string    `json:"id"`
	Domain     string    `json:"domain"` // life|feelings|thoughts|plans|knowledge|routines
	Kind       string    `json:"kind"`   // episodic|semantic|social|reflection
	Title      string    `json:"title"`
	Body       string    `json:"body"`
	EventTime  time.Time `json:"event_time"`           // when it happened
	KnownTime  time.Time `json:"known_time,omitempty"` // when she learned it
	RecordTime time.Time `json:"record_time"`
	// TargetTime is a planned or promised time. It is not an occurrence and
	// never replaces EventTime.
	TargetTime *time.Time `json:"target_time,omitempty"`
	// ValidFrom and ValidUntil bound a state that was true during an
	// interval. A past plan is a past plan, not a completed fact.
	ValidFrom  *time.Time `json:"valid_from,omitempty"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	// TimePrecision states how exact EventTime is. "unknown" keeps the fact
	// honest instead of inventing a precise moment.
	TimePrecision string `json:"time_precision,omitempty"`
	// EventTimeKnown is false when the occurrence time is genuinely unknown.
	// A record time is never promoted to an occurrence time.
	EventTimeKnown     bool      `json:"event_time_known,omitempty"`
	Importance         int       `json:"importance"` // 1..5
	Visibility         string    `json:"visibility"` // public|relationship|private
	VisibilityPeopleID string    `json:"visibility_people_id,omitempty"`
	Emotion            string    `json:"emotion"`
	PeopleIDs          []string  `json:"people_ids"`
	Source             string    `json:"source"`
	SourceIDs          []string  `json:"source_ids,omitempty"`
	SourceVersion      string    `json:"source_version,omitempty"`
	VaultPath          string    `json:"vault_path"`
	Version            int       `json:"version,omitempty"`
	Status             string    `json:"status,omitempty"` // active|superseded|retracted|invalidated|expired
	SupersededBy       string    `json:"superseded_by,omitempty"`
	Assertion          string    `json:"assertion,omitempty"` // event|user_statement|other_statement|agent_feeling|inference|plan|promise
	Confidence         float64   `json:"confidence,omitempty"`
	Uncertainty        string    `json:"uncertainty,omitempty"`
	DerivedFrom        []string  `json:"derived_from,omitempty"`
	ConflictWith       []string  `json:"conflict_with,omitempty"`
	UpdatedAt          time.Time `json:"updated_at,omitempty"`
}

type Activity struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"` // learn|research|organize|write|create|maintain|social|rest
	Title       string     `json:"title"`
	Detail      string     `json:"detail"`
	Status      string     `json:"status"` // planned|running|paused|done|failed|cancelled
	Progress    int        `json:"progress"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	Summary     string     `json:"summary"`
	ArtifactIDs []string   `json:"artifact_ids"`
	GoalID      string     `json:"goal_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type Artifact struct {
	ID         string    `json:"id"`
	ActivityID string    `json:"activity_id,omitempty"`
	Kind       string    `json:"kind"` // file|doc|note|image|post|project
	Title      string    `json:"title"`
	Path       string    `json:"path"`
	Mime       string    `json:"mime"`
	Bytes      int64     `json:"bytes"`
	CreatedAt  time.Time `json:"created_at"`
}

type Approval struct {
	ID         string     `json:"id"`
	Command    string     `json:"command"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // pending|executing|approved|denied|failed|unknown
	Output     string     `json:"output,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

type Heartbeat struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"` // self|manual
	DueAt         time.Time      `json:"due_at"`
	Reason        string         `json:"reason"`
	Status        string         `json:"status"` // pending|fired|cancelled|superseded|missed|expired
	NoopCount     int            `json:"noop_count"`
	LifetimeUntil *time.Time     `json:"lifetime_until,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	FiredAt       *time.Time     `json:"fired_at,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}

type HeartbeatRun struct {
	ID               string     `json:"id"`
	HeartbeatID      string     `json:"heartbeat_id,omitempty"`
	Kind             string     `json:"kind"` // self|fallback|event|manual
	StartedAt        time.Time  `json:"started_at"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
	Outcome          string     `json:"outcome"` // living|progress|done|blocked|resting|needs_attention|noop|interrupted|error
	Notify           *bool      `json:"notify,omitempty"`
	Summary          string     `json:"summary"`
	ModelTurns       int        `json:"model_turns"`
	NextDueAt        *time.Time `json:"next_due_at,omitempty"`
	NextReason       string     `json:"next_reason"`
	Error            string     `json:"error"`
	PrivateAccess    bool       `json:"private_access,omitempty"`
	NotifySuppressed bool       `json:"notify_suppressed,omitempty"`
}

type ReplyDecision struct {
	ID         string         `json:"id"`
	PeopleID   string         `json:"people_id"`
	Channel    string         `json:"channel"`
	InboundRef string         `json:"inbound_ref"`
	ReceivedAt time.Time      `json:"received_at"`
	Factors    map[string]any `json:"factors"`
	Action     string         `json:"action"` // immediate|short|later|no_reply|explain_later
	Reason     string         `json:"reason"`
	DecidedAt  time.Time      `json:"decided_at"`
	SentAt     *time.Time     `json:"sent_at,omitempty"`
	Outcome    string         `json:"outcome"`
}

type Outbox struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"` // reply|proactive|explain
	Channel         string     `json:"channel"`
	PeopleID        string     `json:"people_id"`
	ConversationRef string     `json:"conversation_ref"`
	DecisionID      string     `json:"decision_id,omitempty"`
	DueAt           time.Time  `json:"due_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Status          string     `json:"status"` // draft|queued|sending|sent|failed|unknown|cancelled|expired
	Payload         string     `json:"payload"`
	RefType         string     `json:"ref_type"`
	RefID           string     `json:"ref_id"`
	Attempts        int        `json:"attempts"`
	LastError       string     `json:"last_error"`
	SentAt          *time.Time `json:"sent_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type Message struct {
	ID string `json:"id"`
	// Seq is the archive write order. Background passes use it as an
	// incremental cursor so a long archive cannot hide newer sources.
	Seq              int64     `json:"seq,omitempty"`
	ConversationID   string    `json:"conversation_id"`
	ConversationType string    `json:"conversation_type,omitempty"` // private|group|thread
	Channel          string    `json:"channel"`
	PeopleID         string    `json:"people_id"`
	Role             string    `json:"role"` // user|assistant|system
	Content          string    `json:"content"`
	At               time.Time `json:"at"`
	// OccurredAt is the true occurrence time when it differs from At. It is
	// set for imported history whose real moment is known; it stays nil when
	// only the record time is known.
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	// Origin classifies the source of the message. Empty means legacy.
	Origin string `json:"origin,omitempty"`
	// OriginTimezone is the IANA zone the source reported, when it reported
	// one. It is never inferred from IP, language or data centre.
	OriginTimezone string `json:"origin_timezone,omitempty"`
	// TimePrecision states how exact the stored instant is.
	TimePrecision string `json:"time_precision,omitempty"`
	// SourceVersion is the content hash of the source event this message
	// was projected from. It is what makes an edited message detectable.
	SourceVersion string `json:"source_version,omitempty"`
	ExternalID    string `json:"external_id,omitempty"`
	ReplyTo       string `json:"reply_to,omitempty"`
	Direction     string `json:"direction"` // inbound|outbound
}

type Conversation struct {
	ID          string    `json:"id"`
	Channel     string    `json:"channel"`
	PeopleID    string    `json:"people_id"`
	ExternalKey string    `json:"external_key"`
	GroupID     string    `json:"group_id,omitempty"`
	Title       string    `json:"title"`
	LastAt      time.Time `json:"last_at"`
}

type Diary struct {
	ID      string    `json:"id"`
	Day     string    `json:"day"` // YYYY-MM-DD, person timezone
	Content string    `json:"content"`
	Mood    string    `json:"mood"`
	Summary string    `json:"summary"`
	At      time.Time `json:"at"`
}

type Dream struct {
	ID        string         `json:"id"`
	StartedAt time.Time      `json:"started_at"`
	EndedAt   *time.Time     `json:"ended_at,omitempty"`
	Status    string         `json:"status"` // running|ok|failed
	Summary   string         `json:"summary"`
	Stats     map[string]any `json:"stats"`
}

type Interest struct {
	ID        string    `json:"id"`
	Topic     string    `json:"topic"`
	Summary   string    `json:"summary"`
	Strength  int       `json:"strength"`
	Source    string    `json:"source"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Goal struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	Progress int    `json:"progress"`
	// NextStep is what she decided to do next. It is what makes tomorrow's
	// activity a continuation instead of a fresh start.
	NextStep string `json:"next_step,omitempty"`
	// EvidenceArtifactIDs are the products that actually exist for this goal.
	EvidenceArtifactIDs []string  `json:"evidence_artifact_ids,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// Extension is the persisted enable/disable state of one host-provided
// capability. Its identity and declared permissions live in code, not here, so
// a state file cannot invent a capability the host did not ship.
type RSSConfig struct {
	MaxItems int `json:"max_items"`
}

type Extension struct {
	RSS       *RSSConfig `json:"rss,omitempty"`
	ID        string     `json:"id"`
	Version   string     `json:"version"`
	Enabled   bool       `json:"enabled"`
	Failure   string     `json:"failure,omitempty"`
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type Thread struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	PeopleIDs []string  `json:"people_ids"`
	Summary   string    `json:"summary"`
	NextStep  string    `json:"next_step"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Event struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail,omitempty"`
	PeopleID   string    `json:"people_id,omitempty"`
	ActivityID string    `json:"activity_id,omitempty"`
}

type RuntimeState struct {
	Energy            int        `json:"energy"`
	Mood              int        `json:"mood"`
	SocialNeed        int        `json:"social_need"`
	Satiety           int        `json:"satiety"`
	Attention         string     `json:"attention"`
	CurrentActivityID string     `json:"current_activity_id,omitempty"`
	LastHeartbeatAt   *time.Time `json:"last_heartbeat_at,omitempty"`
	LastWakeAt        *time.Time `json:"last_wake_at,omitempty"`
	LastTickAt        time.Time  `json:"last_tick_at"`
	NoopStreak        int        `json:"noop_streak"`
	HeartbeatPaused   bool       `json:"heartbeat_paused"`
	// LastHumanInteractionAt is the last real human exchange. Heartbeats,
	// dreams, whispers and tool rounds never advance it.
	LastHumanInteractionAt *time.Time `json:"last_human_interaction_at,omitempty"`
	// LastBackgroundActivityAt is the last background task activity, tracked
	// separately from human contact.
	LastBackgroundActivityAt *time.Time `json:"last_background_activity_at,omitempty"`
	// LastDreamAt and LastWhisperAt let the agent tell her own background
	// activity apart from a human conversation.
	LastDreamAt   *time.Time `json:"last_dream_at,omitempty"`
	LastWhisperAt *time.Time `json:"last_whisper_at,omitempty"`
	// LastToolActivityAt is the last tool execution, human-initiated or not.
	LastToolActivityAt *time.Time `json:"last_tool_activity_at,omitempty"`
}

type State struct {
	Schema         int             `json:"schema"`
	Person         *Person         `json:"person,omitempty"`
	People         []Person        `json:"people"`
	Memories       []Memory        `json:"memories"`
	Activities     []Activity      `json:"activities"`
	Artifacts      []Artifact      `json:"artifacts"`
	Heartbeats     []Heartbeat     `json:"heartbeats"`
	HeartbeatRuns  []HeartbeatRun  `json:"heartbeat_runs"`
	ReplyDecisions []ReplyDecision `json:"reply_decisions"`
	Outbox         []Outbox        `json:"outbox"`
	Messages       []Message       `json:"messages"`
	Conversations  []Conversation  `json:"conversations"`
	Diaries        []Diary         `json:"diaries"`
	Approvals      []Approval      `json:"approvals"`
	Dreams         []Dream         `json:"dreams"`
	Interests      []Interest      `json:"interests"`
	Goals          []Goal          `json:"goals"`
	Threads        []Thread        `json:"threads"`
	Events         []Event         `json:"events"`
	Runtime        RuntimeState    `json:"runtime"`
	// Standing structures are first-class fields, not entries in Meta. Keeping
	// them in Meta forced a hand-written codec and produced a recurring class of
	// bug where a value written during a mutation has a Go type and the same
	// value after a reload has a JSON type.
	RelationshipFocus []RelationshipFocus `json:"relationship_focus,omitempty"`
	ProfileItems      []ProfileItem       `json:"profile_items,omitempty"`
	HeartTraces       []HeartTrace        `json:"heart_traces,omitempty"`
	InsightCards      []InsightCard       `json:"insight_cards,omitempty"`
	// Extensions are declared capabilities she can turn on or off. Only
	// host-shipped extensions exist today; there is no third-party loader.
	Extensions []Extension    `json:"extensions,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
}
