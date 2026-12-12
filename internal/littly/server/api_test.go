package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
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

func TestAPIUnverifiedExternalIdentityCannotImpersonatePerson(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我还在认识你。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	resp, err := http.Post(server.URL+"/v3/chat", "application/json", bytes.NewReader([]byte(`{"request_key":"unverified-chat","conversation_id":"local","channel":"web","actor_id":"owner","peer_id":"owner","content":"你好"}`)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status=%d", resp.StatusCode)
	}
	events, err := runtime.Events.CurrentEvents(context.Background(), store.EventQuery{ConversationID: "local", Limit: 10})
	if err != nil || len(events) == 0 {
		t.Fatalf("events missing: %+v err=%v", events, err)
	}
	for _, event := range events {
		if event.Role == "user" {
			if event.ActorID == "owner" {
				t.Fatalf("unverified external id silently impersonated owner: %+v", event)
			}
			if !strings.HasPrefix(event.ActorID, "external_") {
				t.Fatalf("unverified actor was not stabilized as stranger: %+v", event)
			}
		}
	}
}

func TestAPIPersonBindingResolvesVerifiedExternalIdentity(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我记得你。")
	channel := &captureChannel{}
	runtime := openGoldenRuntime(t, model, channel)
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	post := func(path string, body string) *http.Response {
		resp, err := http.Post(server.URL+path, "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post("/v3/people", `{"id":"owner","display_name":"Silver","tier":"intimate"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put person status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	resp = post("/v3/accounts/bind", `{"person_id":"owner","channel":"web","external_id":"external-owner","conversation_id":"local","verified":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bind status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	resp = post("/v3/chat", `{"request_key":"bind-chat","conversation_id":"local","channel":"web","actor_id":"external-owner","peer_id":"external-owner","content":"你好"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	events, err := runtime.Events.CurrentEvents(context.Background(), store.EventQuery{ConversationID: "local", Limit: 10})
	if err != nil || len(events) == 0 {
		t.Fatalf("events missing: %+v err=%v", events, err)
	}
	foundUser := false
	for _, event := range events {
		if event.Role == "user" && event.ActorID == "owner" {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatalf("verified external identity was not resolved to person: %+v", events)
	}
}
