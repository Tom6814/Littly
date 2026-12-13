package memory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

const (
	MemoryActive     = "active"
	MemoryStale      = "stale"
	MemorySuperseded = "superseded"
	MemoryDeleted    = "deleted"
)

// MemoryRecord is a derived, rebuildable semantic memory. Unlike SourceEvent
// it may be superseded as she understands something better, but it must always
// cite the immutable evidence it was derived from.
type MemoryRecord struct {
	ID                     string
	InstanceID             string
	Text                   string
	Kind                   string
	AudienceScope          string
	AudiencePeopleIDs      []string
	AudienceConversationID string
	SourceEventIDs         []string
	SourceHash             string
	Confidence             float64
	Uncertain              bool
	Lifecycle              string
	Pinned                 bool
	RecallCount            int
	// RecallScore is transient query ordering evidence, not persisted state.
	RecallScore    float64
	CreatedAt      time.Time
	UpdatedAt      time.Time
	LastRecalledAt time.Time
}

func ValidateMemoryRecord(record MemoryRecord) error {
	if strings.TrimSpace(record.ID) == "" {
		return fmt.Errorf("memory id is required")
	}
	if strings.TrimSpace(record.InstanceID) == "" {
		return fmt.Errorf("memory %q instance id is required", record.ID)
	}
	if strings.TrimSpace(record.Text) == "" {
		return fmt.Errorf("memory %q text is required", record.ID)
	}
	if len(record.SourceEventIDs) == 0 {
		return fmt.Errorf("memory %q must cite at least one source event", record.ID)
	}
	if strings.TrimSpace(record.SourceHash) == "" {
		return fmt.Errorf("memory %q source hash is required", record.ID)
	}
	if record.CreatedAt.IsZero() || record.UpdatedAt.IsZero() {
		return fmt.Errorf("memory %q created/updated time is required", record.ID)
	}
	switch record.AudienceScope {
	case store.AudienceAgentPrivate, store.AudienceDyadPrivate, store.AudienceGroupShared, store.AudienceAgentPublic:
	default:
		return fmt.Errorf("memory %q audience scope %q is invalid", record.ID, record.AudienceScope)
	}
	return nil
}

// KnowledgeRecord is external knowledge. It is not memory and must cite a
// document plus span so she never mistakes reading for lived experience.
type KnowledgeRecord struct {
	ID                     string
	InstanceID             string
	Title                  string
	Text                   string
	Origin                 string
	DocumentID             string
	Span                   string
	AudienceScope          string
	AudiencePeopleIDs      []string
	AudienceConversationID string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

func ValidateKnowledgeRecord(record KnowledgeRecord) error {
	if strings.TrimSpace(record.ID) == "" || strings.TrimSpace(record.InstanceID) == "" {
		return fmt.Errorf("knowledge id and instance id are required")
	}
	if strings.TrimSpace(record.Text) == "" {
		return fmt.Errorf("knowledge %q text is required", record.ID)
	}
	if strings.TrimSpace(record.DocumentID) == "" || strings.TrimSpace(record.Span) == "" {
		return fmt.Errorf("knowledge %q must cite document and span", record.ID)
	}
	switch record.AudienceScope {
	case store.AudienceAgentPrivate, store.AudienceDyadPrivate, store.AudienceGroupShared, store.AudienceAgentPublic:
	default:
		return fmt.Errorf("knowledge %q audience scope %q is invalid", record.ID, record.AudienceScope)
	}
	if record.CreatedAt.IsZero() || record.UpdatedAt.IsZero() {
		return fmt.Errorf("knowledge %q created/updated time is required", record.ID)
	}
	return nil
}

type MemoryQuery struct {
	InstanceID string
	Viewer     Viewer
	Text       string
	Limit      int
	MinScore   float64
	ScanLimit  int
}

type KnowledgeQuery struct {
	InstanceID string
	Viewer     Viewer
	Text       string
	Limit      int
	MinScore   float64
	ScanLimit  int
}

// ProjectionStore is the derived-memory persistence seam. It is intentionally
// mutable because projections are rebuildable; the immutable truth remains the
// SourceEvent archive below it.
type ProjectionStore interface {
	// ResetProjections clears derived rows for one instance before a verified
	// replay. It is legal only because every row can be rebuilt from source events.
	ResetProjections(ctx context.Context, instanceID string) error
	PutMemory(ctx context.Context, record MemoryRecord) error
	Memory(ctx context.Context, id string) (MemoryRecord, bool, error)
	QueryMemories(ctx context.Context, query MemoryQuery) ([]MemoryRecord, error)
	MemoriesCiting(ctx context.Context, eventID string) ([]MemoryRecord, error)
	MarkStaleCiting(ctx context.Context, eventID string, at time.Time) (int, error)
	TouchMemories(ctx context.Context, ids []string, at time.Time) error
	PutKnowledge(ctx context.Context, record KnowledgeRecord) error
	Knowledge(ctx context.Context, id string) (KnowledgeRecord, bool, error)
	QueryKnowledge(ctx context.Context, query KnowledgeQuery) ([]KnowledgeRecord, error)
}

// HashSources binds a projection to the exact immutable evidence versions it
// consumed. Revisions therefore invalidate projections mechanically instead of
// by convention.
func HashSources(events []store.SourceEvent) string {
	parts := make([]string, 0, len(events))
	for _, event := range events {
		parts = append(parts, event.ID+":"+event.SourceVersion)
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return fmt.Sprintf("%x", sum[:])
}

// ProjectionRecaller recalls derived memory only. Raw lexical recall remains
// available as a fallback/recovery path, but normal conversation should prefer
// consolidated memory once Dream exists.
type ProjectionRecaller struct {
	Store  ProjectionStore
	events store.EventStore
	clock  kernel.Clock
}

func NewProjectionRecaller(projections ProjectionStore, clock kernel.Clock) *ProjectionRecaller {
	if projections == nil || clock == nil {
		panic("memory: projection recaller requires store and clock")
	}
	return &ProjectionRecaller{Store: projections, clock: clock}
}

// SetEventStore lets recall recover the real occurrence time of cited source
// events. Without it the recaller must leave occurrence time unknown rather
// than masquerading projection update time as life history.
func (r *ProjectionRecaller) SetEventStore(events store.EventStore) {
	r.events = events
}

func (r *ProjectionRecaller) Recall(ctx context.Context, query RecallQuery) ([]RecallItem, error) {
	records, err := r.Store.QueryMemories(ctx, MemoryQuery{
		InstanceID: query.InstanceID,
		Viewer:     query.Viewer,
		Text:       query.Text,
		Limit:      query.Limit,
		MinScore:   query.MinScore,
		ScanLimit:  query.ScanLimit,
	})
	if err != nil {
		return nil, err
	}
	items := make([]RecallItem, 0, len(records))
	ids := make([]string, 0, len(records))
	for _, record := range records {
		occurred, occurredEnd, precision, err := r.sourceTimeSpan(ctx, record.SourceEventIDs)
		if err != nil {
			return nil, err
		}
		items = append(items, RecallItem{
			SourceEventID:  record.SourceEventIDs[0],
			SourceEventIDs: append([]string(nil), record.SourceEventIDs...),
			Text:           record.Text,
			OccurredAt:     occurred,
			OccurredAtEnd:  occurredEnd,
			TimePrecision:  precision,
			AudienceScope:  record.AudienceScope,
			Score:          record.RecallScore,
			Uncertain:      record.Uncertain,
		})
		ids = append(ids, record.ID)
	}
	if len(ids) > 0 {
		// Recall reinforcement is useful for hot/cold ordering, but a failure to
		// update this derived counter must never hide memory from the person.
		_ = r.Store.TouchMemories(ctx, ids, r.clock.Now())
	}
	return items, nil
}

func precisionRank(precision string) int {
	switch precision {
	case store.PrecisionExact:
		return 0
	case store.PrecisionMinute:
		return 1
	case store.PrecisionHour:
		return 2
	case store.PrecisionDay:
		return 3
	default:
		return 4
	}
}

func worstPrecision(a, b string) string {
	if a == "" {
		return b
	}
	if precisionRank(b) > precisionRank(a) {
		return b
	}
	return a
}

func (r *ProjectionRecaller) sourceTimeSpan(ctx context.Context, ids []string) (time.Time, time.Time, string, error) {
	if r.events == nil || len(ids) == 0 {
		return time.Time{}, time.Time{}, store.PrecisionUnknown, nil
	}
	var start, end time.Time
	precision := ""
	found := false
	for _, id := range ids {
		event, ok, err := r.events.CurrentEvent(ctx, id)
		if err != nil {
			return time.Time{}, time.Time{}, store.PrecisionUnknown, err
		}
		if !ok || event.OccurredAt.IsZero() {
			continue
		}
		if !found || event.OccurredAt.Before(start) {
			start = event.OccurredAt
		}
		if !found || event.OccurredAt.After(end) {
			end = event.OccurredAt
		}
		precision = worstPrecision(precision, event.TimePrecision)
		found = true
	}
	if !found {
		return time.Time{}, time.Time{}, store.PrecisionUnknown, nil
	}
	if end.Equal(start) {
		end = time.Time{}
	}
	return start, end, precision, nil
}

func memoryVisible(record MemoryRecord, viewer Viewer) bool {
	return audienceVisible(record.AudienceScope, record.AudiencePeopleIDs, record.AudienceConversationID, viewer)
}

func knowledgeVisible(record KnowledgeRecord, viewer Viewer) bool {
	return audienceVisible(record.AudienceScope, record.AudiencePeopleIDs, record.AudienceConversationID, viewer)
}

func marshalStrings(ids []string) string {
	raw, _ := json.Marshal(ids)
	return string(raw)
}

func unmarshalStrings(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}
