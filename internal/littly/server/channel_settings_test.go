package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/kernel"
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
	// A manually entered card contact for the same channel is the contact being
	// bound; channel configuration must update it rather than duplicate it.
	cardBody := []byte(`{"contacts":[{"channel":"qq","label":"QQ","account":"439967581","visible":true}]}`)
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
	if qqCount != 1 {
		t.Fatalf("binding channel settings duplicated qq contact: %+v", qqCard.Contacts)
	}

}
