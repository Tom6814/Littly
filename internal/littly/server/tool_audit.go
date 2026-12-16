package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

// toolAuditSink persists privacy-preserving tool audits as append-only audit
// events. Raw arguments never enter the event; their hash is enough to detect
// repeated or differing attempts during debugging.
type toolAuditSink struct {
	events     store.EventStore
	instanceID string
	clock      kernel.Clock
}

func newToolAuditSink(events store.EventStore, instanceID string, clock kernel.Clock) tools.AuditSink {
	return tools.AuditFunc(func(ctx context.Context, audit tools.Audit) error {
		if events == nil {
			return fmt.Errorf("tool audit event store is required")
		}
		if instanceID == "" {
			instanceID = "littly"
		}
		if clock == nil {
			clock = kernel.RealClock{}
		}
		now := clock.Now()
		recordedAt := audit.FinishedAt
		if recordedAt.IsZero() {
			recordedAt = now
		}
		callPart := audit.CallID
		if audit.CorrelationID != "" {
			// Tool call ids are only model-local. Providers may reuse the same
			// simple id in every turn, so audit identity must include the turn
			// correlation; audit rows are evidence of actual executions.
			callPart += "\x00" + audit.CorrelationID
		}
		if callPart == "" {
			callPart = audit.ToolName + "\x00" + audit.CorrelationID + "\x00" + recordedAt.UTC().Format(time.RFC3339Nano)
		}
		event := store.SourceEvent{
			ID: stableAPIID("toolaudit", audit.ToolName+"\x00"+callPart), PersonID: instanceID,
			ConversationID: "internal", ConversationType: "internal", ActorID: firstNonEmptyString(audit.PersonID, instanceID),
			AudienceScope: store.AudienceAgentPrivate, Role: "system", Kind: store.EventKindAudit,
			Content: toolAuditSummary(audit), Payload: map[string]any{
				"tool_name": audit.ToolName, "call_id": audit.CallID, "correlation_id": audit.CorrelationID,
				"arguments_hash": audit.ArgumentsHash, "allowed": audit.Allowed, "deny_reason": audit.DenyReason,
				"error_class": audit.ErrorClass, "duration_ms": audit.Duration.Milliseconds(),
			},
			OccurredAt: audit.StartedAt, RecordedAt: recordedAt, CorrelationID: audit.CorrelationID,
		}
		if event.OccurredAt.IsZero() {
			event.OccurredAt = recordedAt
		}
		_, err := events.AppendEvents(ctx, event)
		return err
	})
}

func toolAuditSummary(audit tools.Audit) string {
	state := "允许"
	if !audit.Allowed {
		state = "拒绝"
	}
	summary := strings.TrimSpace(audit.ResultSummary)
	if len([]rune(summary)) > 80 {
		summary = string([]rune(summary)[:80])
	}
	if summary == "" {
		return fmt.Sprintf("工具 %s 被%s", audit.ToolName, state)
	}
	return fmt.Sprintf("工具 %s 被%s：%s", audit.ToolName, state, summary)
}
