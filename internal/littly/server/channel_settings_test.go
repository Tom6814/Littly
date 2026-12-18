package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/persona"
)

func TestChannelPluginSettingsPersistAndSyncCardContacts(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	body := []byte(`{"plugins":[{"name":"wechat-openilink","display_name":"微信","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","secret":"plugin-secret","timeout_seconds":10,"capabilities":{"text":true,"group":true,"reply":true},"card_contact":{"account":"littly-wechat","visible":true}}]}`)
	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save channel settings status=%d", resp.StatusCode)
	}
	var saved struct {
		Plugins []struct {
			Name      string `json:"name"`
			Secret    string `json:"secret"`
			SecretSet bool   `json:"secret_set"`
		} `json:"plugins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Plugins) != 1 || saved.Plugins[0].Secret != "" || !saved.Plugins[0].SecretSet {
		t.Fatalf("secret handling wrong: %+v", saved.Plugins)
	}
	info, err := os.Stat(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("registry permission=%o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "plugin-secret") {
		t.Fatal("local registry did not persist connector secret")
	}
	loaded, err := gateway.LoadPluginsFile(registryPath)
	if err != nil || len(loaded) != 1 || loaded[0].Secret != "plugin-secret" {
		t.Fatalf("registry did not round trip: %+v err=%v", loaded, err)
	}

	resp, err = http.Get(server.URL + "/v3/card/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var card struct {
		Contacts []struct {
			ID      string `json:"id"`
			Channel string `json:"channel"`
			Account string `json:"account"`
			Visible bool   `json:"visible"`
		} `json:"contacts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&card); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, contact := range card.Contacts {
		if contact.ID == "channel-wechat" && contact.Channel == "wechat" && contact.Account == "littly-wechat" && contact.Visible {
			found = true
		}
	}
	if !found {
		t.Fatalf("configured channel did not sync to card: %+v", card.Contacts)
	}
	// A manually entered card contact for the same channel stays owner-owned;
	// connector configuration creates a separate generated projection.
	cardBody := []byte(`{"contacts":[{"channel":"qq","label":"QQ","account":"owner-entered-qq","visible":true}]}`)
	req, err = http.NewRequest(http.MethodPut, server.URL+"/v3/card/settings", bytes.NewReader(cardBody))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed card settings status=%d", resp.StatusCode)
	}

	qqBody := []byte(`{"plugins":[{"name":"qq-onebot","display_name":"QQ","channels":["qq"],"url":"http://127.0.0.1:18211/deliver","secret":"qq-secret","timeout_seconds":10,"capabilities":{"text":true,"group":true,"reply":true},"card_contact":{"account":"439967581","visible":true}}]}`)
	req, err = http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(qqBody))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save qq channel settings status=%d", resp.StatusCode)
	}

	resp, err = http.Get(server.URL + "/v3/card/settings")
	if err != nil {
		t.Fatal(err)
	}
	var qqCard struct {
		Contacts []struct {
			Channel string `json:"channel"`
		} `json:"contacts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&qqCard); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	qqCount := 0
	for _, contact := range qqCard.Contacts {
		if contact.Channel == "qq" {
			qqCount++
		}
	}
	if qqCount != 2 {
		t.Fatalf("manual and connector qq contacts should remain distinct: %+v", qqCard.Contacts)
	}

}

func TestChannelPluginSettingsRollbackWhenCardSyncFails(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	body := []byte(`{"plugins":[{"name":"wechat-openilink","display_name":"微信","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","secret":"plugin-secret","timeout_seconds":10,"capabilities":{"text":true},"card_contact":{"account":"littly-wechat","visible":true}}]}`)
	put := func() *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	failures := 1
	api.syncChannelContacts = func(ctx context.Context, configs []gateway.PluginConfig) error {
		if failures > 0 {
			failures--
			return errInjectedCardSync
		}
		return api.syncConfiguredChannelContacts(ctx, configs)
	}
	resp := put()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("injected sync failure status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	if _, err := os.Stat(registryPath); !os.IsNotExist(err) {
		t.Fatalf("failed save left replacement registry behind: stat err=%v", err)
	}
	if got := len(router.Configs()); got != 0 {
		t.Fatalf("failed save activated replacement router configs: %d", got)
	}

	resp = put()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retry after rollback status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	loaded, err := gateway.LoadPluginsFile(registryPath)
	if err != nil || len(loaded) != 1 || loaded[0].Name != "wechat-openilink" {
		t.Fatalf("retry did not persist registry: %+v err=%v", loaded, err)
	}
	if got := router.Configs(); len(got) != 1 || got[0].Name != "wechat-openilink" {
		t.Fatalf("retry did not activate router: %+v", got)
	}

	// Repeating the same effective save is idempotent and does not require the
	// client to resend the secret after it has been persisted locally.
	bodyWithoutSecret := bytes.Replace(body, []byte(`"secret":"plugin-secret",`), nil, 1)
	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(bodyWithoutSecret))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent repeat status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	loaded, err = gateway.LoadPluginsFile(registryPath)
	if err != nil || len(loaded) != 1 || loaded[0].Secret != "plugin-secret" {
		t.Fatalf("idempotent repeat lost secret: %+v err=%v", loaded, err)
	}
}

var errInjectedCardSync = errors.New("injected card sync failure")

func TestChannelPluginSettingsPersistenceFailureDoesNotActivateAndReconcileReplays(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryDir := t.TempDir()
	registryPath := filepath.Join(registryDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	body := []byte(`{"plugins":[{"name":"wechat-openilink","display_name":"微信","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","secret":"plugin-secret","timeout_seconds":10,"capabilities":{"text":true},"card_contact":{"account":"littly-wechat","visible":true}}]}`)
	put := func() *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	if err := os.Chmod(registryDir, 0o500); err != nil {
		t.Fatal(err)
	}
	resp := put()
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("registry persistence failure status=%d", resp.StatusCode)
	}
	if err := os.Chmod(registryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(registryPath); !os.IsNotExist(err) {
		t.Fatalf("failed registry write left file behind: %v", err)
	}
	if got := len(router.Configs()); got != 0 {
		t.Fatalf("failed registry write activated router configs: %d", got)
	}

	resp = put()
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save after restoring write access status=%d", resp.StatusCode)
	}

	// Reconciliation is replayable: removing the derived card contact and
	// reapplying the persisted registry restores the same public projection.
	runtime.Persona.PutCardProfile(context.Background(), persona.CardProfile{InstanceID: runtime.InstanceID})
	if err := api.ReconcileChannelPluginContacts(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	resp, err := http.Get(server.URL + "/v3/card/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var card struct {
		Contacts []struct {
			ID      string `json:"id"`
			Account string `json:"account"`
		} `json:"contacts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&card); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, contact := range card.Contacts {
		if contact.ID == "channel-wechat" && contact.Account == "littly-wechat" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reconciliation did not replay registry into card: %+v", card.Contacts)
	}
}

func TestChannelPluginSettingsConcurrentIdenticalSavesConverge(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	body := []byte(`{"plugins":[{"name":"wechat-openilink","display_name":"微信","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","secret":"plugin-secret","timeout_seconds":10,"capabilities":{"text":true},"card_contact":{"account":"littly-wechat","visible":true}}]}`)

	const workers = 8
	results := make(chan int, workers)
	for i := 0; i < workers; i++ {
		go func() {
			req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
			if err != nil {
				results <- -1
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results <- -2
				return
			}
			_ = resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	for i := 0; i < workers; i++ {
		if code := <-results; code != http.StatusOK {
			t.Fatalf("concurrent save status=%d", code)
		}
	}
	loaded, err := gateway.LoadPluginsFile(registryPath)
	if err != nil || len(loaded) != 1 || loaded[0].Name != "wechat-openilink" {
		t.Fatalf("concurrent saves did not persist one registry winner: %+v err=%v", loaded, err)
	}
	routing := router.Configs()
	if len(routing) != 1 || routing[0].Name != loaded[0].Name || routing[0].Secret != loaded[0].Secret {
		t.Fatalf("router diverged from persisted registry after concurrent saves: file=%+v router=%+v", loaded, routing)
	}
}

func TestChannelPluginReconcilePreservesOwnerHiddenVisibility(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	body := []byte(`{"plugins":[{"name":"wechat-openilink","display_name":"微信","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","secret":"plugin-secret","timeout_seconds":10,"capabilities":{"text":true},"card_contact":{"account":"littly-wechat","visible":true}}]}`)
	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save channel settings status=%d", resp.StatusCode)
	}

	profile, found, err := runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil || !found || len(profile.Contacts) != 1 {
		t.Fatalf("load synced profile: %+v found=%v err=%v", profile, found, err)
	}
	profile.Contacts[0].Visible = false
	if err := runtime.Persona.PutCardProfile(context.Background(), profile); err != nil {
		t.Fatalf("hide contact: %v", err)
	}
	if err := api.ReconcileChannelPluginContacts(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	profile, found, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil || !found || len(profile.Contacts) != 1 {
		t.Fatalf("reload profile: %+v found=%v err=%v", profile, found, err)
	}
	if profile.Contacts[0].Visible {
		t.Fatalf("restart reconciliation republished owner-hidden contact: %+v", profile.Contacts[0])
	}

	// Re-saving the registry is not a visibility decision; ongoing visibility
	// belongs to the card profile once the projected contact exists.
	req, err = http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same registry save status=%d", resp.StatusCode)
	}
	profile, _, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil || len(profile.Contacts) != 1 || profile.Contacts[0].Visible {
		t.Fatalf("same registry save republished hidden contact: %+v err=%v", profile.Contacts, err)
	}

}

func TestChannelPluginFirstBindDoesNotPublishNewDetailsThroughManualContact(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	profile, err := api.cardProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	profile.Contacts = append(profile.Contacts, persona.CardContactMethod{ID: "manual-qq", Channel: "qq", Label: "QQ", Account: "manual-account", Visible: true})
	if err := runtime.Persona.PutCardProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"plugins":[{"name":"qq-onebot","display_name":"QQ","channels":["qq"],"url":"http://127.0.0.1:18211/deliver","secret":"qq-secret","timeout_seconds":10,"capabilities":{"text":true},"card_contact":{"account":"new-private-account","visible":false}}]}`)
	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save channel settings status=%d", resp.StatusCode)
	}

	resp, err = http.Get(server.URL + "/v3/card")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var publicCard struct {
		Contacts []struct {
			Channel string `json:"channel"`
			Account string `json:"account"`
		} `json:"contacts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&publicCard); err != nil {
		t.Fatal(err)
	}
	for _, contact := range publicCard.Contacts {
		if contact.Account == "new-private-account" {
			t.Fatalf("unchecked initial connector details became public through manual contact: %+v", publicCard.Contacts)
		}
	}
	profile, _, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil || len(profile.Contacts) != 2 {
		t.Fatalf("manual and connector contacts should remain distinct: %+v err=%v", profile.Contacts, err)
	}
	var manual, generated *persona.CardContactMethod
	for i := range profile.Contacts {
		contact := &profile.Contacts[i]
		if contact.ID == "manual-qq" {
			manual = contact
		}
		if contact.ID == "channel-qq" {
			generated = contact
		}
	}
	if manual == nil || generated == nil || manual.Account != "manual-account" || !manual.Visible || generated.Account != "new-private-account" || generated.Visible {
		t.Fatalf("manual or generated contact mutated incorrectly: %+v", profile.Contacts)
	}

	// Removing the connector removes only its generated projection; the owner's
	// manually entered contact remains even when it uses the same channel.
	req, err = http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader([]byte(`{"plugins":[]}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove channel settings status=%d", resp.StatusCode)
	}
	profile, _, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil || len(profile.Contacts) != 1 || profile.Contacts[0].ID != "manual-qq" || profile.Contacts[0].Account != "manual-account" {
		t.Fatalf("connector removal deleted or mutated manual contact: %+v err=%v", profile.Contacts, err)
	}
}

func TestChannelPluginExactManualContactRepresentsConnectorWithoutMerging(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	profile, err := api.cardProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	profile.Contacts = append(profile.Contacts, persona.CardContactMethod{
		ID: "manual-qq", Channel: "qq", Label: "手工 QQ", Account: "439967581", Visible: false,
	})
	if err := runtime.Persona.PutCardProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}

	body := []byte(`{"plugins":[{"name":"qq-onebot","channels":["qq"],"url":"http://127.0.0.1:9/deliver","secret":"test-secret","capabilities":{"text":true},"card_contact":{"account":"439967581","visible":true}}]}`)
	req := httptest.NewRequest(http.MethodPut, "/v3/gateway/plugins/settings", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save exact manual contact status=%d body=%s", rec.Code, rec.Body.String())
	}
	profile, _, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Contacts) != 1 || profile.Contacts[0].ID != "manual-qq" || profile.Contacts[0].Visible {
		t.Fatalf("exact manual contact should remain the untouched representation: %+v", profile.Contacts)
	}

	body = []byte(`{"plugins":[]}`)
	req = httptest.NewRequest(http.MethodPut, "/v3/gateway/plugins/settings", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove connector status=%d body=%s", rec.Code, rec.Body.String())
	}
	profile, _, err = runtime.Persona.CardProfile(context.Background(), runtime.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Contacts) != 1 || profile.Contacts[0].ID != "manual-qq" {
		t.Fatalf("connector removal deleted exact manual contact: %+v", profile.Contacts)
	}
}

func TestChannelPluginSettingsMigratesLegacyWebhookSecret(t *testing.T) {
	model := &brain.FakeChatModel{}
	router := gateway.NewRouter(&captureChannel{}, kernel.RealClock{})
	legacy := gateway.PluginConfig{
		Name: "legacy-webhook", DisplayName: "Generic Webhook", Channels: []string{"*"},
		URL: "http://127.0.0.1:18212/deliver", Secret: "legacy-secret", TimeoutSecs: 10,
		Capabilities: brain.ChannelCapabilities{Text: true},
	}
	if err := router.RegisterPlugin(legacy); err != nil {
		t.Fatal(err)
	}
	runtime := openGoldenRuntime(t, model, router)
	registryPath := filepath.Join(runtime.DataDir, "channel-plugins.json")
	registryPlugin := gateway.PluginConfig{
		Name: "wechat-openilink", Channels: []string{"wechat"}, URL: "http://127.0.0.1:18210/deliver", Secret: "registry-secret", TimeoutSecs: 10,
		Capabilities: brain.ChannelCapabilities{Text: true},
	}
	if err := gateway.WritePluginsFile(registryPath, []gateway.PluginConfig{registryPlugin}); err != nil {
		t.Fatal(err)
	}
	if err := router.RegisterPlugin(registryPlugin); err != nil {
		t.Fatal(err)
	}
	api := NewAPI(runtime, model, "").WithChannelPluginStore(registryPath)
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	body := []byte(`{"plugins":[{"name":"legacy-webhook","display_name":"Generic Webhook","channels":["*"],"url":"http://127.0.0.1:18212/deliver","timeout_seconds":10,"capabilities":{"text":true}},{"name":"wechat-openilink","channels":["wechat"],"url":"http://127.0.0.1:18210/deliver","timeout_seconds":10,"capabilities":{"text":true}}]}`)
	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/gateway/plugins/settings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy webhook save status=%d", resp.StatusCode)
	}
	loaded, err := gateway.LoadPluginsFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, config := range loaded {
		secrets[config.Name] = config.Secret
	}
	if secrets["legacy-webhook"] != "legacy-secret" || secrets["wechat-openilink"] != "registry-secret" {
		t.Fatalf("legacy or registry secrets were not preserved: %+v", secrets)
	}
}
