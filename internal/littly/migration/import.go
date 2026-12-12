// Package migration implements the offline v2→v3 importer. It is deliberately
// outside runtime serving paths: v3 runtime carries no live v2 compatibility.
package migration

import (
	"context"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/store"
)

type ImportResult struct {
	Plan             store.MigrationPlan
	ImportedEvents   int
	ImportedMemories int
	ImportedDiaries  int
	WorkContract     store.WorkContract
	Receipt          store.ChangeReceipt
}

// ImportV2State deterministically imports the parts of a v2 export that have
// evidence. Review/drop candidates are never silently promoted.
func ImportV2State(ctx context.Context, state store.State, events store.EventStore, projections memory.ProjectionStore, clock kernel.Clock) (ImportResult, error) {
	if events == nil || projections == nil || clock == nil {
		return ImportResult{}, fmt.Errorf("migration requires event store, projection store and clock")
	}
	now := clock.Now()
	plan := store.AnalyzeV2State(state, now)
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	contract := store.WorkContract{
		ID: "migration_v2_" + now.UTC().Format("20060102T150405Z"), Kind: "migration",
		Goal: "把 v2 导出中有证据的数据迁移到 v3", OutputArtifact: "v3 source events and memory projections",
		DoneWhen: []string{"importable evidence appended or conflict reported"}, RetryCap: 0,
		Status: store.WorkRunning, CorrelationID: corrID, CreatedAt: now, UpdatedAt: now,
	}
	if err := events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) }); err != nil {
		return ImportResult{}, err
	}
	result, runErr := importPlan(ctx, state, plan, events, projections, corrID)
	finished := clock.Now()
	contract.UpdatedAt = finished
	contract.CompletedAt = &finished
	if runErr != nil {
		contract.Status = store.WorkFailed
	} else {
		contract.Status = store.WorkSucceeded
	}
	result.WorkContract = contract
	result.Receipt = store.ChangeReceipt{
		ID: "receipt_" + contract.ID, WorkUnitID: contract.ID, CorrelationID: corrID,
		ContextSources: plan.MessageEventIDs, ModelRoute: "none", ArtifactRef: "v2 migration",
		Outcome: contract.Status, FailureReason: errorString(runErr), CreatedAt: finished,
		Verification: map[string]any{
			"memory_evidence_strict": true, "review_count": plan.Report.MemoriesNeedReview,
			"drop_count": plan.Report.MemoriesDropped, "dry_run_first_recommended": true,
		},
	}
	_ = events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		return tx.AppendWorkReceipt(result.Receipt)
	})
	return result, runErr
}

func importPlan(ctx context.Context, state store.State, plan store.MigrationPlan, events store.EventStore, projections memory.ProjectionStore, corrID string) (ImportResult, error) {
	result := ImportResult{Plan: plan}
	validIDs := map[string]bool{}
	for _, id := range plan.MessageEventIDs {
		validIDs[id] = true
	}
	sourceEvents := []store.SourceEvent{}
	for _, message := range state.Messages {
		if validIDs[message.ID] {
			event := store.SourceEventFromLegacyMessage(message)
			event.CorrelationID = firstNonEmpty(event.CorrelationID, corrID)
			sourceEvents = append(sourceEvents, event)
		}
	}
	for _, diary := range state.Diaries {
		id := "migration_diary_" + diary.ID
		planned := false
		for _, plannedID := range plan.DiaryEventIDs {
			if plannedID == id {
				planned = true
				break
			}
		}
		if !planned {
			continue
		}
		at := diary.At
		precision := "exact"
		if at.IsZero() {
			precision = "unknown"
		}
		sourceEvents = append(sourceEvents, store.SourceEvent{
			ID: id, PersonID: "littly", ConversationID: "internal", ConversationType: "internal",
			ActorID: "littly", AudienceScope: store.AudienceAgentPrivate, Role: "assistant", Kind: store.EventKindDiary,
			Content: diary.Content, Payload: map[string]any{"migration_legacy_id": diary.ID, "day": diary.Day, "mood": diary.Mood},
			OccurredAt: at, RecordedAt: at, TimePrecision: precision, CorrelationID: corrID,
		})
		result.ImportedDiaries++
	}
	if len(sourceEvents) > 0 {
		if _, err := events.AppendEvents(ctx, sourceEvents...); err != nil {
			return result, err
		}
		result.ImportedEvents = len(sourceEvents)
	}
	imported := 0
	for _, candidate := range plan.MemoryCandidates {
		if candidate.Decision != "import" {
			continue
		}
		evidence := []store.SourceEvent{}
		missing := false
		for _, id := range candidate.SourceEventIDs {
			event, found, err := events.CurrentEvent(ctx, id)
			if err != nil {
				return result, err
			}
			if !found {
				missing = true
				break
			}
			evidence = append(evidence, event)
		}
		if missing {
			continue
		}
		now := evidence[len(evidence)-1].RecordedAt
		record := memory.MemoryRecord{
			ID: candidate.TargetID, InstanceID: "littly", Text: candidate.Text, Kind: firstNonEmpty(candidate.Kind, "semantic"),
			AudienceScope: candidate.AudienceScope, AudiencePeopleIDs: candidate.AudiencePeople,
			SourceEventIDs: candidate.SourceEventIDs, SourceHash: memory.HashSources(evidence),
			Confidence: 0.7, Lifecycle: memory.MemoryActive, CreatedAt: now, UpdatedAt: now,
		}
		if err := memory.ValidateMemoryRecord(record); err != nil {
			return result, fmt.Errorf("migration memory %q invalid: %w", candidate.LegacyID, err)
		}
		if err := projections.PutMemory(ctx, record); err != nil {
			return result, err
		}
		imported++
	}
	result.ImportedMemories = imported
	return result, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
