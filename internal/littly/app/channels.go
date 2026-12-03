package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/channel"
	"github.com/felinics/memoh/internal/channel/adapters/discord"
	"github.com/felinics/memoh/internal/channel/adapters/feishu"
	slackadapter "github.com/felinics/memoh/internal/channel/adapters/slack"
	"github.com/felinics/memoh/internal/channel/adapters/telegram"
	"github.com/felinics/memoh/internal/channel/adapters/weixin"
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
)

type ChannelStatus struct {
	Type      string `json:"type"`
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	SelfID    string `json:"self_id,omitempty"`
	LastError string `json:"last_error,omitempty"`
	LastEvent string `json:"last_event,omitempty"`
}

type channelRuntime struct {
	typ     string
	adapter channel.Adapter
	sender  channel.Sender
	cfg     channel.ChannelConfig
	conn    channel.Connection
	status  ChannelStatus
}

var supportedChannelTypes = []string{"feishu", "weixin", "wechat", "telegram", "discord", "slack"}

func newChannelAdapter(typ string, log interface{ Error(string, ...any) }) (channel.Adapter, channel.Sender, error) {
	switch typ {
	case "feishu":
		a := feishu.NewFeishuAdapter(nil)
		return a, a, nil
	case "weixin":
		a := weixin.NewWeixinAdapter(nil)
		return a, a, nil
	case "telegram":
		a := telegram.NewTelegramAdapter(nil)
		return a, a, nil
	case "discord":
		a := discord.NewDiscordAdapter(nil)
		return a, a, nil
	case "slack":
		a := slackadapter.NewSlackAdapter(nil)
		return a, a, nil
	default:
		return nil, nil, fmt.Errorf("unsupported channel %q", typ)
	}
}

// startChannels rewires all configured external channels from her config.
func (s *Service) startChannels() {
	s.channelMu.Lock()
	defer s.channelMu.Unlock()
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	old := s.channels
	s.channels = map[string]*channelRuntime{}
	s.mu.Unlock()
	for _, rt := range old {
		if rt.conn != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = rt.conn.Stop(ctx)
			cancel()
		}
	}
	snapshot := s.Config()
	types := append([]string(nil), supportedChannelTypes...)

	for _, typ := range types {
		conf, ok := snapshot.Channels.Connections[typ]
		if !ok || !conf.Enabled {
			continue
		}
		if typ == "wechat" {
			continue
		}
		adapter, sender, err := newChannelAdapter(typ, nil)
		rt := &channelRuntime{typ: typ, adapter: adapter, sender: sender}
		if err != nil {
			rt.status = ChannelStatus{Type: typ, Enabled: true, LastError: err.Error()}
			s.mu.Lock()
			s.channels[typ] = rt
			s.mu.Unlock()
			continue
		}
		rt.cfg = channel.ChannelConfig{ID: "owner-" + typ, TeamID: "owner", BotID: "owner", ChannelType: channel.ChannelType(typ), Credentials: conf.Credentials}
		receiver, ok := adapter.(channel.Receiver)
		if !ok {
			rt.status = ChannelStatus{Type: typ, Enabled: true, LastError: "adapter does not support receiving"}
			s.mu.Lock()
			s.channels[typ] = rt
			s.mu.Unlock()
			continue
		}
		conn, err := receiver.Connect(context.Background(), rt.cfg, s.onChannelInbound(typ))
		if err != nil {
			rt.status = ChannelStatus{Type: typ, Enabled: true, LastError: err.Error()}
		} else {
			rt.conn = conn
			rt.status = ChannelStatus{Type: typ, Enabled: true, Connected: true}
			s.log.Info("littly: channel started", "type", typ)
		}
		s.mu.Lock()
		s.channels[typ] = rt
		s.mu.Unlock()
	}
}

// channelChatOptions derives the time metadata a channel adapter reported.
//
// The arrival instant is used when the platform provides one. A platform that
// reports nothing says so, and the message is then anchored to the moment
// the service received it. No zone is inferred from the message or from the
// sender.
func channelChatOptions(msg channel.InboundMessage) ChatOptions {
	opts := ChatOptions{Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionMinute}
	if !msg.ReceivedAt.IsZero() {
		opts.ReceivedAt = msg.ReceivedAt.UTC()
		opts.ReceivedKnown = true
	}
	return opts
}

func (s *Service) onChannelInbound(typ string) channel.InboundHandler {
	return func(ctx context.Context, cfg channel.ChannelConfig, msg channel.InboundMessage) error {
		text := strings.TrimSpace(msg.Message.PlainText())
		if text == "" {
			return nil
		}
		ext := strings.TrimSpace(msg.Sender.SubjectID)
		if ext == "" {
			return fmt.Errorf("channel sender identity missing")
		}
		if handled, err := s.ConsumeBinding(ctx, typ, ext, text); handled {
			return err
		}
		p, err := s.ResolveChannelPerson(typ, ext, msg.Sender.DisplayName)
		if err != nil {
			return err
		}
		convID := channelConversationID(typ, msg)
		if strings.TrimSpace(msg.ReplyTarget) != "" {
			if err := s.st.Mutate(func(st *store.State) error {
				routes, _ := st.Meta["channel_reply_routes"].(map[string]any)
				if routes == nil {
					routes = map[string]any{}
				}
				routes[convID] = map[string]any{"channel": typ, "people_id": p.ID, "target": msg.ReplyTarget}
				st.Meta["channel_reply_routes"] = routes
				return nil
			}); err != nil {
				return err
			}
		}
		reply, err := s.HandleChannelChatWithOptions(ctx, p, convID, typ, strings.ToLower(strings.TrimSpace(msg.Conversation.Type)), text, channelChatOptions(msg))
		if err != nil || !reply.Replied || strings.TrimSpace(reply.Reply) == "" {
			return err
		}
		s.mu.Lock()
		rt := s.channels[typ]
		s.mu.Unlock()
		if rt == nil || rt.sender == nil {
			return nil
		}
		out := channel.PreparedOutboundMessage{Target: msg.ReplyTarget, Message: channel.PreparedMessage{Message: channel.Message{Text: reply.Reply, Format: channel.MessageFormatPlain}}}
		if err := rt.sender.Send(ctx, rt.cfg, out); err != nil {
			// She produced the answer but the platform refused it. The two
			// facts stay separate: the turn is completed, the delivery failed.
			if reply.TurnID != "" {
				_ = s.RecordDelivery(ctx, TurnHandle{TurnID: reply.TurnID}, store.DeliveryFailed, err)
			}
			return err
		}
		if reply.TurnID != "" {
			_ = s.RecordDelivery(ctx, TurnHandle{TurnID: reply.TurnID}, store.DeliverySent, nil)
		}
		s.mu.Lock()
		if rt.status.LastEvent == "" || time.Since(parseLoose(rt.status.LastEvent)) > time.Second {
			rt.status.LastEvent = time.Now().Format(time.RFC3339)
		}
		s.mu.Unlock()
		return nil
	}
}

func parseLoose(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func (s *Service) stopChannels() {
	s.channelMu.Lock()
	defer s.channelMu.Unlock()
	s.mu.Lock()
	old := s.channels
	s.channels = map[string]*channelRuntime{}
	s.mu.Unlock()
	for _, rt := range old {
		if rt.conn != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = rt.conn.Stop(ctx)
			cancel()
		}
	}

}

func (s *Service) channelStatuses() []ChannelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ChannelStatus, 0, len(supportedChannelTypes))
	for _, typ := range supportedChannelTypes {
		if rt, ok := s.channels[typ]; ok {
			st := rt.status
			if rt.conn != nil {
				st.Connected = rt.conn.Running()
			}
			out = append(out, st)
		} else {
			conf := s.cfg.Channels.Connections[typ]
			out = append(out, ChannelStatus{Type: typ, Enabled: conf.Enabled})
		}
	}
	return out
}

func (s *Service) updateChannelConfig(typ string, enabled bool, credentials map[string]any) error {
	found := false
	for _, t := range supportedChannelTypes {
		if t == typ {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unsupported channel %q", typ)
	}
	err := s.UpdateConfig(func(c *config.Config) {
		if c.Channels.Connections == nil {
			c.Channels.Connections = map[string]config.ChannelConnection{}
		}
		prev := c.Channels.Connections[typ]
		creds := map[string]any{}
		for k, v := range prev.Credentials {
			creds[k] = v
		}
		for k, v := range credentials {
			if sv, ok := v.(string); ok && sv == "***" {
				continue
			}
			creds[k] = v
		}
		c.Channels.Connections[typ] = config.ChannelConnection{Enabled: enabled, Credentials: creds}
	})
	if err != nil {
		return err
	}
	if typ == "wechat" {
		b, _ := json.Marshal(map[string]bool{"enabled": enabled})
		return s.wechatRequest(context.Background(), "/config", b)
	}
	s.startChannels()
	return nil
}

// Include conversation and thread scope; a display name is never an identity.
func channelConversationID(typ string, msg channel.InboundMessage) string {
	return fmt.Sprintf("%s:%s:%s:%s:%s", typ, msg.BotID, msg.Conversation.ID, msg.Conversation.ThreadID, msg.Sender.SubjectID)
}

// deliverChannel confirms delivery before callers mark an outbox entry sent.
// errDeliveryUnavailable marks a message that never left this process: the
// channel, recipient or credential was missing before any send attempt. The
// platform cannot have it, so the outcome is "failed", not "unknown".
var errDeliveryUnavailable = errors.New("delivery unavailable")

func deliveryUnavailable(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errDeliveryUnavailable, fmt.Sprintf(format, args...))
}

// errDeliveryTransient marks a channel that exists in configuration but is not
// connected right now. Retrying later can succeed; a missing recipient cannot.
var errDeliveryTransient = errors.New("delivery transient")

func deliveryTransient(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errDeliveryTransient, fmt.Sprintf(format, args...))
}

func (s *Service) deliverChannel(ctx context.Context, typ, peopleID, conversationRef, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if typ == "web" {
		return nil
	}
	if typ == "snowluma" {
		return s.snowlumaSend(peopleID, text)
	}
	if typ == "wechat" && peopleID == "owner" {
		var ext string
		_ = s.st.View(func(st *store.State) error { ext = ownerIdentities(st)["wechat"]; return nil })
		if strings.TrimSpace(ext) == "" {
			return deliveryUnavailable("wechat owner identity not bound")
		}
		b, _ := json.Marshal(map[string]string{"to": ext, "text": text})
		return s.wechatRequest(ctx, "/send", b)
	}
	p, ok := s.st.GetPerson(peopleID)
	if peopleID == "owner" {
		_ = s.st.View(func(st *store.State) error {
			if ext := ownerIdentities(st)[typ]; ext != "" {
				p.Channel = typ
				p.ExternalID = ext
				ok = true
			}
			return nil
		})
	}
	if !ok || p.Channel != typ || strings.TrimSpace(p.ExternalID) == "" {
		return deliveryUnavailable("channel recipient not found")
	}
	if typ == "wechat" {
		b, _ := json.Marshal(map[string]string{"to": p.ExternalID, "text": text})
		return s.wechatRequest(ctx, "/send", b)
	}
	s.mu.Lock()
	rt := s.channels[typ]
	s.mu.Unlock()
	if rt == nil || rt.conn == nil || !rt.conn.Running() || rt.sender == nil {
		return deliveryTransient("channel unavailable")
	}
	target := p.ExternalID
	if conversationRef != "" {
		_ = s.st.View(func(st *store.State) error {
			routes, _ := st.Meta["channel_reply_routes"].(map[string]any)
			b, _ := json.Marshal(routes[conversationRef])
			var route map[string]string
			_ = json.Unmarshal(b, &route)
			if route["channel"] == typ && route["people_id"] == p.ID && route["target"] != "" {
				target = route["target"]
			}
			return nil
		})
	}
	return rt.sender.Send(ctx, rt.cfg, channel.PreparedOutboundMessage{Target: target, Message: channel.PreparedMessage{Message: channel.Message{Text: text, Format: channel.MessageFormatPlain}}})
}

func (s *Service) wechatRequest(ctx context.Context, path string, body []byte) error {
	token := os.Getenv("LITTLY_BRIDGE_TOKEN")
	if token == "" {
		return deliveryUnavailable("wechat bridge token missing")
	}
	base := strings.TrimRight(os.Getenv("LITTLY_WECHAT_URL"), "/")
	if base == "" {
		base = "http://littly-wechat:3200"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Littly-Bridge-Token", token)
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("wechat delivery failed: status %d", res.StatusCode)
	}
	if path == "/send" {
		var receipt struct {
			OK       bool   `json:"ok"`
			ClientID string `json:"clientId"`
		}
		if err = json.NewDecoder(res.Body).Decode(&receipt); err != nil {
			return err
		}
		if !receipt.OK || receipt.ClientID == "" {
			return fmt.Errorf("wechat receipt missing")
		}
	}
	return nil
}
