package brain

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// ChannelCapabilities declares what an edge adapter can truthfully do. The
// runtime must use this instead of assuming every channel supports images,
// replies, edits, presence or receipts.
type ChannelCapabilities struct {
	Text      bool `json:"text"`
	Images    bool `json:"images,omitempty"`
	Reply     bool `json:"reply,omitempty"`
	Group     bool `json:"group,omitempty"`
	Edit      bool `json:"edit,omitempty"`
	Withdraw  bool `json:"withdraw,omitempty"`
	Receipts  bool `json:"receipts,omitempty"`
	RateLimit bool `json:"rate_limit,omitempty"`
	Presence  bool `json:"presence,omitempty"`
}

// CapabilityChannel is an optional extension implemented by real adapters.
// Unknown adapters conservatively support text only.
type CapabilityChannel interface {
	Capabilities(channel string) ChannelCapabilities
}

func CapabilitiesFor(channel Channel, name string) ChannelCapabilities {
	if provider, ok := channel.(CapabilityChannel); ok {
		return provider.Capabilities(name)
	}
	return ChannelCapabilities{Text: true}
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

// ChannelPlaceLabel names the social place in the way she should understand it.
// It is intentionally semantic rather than adapter-specific.
func ChannelPlaceLabel(channel string) string {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "wechat", "wx":
		return "微信"
	case "qq":
		return "QQ"
	case "feishu", "lark":
		return "飞书"
	case "telegram":
		return "Telegram"
	case "discord":
		return "Discord"
	case "slack":
		return "Slack"
	case "x", "twitter":
		return "X"
	case "email", "mail":
		return "邮箱"
	case "fake":
		return "测试渠道"
	case "web", "cli", "local", "":
		return ""
	default:
		return strings.TrimSpace(channel)
	}
}

// ChannelSocialContext is a first-person-ready situational fact. It says where
// the interaction is happening without exposing connector machinery.
func ChannelSocialContext(channel, conversationType string) string {
	label := ChannelPlaceLabel(channel)
	if label == "" {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(conversationType)) {
	case "group":
		return fmt.Sprintf("这段对话发生在%s的群聊里。", label)
	case "private", "":
		return fmt.Sprintf("这段对话发生在%s的私聊里。", label)
	default:
		return fmt.Sprintf("这段对话发生在%s。", label)
	}
}
