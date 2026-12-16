// Package channelfake is a reference external connector used to verify the
// gateway boundary end to end without a real platform account.
package channelfake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
)

type Connector struct {
	Plugin     string
	Channel    string
	Secret     string
	GatewayURL string

	client   *http.Client
	mu       sync.RWMutex
	sent     []gateway.DeliveryRequest
	receipts map[string]gateway.DeliveryResponse
	now      func() time.Time
}

func New(plugin, channel, secret, gatewayURL string) *Connector {
	if strings.TrimSpace(plugin) == "" {
		plugin = "fake"
	}
	if strings.TrimSpace(channel) == "" {
		channel = "fake"
	}
	return &Connector{
		Plugin: plugin, Channel: channel, Secret: secret, GatewayURL: strings.TrimRight(gatewayURL, "/"),
		client: &http.Client{Timeout: 10 * time.Second}, now: time.Now, receipts: map[string]gateway.DeliveryResponse{},
	}
}

func (c *Connector) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /deliver", c.handleDeliver)
	mux.HandleFunc("GET /messages", c.handleMessages)
	mux.HandleFunc("POST /send", c.handleSend)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plugin": c.Plugin, "channel": c.Channel})
	})
	return mux
}

func (c *Connector) handleDeliver(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if !c.validSignedRequest(r, raw) {
		writeError(w, http.StatusUnauthorized, "invalid connector signature")
		return
	}
	var delivery gateway.DeliveryRequest
	if err := json.Unmarshal(raw, &delivery); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if delivery.Plugin != c.Plugin || gateway.NormalizeChannel(delivery.Message.Channel) != gateway.NormalizeChannel(c.Channel) {
		writeError(w, http.StatusForbidden, "delivery routed to wrong connector")
		return
	}
	c.mu.Lock()
	if receipt, found := c.receipts[delivery.Message.DeliveryID]; found {
		c.mu.Unlock()
		writeJSON(w, http.StatusOK, receipt)
		return
	}
	c.sent = append(c.sent, delivery)
	count := len(c.sent)
	receipt := gateway.DeliveryResponse{State: brain.ChannelDeliverySent, ExternalID: fmt.Sprintf("fake-%s-%d", delivery.Message.DeliveryID, count)}
	c.receipts[delivery.Message.DeliveryID] = receipt
	c.mu.Unlock()
	writeJSON(w, http.StatusOK, receipt)
}

func (c *Connector) validSignedRequest(r *http.Request, raw []byte) bool {
	timestampText := strings.TrimSpace(r.Header.Get("x-littly-timestamp"))
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil {
		return false
	}
	at := time.Unix(timestamp, 0)
	now := c.now()
	if at.After(now.Add(5*time.Minute)) || at.Before(now.Add(-5*time.Minute)) {
		return false
	}
	return gateway.ValidSignature(c.Secret, timestampText, raw, r.Header.Get("x-littly-signature"))
}

func (c *Connector) Messages() []gateway.DeliveryRequest {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]gateway.DeliveryRequest(nil), c.sent...)
}

func (c *Connector) handleMessages(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	items := append([]gateway.DeliveryRequest(nil), c.sent...)
	c.mu.RUnlock()
	if items == nil {
		items = []gateway.DeliveryRequest{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": items})
}

func (c *Connector) handleSend(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(c.GatewayURL) == "" {
		writeError(w, http.StatusBadRequest, "gateway url is not configured")
		return
	}
	var envelope gateway.InboundEnvelope
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&envelope); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if envelope.Channel == "" {
		envelope.Channel = c.Channel
	}
	if envelope.ConversationType == "" {
		envelope.ConversationType = "private"
	}
	if envelope.OccurredAt.IsZero() {
		envelope.OccurredAt = c.now().UTC()
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, c.GatewayURL+"/v3/gateway/inbound", bytes.NewReader(raw))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	req.Header.Set("content-type", "application/json")
	timestamp := strconv.FormatInt(c.now().Unix(), 10)
	gateway.SignRequest(req, c.Secret, timestamp, raw)
	resp, err := c.client.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
