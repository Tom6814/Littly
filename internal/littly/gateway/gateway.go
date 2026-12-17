// Package gateway owns the protocol boundary between Littly's core runtime and
// independent channel connector plugins. It normalizes trust, idempotency,
// routing, capabilities and delivery health without hiding channel semantics.
package gateway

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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
)

const wildcardChannel = "*"

// PluginConfig registers one independently running channel connector. Secret
// stays inside the local runtime configuration and is never exposed through
// status APIs.
type PluginConfig struct {
	Name         string                    `json:"name"`
	DisplayName  string                    `json:"display_name,omitempty"`
	Channels     []string                  `json:"channels"`
	URL          string                    `json:"url"`
	Secret       string                    `json:"secret"`
	Disabled     bool                      `json:"disabled,omitempty"`
	Capabilities brain.ChannelCapabilities `json:"capabilities"`
	CardContact  *ChannelCardContact       `json:"card_contact,omitempty"`
	Timeout      time.Duration             `json:"-"`
	TimeoutSecs  int                       `json:"timeout_seconds,omitempty"`
}

// ChannelCardContact is the owner-controlled public representation of a
// configured social channel. It is configuration evidence for the personal
// card, while delivery credentials remain inside the connector boundary.
type ChannelCardContact struct {
	Account string `json:"account,omitempty"`
	QRText  string `json:"qr_text,omitempty"`
	Visible bool   `json:"visible"`
}

type registryFile struct {
	Plugins []PluginConfig `json:"plugins"`
}

func WritePluginsFile(path string, plugins []PluginConfig) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("channel plugin registry path is required")
	}
	raw, err := json.MarshalIndent(registryFile{Plugins: plugins}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, byte('\n')), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func LoadPluginsFile(path string) ([]PluginConfig, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read channel plugin registry: %w", err)
	}
	var file registryFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse channel plugin registry: %w", err)
	}
	return file.Plugins, nil
}

// InboundEnvelope is the canonical signed message envelope a channel connector
// sends to the gateway. IDs here are external evidence until social binding
// resolves them; they are not proof of personhood.
type InboundEnvelope struct {
	RequestKey        string         `json:"request_key"`
	ConversationID    string         `json:"conversation_id"`
	ConversationType  string         `json:"conversation_type"`
	Channel           string         `json:"channel"`
	ActorID           string         `json:"actor_id"`
	PeerID            string         `json:"peer_id"`
	ParticipantIDs    []string       `json:"participant_ids"`
	AudienceScope     string         `json:"audience_scope"`
	AudiencePeopleIDs []string       `json:"audience_people_ids"`
	Content           string         `json:"content"`
	OccurredAt        time.Time      `json:"occurred_at"`
	TimePrecision     string         `json:"time_precision"`
	ExternalID        string         `json:"external_id,omitempty"`
	ReplyTo           string         `json:"reply_to,omitempty"`
	Metadata          map[string]any `json:"metadata,omitempty"`
}

// DeliveryRequest is the signed outbound payload sent to a connector. The
// nested message keeps brain's stable delivery idempotency key while Plugin
// tells the connector which registered identity is calling it.
type DeliveryRequest struct {
	Plugin  string                `json:"plugin"`
	Message brain.OutboundMessage `json:"message"`
}

type DeliveryResponse struct {
	State      string `json:"state"`
	ExternalID string `json:"external_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// PluginHealth is the owner-visible operational state of one connector edge.
// It intentionally contains no secret or platform credential.
type PluginHealth struct {
	Name             string                    `json:"name"`
	DisplayName      string                    `json:"display_name,omitempty"`
	Channels         []string                  `json:"channels"`
	URL              string                    `json:"url"`
	Disabled         bool                      `json:"disabled"`
	Capabilities     brain.ChannelCapabilities `json:"capabilities"`
	InboundAccepted  int64                     `json:"inbound_accepted"`
	InboundRejected  int64                     `json:"inbound_rejected"`
	OutboundAttempts int64                     `json:"outbound_attempts"`
	OutboundSent     int64                     `json:"outbound_sent"`
	LastInboundAt    *time.Time                `json:"last_inbound_at,omitempty"`
	LastOutboundAt   *time.Time                `json:"last_outbound_at,omitempty"`
	LastError        string                    `json:"last_error,omitempty"`
	LastErrorAt      *time.Time                `json:"last_error_at,omitempty"`
}

type pluginRuntime struct {
	config PluginConfig
	health PluginHealth
}

// Router is a brain.Channel that routes outbound delivery to the connector
// registered for the message's semantic channel. It keeps local interactive
// surfaces in-process and uses exact channel registrations before wildcard.
type Router struct {
	local  brain.Channel
	client *http.Client
	clock  kernel.Clock

	mu      sync.RWMutex
	plugins map[string]*pluginRuntime
	order   []string
}

func NewRouter(local brain.Channel, clock kernel.Clock) *Router {
	if clock == nil {
		clock = kernel.RealClock{}
	}
	return &Router{local: local, client: &http.Client{Timeout: 10 * time.Second}, clock: clock, plugins: map[string]*pluginRuntime{}}
}

func (r *Router) Local() brain.Channel { return r.local }

func (r *Router) RegisterPlugin(config PluginConfig) error {
	config.Name = strings.TrimSpace(config.Name)
	config.URL = strings.TrimSpace(config.URL)
	if config.Name == "" {
		return fmt.Errorf("channel plugin name is required")
	}
	if config.URL == "" {
		return fmt.Errorf("channel plugin %q url is required", config.Name)
	}
	if len(config.Channels) == 0 {
		return fmt.Errorf("channel plugin %q must declare at least one channel", config.Name)
	}
	if strings.TrimSpace(config.Secret) == "" {
		return fmt.Errorf("channel plugin %q secret is required", config.Name)
	}
	if config.Timeout <= 0 {
		if config.TimeoutSecs > 0 {
			config.Timeout = time.Duration(config.TimeoutSecs) * time.Second
		} else {
			config.Timeout = 10 * time.Second
		}
	}
	normalized := make([]string, 0, len(config.Channels))
	seen := map[string]bool{}
	for _, channel := range config.Channels {
		channel = NormalizeChannel(channel)
		if channel == "" || seen[channel] {
			continue
		}
		seen[channel] = true
		normalized = append(normalized, channel)
	}
	if len(normalized) == 0 {
		return fmt.Errorf("channel plugin %q has no valid channels", config.Name)
	}
	config.Channels = normalized
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.plugins {
		if existing.config.Name == config.Name {
			return fmt.Errorf("channel plugin %q is registered more than once", config.Name)
		}
	}
	for _, channel := range normalized {
		if channel == wildcardChannel {
			continue
		}
		if existing, exists := r.plugins[channel]; exists {
			return fmt.Errorf("channel %q is registered to both %q and %q", channel, existing.config.Name, config.Name)
		}
	}
	plugin := &pluginRuntime{config: config, health: PluginHealth{
		Name: config.Name, DisplayName: config.DisplayName, Channels: append([]string(nil), config.Channels...),
		URL: config.URL, Disabled: config.Disabled, Capabilities: config.Capabilities,
	}}
	for _, channel := range normalized {
		r.plugins[channel] = plugin
	}
	r.order = appendIfMissing(r.order, config.Name)
	return nil
}

func appendIfMissing(items []string, item string) []string {
	for _, existing := range items {
		if existing == item {
			return items
		}
	}
	return append(items, item)
}

func (r *Router) Configs() []PluginConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := map[string]bool{}
	out := make([]PluginConfig, 0, len(r.order))
	for _, name := range r.order {
		if seen[name] {
			continue
		}
		for _, plugin := range r.plugins {
			if plugin.config.Name == name && !seen[name] {
				out = append(out, plugin.config)
				seen[name] = true
				break
			}
		}
	}
	return out
}

// ReplacePlugins atomically swaps the whole registry after the caller has
// validated the replacement. Runtime health counters reset with the registry;
// delivery evidence remains in the append-only history.
func (r *Router) ReplacePlugins(configs []PluginConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plugins = map[string]*pluginRuntime{}
	r.order = nil
	for _, config := range configs {
		normalized := append([]string(nil), config.Channels...)
		plugin := &pluginRuntime{config: config, health: PluginHealth{
			Name: config.Name, DisplayName: config.DisplayName, Channels: append([]string(nil), normalized...),
			URL: config.URL, Disabled: config.Disabled, Capabilities: config.Capabilities,
		}}
		for _, channel := range normalized {
			r.plugins[channel] = plugin
		}
		r.order = appendIfMissing(r.order, config.Name)
	}
}

func ValidatePluginConfigs(configs []PluginConfig) error {
	probe := NewRouter(nil, nil)
	for _, config := range configs {
		if err := probe.RegisterPlugin(config); err != nil {
			return err
		}
	}
	return nil
}

func NormalizeChannel(channel string) string {
	return strings.ToLower(strings.TrimSpace(channel))
}

func (r *Router) pluginFor(channel string) (*pluginRuntime, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if plugin, ok := r.plugins[NormalizeChannel(channel)]; ok {
		return plugin, true
	}
	plugin, ok := r.plugins[wildcardChannel]
	return plugin, ok
}

func (r *Router) PluginForChannel(channel string) (PluginConfig, bool) {
	plugin, ok := r.pluginFor(channel)
	if !ok || plugin.config.Disabled {
		return PluginConfig{}, false
	}
	return plugin.config, true
}

func (r *Router) PluginNamed(name string) (PluginConfig, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, plugin := range r.plugins {
		if plugin.config.Name == name {
			return plugin.config, true
		}
	}
	return PluginConfig{}, false
}

func (r *Router) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	channel := NormalizeChannel(msg.Channel)
	if channel == "" || channel == "web" || channel == "cli" || channel == "local" {
		if r.local == nil {
			err := fmt.Errorf("no local channel adapter")
			return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error()}, err
		}
		return r.local.Send(ctx, msg)
	}
	plugin, ok := r.pluginFor(channel)
	if !ok || plugin.config.Disabled {
		err := fmt.Errorf("no enabled connector for channel %q", msg.Channel)
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error(), ReceivedAt: r.clock.Now()}, err
	}
	receipt, err := r.sendPlugin(ctx, plugin, msg)
	r.recordOutbound(plugin.config.Name, receipt, err)
	return receipt, err
}

func (r *Router) sendPlugin(ctx context.Context, plugin *pluginRuntime, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	payload, err := json.Marshal(DeliveryRequest{Plugin: plugin.config.Name, Message: msg})
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error()}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, plugin.config.URL, bytes.NewReader(payload))
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error()}, err
	}
	req.Header.Set("content-type", "application/json")
	timestamp := strconv.FormatInt(r.clock.Now().Unix(), 10)
	SignRequest(req, plugin.config.Secret, timestamp, payload)
	client := r.client
	if plugin.config.Timeout != client.Timeout {
		copyClient := *client
		copyClient.Timeout = plugin.config.Timeout
		client = &copyClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error(), ReceivedAt: r.clock.Now()}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := fmt.Errorf("connector delivery status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		return brain.DeliveryReceipt{State: brain.ChannelDeliveryFailed, Error: err.Error(), ReceivedAt: r.clock.Now()}, err
	}
	var decoded DeliveryResponse
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &decoded); err != nil {
			return brain.DeliveryReceipt{State: brain.ChannelDeliveryUnknown, Error: "invalid connector receipt: " + err.Error(), ReceivedAt: r.clock.Now()}, err
		}
	}
	state := decoded.State
	if state == "" {
		state = brain.ChannelDeliveryUnknown
	}
	return brain.DeliveryReceipt{State: state, ExternalID: decoded.ExternalID, Error: decoded.Error, ReceivedAt: r.clock.Now()}, nil
}

func (r *Router) Capabilities(channel string) brain.ChannelCapabilities {
	name := NormalizeChannel(channel)
	if name == "" || name == "web" || name == "cli" || name == "local" {
		return brain.CapabilitiesFor(r.local, channel)
	}
	if plugin, ok := r.pluginFor(name); ok && !plugin.config.Disabled {
		caps := plugin.config.Capabilities
		if !caps.Text && caps == (brain.ChannelCapabilities{}) {
			caps.Text = true
		}
		return caps
	}
	return brain.ChannelCapabilities{}
}

func (r *Router) RecordInbound(channel string, accepted bool, err error) {
	plugin, ok := r.pluginFor(channel)
	if !ok {
		return
	}
	now := r.clock.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if accepted {
		plugin.health.InboundAccepted++
		plugin.health.LastInboundAt = &now
	} else {
		plugin.health.InboundRejected++
	}
	if err != nil {
		plugin.health.LastError = err.Error()
		plugin.health.LastErrorAt = &now
	}
}

func (r *Router) recordOutbound(name string, receipt brain.DeliveryReceipt, sendErr error) {
	now := r.clock.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, plugin := range r.plugins {
		if plugin.config.Name != name {
			continue
		}
		plugin.health.OutboundAttempts++
		plugin.health.LastOutboundAt = &now
		if receipt.State == brain.ChannelDeliverySent {
			plugin.health.OutboundSent++
		}
		if sendErr != nil {
			plugin.health.LastError = sendErr.Error()
			plugin.health.LastErrorAt = &now
		} else if receipt.Error != "" {
			plugin.health.LastError = receipt.Error
			plugin.health.LastErrorAt = &now
		}
		return
	}
}

func (r *Router) Health() []PluginHealth {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := map[string]bool{}
	out := make([]PluginHealth, 0, len(r.order))
	for _, name := range r.order {
		if seen[name] {
			continue
		}
		for _, plugin := range r.plugins {
			if plugin.config.Name != name {
				continue
			}
			seen[name] = true
			health := plugin.health
			health.Channels = append([]string(nil), plugin.config.Channels...)
			health.Capabilities = plugin.config.Capabilities
			health.Disabled = plugin.config.Disabled
			out = append(out, health)
			break
		}
	}
	return out
}

func SignRequest(req *http.Request, secret, timestamp string, body []byte) {
	if strings.TrimSpace(secret) == "" {
		return
	}
	req.Header.Set("x-littly-timestamp", timestamp)
	req.Header.Set("x-littly-signature", Signature(secret, timestamp, body))
}

func Signature(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "." + string(body)))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func ValidSignature(secret, timestamp string, body []byte, signature string) bool {
	if strings.TrimSpace(secret) == "" {
		return false
	}
	expected := Signature(secret, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(signature)))
}
