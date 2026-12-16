package gateway_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/plugins/channelfake"
)

func TestRouterDeliversSignedOutboundToRegisteredPlugin(t *testing.T) {
	connector := channelfake.New("fake", "fake", "plugin-secret", "")
	connectorServer := httptest.NewServer(connector.Handler())
	defer connectorServer.Close()

	local := &brain.FakeChannel{Now: func() time.Time { return time.Unix(1, 0).UTC() }}
	router := gateway.NewRouter(local, kernel.RealClock{})
	if err := router.RegisterPlugin(gateway.PluginConfig{
		Name: "fake", DisplayName: "测试渠道", Channels: []string{"fake"}, URL: connectorServer.URL + "/deliver", Secret: "plugin-secret",
		Capabilities: brain.ChannelCapabilities{Text: true, Reply: true, Group: true},
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := router.Send(context.Background(), brain.OutboundMessage{DeliveryID: "d1", ConversationID: "c1", Channel: "fake", Body: "你好"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if receipt.State != brain.ChannelDeliverySent || receipt.ExternalID == "" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	messages := connector.Messages()
	if len(messages) != 1 || messages[0].Plugin != "fake" || messages[0].Message.Body != "你好" || messages[0].Message.DeliveryID != "d1" {
		t.Fatalf("connector did not receive routed delivery: %+v", messages)
	}
	if caps := router.Capabilities("fake"); !caps.Text || !caps.Group || !caps.Reply {
		t.Fatalf("plugin capabilities not exposed: %+v", caps)
	}
	health := router.Health()
	if len(health) != 1 || health[0].OutboundAttempts != 1 || health[0].OutboundSent != 1 {
		t.Fatalf("plugin health not recorded: %+v", health)
	}
}

func TestRouterDoesNotTrustWrongConnectorSignature(t *testing.T) {
	connector := channelfake.New("fake", "fake", "connector-secret", "")
	connectorServer := httptest.NewServer(connector.Handler())
	defer connectorServer.Close()

	router := gateway.NewRouter(&brain.FakeChannel{}, kernel.RealClock{})
	if err := router.RegisterPlugin(gateway.PluginConfig{
		Name: "fake", Channels: []string{"fake"}, URL: connectorServer.URL + "/deliver", Secret: "wrong-secret",
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := router.Send(context.Background(), brain.OutboundMessage{DeliveryID: "d1", ConversationID: "c1", Channel: "fake", Body: "你好"})
	if err == nil {
		t.Fatal("wrong signature unexpectedly succeeded")
	}
	if receipt.State != brain.ChannelDeliveryFailed {
		t.Fatalf("unexpected receipt state: %+v", receipt)
	}
	if len(connector.Messages()) != 0 {
		t.Fatalf("connector accepted unsigned/wrongly signed delivery")
	}
}

func TestRouterKeepsLocalConversationInProcess(t *testing.T) {
	local := &brain.FakeChannel{Receipts: []brain.DeliveryReceipt{{State: brain.ChannelDeliverySent}}, Now: func() time.Time { return time.Unix(1, 0).UTC() }}
	router := gateway.NewRouter(local, kernel.RealClock{})
	receipt, err := router.Send(context.Background(), brain.OutboundMessage{DeliveryID: "local-1", ConversationID: "local", Channel: "web", Body: "hi"})
	if err != nil || receipt.State != brain.ChannelDeliverySent {
		t.Fatalf("local send receipt=%+v err=%v", receipt, err)
	}
	if len(local.Sent) != 1 {
		t.Fatalf("local channel was bypassed: %+v", local.Sent)
	}
}

func TestRouterRejectsDuplicateExactChannelRegistration(t *testing.T) {
	router := gateway.NewRouter(&brain.FakeChannel{}, kernel.RealClock{})
	first := gateway.PluginConfig{Name: "one", Channels: []string{"wechat"}, URL: "http://127.0.0.1/one", Secret: "one-secret"}
	second := gateway.PluginConfig{Name: "two", Channels: []string{"wechat"}, URL: "http://127.0.0.1/two", Secret: "two-secret"}
	if err := router.RegisterPlugin(first); err != nil {
		t.Fatal(err)
	}
	if err := router.RegisterPlugin(second); err == nil {
		t.Fatal("duplicate exact channel was accepted")
	}
}

func TestRouterExactChannelOverridesWildcard(t *testing.T) {
	router := gateway.NewRouter(&brain.FakeChannel{}, kernel.RealClock{})
	if err := router.RegisterPlugin(gateway.PluginConfig{Name: "wild", Channels: []string{"*"}, URL: "http://127.0.0.1/wild", Secret: "wild-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := router.RegisterPlugin(gateway.PluginConfig{Name: "wechat", Channels: []string{"wechat"}, URL: "http://127.0.0.1/wechat", Secret: "wechat-secret"}); err != nil {
		t.Fatal(err)
	}
	plugin, found := router.PluginForChannel("wechat")
	if !found || plugin.Name != "wechat" {
		t.Fatalf("exact channel did not override wildcard: %+v found=%v", plugin, found)
	}
}
