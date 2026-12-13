package server

import (
	"context"
	"sync"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
)

// LocalChannel is the minimal real channel adapter for the local web UI. It is
// not a test fake: outbound facts are delivered into a durable-in-process feed
// that the browser polls. Restart recovery still comes from the outbox.
type LocalChannel struct {
	clock kernel.Clock

	mu       sync.RWMutex
	messages []brain.OutboundMessage
}

func NewLocalChannel(clock kernel.Clock) *LocalChannel {
	if clock == nil {
		panic("server: nil local channel clock")
	}
	return &LocalChannel{clock: clock}
}

func (c *LocalChannel) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	c.mu.Lock()
	c.messages = append(c.messages, msg)
	c.mu.Unlock()
	return brain.DeliveryReceipt{State: brain.ChannelDeliverySent, ReceivedAt: c.clock.Now()}, nil
}

func (c *LocalChannel) MessagesSince(index int) ([]brain.OutboundMessage, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if index < 0 {
		index = 0
	}
	if index > len(c.messages) {
		index = len(c.messages)
	}
	out := append([]brain.OutboundMessage(nil), c.messages[index:]...)
	return out, len(c.messages)
}

func (c *LocalChannel) Capabilities(channel string) brain.ChannelCapabilities {
	return brain.ChannelCapabilities{Text: true, Reply: true, Presence: true}
}
