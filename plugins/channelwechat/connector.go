// Package channelwechat adapts OpeniLink Hub's channel API into Littly's
// signed channel gateway protocol. Platform login and account custody remain
// inside OpeniLink Hub, outside Littly's domain core.
package channelwechat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
)

type Config struct {
	Plugin     string
	Secret     string
	HubURL     string
	APIKey     string
	GatewayURL string
}

type Connector struct {
	config Config
	client *http.Client

	mu        sync.RWMutex
	wsState   string
	lastError string
	lastSeen  time.Time
	receipts  map[string]gateway.DeliveryResponse
}

func New(config Config) *Connector {
	if strings.TrimSpace(config.Plugin) == "" {
		config.Plugin = "wechat-openilink"
	}
	return &Connector{config: config, client: &http.Client{Timeout: 15 * time.Second}, wsState: "disconnected", receipts: map[string]gateway.DeliveryResponse{}}
}

func (c *Connector) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /deliver", c.handleDeliver)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		c.mu.RLock()
		state, lastError, lastSeen := c.wsState, c.lastError, c.lastSeen
		c.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": lastError == "", "plugin": c.config.Plugin, "channel": "wechat", "hub_state": state, "last_error": lastError, "last_message_at": lastSeen})
	})
	return mux
}

func (c *Connector) setState(state string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wsState = state
	if err == nil {
		c.lastError = ""
	} else {
		c.lastError = err.Error()
	}
}

func (c *Connector) markSeen(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSeen = at
}

// Run maintains the upstream OpeniLink Hub websocket. Reconnects are owned by
// this plugin so a platform disconnect never blocks or crashes Littly core.
func (c *Connector) Run(ctx context.Context) error {
	if strings.TrimSpace(c.config.HubURL) == "" || strings.TrimSpace(c.config.APIKey) == "" || strings.TrimSpace(c.config.GatewayURL) == "" {
		return fmt.Errorf("wechat connector requires hub url, api key and gateway url")
	}
	backoff := time.Second
	for {
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.setState("disconnected", err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c *Connector) runOnce(ctx context.Context) error {
	wsURL, err := openiLinkWSURL(c.config.HubURL, c.config.APIKey)
	if err != nil {
		return err
	}
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("connect openilink hub: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "connector stopping")
	c.setState("connected", nil)
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("read openilink hub: %w", err)
		}
		var envelope hubEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			continue
		}
		if envelope.Type != "message" {
			continue
		}
		inbound, ok := inboundFromHubMessage(envelope.Data)
		if !ok {
			continue
		}
		c.markSeen(inbound.OccurredAt)
		if err := c.postInbound(ctx, inbound); err != nil {
			c.setState("connected", err)
		} else {
			c.setState("connected", nil)
		}
	}
}

func openiLinkWSURL(base, apiKey string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return "", err
	}
	if parsed.Scheme == "http" {
		parsed.Scheme = "ws"
	} else if parsed.Scheme == "https" {
		parsed.Scheme = "wss"
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/api/v1/channels/connect"
	query := parsed.Query()
	query.Set("key", apiKey)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

type hubEnvelope struct {
	Type  string          `json:"type"`
	ReqID string          `json:"req_id,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

type hubMessage struct {
	SeqID      int64  `json:"seq_id"`
	ExternalID string `json:"external_id,omitempty"`
	Sender     string `json:"sender"`
	Recipient  string `json:"recipient,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	Timestamp  int64  `json:"timestamp"`
	Items      []struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		FileName string `json:"file_name,omitempty"`
	} `json:"items"`
	SessionID string `json:"session_id,omitempty"`
}

func inboundFromHubMessage(raw json.RawMessage) (gateway.InboundEnvelope, bool) {
	var msg hubMessage
	if err := json.Unmarshal(raw, &msg); err != nil || strings.TrimSpace(msg.Sender) == "" {
		return gateway.InboundEnvelope{}, false
	}
	textParts := []string{}
	unsupported := []string{}
	for _, item := range msg.Items {
		if strings.TrimSpace(item.Text) != "" {
			textParts = append(textParts, strings.TrimSpace(item.Text))
		}
		if item.Type != "" && item.Type != "text" {
			unsupported = append(unsupported, item.Type)
		}
	}
	content := strings.Join(textParts, "\n")
	if content == "" {
		return gateway.InboundEnvelope{}, false
	}
	conversationType := "private"
	conversationID := "wechat-private-" + msg.Sender
	if msg.GroupID != "" {
		conversationType = "group"
		conversationID = "wechat-group-" + msg.GroupID
	}
	externalID := msg.ExternalID
	if externalID == "" {
		externalID = strconv.FormatInt(msg.SeqID, 10)
	}
	return gateway.InboundEnvelope{
		RequestKey: "openilink:wechat:" + externalID, ConversationID: conversationID, ConversationType: conversationType,
		Channel: "wechat", ActorID: msg.Sender, PeerID: msg.Sender, ParticipantIDs: []string{msg.Sender},
		Content: content, OccurredAt: openiLinkTime(msg.Timestamp), TimePrecision: "exact", ExternalID: externalID,
		Metadata: map[string]any{"group_id": msg.GroupID, "unsupported_item_types": unsupported, "session_id": msg.SessionID},
	}, true
}

func openiLinkTime(timestamp int64) time.Time {
	if timestamp <= 0 {
		return time.Now().UTC()
	}
	if timestamp > 1_000_000_000_000 {
		return time.UnixMilli(timestamp).UTC()
	}
	return time.Unix(timestamp, 0).UTC()
}

func (c *Connector) postInbound(ctx context.Context, inbound gateway.InboundEnvelope) error {
	raw, err := json.Marshal(inbound)
	if err != nil {
		return err
	}
	url := strings.TrimRight(c.config.GatewayURL, "/") + "/v3/gateway/inbound"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	gateway.SignRequest(req, c.config.Secret, timestamp, raw)
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("gateway inbound status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *Connector) handleDeliver(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	timestampText := strings.TrimSpace(r.Header.Get("x-littly-timestamp"))
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil || staleTimestamp(timestamp, time.Now()) || !gateway.ValidSignature(c.config.Secret, timestampText, raw, r.Header.Get("x-littly-signature")) {
		writeError(w, http.StatusUnauthorized, "invalid connector signature")
		return
	}
	var delivery gateway.DeliveryRequest
	if err := json.Unmarshal(raw, &delivery); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if delivery.Plugin != c.config.Plugin || gateway.NormalizeChannel(delivery.Message.Channel) != "wechat" {
		writeError(w, http.StatusForbidden, "delivery routed to wrong connector")
		return
	}
	c.mu.RLock()
	cached, found := c.receipts[delivery.Message.DeliveryID]
	c.mu.RUnlock()
	if found {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	clientID, err := c.sendText(r.Context(), wechatRecipient(delivery.Message), delivery.Message.Body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, gateway.DeliveryResponse{State: brain.ChannelDeliveryFailed, Error: err.Error()})
		return
	}
	receipt := gateway.DeliveryResponse{State: brain.ChannelDeliverySent, ExternalID: clientID}
	c.mu.Lock()
	c.receipts[delivery.Message.DeliveryID] = receipt
	c.mu.Unlock()
	writeJSON(w, http.StatusOK, receipt)
}

func staleTimestamp(timestamp int64, now time.Time) bool {
	at := time.Unix(timestamp, 0)
	return at.After(now.Add(5*time.Minute)) || at.Before(now.Add(-5*time.Minute))
}

func wechatRecipient(msg brain.OutboundMessage) string {
	if msg.Metadata != nil {
		if recipient := strings.TrimSpace(msg.Metadata["recipient"]); recipient != "" {
			return recipient
		}
	}
	if strings.HasPrefix(msg.ConversationID, "wechat-private-") {
		return strings.TrimPrefix(msg.ConversationID, "wechat-private-")
	}
	if strings.HasPrefix(msg.ConversationID, "wechat-group-") {
		return strings.TrimPrefix(msg.ConversationID, "wechat-group-")
	}
	return ""
}

func (c *Connector) sendText(ctx context.Context, recipient, text string) (string, error) {
	if strings.TrimSpace(recipient) == "" {
		return "", fmt.Errorf("recipient is required")
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("text is required")
	}
	payload, _ := json.Marshal(map[string]string{"recipient": recipient, "text": text})
	endpoint, err := url.Parse(strings.TrimRight(c.config.HubURL, "/") + "/api/v1/channels/send")
	if err != nil {
		return "", err
	}
	query := endpoint.Query()
	query.Set("key", c.config.APIKey)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("openilink send status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var decoded struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(body, &decoded)
	return decoded.ClientID, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
