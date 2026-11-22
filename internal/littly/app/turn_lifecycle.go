package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// The turn lifecycle is the observable half of a conversation: what came in,
// what she decided, whether an answer was produced, and whether anybody
// actually received it.
//
// Two facts are deliberately kept apart. "She produced an answer" is decided
// by the model run and recorded as the turn status. "The platform accepted
// the answer" is decided by the channel and recorded as the delivery state.
// A generated reply that never reached anybody is not a delivered reply.

// TurnInput describes one inbound request.
type TurnInput struct {
	// PersonID scopes the turn to one instance.
	PersonID string
	// ConversationID groups the events of one conversation.
	ConversationID string
	// ConversationType is private|group|thread|web|internal.
	ConversationType string
	Channel          string
	// ActorID is who spoke.
	ActorID string
	// AudienceID is who she was talking to. It is empty for a group.
	AudienceID string
	// AudiencePeopleIDs names everyone who may hear the answer.
	AudiencePeopleIDs []string
	// ParticipantIDs are everyone present in the conversation.
	ParticipantIDs []string
	// SubjectIDs are the people the request is about.
	SubjectIDs []string
	// Role is user|assistant|system|tool.
	Role string
	// Kind is one of the store.EventKind* values.
	Kind string
	// Content is the original text.
	Content string
	// Payload carries structured extras such as the reported origin.
	Payload map[string]any
	// OccurredAt is when the event happened. Zero means "now, exactly".
	OccurredAt time.Time
	// OccurredKnown reports whether the source stated the arrival time.
	OccurredKnown bool
	// TimePrecision states how exact the arrival instant is.
	TimePrecision string
	// ExternalID is the platform's own message id.
	ExternalID string
	// ReplyTo links a reply to the event it answers.
	ReplyTo string
	// RequestEventID makes the write idempotent. A retry passes the id of the
	// original request event, so the human input is never appended twice.
	RequestEventID string
	// RetryOf points at the turn this one retries.
	RetryOf string
	// DecisionID links the reply decision that produced this turn.
	DecisionID string
}

// TurnHandle identifies an open turn.
type TurnHandle struct {
	TurnID         string
	RequestEventID string
	ConversationID string
	// Attempt counts retries of the same request event.
	Attempt int
	// Replayed is true when the request event already existed and no second
	// copy of the human input was written.
	Replayed bool
}

// TurnReply carries the answer that ends a turn.
type TurnReply struct {
	Content string
	// OccurredAt is when the answer was produced.
	OccurredAt time.Time
	// Payload carries structured extras.
	Payload map[string]any
	// DeliveryState records whether the platform accepted the answer.
	DeliveryState string
	// DeliveryError explains a failed delivery.
	DeliveryError string
}

// BeginTurn records the inbound request and opens its turn.
//
// The request event and the turn that is processing are written in one
// transaction: either both are there or neither is. A crash during generation
// therefore leaves a visible interrupted turn instead of a human message that
// looks like it was answered.
func (s *Service) BeginTurn(ctx context.Context, in TurnInput) (TurnHandle, error) {
	now := s.Now()
	if in.PersonID == "" {
		in.PersonID = OwnerID
	}
	if in.Role == "" {
		in.Role = "user"
	}
	if in.Kind == "" {
		in.Kind = store.EventKindMessage
	}
	if in.TimePrecision == "" {
		in.TimePrecision = store.PrecisionMinute
	}
	if in.OccurredAt.IsZero() {
		in.OccurredAt = now
	}
	archive := s.st.Archive()

	// An explicit request event id makes the write idempotent: a retry of the
	// same request must not append the human input a second time.
	if in.RequestEventID != "" {
		if _, ok, err := archive.Event(ctx, in.RequestEventID); err != nil {
			return TurnHandle{}, err
		} else if ok {
			return s.reopenTurn(ctx, in, now)
		}
	}
	requestEventID := in.RequestEventID
	if requestEventID == "" {
		requestEventID = store.NewID("evt")
	}
	audience := in.AudiencePeopleIDs
	if len(audience) == 0 && in.AudienceID != "" {
		audience = []string{in.AudienceID}
	}
	scope := store.AudienceScopeFor(in.ConversationType, audience)
	participants := in.ParticipantIDs
	if len(participants) == 0 {
		participants = audience
	}
	ev := store.SourceEvent{
		ID:                requestEventID,
		PersonID:          in.PersonID,
		ConversationID:    in.ConversationID,
		ConversationType:  in.ConversationType,
		Channel:           in.Channel,
		ActorID:           in.ActorID,
		PeerID:            in.ActorID,
		SubjectIDs:        in.SubjectIDs,
		ParticipantIDs:    participants,
		AudienceScope:     scope,
		AudiencePeopleIDs: audience,
		Role:              in.Role,
		Kind:              in.Kind,
		Content:           in.Content,
		Payload:           in.Payload,
		OccurredAt:        in.OccurredAt,
		RecordedAt:        now,
		TimePrecision:     in.TimePrecision,
		LifecycleStatus:   store.EventActive,
		ReplyTo:           in.ReplyTo,
		ExternalID:        in.ExternalID,
	}
	ev.SourceVersion = store.SourceVersion(ev)
	turn := store.ConversationTurn{
		TurnID:           store.NewID("turn"),
		PersonID:         in.PersonID,
		ConversationID:   in.ConversationID,
		ConversationType: in.ConversationType,
		Channel:          in.Channel,
		ActorID:          in.ActorID,
		AudienceID:       in.AudienceID,
		RequestEventID:   requestEventID,
		Status:           store.TurnProcessing,
		StartedAt:        now,
		RetryOf:          in.RetryOf,
		Attempt:          1,
		DeliveryState:    store.DeliveryNotAttempted,
		DecisionID:       in.DecisionID,
	}
	ev.TurnID = turn.TurnID
	if err := archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		if err := tx.AppendEvent(ev); err != nil {
			return err
		}
		return tx.PutTurn(turn)
	}); err != nil {
		return TurnHandle{}, err
	}
	return TurnHandle{
		TurnID:         turn.TurnID,
		RequestEventID: requestEventID,
		ConversationID: in.ConversationID,
		Attempt:        turn.Attempt,
	}, nil
}

// reopenTurn handles a request that carries an already known request event id.
// It never appends the human input again. A new turn is opened so the retry
// has its own lifecycle, and it points back at the attempt it replaces.
func (s *Service) reopenTurn(ctx context.Context, in TurnInput, now time.Time) (TurnHandle, error) {
	archive := s.st.Archive()
	previous, err := archive.Turns(ctx, store.TurnQuery{
		PersonID:       in.PersonID,
		RequestEventID: in.RequestEventID,
		Ascending:      true,
	})
	if err != nil {
		return TurnHandle{}, err
	}
	attempt := 1
	retryOf := in.RetryOf
	if len(previous) > 0 {
		attempt = previous[len(previous)-1].Attempt + 1
		if retryOf == "" {
			retryOf = previous[len(previous)-1].TurnID
		}
	}
	turn := store.ConversationTurn{
		TurnID:           store.NewID("turn"),
		PersonID:         in.PersonID,
		ConversationID:   in.ConversationID,
		ConversationType: in.ConversationType,
		Channel:          in.Channel,
		ActorID:          in.ActorID,
		AudienceID:       in.AudienceID,
		RequestEventID:   in.RequestEventID,
		Status:           store.TurnProcessing,
		StartedAt:        now,
		RetryOf:          retryOf,
		Attempt:          attempt,
		DeliveryState:    store.DeliveryNotAttempted,
		DecisionID:       in.DecisionID,
	}
	if err := archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		return tx.PutTurn(turn)
	}); err != nil {
		return TurnHandle{}, err
	}
	return TurnHandle{
		TurnID:         turn.TurnID,
		RequestEventID: in.RequestEventID,
		ConversationID: in.ConversationID,
		Attempt:        attempt,
		Replayed:       true,
	}, nil
}

// CompleteTurn records the answer and closes the turn.
//
// The answer event and the turn that is completed are written in one
// transaction, so a turn is never completed without its answer.
func (s *Service) CompleteTurn(ctx context.Context, handle TurnHandle, reply TurnReply) error {
	now := s.Now()
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, handle.TurnID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("turn %s not found", handle.TurnID)
	}
	if turn.Status != store.TurnProcessing {
		return fmt.Errorf("turn %s is already %s", turn.TurnID, turn.Status)
	}
	occurred := reply.OccurredAt
	if occurred.IsZero() {
		occurred = now
	}
	payload := reply.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	ev := store.SourceEvent{
		ID:                store.NewID("evt"),
		PersonID:          turn.PersonID,
		ConversationID:    turn.ConversationID,
		ConversationType:  turn.ConversationType,
		Channel:           turn.Channel,
		ActorID:           AgentSelfID,
		PeerID:            turn.AudienceID,
		SubjectIDs:        []string{turn.ActorID},
		ParticipantIDs:    participantSet(turn.AudienceID, turn.ActorID),
		AudienceScope:     store.AudienceScopeFor(turn.ConversationType, audienceSet(turn.AudienceID)),
		AudiencePeopleIDs: audienceSet(turn.AudienceID),
		Role:              "assistant",
		Kind:              store.EventKindMessage,
		Content:           reply.Content,
		Payload:           payload,
		OccurredAt:        occurred,
		RecordedAt:        now,
		TimePrecision:     store.PrecisionExact,
		LifecycleStatus:   store.EventActive,
		TurnID:            turn.TurnID,
		ReplyTo:           turn.RequestEventID,
	}
	ev.SourceVersion = store.SourceVersion(ev)
	turn.AssistantEventID = ev.ID
	turn.Status = store.TurnCompleted
	finished := now
	turn.FinishedAt = &finished
	if reply.DeliveryState != "" {
		turn.DeliveryState = reply.DeliveryState
	}
	turn.DeliveryError = reply.DeliveryError
	return archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		if err := tx.AppendEvent(ev); err != nil {
			return err
		}
		return tx.PutTurn(turn)
	})
}

// FailTurn closes a turn that produced no answer. A failed turn never gains a
// reply event: the failure itself is the record.
func (s *Service) FailTurn(ctx context.Context, handle TurnHandle, class string, cause error) error {
	now := s.Now()
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, handle.TurnID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("turn %s not found", handle.TurnID)
	}
	if turn.Status != store.TurnProcessing {
		return nil
	}
	if class == "" {
		class = store.FailureUnknown
	}
	turn.Status = store.TurnFailed
	finished := now
	turn.FinishedAt = &finished
	turn.FailureClass = class
	if cause != nil {
		turn.FailureMessage = cause.Error()
	}
	return archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		return tx.PutTurn(turn)
	})
}

// InterruptTurn closes a turn that was abandoned, for example because the
// process stopped while the answer was still being generated.
func (s *Service) InterruptTurn(ctx context.Context, handle TurnHandle, cause error) error {
	now := s.Now()
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, handle.TurnID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("turn %s not found", handle.TurnID)
	}
	if turn.Status != store.TurnProcessing {
		return nil
	}
	turn.Status = store.TurnInterrupted
	finished := now
	turn.FinishedAt = &finished
	turn.FailureClass = store.FailureCancelled
	if cause != nil {
		turn.FailureMessage = cause.Error()
	}
	return archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		return tx.PutTurn(turn)
	})
}

// NoReplyTurn closes a turn she deliberately left unanswered. Silence is a
// real outcome and is not recorded as a failure.
func (s *Service) NoReplyTurn(ctx context.Context, handle TurnHandle, reason string) error {
	now := s.Now()
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, handle.TurnID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("turn %s not found", handle.TurnID)
	}
	if turn.Status != store.TurnProcessing {
		return nil
	}
	turn.Status = store.TurnNoReply
	finished := now
	turn.FinishedAt = &finished
	turn.FailureClass = ""
	turn.FailureMessage = reason
	return archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		return tx.PutTurn(turn)
	})
}

// RecordDelivery separates "she produced an answer" from "the platform
// accepted it". It is called after the send attempt, never before.
func (s *Service) RecordDelivery(ctx context.Context, handle TurnHandle, state string, cause error) error {
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, handle.TurnID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("turn %s not found", handle.TurnID)
	}
	if state == "" {
		state = store.DeliveryUnknown
	}
	turn.DeliveryState = state
	if cause != nil {
		turn.DeliveryError = cause.Error()
	}
	return archive.WithTx(ctx, func(tx store.ArchiveTx) error {
		return tx.PutTurn(turn)
	})
}

// RetryTurn opens a new attempt at a request that was never answered. It
// reuses the original request event, so the human input is not appended a
// second time and the retry can be recognised as a retry.
func (s *Service) RetryTurn(ctx context.Context, turnID string) (TurnHandle, error) {
	archive := s.st.Archive()
	turn, ok, err := archive.Turn(ctx, turnID)
	if err != nil {
		return TurnHandle{}, err
	}
	if !ok {
		return TurnHandle{}, fmt.Errorf("turn %s not found", turnID)
	}
	if turn.Status == store.TurnProcessing {
		return TurnHandle{}, fmt.Errorf("turn %s is still running", turnID)
	}
	ev, ok, err := archive.Event(ctx, turn.RequestEventID)
	if err != nil {
		return TurnHandle{}, err
	}
	if !ok {
		return TurnHandle{}, fmt.Errorf("request event %s not found", turn.RequestEventID)
	}
	in := TurnInput{
		PersonID:         turn.PersonID,
		ConversationID:   turn.ConversationID,
		ConversationType: turn.ConversationType,
		Channel:          turn.Channel,
		ActorID:          turn.ActorID,
		AudienceID:       turn.AudienceID,
		Role:             ev.Role,
		Kind:             ev.Kind,
		Content:          ev.Content,
		Payload:          ev.Payload,
		OccurredAt:       ev.OccurredAt,
		OccurredKnown:    true,
		TimePrecision:    ev.TimePrecision,
		ExternalID:       ev.ExternalID,
		RequestEventID:   turn.RequestEventID,
		RetryOf:          turn.TurnID,
		DecisionID:       turn.DecisionID,
	}
	return s.BeginTurn(ctx, in)
}

func audienceSet(audienceID string) []string {
	if strings.TrimSpace(audienceID) == "" {
		return nil
	}
	return []string{audienceID}
}

func participantSet(audienceID, actorID string) []string {
	out := make([]string, 0, 2)
	if strings.TrimSpace(audienceID) != "" {
		out = append(out, audienceID)
	}
	if strings.TrimSpace(actorID) != "" && actorID != audienceID {
		out = append(out, actorID)
	}
	return out
}
