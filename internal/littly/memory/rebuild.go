package memory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

type memoryProjectionPayload struct {
	MemoryID       string   `json:"memory_id"`
	Kind           string   `json:"kind"`
	SourceEventIDs []string `json:"source_event_ids"`
	SourceHash     string   `json:"source_hash"`
	Confidence     float64  `json:"confidence"`
	Uncertain      bool     `json:"uncertain"`
	Pinned         bool     `json:"pinned"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
}

type knowledgeIngestPayload struct {
	KnowledgeID string `json:"knowledge_id"`
	Title       string `json:"title"`
	Origin      string `json:"origin"`
	DocumentID  string `json:"document_id"`
	Span        string `json:"span"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// MemoryProjectionEvent records a validated derived memory as an immutable
// system fact. The memory's semantic evidence remains SourceEventIDs; this
// artifact only makes the derived index replayable after repair or migration.
func MemoryProjectionEvent(instanceID, contractID string, record MemoryRecord, at time.Time) store.SourceEvent {
	payload := memoryProjectionPayload{
		MemoryID: record.ID, Kind: record.Kind, SourceEventIDs: append([]string(nil), record.SourceEventIDs...),
		SourceHash: record.SourceHash, Confidence: record.Confidence, Uncertain: record.Uncertain, Pinned: record.Pinned,
		CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: record.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	raw, _ := json.Marshal(payload)
	var values map[string]any
	_ = json.Unmarshal(raw, &values)
	sum := sha256.Sum256([]byte(contractID + "\x00" + record.ID))
	return store.SourceEvent{
		ID: fmt.Sprintf("memproj_%x", sum[:12]), PersonID: instanceID, ConversationID: "internal", ConversationType: "internal",
		ActorID: "system", AudienceScope: record.AudienceScope, AudiencePeopleIDs: append([]string(nil), record.AudiencePeopleIDs...),
		Role: "system", Kind: store.EventKindMemoryProjection,
		Content: record.Text, Payload: values, OccurredAt: at, RecordedAt: at,
	}
}

// KnowledgeIngestEvent records external material as knowledge intake, distinct
// from lived memory. It is the replayable fact behind the knowledge index.
func KnowledgeIngestEvent(record KnowledgeRecord, at time.Time) store.SourceEvent {
	payload := knowledgeIngestPayload{
		KnowledgeID: record.ID, Title: record.Title, Origin: record.Origin, DocumentID: record.DocumentID, Span: record.Span,
		CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: record.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	raw, _ := json.Marshal(payload)
	var values map[string]any
	_ = json.Unmarshal(raw, &values)
	sum := sha256.Sum256([]byte("knowledge\x00" + record.ID))
	return store.SourceEvent{
		ID: fmt.Sprintf("knowing_%x", sum[:12]), PersonID: record.InstanceID, ConversationID: "internal", ConversationType: "internal",
		ActorID: "system", AudienceScope: record.AudienceScope, AudiencePeopleIDs: append([]string(nil), record.AudiencePeopleIDs...),
		Role: "system", Kind: store.EventKindKnowledgeIngest,
		Content: record.Text, Payload: values, OccurredAt: at, RecordedAt: at,
	}
}

type RebuildStats struct {
	MemoryEvents    int `json:"memory_events"`
	Memories        int `json:"memories"`
	StaleMemories   int `json:"stale_memories"`
	KnowledgeEvents int `json:"knowledge_events"`
	Knowledge       int `json:"knowledge"`
}

// RebuildProjections replaces the derived memory/knowledge index with a replay
// of projection artifacts in the append-only archive. It intentionally resets
// recall counters: those counters are ranking hints, not semantic truth.
func RebuildProjections(ctx context.Context, events store.EventStore, projections ProjectionStore, instanceID string) (RebuildStats, error) {
	if strings.TrimSpace(instanceID) == "" {
		instanceID = "littly"
	}
	if err := projections.ResetProjections(ctx, instanceID); err != nil {
		return RebuildStats{}, err
	}
	stats := RebuildStats{}
	var after int64
	for {
		batch, err := events.CurrentEvents(ctx, store.EventQuery{
			PersonID: instanceID, Kinds: []string{store.EventKindMemoryProjection, store.EventKindKnowledgeIngest},
			AfterChangeSeq: after, Limit: 500, Ascending: true,
		})
		if err != nil {
			return stats, err
		}
		if len(batch) == 0 {
			return stats, nil
		}
		for _, event := range batch {
			after = event.ChangeSeq
			switch event.Kind {
			case store.EventKindMemoryProjection:
				stats.MemoryEvents++
				record, err := memoryRecordFromProjectionEvent(event)
				if err != nil {
					return stats, err
				}
				stale, err := memoryEvidenceInactive(ctx, events, record.SourceEventIDs)
				if err != nil {
					return stats, err
				}
				if stale {
					record.Lifecycle = MemoryStale
					stats.StaleMemories++
				}
				if err := projections.PutMemory(ctx, record); err != nil {
					return stats, err
				}
				stats.Memories++
			case store.EventKindKnowledgeIngest:
				stats.KnowledgeEvents++
				record, err := knowledgeRecordFromIngestEvent(event)
				if err != nil {
					return stats, err
				}
				if err := projections.PutKnowledge(ctx, record); err != nil {
					return stats, err
				}
				stats.Knowledge++
			}
		}
		if len(batch) < 500 {
			return stats, nil
		}
	}
}

func memoryRecordFromProjectionEvent(event store.SourceEvent) (MemoryRecord, error) {
	var payload memoryProjectionPayload
	raw, err := json.Marshal(event.Payload)
	if err != nil {
		return MemoryRecord{}, err
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return MemoryRecord{}, fmt.Errorf("memory projection event %s payload: %w", event.ID, err)
	}
	created, err := time.Parse(time.RFC3339Nano, payload.CreatedAt)
	if err != nil {
		return MemoryRecord{}, fmt.Errorf("memory projection event %s created_at: %w", event.ID, err)
	}
	updated, err := time.Parse(time.RFC3339Nano, payload.UpdatedAt)
	if err != nil {
		return MemoryRecord{}, fmt.Errorf("memory projection event %s updated_at: %w", event.ID, err)
	}
	return MemoryRecord{
		ID: payload.MemoryID, InstanceID: event.PersonID, Text: event.Content, Kind: payload.Kind,
		AudienceScope: event.AudienceScope, AudiencePeopleIDs: append([]string(nil), event.AudiencePeopleIDs...),
		AudienceConversationID: audienceConversationID(event), SourceEventIDs: append([]string(nil), payload.SourceEventIDs...),
		SourceHash: payload.SourceHash, Confidence: payload.Confidence, Uncertain: payload.Uncertain,
		Lifecycle: MemoryActive, Pinned: payload.Pinned, CreatedAt: created, UpdatedAt: updated,
	}, nil
}

func knowledgeRecordFromIngestEvent(event store.SourceEvent) (KnowledgeRecord, error) {
	var payload knowledgeIngestPayload
	raw, err := json.Marshal(event.Payload)
	if err != nil {
		return KnowledgeRecord{}, err
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return KnowledgeRecord{}, fmt.Errorf("knowledge ingest event %s payload: %w", event.ID, err)
	}
	created, err := time.Parse(time.RFC3339Nano, payload.CreatedAt)
	if err != nil {
		return KnowledgeRecord{}, fmt.Errorf("knowledge ingest event %s created_at: %w", event.ID, err)
	}
	updated, err := time.Parse(time.RFC3339Nano, payload.UpdatedAt)
	if err != nil {
		return KnowledgeRecord{}, fmt.Errorf("knowledge ingest event %s updated_at: %w", event.ID, err)
	}
	return KnowledgeRecord{
		ID: payload.KnowledgeID, InstanceID: event.PersonID, Title: payload.Title, Text: event.Content, Origin: payload.Origin,
		DocumentID: payload.DocumentID, Span: payload.Span, AudienceScope: event.AudienceScope,
		AudiencePeopleIDs: append([]string(nil), event.AudiencePeopleIDs...), AudienceConversationID: audienceConversationID(event),
		CreatedAt: created, UpdatedAt: updated,
	}, nil
}

func audienceConversationID(event store.SourceEvent) string {
	if event.ConversationType == "internal" {
		return ""
	}
	return event.ConversationID
}

func memoryEvidenceInactive(ctx context.Context, events store.EventStore, refs []string) (bool, error) {
	for _, ref := range refs {
		event, found, err := events.CurrentEvent(ctx, ref)
		if err != nil {
			return false, err
		}
		if !found || event.LifecycleStatus == store.EventRetracted || event.LifecycleStatus == store.EventDeleted {
			return true, nil
		}
	}
	return false, nil
}
