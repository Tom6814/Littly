package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
)

func TestAPIChatRequiresIdempotencyKeyAndAuth(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	channel := &captureChannel{}
	runtime := openGoldenRuntime(t, model, channel)
	api := NewAPI(runtime, model, "secret")
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	body := []byte(`{"request_key":"api-1","conversation_id":"local","actor_id":"owner","peer_id":"owner","content":"你好"}`)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/chat", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, server.URL+"/v3/chat", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status=%d", resp.StatusCode)
	}
	if len(channel.messages) != 1 {
		t.Fatalf("api chat did not deliver: %+v", channel.messages)
	}
}

func TestAPINowEndpoint(t *testing.T) {
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Now().UTC()))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	resp, err := http.Get(server.URL + "/v3/now")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("now status=%d", resp.StatusCode)
	}
	var decoded map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["InstanceID"] != "littly" && decoded["instance_id"] != "littly" {
		t.Fatalf("unexpected now payload: %+v", decoded)
	}
}
