package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
)

var tinyPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}

func TestCardAPIVisibilityAvatarAndRestart(t *testing.T) {
	dir := t.TempDir()
	model := &brain.FakeChatModel{}
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	server := httptest.NewServer(NewAPI(rt, model, "").Handler())
	defer server.Close()

	putBody := []byte(`{"contacts":[
		{"channel":"wechat","label":"微信","account":"littly-wechat","qr_text":"https://example.com/littly","visible":true},
		{"channel":"qq","label":"QQ","account":"123456","visible":false}
	]}`)
	req, _ := http.NewRequest(http.MethodPut, server.URL+"/v3/card/settings", bytes.NewReader(putBody))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		body := make([]byte, 512)
		n, _ := resp.Body.Read(body)
		_ = resp.Body.Close()
		t.Fatalf("put settings status=%d body=%s", resp.StatusCode, body[:n])
	}
	_ = resp.Body.Close()

	avatarReq, _ := http.NewRequest(http.MethodPost, server.URL+"/v3/card/avatar", bytes.NewReader(tinyPNG))
	avatarReq.Header.Set("content-type", "image/png")
	resp, err = http.DefaultClient.Do(avatarReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("avatar upload status=%d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "card-avatar")); err != nil {
		t.Fatalf("avatar file missing: %v", err)
	}

	resp, err = http.Get(server.URL + "/v3/card")
	if err != nil {
		t.Fatal(err)
	}
	var public cardResponse
	if err := json.NewDecoder(resp.Body).Decode(&public); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(public.Contacts) != 1 || public.Contacts[0].Channel != "wechat" || public.AvatarURL == "" {
		t.Fatalf("public card wrong: status=%d %+v", resp.StatusCode, public)
	}
	resp, err = http.Get(server.URL + "/v3/card/settings")
	if err != nil {
		t.Fatal(err)
	}
	var settings cardResponse
	if err := json.NewDecoder(resp.Body).Decode(&settings); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(settings.Contacts) != 2 {
		t.Fatalf("settings hid invisible contacts: %+v", settings)
	}

	resp, err = http.Get(server.URL + public.AvatarURL)
	if err != nil {
		t.Fatal(err)
	}
	avatarBody := make([]byte, len(tinyPNG))
	n, _ := resp.Body.Read(avatarBody)
	contentType := resp.Header.Get("content-type")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || contentType != "image/png" || n != len(tinyPNG) {
		t.Fatalf("avatar fetch wrong: status=%d type=%s n=%d", resp.StatusCode, contentType, n)
	}
	resp, err = http.Get(server.URL + "/v3/card/qr/" + public.Contacts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	qrType := resp.Header.Get("content-type")
	qrBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || qrType != "image/png" || len(qrBytes) < 100 {
		t.Fatalf("qr fetch wrong: status=%d type=%s bytes=%d", resp.StatusCode, qrType, len(qrBytes))
	}
	resp, err = http.Get(server.URL + "/v3/card/qr/qq-2")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("hidden contact qr exposed: status=%d", resp.StatusCode)
	}

	if err := rt.Close(); err != nil {
		t.Fatalf("close runtime: %v", err)
	}
	restarted, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, &brain.FakeChatModel{}, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("reopen runtime: %v", err)
	}
	defer restarted.Close()
	card, found, err := restarted.Persona.CardProfile(t.Context(), "littly")
	if err != nil || !found || card.AvatarContentType != "image/png" || len(card.Contacts) != 2 {
		t.Fatalf("card profile did not survive restart: %+v found=%v err=%v", card, found, err)
	}
}

func TestCardAPIRejectsInvalidContactAndAvatar(t *testing.T) {
	dir := t.TempDir()
	model := &brain.FakeChatModel{}
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, model, &captureChannel{}, kernel.NewVirtualClock(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(NewAPI(rt, model, "").Handler())
	defer server.Close()

	req, _ := http.NewRequest(http.MethodPut, server.URL+"/v3/card/settings", bytes.NewReader([]byte(`{"contacts":[{"channel":"wechat"}]}`)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("contact without account accepted: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/v3/card/avatar", bytes.NewReader([]byte("not an image")))
	req.Header.Set("content-type", "image/png")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid avatar accepted: %d", resp.StatusCode)
	}
}
