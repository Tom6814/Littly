// Package migration implements the offline v2→v3 importer. It is deliberately
// outside runtime serving paths: v3 runtime carries no live v2 compatibility.
package migration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/social"
	"github.com/felinics/memoh/internal/littly/store"
)

type ImportResult struct {
	Plan             store.MigrationPlan
	ImportedEvents   int
	ImportedMemories int
	ImportedDiaries  int
	ImportedPeople   int
	ImportedBindings int
	WorkContract     store.WorkContract
	Receipt          store.ChangeReceipt
}

// ImportV2State deterministically imports the parts of a v2 export that have
// evidence. Review/drop candidates are never silently promoted.
func ImportV2State(ctx context.Context, state store.State, events store.EventStore, projections memory.ProjectionStore, socialStore social.Store, clock kernel.Clock) (ImportResult, error) {
	if events == nil || projections == nil || socialStore == nil || clock == nil {
		return ImportResult{}, fmt.Errorf("migration requires event store, projection store, social store and clock")
	}
	now := clock.Now()
	plan := store.AnalyzeV2State(state, now)
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	fingerprint, err := json.Marshal(state)
	if err != nil {
		return ImportResult{}, err
	}
	contractID := stableMigrationID("migration_v2", string(fingerprint))
	if existing, found, err := events.WorkContract(ctx, contractID); err != nil {
		return ImportResult{}, err
	} else if found && existing.Status == store.WorkSucceeded {
		result := ImportResult{Plan: plan, WorkContract: existing}
		if receipts, err := events.WorkReceipts(ctx, contractID); err == nil && len(receipts) > 0 {
			result.Receipt = receipts[len(receipts)-1]
		}
		return result, nil
	}
	contract := store.WorkContract{
		ID: contractID, Kind: "migration",
		Goal: "把 v2 导出中有证据的数据迁移到 v3", OutputArtifact: "v3 source events and memory projections",
		DoneWhen: []string{"importable evidence appended or conflict reported"}, RetryCap: 0,
		Status: store.WorkRunning, CorrelationID: corrID, CreatedAt: now, UpdatedAt: now,
	}
	if err := events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) }); err != nil {
		return ImportResult{}, err
	}
	result, runErr := importPlan(ctx, state, plan, events, projections, socialStore, corrID)
	finished := clock.Now()
	contract.UpdatedAt = finished
	contract.CompletedAt = &finished
	if runErr != nil {
		contract.Status = store.WorkFailed
	} else {
		contract.Status = store.WorkSucceeded
	}
	result.WorkContract = contract
	receiptSeq := 1
	if receipts, err := events.WorkReceipts(ctx, contract.ID); err == nil {
		receiptSeq = len(receipts) + 1
	}
	result.Receipt = store.ChangeReceipt{
		ID: fmt.Sprintf("receipt_%s_%d", contract.ID, receiptSeq), WorkUnitID: contract.ID, CorrelationID: corrID,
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

func importPlan(ctx context.Context, state store.State, plan store.MigrationPlan, events store.EventStore, projections memory.ProjectionStore, socialStore social.Store, corrID string) (ImportResult, error) {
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
	}
	pending := []store.SourceEvent{}
	for _, event := range sourceEvents {
		existing, found, err := events.CurrentEvent(ctx, event.ID)
		if err != nil {
			return result, err
		}
		if found {
			if sameMigratedEvent(existing, event) {
				continue
			}
			return result, fmt.Errorf("migration event %q conflicts with existing v3 event", event.ID)
		}
		if event.Kind == store.EventKindDiary {
			result.ImportedDiaries++
		}
		pending = append(pending, event)
	}
	if len(pending) > 0 {
		if _, err := events.AppendEvents(ctx, pending...); err != nil {
			return result, err
		}
		result.ImportedEvents = len(pending)
	}
	if err := importLegacyPeople(ctx, state, plan, socialStore, corrID, &result); err != nil {
		return result, err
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

func sameMigratedEvent(existing, candidate store.SourceEvent) bool {
	if existing.LifecycleStatus != "" && existing.LifecycleStatus != store.EventActive {
		return false
	}
	// Correlation ids name each migration run, not the historical fact itself;
	// everything that makes the migrated evidence the same evidence must match.
	existing.CorrelationID = ""
	candidate.CorrelationID = ""
	return existing.ID == candidate.ID && existing.PersonID == candidate.PersonID &&
		existing.ConversationID == candidate.ConversationID && existing.Channel == candidate.Channel &&
		existing.ActorID == candidate.ActorID && existing.PeerID == candidate.PeerID &&
		existing.Role == candidate.Role && existing.Kind == candidate.Kind &&
		existing.Content == candidate.Content && existing.OccurredAt.Equal(candidate.OccurredAt)
}

func importLegacyPeople(ctx context.Context, state store.State, plan store.MigrationPlan, socialStore social.Store, corrID string, result *ImportResult) error {
	people := append([]store.Person(nil), state.People...)
	if state.Person != nil {
		found := false
		for _, person := range people {
			if person.ID == state.Person.ID {
				found = true
				break
			}
		}
		if !found {
			people = append(people, *state.Person)
		}
	}
	seen := map[string]bool{}
	validEvidence := map[string]bool{}
	for _, id := range plan.MessageEventIDs {
		validEvidence[id] = true
	}
	for _, legacy := range people {
		if strings.TrimSpace(legacy.ID) == "" || seen[legacy.ID] {
			continue
		}
		seen[legacy.ID] = true
		created := legacy.CreatedAt
		updated := legacy.UpdatedAt
		if created.IsZero() {
			created = plan.Report.GeneratedAt
		}
		if updated.IsZero() {
			updated = created
		}
		person := social.Person{
			ID: legacy.ID, InstanceID: "littly", DisplayName: legacy.DisplayName, Nickname: legacy.Nickname,
			Timezone: legacy.Timezone, Tier: legacy.Tier, Relationship: legacy.Relationship,
			Important: legacy.Important, Brief: legacy.Brief, CreatedAt: created, UpdatedAt: updated,
		}
		if err := social.ValidatePerson(person); err != nil {
			return fmt.Errorf("migration person %q invalid: %w", legacy.ID, err)
		}
		if err := socialStore.PutPerson(ctx, person); err != nil {
			return err
		}
		result.ImportedPeople++
	}
	for _, candidate := range plan.BindingCandidates {
		if candidate.Decision != "import" {
			continue
		}
		for _, id := range candidate.EvidenceIDs {
			if !validEvidence[id] {
				return fmt.Errorf("migration binding %q cites unavailable evidence %q", candidate.LegacyPersonID, id)
			}
		}
		now := plan.Report.GeneratedAt
		conversationID := candidate.ConversationID
		if conversationID == "" {
			conversationID = "legacy"
		}
		account := social.ChannelAccount{
			ID:         stableMigrationID("migration_account", candidate.Channel+"\x00"+candidate.ExternalID),
			InstanceID: "littly", PersonID: candidate.LegacyPersonID, Channel: candidate.Channel,
			ExternalID: candidate.ExternalID, ConversationID: conversationID, Verified: true,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := social.ValidateChannelAccount(account); err != nil {
			return fmt.Errorf("migration account %q invalid: %w", candidate.LegacyPersonID, err)
		}
		if err := socialStore.BindAccount(ctx, account); err != nil {
			return err
		}
		result.ImportedBindings++
	}
	return nil
}

func stableMigrationID(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s_%x", prefix, sum[:12])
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
