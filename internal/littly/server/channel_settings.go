package server

import (
	"encoding/json"
	"io"
	"net/http"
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
	existing := map[string]gateway.PluginConfig{}
	for _, config := range router.Configs() {
		existing[config.Name] = config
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
	if a.channelPluginsPath != "" {
		if err := gateway.WritePluginsFile(a.channelPluginsPath, configs); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	router.ReplacePlugins(configs)
	if err := a.syncConfiguredChannelContacts(r, configs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.handleChannelPluginSettingsGet(w, r)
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

func (a *API) syncConfiguredChannelContacts(r *http.Request, configs []gateway.PluginConfig) error {
	profile, err := a.cardProfile(r)
	if err != nil {
		return err
	}
	contacts := append([]persona.CardContactMethod(nil), profile.Contacts...)
	byID := map[string]int{}
	byChannel := map[string]int{}
	for i, contact := range contacts {
		byID[contact.ID] = i
		if _, exists := byChannel[contact.Channel]; !exists {
			byChannel[contact.Channel] = i
		}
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
				ID: id, Channel: channel, Label: channelContactLabel(channel), Account: account, QRText: qrText, Visible: config.CardContact.Visible,
			}
			if idx, found := byID[id]; found {
				contacts[idx] = contact
			} else if idx, found := byChannel[channel]; found {
				contact.ID = contacts[idx].ID
				contacts[idx] = contact
				byID[contact.ID] = idx
			} else {
				byID[id] = len(contacts)
				byChannel[channel] = len(contacts)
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
	return a.runtime.Persona.PutCardProfile(r.Context(), profile)
}
