// Package channelqq adapts a OneBot v11 compatible QQ service into Littly's
// signed channel gateway protocol. QQ login/account custody remain inside the
// external OneBot service.
package channelqq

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
	Plugin      string
	Secret      string
	OneBotURL   string
	AccessToken string
	GatewayURL  string
}

type Connector struct {
	config Config
	client *http.Client

	mu        sync.RWMutex
	conn      *websocket.Conn
	writeMu   sync.Mutex
	pending   map[string]chan onebotResponse
	state     string
	lastError string
	lastSeen  time.Time
	receipts  map[string]gateway.DeliveryResponse
}

type onebotResponse struct {
	Status  string          `json:"status"`
	Retcode int             `json:"retcode"`
	Data    json.RawMessage `json:"data"`
	Echo    string          `json:"echo"`
	Message string          `json:"message,omitempty"`
	Wording string          `json:"wording,omitempty"`
}

func New(config Config) *Connector {
	if strings.TrimSpace(config.Plugin) == "" {
		config.Plugin = "qq-onebot"
	}
	return &Connector{config: config, client: &http.Client{Timeout: 15 * time.Second}, pending: map[string]chan onebotResponse{}, state: "disconnected", receipts: map[string]gateway.DeliveryResponse{}}
}

func (c *Connector) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /deliver", c.handleDeliver)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		c.mu.RLock()
		state, lastError, lastSeen := c.state, c.lastError, c.lastSeen
		c.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": lastError == "", "plugin": c.config.Plugin, "channel": "qq", "onebot_state": state, "last_error": lastError, "last_message_at": lastSeen})
	})
	return mux
}

func (c *Connector) setState(state string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = state
	if err == nil {
		c.lastError = ""
	} else {
		c.lastError = err.Error()
	}
}

func (c *Connector) setConn(conn *websocket.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
}

func (c *Connector) currentConn() *websocket.Conn {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn
}

func (c *Connector) markSeen(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSeen = at
}

func (c *Connector) Run(ctx context.Context) error {
	if strings.TrimSpace(c.config.OneBotURL) == "" || strings.TrimSpace(c.config.GatewayURL) == "" {
		return fmt.Errorf("qq connector requires onebot url and gateway url")
	}
	backoff := time.Second
	for {
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.setConn(nil)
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
	wsURL, err := onebotWSURL(c.config.OneBotURL, c.config.AccessToken)
	if err != nil {
		return err
	}
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("connect onebot: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "connector stopping")
	c.setConn(conn)
	c.setState("connected", nil)
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("read onebot: %w", err)
		}
		var probe struct {
			Echo string `json:"echo,omitempty"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		if probe.Echo != "" {
			var response onebotResponse
			if err := json.Unmarshal(raw, &response); err != nil {
				continue
			}
			response.Echo = probe.Echo
			c.mu.RLock()
			waiter := c.pending[probe.Echo]
			c.mu.RUnlock()
			if waiter != nil {
				waiter <- response
			}
			continue
		}
		var frame onebotFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			continue
		}
		if frame.PostType != "message" {
			continue
		}
		inbound, ok := inboundFromOneBot(frame)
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

func onebotWSURL(rawURL, token string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	if parsed.Scheme == "http" {
		parsed.Scheme = "ws"
	} else if parsed.Scheme == "https" {
		parsed.Scheme = "wss"
	}
	if token != "" {
		query := parsed.Query()
		if query.Get("access_token") == "" {
			query.Set("access_token", token)
		}
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

type onebotFrame struct {
	PostType    string          `json:"post_type,omitempty"`
	MessageType string          `json:"message_type,omitempty"`
	SubType     string          `json:"sub_type,omitempty"`
	MessageID   int64           `json:"message_id,omitempty"`
	UserID      int64           `json:"user_id,omitempty"`
	GroupID     int64           `json:"group_id,omitempty"`
	SelfID      int64           `json:"self_id,omitempty"`
	Time        int64           `json:"time,omitempty"`
	RawMessage  string          `json:"raw_message,omitempty"`
	Message     json.RawMessage `json:"message,omitempty"`
	Action      string          `json:"action,omitempty"`
	Echo        string          `json:"echo,omitempty"`
	Status      string          `json:"status,omitempty"`
	Retcode     int             `json:"retcode,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
}

func inboundFromOneBot(frame onebotFrame) (gateway.InboundEnvelope, bool) {
	if frame.UserID == 0 || frame.MessageID == 0 {
		return gateway.InboundEnvelope{}, false
	}
	content := extractOneBotText(frame.Message, frame.RawMessage)
	if strings.TrimSpace(content) == "" {
		return gateway.InboundEnvelope{}, false
	}
	actor := strconv.FormatInt(frame.UserID, 10)
	conversationType := "private"
	conversationID := "qq-private-" + actor
	if frame.MessageType == "group" && frame.GroupID != 0 {
		conversationType = "group"
		conversationID = "qq-group-" + strconv.FormatInt(frame.GroupID, 10)
	}
	occurredAt := time.Now().UTC()
	if frame.Time > 0 {
		occurredAt = time.Unix(frame.Time, 0).UTC()
	}
	return gateway.InboundEnvelope{
		RequestKey: "onebot:qq:" + strconv.FormatInt(frame.MessageID, 10), ConversationID: conversationID,
		ConversationType: conversationType, Channel: "qq", ActorID: actor, PeerID: actor, ParticipantIDs: []string{actor},
		Content: content, OccurredAt: occurredAt, TimePrecision: "exact", ExternalID: strconv.FormatInt(frame.MessageID, 10),
		Metadata: map[string]any{"group_id": frame.GroupID, "self_id": frame.SelfID, "sub_type": frame.SubType},
	}, true
}

func extractOneBotText(raw json.RawMessage, rawMessage string) string {
	if len(raw) > 0 {
		var text string
		if err := json.Unmarshal(raw, &text); err == nil {
			return stripCQCodes(text)
		}
		var segments []struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(raw, &segments); err == nil {
			parts := []string{}
			for _, segment := range segments {
				if segment.Type != "text" {
					continue
				}
				if value, ok := segment.Data["text"].(string); ok {
					parts = append(parts, value)
				}
			}
			return strings.TrimSpace(strings.Join(parts, ""))
		}
	}
	return stripCQCodes(rawMessage)
}

func stripCQCodes(input string) string {
	var out strings.Builder
	for i := 0; i < len(input); {
		if strings.HasPrefix(input[i:], "[CQ:") {
			if end := strings.IndexByte(input[i:], ']'); end >= 0 {
				i += end + 1
				continue
			}
		}
		out.WriteByte(input[i])
		i++
	}
	return strings.TrimSpace(out.String())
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
	if delivery.Plugin != c.config.Plugin || gateway.NormalizeChannel(delivery.Message.Channel) != "qq" {
		writeError(w, http.StatusForbidden, "delivery routed to wrong connector")
		return
	}
	action, params, err := qqAction(delivery.Message)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, gateway.DeliveryResponse{State: brain.ChannelDeliveryFailed, Error: err.Error()})
		return
	}
	c.mu.RLock()
	cached, found := c.receipts[delivery.Message.DeliveryID]
	c.mu.RUnlock()
	if found {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	externalID, err := c.sendAction(r.Context(), delivery.Message.DeliveryID, action, params)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, gateway.DeliveryResponse{State: brain.ChannelDeliveryFailed, Error: err.Error()})
		return
	}
	receipt := gateway.DeliveryResponse{State: brain.ChannelDeliverySent, ExternalID: externalID}
	c.mu.Lock()
	c.receipts[delivery.Message.DeliveryID] = receipt
	c.mu.Unlock()
	writeJSON(w, http.StatusOK, receipt)
}

func staleTimestamp(timestamp int64, now time.Time) bool {
	at := time.Unix(timestamp, 0)
	return at.After(now.Add(5*time.Minute)) || at.Before(now.Add(-5*time.Minute))
}

func qqAction(msg brain.OutboundMessage) (string, map[string]any, error) {
	message := strings.TrimSpace(msg.Body)
	if message == "" {
		return "", nil, fmt.Errorf("message text is required")
	}
	if msg.Metadata != nil {
		if userID := parseQQID(msg.Metadata["user_id"]); userID != 0 {
			return "send_private_msg", map[string]any{"user_id": userID, "message": message}, nil
		}
		if groupID := parseQQID(msg.Metadata["group_id"]); groupID != 0 {
			return "send_group_msg", map[string]any{"group_id": groupID, "message": message}, nil
		}
	}
	if strings.HasPrefix(msg.ConversationID, "qq-private-") {
		userID := parseQQID(strings.TrimPrefix(msg.ConversationID, "qq-private-"))
		if userID != 0 {
			return "send_private_msg", map[string]any{"user_id": userID, "message": message}, nil
		}
	}
	if strings.HasPrefix(msg.ConversationID, "qq-group-") {
		groupID := parseQQID(strings.TrimPrefix(msg.ConversationID, "qq-group-"))
		if groupID != 0 {
			return "send_group_msg", map[string]any{"group_id": groupID, "message": message}, nil
		}
	}
	return "", nil, fmt.Errorf("cannot infer qq recipient from conversation %q", msg.ConversationID)
}

func parseQQID(raw string) int64 {
	parsed, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return parsed
}

func (c *Connector) sendAction(ctx context.Context, echo, action string, params map[string]any) (string, error) {
	conn := c.currentConn()
	if conn == nil {
		return "", fmt.Errorf("onebot websocket is not connected")
	}
	if echo == "" {
		echo = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	waiter := make(chan onebotResponse, 1)
	c.mu.Lock()
	c.pending[echo] = waiter
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, echo)
		c.mu.Unlock()
	}()
	payload, _ := json.Marshal(map[string]any{"action": action, "params": params, "echo": echo})
	c.writeMu.Lock()
	err := conn.Write(ctx, websocket.MessageText, payload)
	c.writeMu.Unlock()
	if err != nil {
		return "", err
	}
	select {
	case response := <-waiter:
		if response.Retcode != 0 {
			message := response.Message
			if message == "" {
				message = response.Wording
			}
			return "", fmt.Errorf("onebot action failed retcode=%d: %s", response.Retcode, message)
		}
		var data struct {
			MessageID int64 `json:"message_id"`
		}
		_ = json.Unmarshal(response.Data, &data)
		return strconv.FormatInt(data.MessageID, 10), nil
	case <-time.After(10 * time.Second):
		return "", fmt.Errorf("onebot action timed out")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
