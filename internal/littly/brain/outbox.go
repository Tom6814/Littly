package brain

import (
	"context"
	"fmt"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
)

// Outbox treats completed turns with an undelivered assistant event as the
// durable delivery queue. The event itself is never rewritten; only the
// mutable operational turn projection records delivery state.
type Outbox struct {
	store        store.EventStore
	channel      Channel
	clock        kernel.Clock
	personaStore persona.Store
}

func NewOutbox(eventStore store.EventStore, channel Channel, clock kernel.Clock) *Outbox {
	if eventStore == nil || channel == nil || clock == nil {
		panic("brain: outbox requires store, channel and clock")
	}
	return &Outbox{store: eventStore, channel: channel, clock: clock}
}

// SetPersonaStore lets successful delivery project first-person commitments.
// The projection belongs to delivery, not generation: a promise nobody could
// receive is not yet a social commitment.
func (o *Outbox) SetPersonaStore(personaStore persona.Store) {
	o.personaStore = personaStore
}

// DeliverPending retries turns that generated a reply but have no accepted
// receipt. Retryable failures use the durable NextDeliveryAt backoff cursor;
// a message is never dropped merely because one channel attempt failed.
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
	now := o.clock.Now()
	for _, turn := range turns {
		if turn.DeliveryState == store.DeliverySent {
			continue
		}
		if turn.NextDeliveryAt != nil && now.Before(*turn.NextDeliveryAt) {
			continue
		}
		updated, err := o.deliverTurn(ctx, turn)
		if updated.DeliveryState == store.DeliverySent {
			delivered++
		}
		if err != nil && updated.DeliveryState == turn.DeliveryState {
			// Store/projection failures are fatal to the scan; ordinary channel
			// failures are already recorded on the mutable turn projection and
			// must not prevent other queued messages from trying.
			return delivered, err
		}
	}
	return delivered, nil
}

// DeliverOne retries one completed turn by id. It is used by proactive work
// that intentionally queues first and then attempts delivery atomically in
// the same work unit.
func (o *Outbox) DeliverOne(ctx context.Context, turnID string) (store.ConversationTurn, error) {
	turn, found, err := o.store.Turn(ctx, turnID)
	if err != nil {
		return store.ConversationTurn{}, err
	}
	if !found {
		return store.ConversationTurn{}, fmt.Errorf("turn %q not found", turnID)
	}
	if turn.NextDeliveryAt != nil && o.clock.Now().Before(*turn.NextDeliveryAt) {
		return turn, nil
	}
	return o.deliverTurn(ctx, turn)
}

func deliveryBackoff(attempts int) time.Duration {
	if attempts <= 1 {
		return time.Minute
	}
	backoff := time.Minute << minInt(attempts-1, 5)
	if backoff > 30*time.Minute {
		return 30 * time.Minute
	}
	return backoff
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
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
		DeliveryID: "delivery_" + turn.TurnID, ConversationID: turn.ConversationID, Channel: turn.Channel,
		Body: event.Content, CorrelationID: turn.CorrelationID,
	})
	if sendErr != nil {
		receipt = DeliveryReceipt{State: ChannelDeliveryFailed, Error: sendErr.Error()}
	}
	if receipt.State == "" {
		receipt.State = ChannelDeliveryUnknown
	}
	turn.DeliveryAttempts++
	turn.DeliveryState = receipt.State
	turn.DeliveryError = receipt.Error
	if receipt.State == ChannelDeliverySent {
		turn.NextDeliveryAt = nil
	} else {
		next := o.clock.Now().Add(deliveryBackoff(turn.DeliveryAttempts))
		turn.NextDeliveryAt = &next
	}
	if err := o.store.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
		return turn, err
	}
	if receipt.State == ChannelDeliverySent {
		RecordCommitments(ctx, o.personaStore, event, o.clock.Now())
	}
	if sendErr != nil {
		return turn, sendErr
	}
	return turn, nil
}
