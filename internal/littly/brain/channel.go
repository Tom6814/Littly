package brain

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	ChannelDeliverySent    = "sent"
	ChannelDeliveryFailed  = "failed"
	ChannelDeliveryUnknown = "unknown"
)

// OutboundMessage is one attempt-independent message the runtime wants a
// channel to deliver. DeliveryID is the idempotency boundary: a retry reuses
// it rather than creating a new visible message.
type OutboundMessage struct {
	DeliveryID     string            `json:"delivery_id"`
	ConversationID string            `json:"conversation_id"`
	Channel        string            `json:"channel,omitempty"`
	Body           string            `json:"body"`
	ReplyTo        string            `json:"reply_to,omitempty"`
	CorrelationID  string            `json:"correlation_id,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

// DeliveryReceipt is the channel's receipt, not the model's claim. A model
// saying "I sent it" can never create this state by itself.
type DeliveryReceipt struct {
	State      string    `json:"state"`
	ExternalID string    `json:"external_id,omitempty"`
	Error      string    `json:"error,omitempty"`
	ReceivedAt time.Time `json:"received_at"`
}

// Channel is the outbound delivery port implemented by edge adapters.
type Channel interface {
	Send(ctx context.Context, msg OutboundMessage) (DeliveryReceipt, error)
}

var ErrFakeChannelExhausted = errors.New("fake channel receipt queue exhausted")

// FakeChannel records outbound messages and can deterministically simulate
// sent, failed, unknown and duplicate delivery behavior.
type FakeChannel struct {
	mu       sync.Mutex
	Sent     []OutboundMessage
	Receipts []DeliveryReceipt
	Errors   []error
	Now      func() time.Time
}

func (f *FakeChannel) Send(ctx context.Context, msg OutboundMessage) (DeliveryReceipt, error) {
	if err := ctx.Err(); err != nil {
		return DeliveryReceipt{}, err
	}
	f.mu.Lock()
	f.Sent = append(f.Sent, msg)
	var receipt DeliveryReceipt
	var err error
	if len(f.Receipts) > 0 {
		receipt = f.Receipts[0]
		f.Receipts = f.Receipts[1:]
	} else if len(f.Errors) > 0 {
		err = f.Errors[0]
		f.Errors = f.Errors[1:]
	} else {
		err = ErrFakeChannelExhausted
	}
	now := f.Now
	f.mu.Unlock()
	if receipt.State == "" && err == nil {
		receipt.State = ChannelDeliverySent
	}
	if receipt.ReceivedAt.IsZero() {
		if now != nil {
			receipt.ReceivedAt = now()
		} else {
			receipt.ReceivedAt = time.Unix(0, 0).UTC()
		}
	}
	return receipt, err
}
