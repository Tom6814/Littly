package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/persona"
)

type channelPluginSettingsItem struct {
	gateway.PluginConfig
	Secret    string `json:"secret,omitempty"`
	SecretSet bool   `json:"secret_set,omitempty"`
}

type channelPluginSettingsResponse struct {
	Plugins []channelPluginSettingsItem `json:"plugins"`
}

func (a *API) WithChannelPluginStore(path string) *API {
	a.channelPluginsPath = strings.TrimSpace(path)
	return a
}

func publicPluginConfig(config gateway.PluginConfig) channelPluginSettingsItem {
	copyConfig := config
	copyConfig.Secret = ""
	return channelPluginSettingsItem{PluginConfig: copyConfig, SecretSet: strings.TrimSpace(config.Secret) != ""}
}

func (a *API) handleChannelPluginSettingsGet(w http.ResponseWriter, r *http.Request) {
	router := a.gatewayRouter()
	items := []channelPluginSettingsItem{}
	if router != nil {
		for _, config := range router.Configs() {
			items = append(items, publicPluginConfig(config))
		}
	}
	writeJSON(w, http.StatusOK, channelPluginSettingsResponse{Plugins: items})
}

func (a *API) handleChannelPluginSettingsPut(w http.ResponseWriter, r *http.Request) {
	// Registry file, derived card projection and in-memory router are separate
	// stores. Serialize replacement so concurrent retries cannot interleave a
	// rollback or activate a different config than the persisted winner.
	a.channelSettingsMu.Lock()
	defer a.channelSettingsMu.Unlock()
	router := a.gatewayRouter()
	if router == nil {
		writeError(w, http.StatusForbidden, "channel gateway is not configured")
		return
	}
	var req channelPluginSettingsResponse
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid channel settings json")
		return
	}
	var backup []byte
	backupExists := false
	if a.channelPluginsPath != "" {
		var backupErr error
		backup, backupErr = os.ReadFile(a.channelPluginsPath)
		backupExists = backupErr == nil
		if backupErr != nil && !os.IsNotExist(backupErr) {
			writeError(w, http.StatusInternalServerError, "read channel plugin registry backup: "+backupErr.Error())
			return
		}
	}
	existing := map[string]gateway.PluginConfig{}
	// Runtime-only legacy webhook connectors are not in the registry yet. Keep
	// their local secrets long enough for the first settings save to migrate
	// them; for registry-backed names the file remains the source of truth.
	for _, config := range router.Configs() {
		existing[config.Name] = config
	}
	if backupExists {
		var disk struct {
			Plugins []gateway.PluginConfig `json:"plugins"`
		}
		if json.Unmarshal(backup, &disk) == nil {
			for _, config := range disk.Plugins {
				existing[config.Name] = config
			}
		}
	}
	configs := make([]gateway.PluginConfig, 0, len(req.Plugins))
	for _, item := range req.Plugins {
		config := item.PluginConfig
		config.Secret = strings.TrimSpace(item.Secret)
		if config.Secret == "" {
			config.Secret = existing[config.Name].Secret
		}
		config.Name = strings.TrimSpace(config.Name)
		config.URL = strings.TrimSpace(config.URL)
		config.DisplayName = strings.TrimSpace(config.DisplayName)
		if config.Timeout <= 0 && config.TimeoutSecs > 0 {
			config.Timeout = time.Duration(config.TimeoutSecs) * time.Second
		}
		normalizedChannels := make([]string, 0, len(config.Channels))
		seenChannels := map[string]bool{}
		for _, channel := range config.Channels {
			channel = gateway.NormalizeChannel(channel)
			if channel == "" || seenChannels[channel] {
				continue
			}
			seenChannels[channel] = true
			normalizedChannels = append(normalizedChannels, channel)
		}
		config.Channels = normalizedChannels
		configs = append(configs, config)
	}
	if err := gateway.ValidatePluginConfigs(configs); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if a.channelPluginsPath == "" {
		writeError(w, http.StatusForbidden, "channel plugin registry persistence is not configured")
		return
	}
	if err := gateway.WritePluginsFile(a.channelPluginsPath, configs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	syncContacts := a.syncChannelContacts
	if syncContacts == nil {
		syncContacts = a.syncConfiguredChannelContacts
	}
	if err := syncContacts(r.Context(), configs); err != nil {
		rollbackErr := restoreChannelPluginsFile(a.channelPluginsPath, backup, backupExists)
		if rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("card contact sync failed (%v) and registry rollback failed (%v); retry the same save after repairing storage", err, rollbackErr))
			return
		}
		writeError(w, http.StatusInternalServerError, "名片联系方式同步失败，渠道配置没有启用："+err.Error())
		return
	}
	// The router is the last thing to change. Until the registry file and the
	// derived card projection have both accepted this exact configuration, the
	// old runtime routing remains authoritative.
	router.ReplacePlugins(configs)
	a.handleChannelPluginSettingsGet(w, r)
}

func restoreChannelPluginsFile(path string, backup []byte, existed bool) error {
	if !existed {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	tmp := path + ".rollback.tmp"
	if err := os.WriteFile(tmp, backup, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ReconcileChannelPluginContacts reapplies the persisted connector registry to
// the derived personal-card projection. The registry file is the source of
// truth; contact rows are projections and may be replayed after a crash, a
// failed save rollback, or a restart.
func (a *API) ReconcileChannelPluginContacts(ctx context.Context) error {
	if strings.TrimSpace(a.channelPluginsPath) == "" {
		return nil
	}
	if _, err := os.Stat(a.channelPluginsPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	configs, err := gateway.LoadPluginsFile(a.channelPluginsPath)
	if err != nil {
		return err
	}
	if err := gateway.ValidatePluginConfigs(configs); err != nil {
		return err
	}
	return a.syncConfiguredChannelContacts(ctx, configs)
}

func channelContactLabel(channel string) string {
	switch channel {
	case "wechat":
		return "微信"
	case "qq":
		return "QQ"
	case "telegram":
		return "Telegram"
	case "discord":
		return "Discord"
	case "slack":
		return "Slack"
	case "feishu":
		return "飞书"
	default:
		return channel
	}
}

func initialContactVisibility(contacts []persona.CardContactMethod, channel, account, qrText string, configuredVisible bool) bool {
	visible := configuredVisible
	for _, existing := range contacts {
		if strings.HasPrefix(existing.ID, "channel-") || existing.Channel != channel {
			continue
		}
		if existing.Account == account && existing.QRText == qrText {
			// The same details may be an older projection or an independent manual
			// row. Without provenance, use the more conservative visibility of
			// both sides rather than expanding either one's public exposure.
			visible = visible && existing.Visible
		}
	}
	return visible
}

func (a *API) syncConfiguredChannelContacts(ctx context.Context, configs []gateway.PluginConfig) error {
	profile, err := a.cardProfile(ctx)
	if err != nil {
		return err
	}
	contacts := append([]persona.CardContactMethod(nil), profile.Contacts...)
	byID := map[string]int{}
	for i, contact := range contacts {
		byID[contact.ID] = i
	}
	configuredChannels := map[string]bool{}
	for _, config := range configs {
		if config.CardContact == nil {
			continue
		}
		for _, channel := range config.Channels {
			channel = gateway.NormalizeChannel(channel)
			if channel == "" || channel == "*" {
				continue
			}
			configuredChannels[channel] = true
			account := strings.TrimSpace(config.CardContact.Account)
			qrText := strings.TrimSpace(config.CardContact.QRText)
			if account == "" && qrText == "" {
				continue
			}
			id := "channel-" + channel
			contact := persona.CardContactMethod{
				ID: id, Channel: channel, Label: channelContactLabel(channel), Account: account, QRText: qrText,
				Visible: initialContactVisibility(contacts, channel, account, qrText, config.CardContact.Visible),
			}
			if idx, found := byID[id]; found {
				contact.Visible = contacts[idx].Visible
				contacts[idx] = contact
			} else {
				// Manual contacts stay manual even when they use the same channel.
				// Connector projections use only the stable generated id, so removing
				// a connector can never delete a contact the owner entered by hand.
				byID[id] = len(contacts)
				contacts = append(contacts, contact)
			}
		}
	}
	kept := contacts[:0]
	for _, contact := range contacts {
		if strings.HasPrefix(contact.ID, "channel-") && !configuredChannels[contact.Channel] {
			continue
		}
		kept = append(kept, contact)
	}
	profile = persona.NormalizeCardProfile(persona.CardProfile{
		InstanceID: a.runtime.InstanceID, AvatarContentType: profile.AvatarContentType,
		Contacts: kept, CreatedAt: profile.CreatedAt,
	}, a.runtime.InstanceID, a.runtime.Clock.Now())
	if err := persona.ValidateCardProfile(profile); err != nil {
		return err
	}
	return a.runtime.Persona.PutCardProfile(ctx, profile)
}
