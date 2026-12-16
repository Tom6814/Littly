package channelwechat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
)

func TestInboundFromHubMessagePrivateText(t *testing.T) {
	raw := json.RawMessage(`{"seq_id":42,"sender":"friend@wx","timestamp":1770000000000,"items":[{"type":"text","text":"你好"},{"type":"image"}]}`)
	inbound, ok := inboundFromHubMessage(raw)
	if !ok {
		t.Fatal("message was not accepted")
	}
	if inbound.Channel != "wechat" || inbound.ConversationID != "wechat-private-friend@wx" || inbound.ActorID != "friend@wx" || inbound.Content != "你好" {
		t.Fatalf("wrong inbound envelope: %+v", inbound)
	}
	if inbound.RequestKey != "openilink:wechat:42" || inbound.ExternalID != "42" {
		t.Fatalf("idempotency identity wrong: %+v", inbound)
	}
	unsupported, _ := inbound.Metadata["unsupported_item_types"].([]string)
	if len(unsupported) != 1 || unsupported[0] != "image" {
		t.Fatalf("unsupported items not preserved as metadata: %+v", inbound.Metadata)
	}
}

func TestInboundFromHubMessageGroup(t *testing.T) {
	raw := json.RawMessage(`{"seq_id":43,"external_id":"wx-msg-43","sender":"friend@wx","group_id":"room-1","timestamp":1770000000,"items":[{"type":"text","text":"大家"}]}`)
	inbound, ok := inboundFromHubMessage(raw)
	if !ok {
		t.Fatal("group message was not accepted")
	}
	if inbound.ConversationType != "group" || inbound.ConversationID != "wechat-group-room-1" {
		t.Fatalf("wrong group conversation: %+v", inbound)
	}
}

func TestSendTextPostsRecipientAndText(t *testing.T) {
	var gotRecipient, gotText, gotKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/channels/send" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		gotKey = r.URL.Query().Get("key")
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotRecipient, gotText = body["recipient"], body["text"]
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"client_id":"client-1"}`))
	}))
	defer server.Close()
	connector := New(Config{HubURL: server.URL, APIKey: "channel-key"})
	clientID, err := connector.sendText(context.Background(), "friend@wx", "你好")
	if err != nil {
		t.Fatal(err)
	}
	if clientID != "client-1" || gotRecipient != "friend@wx" || gotText != "你好" || gotKey != "channel-key" {
		t.Fatalf("unexpected send: client=%q recipient=%q text=%q key=%q", clientID, gotRecipient, gotText, gotKey)
	}
}

func TestWechatRecipientAndWSURL(t *testing.T) {
	recipient := wechatRecipient(brain.OutboundMessage{ConversationID: "wechat-private-friend@wx"})
	if recipient != "friend@wx" {
		t.Fatalf("recipient %q", recipient)
	}
	wsURL, err := openiLinkWSURL("https://hub.example/base/", "key with space")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(wsURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "wss" || parsed.Path != "/base/api/v1/channels/connect" || parsed.Query().Get("key") != "key with space" {
		t.Fatalf("wrong ws url %s", wsURL)
	}
}

func TestConnectorRunPushesHubMessageToGateway(t *testing.T) {
	gatewayReceived := make(chan []byte, 1)
	gatewayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gatewayReceived <- body
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gatewayServer.Close()

	accepted := make(chan struct{}, 1)
	hubServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "test done")
		accepted <- struct{}{}
		data, _ := json.Marshal(map[string]any{
			"seq_id": 42, "sender": "friend@wx", "timestamp": 1770000000000,
			"items": []map[string]string{{"type": "text", "text": "晚上好"}},
		})
		envelope, _ := json.Marshal(map[string]any{"type": "message", "data": json.RawMessage(data)})
		_ = conn.Write(context.Background(), websocket.MessageText, envelope)
		<-r.Context().Done()
	}))
	defer hubServer.Close()

	connector := New(Config{Plugin: "wechat-test", Secret: "plugin-secret", HubURL: hubServer.URL, APIKey: "hub-key", GatewayURL: gatewayServer.URL})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = connector.runOnce(ctx) }()
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("hub websocket was not accepted")
	}
	select {
	case raw := <-gatewayReceived:
		var inbound gateway.InboundEnvelope
		if err := json.Unmarshal(raw, &inbound); err != nil {
			t.Fatal(err)
		}
		if inbound.Channel != "wechat" || inbound.ConversationID != "wechat-private-friend@wx" || inbound.Content != "晚上好" {
			t.Fatalf("gateway received wrong inbound: %+v", inbound)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not receive inbound message")
	}
}

func TestSignedDeliveryPostsToOpeniLink(t *testing.T) {
	sent := make(chan map[string]string, 2)
	hubServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent <- body
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"client_id":"client-9"}`))
	}))
	defer hubServer.Close()
	connector := New(Config{Plugin: "wechat-test", Secret: "plugin-secret", HubURL: hubServer.URL, APIKey: "hub-key"})
	deliveryRaw, _ := json.Marshal(gateway.DeliveryRequest{Plugin: "wechat-test", Message: brain.OutboundMessage{
		DeliveryID: "delivery-wechat", ConversationID: "wechat-private-friend@wx", Channel: "wechat", Body: "我在微信",
	}})
	newSignedRequest := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewReader(deliveryRaw))
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("x-littly-timestamp", timestamp)
		req.Header.Set("x-littly-signature", gateway.Signature("plugin-secret", timestamp, deliveryRaw))
		return req
	}
	recorder := httptest.NewRecorder()
	connector.handleDeliver(recorder, newSignedRequest())
	if recorder.Code != http.StatusOK {
		t.Fatalf("deliver status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	select {
	case body := <-sent:
		if body["recipient"] != "friend@wx" || body["text"] != "我在微信" {
			t.Fatalf("wrong hub send body: %+v", body)
		}
	case <-time.After(time.Second):
		t.Fatal("hub did not receive send")
	}
	var receipt gateway.DeliveryResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.State != brain.ChannelDeliverySent || receipt.ExternalID != "client-9" {
		t.Fatalf("wrong receipt: %+v", receipt)
	}
	duplicateRecorder := httptest.NewRecorder()
	connector.handleDeliver(duplicateRecorder, newSignedRequest())
	if duplicateRecorder.Code != http.StatusOK {
		t.Fatalf("duplicate deliver status=%d", duplicateRecorder.Code)
	}
	select {
	case extra := <-sent:
		t.Fatalf("duplicate delivery reached hub again: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSendTextRefusesMissingRecipient(t *testing.T) {
	connector := New(Config{HubURL: "http://127.0.0.1", APIKey: "channel-key"})
	if _, err := connector.sendText(context.Background(), "", "你好"); err == nil {
		t.Fatal("missing recipient was accepted")
	}
}
