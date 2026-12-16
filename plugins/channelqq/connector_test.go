package channelqq

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
)

func TestInboundFromOneBotGroupSegments(t *testing.T) {
	message, _ := json.Marshal([]map[string]any{
		{"type": "text", "data": map[string]any{"text": "你好"}},
		{"type": "image", "data": map[string]any{"file": "x"}},
		{"type": "text", "data": map[string]any{"text": "，在吗"}},
	})
	inbound, ok := inboundFromOneBot(onebotFrame{
		PostType: "message", MessageType: "group", MessageID: 99, UserID: 123, GroupID: 456, Time: 1770000000, Message: message,
	})
	if !ok {
		t.Fatal("message was not accepted")
	}
	if inbound.Channel != "qq" || inbound.ConversationType != "group" || inbound.ConversationID != "qq-group-456" || inbound.ActorID != "123" || inbound.Content != "你好，在吗" {
		t.Fatalf("wrong inbound envelope: %+v", inbound)
	}
	if inbound.RequestKey != "onebot:qq:99" || inbound.OccurredAt != time.Unix(1770000000, 0).UTC() {
		t.Fatalf("idempotency/time wrong: %+v", inbound)
	}
}

func TestExtractOneBotTextStripsCQCodes(t *testing.T) {
	if got := stripCQCodes("你好[CQ:image,file=x]在吗"); got != "你好在吗" {
		t.Fatalf("cq strip got %q", got)
	}
}

func TestQQActionTargetsPrivateAndGroupConversations(t *testing.T) {
	action, params, err := qqAction(brain.OutboundMessage{ConversationID: "qq-private-123", Body: "hello"})
	if err != nil || action != "send_private_msg" || params["user_id"] != int64(123) {
		t.Fatalf("private action=%q params=%+v err=%v", action, params, err)
	}
	action, params, err = qqAction(brain.OutboundMessage{ConversationID: "qq-group-456", Body: "hello"})
	if err != nil || action != "send_group_msg" || params["group_id"] != int64(456) {
		t.Fatalf("group action=%q params=%+v err=%v", action, params, err)
	}
}

func TestOneBotWSURLAddsAccessToken(t *testing.T) {
	wsURL, err := onebotWSURL("https://onebot.example/ws?existing=1", "token value")
	if err != nil {
		t.Fatal(err)
	}
	if wsURL != "wss://onebot.example/ws?access_token=token+value&existing=1" {
		t.Fatalf("wrong ws url %s", wsURL)
	}
}

func TestConnectorEndToEndOneBotAndGateway(t *testing.T) {
	gatewayReceived := make(chan []byte, 1)
	gatewayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/gateway/inbound" {
			t.Fatalf("unexpected gateway path %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		gatewayReceived <- body
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gatewayServer.Close()

	accepted := make(chan struct{}, 1)
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "test done")
		accepted <- struct{}{}
		event, _ := json.Marshal(map[string]any{
			"post_type": "message", "message_type": "private", "message_id": 77, "user_id": 12345,
			"time": 1770000000, "raw_message": "在吗", "message": "在吗",
		})
		_ = conn.Write(context.Background(), websocket.MessageText, event)
		for {
			_, raw, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var action struct {
				Action string         `json:"action"`
				Params map[string]any `json:"params"`
				Echo   string         `json:"echo"`
			}
			if err := json.Unmarshal(raw, &action); err != nil || action.Echo == "" {
				continue
			}
			if action.Action != "send_private_msg" || action.Params["message"] != "我在" {
				t.Errorf("unexpected action: %+v", action)
			}
			response, _ := json.Marshal(map[string]any{"status": "ok", "retcode": 0, "echo": action.Echo, "data": map[string]any{"message_id": 7788}})
			_ = conn.Write(context.Background(), websocket.MessageText, response)
		}
	}))
	defer wsServer.Close()

	connector := New(Config{Plugin: "qq-test", Secret: "plugin-secret", OneBotURL: wsServer.URL, GatewayURL: gatewayServer.URL})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- connector.runOnce(ctx) }()
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("onebot websocket was not accepted")
	}
	select {
	case raw := <-gatewayReceived:
		var inbound gateway.InboundEnvelope
		if err := json.Unmarshal(raw, &inbound); err != nil {
			t.Fatal(err)
		}
		if inbound.Channel != "qq" || inbound.ConversationID != "qq-private-12345" || inbound.Content != "在吗" {
			t.Fatalf("gateway received wrong inbound: %+v", inbound)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not receive inbound message")
	}

	deliveryRaw, _ := json.Marshal(gateway.DeliveryRequest{Plugin: "qq-test", Message: brain.OutboundMessage{
		DeliveryID: "delivery-test", ConversationID: "qq-private-12345", Channel: "qq", Body: "我在",
	}})
	req := httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewReader(deliveryRaw))
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("x-littly-timestamp", timestamp)
	req.Header.Set("x-littly-signature", gateway.Signature("plugin-secret", timestamp, deliveryRaw))
	recorder := httptest.NewRecorder()
	connector.handleDeliver(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("deliver status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var receipt gateway.DeliveryResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.State != brain.ChannelDeliverySent || receipt.ExternalID != "7788" {
		t.Fatalf("wrong receipt: %+v", receipt)
	}
	cancel()
	select {
	case <-runErr:
	case <-time.After(time.Second):
	}
}
