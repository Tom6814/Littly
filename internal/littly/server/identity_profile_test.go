package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/persona"
)

func TestIdentityProfileAPIRuntimePromptAndRestartContinuity(t *testing.T) {
	dir := t.TempDir()
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	api := NewAPI(rt, model, "")
	server := httptest.NewServer(api.Handler())

	resp, err := http.Get(server.URL + "/v3/setup/identity-profile")
	if err != nil {
		t.Fatal(err)
	}
	var profile persona.IdentityProfile
	if err := json.NewDecoder(resp.Body).Decode(&profile); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || profile.Name != "Littly" {
		t.Fatalf("default profile wrong: status=%d %+v", resp.StatusCode, profile)
	}

	badReq, err := http.NewRequest(http.MethodPut, server.URL+"/v3/setup/identity-profile", bytes.NewReader([]byte(`{"name":"小璃","birth_date":"2001-02"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("incomplete birthday accepted: status=%d", resp.StatusCode)
	}

	req, err := http.NewRequest(http.MethodPut, server.URL+"/v3/setup/identity-profile", bytes.NewReader([]byte(`{"name":"小璃","nickname":"璃璃","birth_date":"2001-02-03"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(resp.Body).Decode(&profile); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || profile.Name != "小璃" || profile.Nickname != "璃璃" || profile.BirthDate != "2001-02-03" {
		t.Fatalf("profile update wrong: status=%d %+v", resp.StatusCode, profile)
	}

	if _, err := rt.HandleMessage(t.Context(), brain.IncomingMessage{
		RequestKey: "profile-chat", PersonID: "owner", ConversationID: "local", Channel: "web", ActorID: "owner", Content: "你是谁？",
	}); err != nil {
		t.Fatalf("chat after profile update: %v", err)
	}
	if len(model.Requests) == 0 {
		t.Fatal("model was not called")
	}
	system := model.Requests[0].Messages[0].Content
	for _, want := range []string{"你是 小璃", "璃璃", "2001-02-03", "不是固定年龄"} {
		if !strings.Contains(system, want) {
			t.Fatalf("conversation prompt lacks %q:\n%s", want, system)
		}
	}
	meta := model.Requests[0].Metadata
	if meta["prompt_task_id"] != "conversation" || meta["prompt_version"] == "" || meta["prompt_hash"] == "" || !strings.Contains(meta["prompt_modules"], "personhood") {
		t.Fatalf("conversation prompt metadata incomplete: %+v", meta)
	}
	server.Close()
	if err := rt.Close(); err != nil {
		t.Fatalf("close runtime: %v", err)
	}

	restartedModel := &brain.FakeChatModel{}
	restartedModel.QueueText("我还在。")
	restarted, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, restartedModel, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("reopen runtime: %v", err)
	}
	defer restarted.Close()
	loaded, found, err := restarted.Persona.IdentityProfile(t.Context(), "littly")
	if err != nil || !found || loaded.Name != "小璃" || loaded.Nickname != "璃璃" || loaded.BirthDate != "2001-02-03" {
		t.Fatalf("profile did not survive restart: %+v found=%v err=%v", loaded, found, err)
	}
	if _, err := restarted.HandleMessage(t.Context(), brain.IncomingMessage{
		RequestKey: "profile-chat-restart", PersonID: "owner", ConversationID: "local", Channel: "web", ActorID: "owner", Content: "你还记得自己吗？",
	}); err != nil {
		t.Fatalf("chat after restart: %v", err)
	}
	restartedSystem := restartedModel.Requests[0].Messages[0].Content
	if !strings.Contains(restartedSystem, "你是 小璃") || !strings.Contains(restartedSystem, "2001-02-03") {
		t.Fatalf("restart prompt lost structured identity:\n%s", restartedSystem)
	}
}
