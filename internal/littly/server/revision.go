package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
)

type RevisionInput struct {
	EventID string
	Kind    string
	Content string
	Payload map[string]any
	Reason  string
	ActorID string
}

// ReviseEvent appends a revision instead of rewriting history, then marks any
// derived memory citing that exact evidence stale. The stale projection can be
// rebuilt from the revised truth; it must not remain recallable by accident.
func (r *Runtime) ReviseEvent(ctx context.Context, input RevisionInput) (store.EventRevision, int, error) {
	if strings.TrimSpace(input.EventID) == "" {
		return store.EventRevision{}, 0, fmt.Errorf("event_id is required")
	}
	if strings.TrimSpace(input.Reason) == "" {
		return store.EventRevision{}, 0, fmt.Errorf("revision reason is required")
	}
	if input.ActorID == "" {
		input.ActorID = "owner"
	}
	switch input.Kind {
	case store.RevisionEdit, store.RevisionRetract, store.RevisionTombstone:
	default:
		return store.EventRevision{}, 0, fmt.Errorf("revision kind must be edit, retract or tombstone")
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	revision, err := r.Events.AppendRevision(ctx, store.EventRevision{
		ID:      stableAPIID("revision", input.EventID+"\x00"+input.Kind+"\x00"+input.Reason+"\x00"+corrID),
		EventID: input.EventID, Kind: input.Kind, Content: input.Content, Payload: input.Payload,
		Reason: strings.TrimSpace(input.Reason), ActorID: input.ActorID,
		CorrelationID: corrID, RecordedAt: r.Clock.Now(),
	})
	if err != nil {
		return store.EventRevision{}, 0, err
	}
	stale, err := r.Projections.MarkStaleCiting(ctx, input.EventID, r.Clock.Now())
	if err != nil {
		return revision, 0, err
	}
	return revision, stale, nil
}
