package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
)

// WebhookChannel is the generic outbound edge adapter for channels that can
// receive a signed JSON callback. Platform-specific inbound adapters may post
// to /v3/chat; this adapter is deliberately small and honest about delivery.
type WebhookChannel struct {
	url    string
	secret string
	client *http.Client
	clock  kernel.Clock
}

func NewWebhookChannel(url, secret string, timeout time.Duration, clock kernel.Clock) (*WebhookChannel, error) {
	if strings.TrimSpace(url) == "" {
		return nil, fmt.Errorf("webhook channel url is required")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if clock == nil {
		clock = kernel.RealClock{}
	}
	return &WebhookChannel{url: url, secret: secret, client: &http.Client{Timeout: timeout}, clock: clock}, nil
}

func (c *WebhookChannel) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error()}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error()}, err
	}
	req.Header.Set("content-type", "application/json")
	if c.secret != "" {
		timestamp := strconv.FormatInt(c.clock.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(c.secret))
		_, _ = mac.Write([]byte(timestamp + "." + string(body)))
		req.Header.Set("x-littly-timestamp", timestamp)
		req.Header.Set("x-littly-signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error(), ReceivedAt: c.clock.Now()}, err
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := fmt.Errorf("webhook delivery status %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error(), ReceivedAt: c.clock.Now()}, err
	}
	return brain.DeliveryReceipt{State: brain.ChannelDeliverySent, ReceivedAt: c.clock.Now()}, nil
}

// RoutedChannel keeps local interactive surfaces in-process while sending
// non-local channel traffic to an external edge adapter when one is configured.
type RoutedChannel struct {
	Local    brain.Channel
	External brain.Channel
}

func (c RoutedChannel) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	channel := strings.ToLower(strings.TrimSpace(msg.Channel))
	if c.External != nil && channel != "" && channel != "web" && channel != "cli" && channel != "local" {
		return c.External.Send(ctx, msg)
	}
	if c.Local != nil {
		return c.Local.Send(ctx, msg)
	}
	return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: "no channel adapter"}, fmt.Errorf("no channel adapter")
}

func (c *WebhookChannel) Capabilities(channel string) brain.ChannelCapabilities {
	// A generic signed callback can carry text, but it cannot honestly claim
	// platform-native receipts, presence, edits or rich media.
	return brain.ChannelCapabilities{Text: true}
}

func (c RoutedChannel) Capabilities(channel string) brain.ChannelCapabilities {
	name := strings.ToLower(strings.TrimSpace(channel))
	if c.External != nil && name != "" && name != "web" && name != "cli" && name != "local" {
		return brain.CapabilitiesFor(c.External, channel)
	}
	if c.Local != nil {
		return brain.CapabilitiesFor(c.Local, channel)
	}
	return brain.ChannelCapabilities{}
}
