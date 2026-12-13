package brain

import (
	"context"
	"fmt"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

// Outbox treats completed turns with an undelivered assistant event as the
// durable delivery queue. The event itself is never rewritten; only the
// mutable operational turn projection records delivery state.
type Outbox struct {
	store   store.EventStore
	channel Channel
	clock   kernel.Clock
}

func NewOutbox(eventStore store.EventStore, channel Channel, clock kernel.Clock) *Outbox {
	if eventStore == nil || channel == nil || clock == nil {
		panic("brain: outbox requires store, channel and clock")
	}
	return &Outbox{store: eventStore, channel: channel, clock: clock}
}

// DeliverPending retries turns that generated a reply but have no accepted
// receipt. Terminal "failed" deliveries are not retried forever by default;
// an operator/recovery policy may reset them deliberately.
func (o *Outbox) DeliverPending(ctx context.Context, personID string, limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	turns, err := o.store.Turns(ctx, store.TurnQuery{
		PersonID: personID, Status: store.TurnCompleted,
		Limit: limit, Ascending: true,
	})
	if err != nil {
		return 0, err
	}
	delivered := 0
	for _, turn := range turns {
		if turn.DeliveryState != "" && turn.DeliveryState != store.DeliveryNotAttempted && turn.DeliveryState != store.DeliveryUnknown {
			continue
		}
		updated, err := o.deliverTurn(ctx, turn)
		if err != nil {
			return delivered, err
		}
		if updated.DeliveryState == store.DeliverySent {
			delivered++
		}
	}
	return delivered, nil
}

func (o *Outbox) deliverTurn(ctx context.Context, turn store.ConversationTurn) (store.ConversationTurn, error) {
	if turn.AssistantEventID == "" {
		return turn, nil
	}
	event, found, err := o.store.CurrentEvent(ctx, turn.AssistantEventID)
	if err != nil {
		return turn, err
	}
	if !found || event.Content == "" {
		turn.DeliveryState = store.DeliveryFailed
		turn.DeliveryError = "assistant event missing or inactive"
		if err := o.store.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
			return turn, err
		}
		return turn, fmt.Errorf("assistant event %q missing or inactive", turn.AssistantEventID)
	}
	receipt, sendErr := o.channel.Send(ctx, OutboundMessage{
		DeliveryID: "delivery_" + turn.TurnID, ConversationID: turn.ConversationID,
		Body: event.Content, CorrelationID: turn.CorrelationID,
	})
	if sendErr != nil {
		receipt = DeliveryReceipt{State: ChannelDeliveryFailed, Error: sendErr.Error()}
	}
	if receipt.State == "" {
		receipt.State = ChannelDeliveryUnknown
	}
	turn.DeliveryState = receipt.State
	turn.DeliveryError = receipt.Error
	if err := o.store.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
		return turn, err
	}
	if sendErr != nil {
		return turn, sendErr
	}
	return turn, nil
}
