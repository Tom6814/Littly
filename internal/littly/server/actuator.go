package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
)

type commitmentActuator struct {
	events    store.EventStore
	persona   persona.Store
	proactive *brain.ProactiveService
	outbox    *brain.Outbox
	clock     kernel.Clock
}

func (a *commitmentActuator) Act(ctx context.Context, request life.ActRequest) (life.ActResult, error) {
	if request.Intention.Kind != "commitment" || !strings.HasPrefix(request.Intention.ID, "goal:") {
		return life.ActResult{}, nil
	}
	if !request.InterruptAllowed {
		return life.ActResult{Summary: "不打断，先等待"}, nil
	}
	goalID := strings.TrimPrefix(request.Intention.ID, "goal:")
	goal, found, err := a.persona.Goal(ctx, goalID)
	if err != nil {
		return life.ActResult{}, err
	}
	if !found || goal.Status != persona.GoalOpen {
		return life.ActResult{Summary: "承诺已经处理过"}, nil
	}
	source, found, err := a.events.CurrentEvent(ctx, goal.SourceEventID)
	if err != nil {
		return life.ActResult{}, err
	}
	if !found {
		return life.ActResult{}, fmt.Errorf("commitment %q source evidence missing", goal.ID)
	}
	if source.Role != "assistant" || source.PeerID == "" || source.ConversationID == "" {
		return life.ActResult{}, fmt.Errorf("commitment %q source evidence is not a delivered conversational promise", goal.ID)
	}
	proactive, err := a.proactive.Generate(ctx, brain.ProactiveRequest{
		ConversationID: source.ConversationID, ConversationType: source.ConversationType,
		Channel: source.Channel, RecipientID: source.PeerID, ParticipantIDs: source.ParticipantIDs,
		AudienceScope: source.AudienceScope, AudiencePeopleIDs: source.AudiencePeopleIDs,
		CommitmentText: goal.Text, Occasion: "这件事到了该跟进的时候",
		IdempotencyKey: "commitment_" + goal.ID,
	})
	if err != nil {
		return life.ActResult{}, err
	}
	turn, err := a.outbox.DeliverOne(ctx, proactive.Turn.TurnID)
	if err != nil {
		return life.ActResult{}, err
	}
	delivered := turn.DeliveryState == store.DeliverySent
	now := a.clock.Now()
	if delivered {
		goal.Status = persona.GoalDone
		goal.CompletedAt = now
	} else if turn.DeliveryState == store.DeliveryFailed {
		// A failed proactive send must not become once-per-minute harassment.
		// Keep the promise open, but back off before it can spend another attempt.
		goal.DueAt = now.Add(30 * time.Minute)
	}
	goal.UpdatedAt = now
	if delivered || turn.DeliveryState == store.DeliveryFailed {
		if err := a.persona.PutGoal(ctx, goal); err != nil {
			return life.ActResult{}, err
		}
	}
	return life.ActResult{Acted: true, Delivered: delivered, Tokens: proactive.Tokens, Summary: "履行一个承诺"}, nil
}

type socialOutreachActuator struct {
	events    store.EventStore
	persona   persona.Store
	social    social.Store
	proactive *brain.ProactiveService
	outbox    *brain.Outbox
	clock     kernel.Clock
}

func (a *socialOutreachActuator) Act(ctx context.Context, request life.ActRequest) (life.ActResult, error) {
	if request.Intention.Kind != "social_outreach" || !strings.HasPrefix(request.Intention.ID, "goal:") {
		return life.ActResult{}, nil
	}
	if !request.InterruptAllowed {
		return life.ActResult{Summary: "现在不适合开口，先等待"}, nil
	}
	goalID := strings.TrimPrefix(request.Intention.ID, "goal:")
	goal, found, err := a.persona.Goal(ctx, goalID)
	if err != nil {
		return life.ActResult{}, err
	}
	if !found || goal.Status != persona.GoalOpen {
		return life.ActResult{Summary: "想联系人的念头已经处理过"}, nil
	}
	source, found, err := a.events.CurrentEvent(ctx, goal.SourceEventID)
	if err != nil {
		return life.ActResult{}, err
	}
	recipient := strings.TrimSpace(goal.TargetPersonID)
	if recipient == "" {
		recipient = source.PeerID
	}
	if recipient == "" && source.ActorID != "" && source.ActorID != "littly" {
		recipient = source.ActorID
	}
	conversationID := source.ConversationID
	conversationType := source.ConversationType
	channel := source.Channel
	participants := source.ParticipantIDs
	audienceScope := source.AudienceScope
	audiencePeople := source.AudiencePeopleIDs
	if recipient != "" && a.social != nil {
		accounts, err := a.social.AccountsForPerson(ctx, firstNonEmptyString(goal.InstanceID, "littly"), recipient)
		if err != nil {
			return life.ActResult{}, err
		}
		for _, account := range accounts {
			if strings.TrimSpace(account.ConversationID) == "" {
				continue
			}
			conversationID = account.ConversationID
			conversationType = "private"
			channel = account.Channel
			participants = []string{recipient, firstNonEmptyString(goal.InstanceID, "littly")}
			audienceScope = store.AudienceDyadPrivate
			audiencePeople = []string{recipient}
			break
		}
	}
	if !found || recipient == "" || conversationID == "" {
		goal.Status = persona.GoalFailed
		goal.UpdatedAt = a.clock.Now()
		_ = a.persona.PutGoal(ctx, goal)
		return life.ActResult{}, fmt.Errorf("social outreach %q lacks a real conversation recipient", goal.ID)
	}
	proactive, err := a.proactive.Generate(ctx, brain.ProactiveRequest{
		ConversationID: conversationID, ConversationType: conversationType,
		Channel: channel, RecipientID: recipient, ParticipantIDs: participants,
		AudienceScope: audienceScope, AudiencePeopleIDs: audiencePeople,
		CommitmentText: goal.Text, Occasion: "这个想联系对方的愿望已经到了可以表达的时候",
		Style: "self_initiated_social", IdempotencyKey: "social_outreach_" + goal.ID,
	})
	if err != nil {
		return life.ActResult{}, err
	}
	turn, err := a.outbox.DeliverOne(ctx, proactive.Turn.TurnID)
	if err != nil {
		return life.ActResult{}, err
	}
	delivered := turn.DeliveryState == store.DeliverySent
	now := a.clock.Now()
	if delivered {
		goal.Status = persona.GoalDone
		goal.CompletedAt = now
	} else if turn.DeliveryState == store.DeliveryFailed {
		goal.DueAt = now.Add(30 * time.Minute)
	}
	goal.UpdatedAt = now
	if delivered || turn.DeliveryState == store.DeliveryFailed {
		if err := a.persona.PutGoal(ctx, goal); err != nil {
			return life.ActResult{}, err
		}
	}
	return life.ActResult{Acted: true, Delivered: delivered, Tokens: proactive.Tokens, Summary: "主动联系了一个想起的人"}, nil
}
