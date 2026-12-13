package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
)

func TestWebhookChannelPostsSignedOutboundMessage(t *testing.T) {
	var body []byte
	var signature string
	var timestamp string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		signature = r.Header.Get("x-littly-signature")
		timestamp = r.Header.Get("x-littly-timestamp")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	channel, err := NewWebhookChannel(server.URL, "secret", time.Second, kernel.RealClock{})
	if err != nil {
		t.Fatal(err)
	}
	msg := brain.OutboundMessage{DeliveryID: "d1", ConversationID: "c1", Channel: "telegram", Body: "你好"}
	receipt, err := channel.Send(context.Background(), msg)
	if err != nil || receipt.State != brain.ChannelDeliverySent {
		t.Fatalf("send receipt=%+v err=%v", receipt, err)
	}
	if timestamp == "" {
		t.Fatal("webhook timestamp missing")
	}
	mac := hmac.New(sha256.New, []byte("secret"))
	_, _ = mac.Write([]byte(timestamp + "." + string(body)))
	if signature != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("bad signature %q", signature)
	}
	var decoded brain.OutboundMessage
	if err := json.Unmarshal(body, &decoded); err != nil || decoded.Channel != "telegram" || decoded.Body != "你好" {
		t.Fatalf("bad webhook body %s err=%v", body, err)
	}
}

func TestRoutedChannelUsesExternalOnlyForNonLocalChannels(t *testing.T) {
	local := &brain.FakeChannel{}
	external := &brain.FakeChannel{}
	routed := RoutedChannel{Local: local, External: external}
	_, _ = routed.Send(context.Background(), brain.OutboundMessage{Channel: "web", Body: "local"})
	_, _ = routed.Send(context.Background(), brain.OutboundMessage{Channel: "telegram", Body: "external"})
	if len(local.Sent) != 1 || len(external.Sent) != 1 {
		t.Fatalf("routing wrong local=%+v external=%+v", local.Sent, external.Sent)
	}
}

func TestChannelCapabilitiesAreExplicitAndConservative(t *testing.T) {
	local := NewLocalChannel(kernel.RealClock{})
	if caps := local.Capabilities("web"); !caps.Text || !caps.Presence {
		t.Fatalf("local capabilities wrong: %+v", caps)
	}
	webhook, err := NewWebhookChannel("http://127.0.0.1/callback", "", time.Second, kernel.RealClock{})
	if err != nil {
		t.Fatal(err)
	}
	if caps := webhook.Capabilities("telegram"); !caps.Text || caps.Presence || caps.Receipts || caps.Images {
		t.Fatalf("generic webhook capabilities overclaim: %+v", caps)
	}
	routed := RoutedChannel{Local: local, External: webhook}
	if caps := routed.Capabilities("telegram"); caps.Presence {
		t.Fatalf("routed external capabilities wrong: %+v", caps)
	}
	if caps := routed.Capabilities("web"); !caps.Presence {
		t.Fatalf("routed local capabilities wrong: %+v", caps)
	}
}
