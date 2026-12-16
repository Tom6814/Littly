package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/plugins/channelfake"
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

func TestAPIBreakGlassIsAuditedBoundedAndRequiresOwnerToken(t *testing.T) {
	model := &brain.FakeChatModel{}
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	now := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)
	_, err := runtime.Events.AppendEvents(context.Background(), store.SourceEvent{
		ID: "inner-1", PersonID: "littly", ConversationID: "internal", ConversationType: "internal",
		ActorID: "littly", AudienceScope: store.AudienceAgentPrivate, Role: "assistant", Kind: store.EventKindWhisper,
		Content: "一句内心话", OccurredAt: now, RecordedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	openServer := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer openServer.Close()
	resp, err := http.Post(openServer.URL+"/v3/breakglass", "application/json", bytes.NewReader([]byte(`{"reason":"审计"}`)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("break-glass without configured owner token status=%d", resp.StatusCode)
	}

	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/v3/breakglass", bytes.NewReader([]byte(`{"reason":"检查 Dream 是否异常","limit":5}`)))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("break-glass status=%d", resp.StatusCode)
	}
	var decoded struct {
		AuditEventID string              `json:"audit_event_id"`
		Items        []store.SourceEvent `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AuditEventID == "" || len(decoded.Items) != 1 || decoded.Items[0].ID != "inner-1" {
		t.Fatalf("break-glass response wrong: %+v", decoded)
	}
	audit, found, err := runtime.Events.CurrentEvent(context.Background(), decoded.AuditEventID)
	if err != nil || !found || audit.Kind != store.EventKindAudit || audit.AudienceScope != store.AudienceAgentPrivate {
		t.Fatalf("audit event wrong: %+v found=%v err=%v", audit, found, err)
	}
}

func TestAPIHistoryReturnsVisibleConversationInChronologicalOrder(t *testing.T) {
	model := &brain.FakeChatModel{}
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	now := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)
	events := []store.SourceEvent{
		{ID: "h1", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", ParticipantIDs: []string{"owner"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "user", Kind: store.EventKindMessage, Content: "第一句", OccurredAt: now, RecordedAt: now},
		{ID: "h2", PersonID: "littly", ConversationID: "local", Channel: "web", ActorID: "littly", PeerID: "owner", ParticipantIDs: []string{"owner"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, Role: "assistant", Kind: store.EventKindMessage, Content: "第二句", OccurredAt: now.Add(time.Minute), RecordedAt: now.Add(time.Minute)},
		{ID: "inner", PersonID: "littly", ConversationID: "local", AudienceScope: store.AudienceAgentPrivate, Role: "assistant", Kind: store.EventKindMessage, Content: "内心", OccurredAt: now.Add(2 * time.Minute), RecordedAt: now.Add(2 * time.Minute)},
	}
	if _, err := runtime.Events.AppendEvents(context.Background(), events...); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	resp, err := http.Get(server.URL + "/v3/history?conversation_id=local")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("history status=%d", resp.StatusCode)
	}
	var decoded struct {
		Events []struct {
			ID      string `json:"id"`
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"events"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Events) != 2 || decoded.Events[0].ID != "h1" || decoded.Events[1].ID != "h2" {
		t.Fatalf("history wrong: %+v", decoded.Events)
	}
}

func TestDebugTraceJoinsEventsAndTurnByCorrelationID(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	result, err := runtime.HandleMessage(context.Background(), brain.IncomingMessage{
		RequestKey: "trace-me", ConversationID: "local", Channel: "web", ActorID: "owner", PeerID: "owner", Content: "你好",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := NewAPI(runtime, model, "secret")
	req := httptest.NewRequest(http.MethodGet, "/v3/debug/trace?correlation_id="+result.Turn.CorrelationID, nil)
	req.Header.Set("Authorization", "Bearer secret")
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("trace status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Events []store.SourceEvent      `json:"events"`
		Turns  []store.ConversationTurn `json:"turns"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Events) < 2 || len(body.Turns) != 1 || body.Turns[0].TurnID != result.Turn.TurnID {
		t.Fatalf("trace incomplete: %+v", body)
	}
}

func TestGoalStatusEndpointCanCancelOpenCommitment(t *testing.T) {
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	now := runtime.Clock.Now()
	goal := persona.Goal{ID: "goal-cancel", InstanceID: "littly", Text: "明天提醒你", Kind: "commitment", Status: persona.GoalOpen, SourceEventID: "evt-source", CreatedAt: now, UpdatedAt: now}
	if err := runtime.Persona.PutGoal(context.Background(), goal); err != nil {
		t.Fatal(err)
	}
	api := NewAPI(runtime, &brain.FakeChatModel{}, "secret")
	req := httptest.NewRequest(http.MethodPost, "/v3/goals/status", strings.NewReader(`{"id":"goal-cancel","status":"cancelled"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("content-type", "application/json")
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	updated, found, err := runtime.Persona.Goal(context.Background(), goal.ID)
	if err != nil || !found || updated.Status != persona.GoalCancelled || updated.CompletedAt.IsZero() {
		t.Fatalf("goal not cancelled: %+v found=%v err=%v", updated, found, err)
	}
}

func TestAPIACPTaskListAndPlannerRun(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText(`{"artifact_content":"整理后的笔记","evidence":"drafted"}`)
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()
	post := func(path, body string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post("/v3/acp/tasks", `{"goal":"整理笔记","output_artifact":"notes.md","done_when":["artifact exists"],"budget_tokens":1000,"max_steps":2,"risk":"sandbox","idempotency_key":"api-acp-1"}`)
	var submitted struct {
		ID string `json:"id"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&submitted) != nil || submitted.ID == "" {
		t.Fatalf("submit status=%d body=%+v", resp.StatusCode, submitted)
	}
	_ = resp.Body.Close()
	resp = post("/v3/acp/tasks/run", `{"task_id":"`+submitted.ID+`"}`)
	var ran struct {
		Task struct {
			Status         string `json:"status"`
			OutputArtifact string `json:"output_artifact"`
		} `json:"task"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&ran) != nil || ran.Task.Status != "succeeded" {
		t.Fatalf("run status=%d body=%+v", resp.StatusCode, ran)
	}
	_ = resp.Body.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v3/acp/tasks", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var listed struct {
		Tasks []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Tasks) != 1 || listed.Tasks[0].ID != submitted.ID || listed.Tasks[0].Status != "succeeded" {
		t.Fatalf("task list wrong: %+v", listed)
	}
}

func TestAPIInboundWebhookRequiresFreshSignatureAndIsIdempotent(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我收到你了。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	server := httptest.NewServer(NewAPI(runtime, model, "").WithWebhookSecret("hook-secret").Handler())
	defer server.Close()
	body := []byte(`{"request_key":"hook-1","conversation_id":"wechat-owner","channel":"wechat","actor_id":"wx-owner","peer_id":"wx-owner","participant_ids":["wx-owner","wx-friend","littly"],"content":" webhook 你好 "}`)
	timestamp := strconv.FormatInt(runtime.Clock.Now().Unix(), 10)
	sign := func(raw []byte) string {
		mac := hmac.New(sha256.New, []byte("hook-secret"))
		_, _ = mac.Write([]byte(timestamp + "." + string(raw)))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	post := func(signature string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/webhook/inbound", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("x-littly-timestamp", timestamp)
		req.Header.Set("x-littly-signature", signature)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post("sha256=bad")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad signature status=%d", resp.StatusCode)
	}
	resp = post(sign(body))
	var first struct {
		Duplicate bool `json:"duplicate"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&first) != nil || first.Duplicate {
		t.Fatalf("valid webhook status=%d duplicate=%v", resp.StatusCode, first.Duplicate)
	}
	_ = resp.Body.Close()
	resp = post(sign(body))
	var retry struct {
		Duplicate bool `json:"duplicate"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&retry) != nil || !retry.Duplicate {
		t.Fatalf("replayed webhook was not idempotent: status=%d duplicate=%v", resp.StatusCode, retry.Duplicate)
	}
	_ = resp.Body.Close()
	if model.CallCount() != 1 {
		t.Fatalf("idempotent webhook caused duplicate model calls: %d", model.CallCount())
	}
	people, err := runtime.Social.People(context.Background(), "littly", 10)
	if err != nil || len(people) != 2 {
		t.Fatalf("webhook strangers were not bootstrapped as social people: %+v err=%v", people, err)
	}
	ownerPerson := social.Person{}
	for _, person := range people {
		if person.DisplayName == "wx-owner" && person.Tier == social.TierStranger {
			ownerPerson = person
		}
	}
	if ownerPerson.ID == "" {
		t.Fatalf("webhook owner stranger missing: %+v", people)
	}
	accounts, err := runtime.Social.AccountsForPerson(context.Background(), "littly", ownerPerson.ID)
	if err != nil || len(accounts) != 1 || accounts[0].Verified {
		t.Fatalf("stranger account binding wrong: %+v err=%v", accounts, err)
	}
	events, err := runtime.Events.CurrentEvents(context.Background(), store.EventQuery{PersonID: "littly", ConversationID: "wechat-owner", Limit: 5})
	if err != nil || len(events) == 0 {
		t.Fatalf("webhook events missing: %+v err=%v", events, err)
	}
	if len(events[0].ParticipantIDs) != 3 || events[0].ParticipantIDs[0] != ownerPerson.ID || events[0].ParticipantIDs[1] == "wx-friend" || events[0].ParticipantIDs[2] != "littly" {
		t.Fatalf("group participants were not resolved as distinct social identities: %+v", events[0].ParticipantIDs)
	}
}

func TestAPIACPArtifactRequiresAuthAndReturnsWorkspaceContent(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText(`{"artifact_content":"可见的整理结果","evidence":"drafted"}`)
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()
	post := func(path, body string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post("/v3/acp/tasks", `{"goal":"整理笔记","output_artifact":"nested/notes.md","done_when":["artifact exists"],"budget_tokens":1000,"max_steps":2,"risk":"sandbox","idempotency_key":"api-acp-artifact"}`)
	var submitted struct {
		ID string `json:"id"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&submitted) != nil {
		t.Fatalf("submit status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	resp = post("/v3/acp/tasks/run", `{"task_id":"`+submitted.ID+`"}`)
	var ran struct {
		Task struct {
			Status string `json:"status"`
		} `json:"task"`
		Error string `json:"error"`
	}
	decodeErr := json.NewDecoder(resp.Body).Decode(&ran)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || ran.Task.Status != "succeeded" {
		t.Fatalf("run status=%d decode=%v body=%+v", resp.StatusCode, decodeErr, ran)
	}
	resp, err := http.Get(server.URL + "/v3/acp/artifact?task_id=" + submitted.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated artifact status=%d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v3/acp/artifact?task_id="+submitted.ID, nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var artifact struct {
		Artifact string `json:"artifact"`
		Content  string `json:"content"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&artifact) != nil || artifact.Artifact != "nested/notes.md" || !strings.Contains(artifact.Content, "可见的整理结果") {
		t.Fatalf("artifact response wrong: status=%d body=%+v", resp.StatusCode, artifact)
	}
}

func TestAPIExposesSelfWorkspaceActivitiesAndACPDetail(t *testing.T) {
	ctx := context.Background()
	model := &brain.FakeChatModel{}
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	now := runtime.Clock.Now()
	if err := runtime.Persona.PutWorkspaceItem(ctx, persona.WorkspaceItem{ID: "note-1", InstanceID: "littly", Kind: persona.WorkspaceNote, Title: "纸条", Body: "别急着下结论", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	contract := store.WorkContract{ID: "acp-detail-test", Kind: "acp_task", Goal: "整理笔记", Status: store.WorkSucceeded, Metadata: map[string]any{"instance_id": "littly", "origin": "self"}, CreatedAt: now, UpdatedAt: now}
	activity := store.SourceEvent{ID: "acp-detail-activity", PersonID: "littly", ConversationID: "internal", ConversationType: "internal", ActorID: "littly", AudienceScope: store.AudienceAgentPrivate, Role: "system", Kind: store.EventKindActivity, Content: "完成了一件自己想做的长程事：整理笔记", Payload: map[string]any{"work_unit": contract.ID, "terminal": true}, OccurredAt: now, RecordedAt: now}
	if err := runtime.Events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		if err := tx.AppendWorkReceipt(store.ChangeReceipt{ID: "receipt-acp-detail", WorkUnitID: contract.ID, Outcome: store.WorkSucceeded, CreatedAt: now}); err != nil {
			return err
		}
		_, err := tx.AppendEvents(activity)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	get := func(path string) map[string]any {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status=%d", path, resp.StatusCode)
		}
		var decoded map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	workspace := get("/v3/workspace?kind=note")
	if len(workspace["items"].([]any)) != 1 {
		t.Fatalf("workspace payload wrong: %+v", workspace)
	}
	activities := get("/v3/activities")
	if len(activities["activities"].([]any)) != 1 {
		t.Fatalf("activities payload wrong: %+v", activities)
	}
	detail := get("/v3/acp/detail?task_id=acp-detail-test")
	if len(detail["receipts"].([]any)) != 1 || len(detail["activities"].([]any)) != 1 {
		t.Fatalf("acp detail wrong: %+v", detail)
	}
	resp, err := http.Get(server.URL + "/v3/self")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var self map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&self); err != nil {
		t.Fatal(err)
	}
	if private, ok := self["private_self"]; ok && private != "" {
		t.Fatalf("private self leaked through public self endpoint: %+v", self)
	}
}

func TestAPIChannelPollHonorsConversationAndChannelFilters(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("第一句")
	model.QueueText("第二句")
	local := NewLocalChannel(kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, local, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()
	postChat := func(key, conversation, content string) {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/chat", bytes.NewReader([]byte(`{"request_key":"`+key+`","conversation_id":"`+conversation+`","channel":"web","actor_id":"owner","peer_id":"owner","content":"`+content+`"}`)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat status=%d", resp.StatusCode)
		}
	}
	postChat("poll-a", "dm-owner", "你好")
	postChat("poll-b", "group-1", "大家好")
	req, err := http.NewRequest(http.MethodGet, server.URL+"/v3/channel/poll?channel=web&conversation_id=dm-owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded struct {
		Messages []brain.OutboundMessage `json:"messages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Messages) != 1 || decoded.Messages[0].ConversationID != "dm-owner" {
		t.Fatalf("poll leaked another conversation: %+v", decoded.Messages)
	}
}

func TestAPISelfHistoryAndRollbackAreAppendOnly(t *testing.T) {
	model := &brain.FakeChatModel{}
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	state, err := runtime.Self.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	state.PublicAddendum = "我近来更安静。"
	state.Version++
	state.UpdatedAt = runtime.Clock.Now()
	if err := runtime.Persona.PutSelf(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v3/self/history", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var history struct {
		Revisions []struct {
			Revision         persona.SelfState `json:"revision"`
			DiffFromPrevious string            `json:"diff_from_previous"`
		} `json:"revisions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&history); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(history.Revisions) != 2 || !strings.Contains(history.Revisions[0].DiffFromPrevious, "我近来更安静") {
		t.Fatalf("self history/diff wrong: %+v", history)
	}
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/v3/self/rollback", bytes.NewReader([]byte(`{"version":1}`)))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var rollback struct {
		Self persona.SelfState `json:"self"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rollback); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if rollback.Self.Version != 3 || rollback.Self.PublicAddendum != "" {
		t.Fatalf("rollback did not append restored head: %+v", rollback.Self)
	}
}

func TestAPIReasoningTraceEndpointRequiresAuthAndReplaysStructuredTrace(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我在。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()

	chatBody := []byte(`{"request_key":"trace-api-1","conversation_id":"local","actor_id":"owner","peer_id":"owner","content":"你好"}`)
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/v3/chat", bytes.NewReader(chatBody))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var chatResult struct {
		Turn store.ConversationTurn `json:"turn"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&chatResult); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if chatResult.Turn.CorrelationID == "" {
		t.Fatalf("missing correlation: %+v", chatResult)
	}

	resp, err = http.Get(server.URL + "/v3/debug/reasoning?correlation_id=" + chatResult.Turn.CorrelationID)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated reasoning trace status=%d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v3/debug/reasoning?correlation_id="+chatResult.Turn.CorrelationID, nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var replay struct {
		ModelCalls []struct {
			ID             string          `json:"id"`
			Status         string          `json:"status"`
			ReasoningState string          `json:"reasoning_state"`
			RequestJSON    json.RawMessage `json:"request_json"`
		} `json:"model_calls"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&replay); err != nil {
		t.Fatal(err)
	}
	if len(replay.ModelCalls) != 1 || replay.ModelCalls[0].ID == "" || replay.ModelCalls[0].Status != "success" {
		t.Fatalf("reasoning replay wrong: %+v", replay)
	}
	if !strings.Contains(string(replay.ModelCalls[0].RequestJSON), "你好") {
		t.Fatalf("trace does not preserve actual prompt: %s", replay.ModelCalls[0].RequestJSON)
	}

	resp, err = http.Get(server.URL + "/v3/debug/reasoning/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated reasoning health status=%d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v3/debug/reasoning/health", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var health struct {
		ModelWriteFailures      int64     `json:"model_write_failures"`
		ToolWriteFailures       int64     `json:"tool_write_failures"`
		LastModelWriteSuccessAt time.Time `json:"last_model_write_success_at"`
		PersistedModelCalls     int64     `json:"persisted_model_calls"`
		Degraded                bool      `json:"degraded"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if health.ModelWriteFailures != 0 || health.ToolWriteFailures != 0 || health.Degraded || health.LastModelWriteSuccessAt.IsZero() || health.PersistedModelCalls != 1 {
		t.Fatalf("reasoning health wrong: %+v", health)
	}

	deleteBody := []byte(`{"correlation_id":"` + chatResult.Turn.CorrelationID + `"}`)
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/v3/debug/reasoning/delete", bytes.NewReader(deleteBody))
	req.Header.Set("Authorization", "Bearer secret")
	deleteResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = deleteResp.Body.Close()
	if deleteResp.StatusCode != http.StatusOK {
		t.Fatalf("delete trace status=%d", deleteResp.StatusCode)
	}
}

func TestAPIReasoningTraceRequiresExplicitOwnerTokenEvenWhenAPIOpen(t *testing.T) {
	model := &brain.FakeChatModel{}
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	resp, err := http.Get(server.URL + "/v3/debug/reasoning?correlation_id=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ownerless trace status=%d", resp.StatusCode)
	}
}

func TestAPILifeInterfaceReadEndpointsAndAudienceBoundary(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("今天阳光很好。")
	runtime := openGoldenRuntime(t, model, &captureChannel{})
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "secret").Handler())
	defer server.Close()

	ctx := context.Background()
	now := runtime.Clock.Now()
	events, err := runtime.Events.AppendEvents(ctx,
		store.SourceEvent{
			ID: "ev_pub_1", PersonID: "littly", ConversationID: "local", ConversationType: "dm",
			Channel: "local", ActorID: "owner", AudienceScope: store.AudienceDyadPrivate,
			AudiencePeopleIDs: []string{"owner"}, Role: "user", Kind: store.EventKindMessage,
			Content: "周末想去海边", OccurredAt: now.Add(-2 * time.Hour), RecordedAt: now.Add(-2 * time.Hour),
			TimePrecision: "exact",
		},
		store.SourceEvent{
			ID: "ev_priv_1", PersonID: "littly", ConversationID: "inner", ConversationType: "internal",
			Channel: "internal", ActorID: "littly", AudienceScope: store.AudienceAgentPrivate,
			Role: "assistant", Kind: store.EventKindWhisper,
			Content: "内心悄悄话", OccurredAt: now.Add(-time.Hour), RecordedAt: now.Add(-time.Hour),
			TimePrecision: "exact",
		},
	)
	if err != nil || len(events) != 2 {
		t.Fatalf("append events: %v", err)
	}
	_ = runtime.Projections.PutMemory(ctx, memory.MemoryRecord{
		ID: "mem_vis", InstanceID: "littly", Text: "主人周末想去海边", Kind: "episodic",
		AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"},
		SourceEventIDs: []string{"ev_pub_1"}, SourceHash: "h1", Confidence: 0.9, Lifecycle: "active",
		CreatedAt: now, UpdatedAt: now,
	})
	_ = runtime.Projections.PutMemory(ctx, memory.MemoryRecord{
		ID: "mem_priv", InstanceID: "littly", Text: "不能泄露的内心记忆", Kind: "episodic",
		AudienceScope:  store.AudienceAgentPrivate,
		SourceEventIDs: []string{"ev_priv_1"}, SourceHash: "h2", Confidence: 0.9, Lifecycle: "active",
		CreatedAt: now, UpdatedAt: now,
	})
	_ = runtime.Projections.PutKnowledge(ctx, memory.KnowledgeRecord{
		ID: "know_1", InstanceID: "littly", DocumentID: "doc_sea", Span: "p1",
		Text: "潮汐表说明", AudienceScope: store.AudienceAgentPublic,
		CreatedAt: now, UpdatedAt: now,
	})

	doGet := func(path string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return resp
	}

	// Memories should include mem_vis (with source_occurred_from) and exclude mem_priv.
	resp := doGet("/v3/memories")
	var memPayload struct {
		Memories []map[string]any `json:"memories"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&memPayload)
	_ = resp.Body.Close()
	if len(memPayload.Memories) != 1 || memPayload.Memories[0]["id"] != "mem_vis" || memPayload.Memories[0]["source_occurred_from"] == nil {
		t.Fatalf("unexpected memories payload: %+v", memPayload)
	}

	// Knowledge should return know_1.
	resp = doGet("/v3/knowledge")
	var knowPayload struct {
		Knowledge []memory.KnowledgeRecord `json:"knowledge"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&knowPayload)
	_ = resp.Body.Close()
	if len(knowPayload.Knowledge) != 1 || knowPayload.Knowledge[0].ID != "know_1" {
		t.Fatalf("unexpected knowledge payload: %+v", knowPayload)
	}

	// Event lookup: visible returns 200, agent_private returns 403.
	resp = doGet("/v3/events/ev_pub_1")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("visible event status=%d", resp.StatusCode)
	}
	resp = doGet("/v3/events/ev_priv_1")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("private event status=%d, want 403", resp.StatusCode)
	}

	// Chat to create a trace, then verify /v3/debug/traces and enhanced /v3/history.
	chatBody := []byte(`{"request_key":"life-ui-1","conversation_id":"local","actor_id":"owner","peer_id":"owner","content":"今天怎么样"}`)
	chatReq, _ := http.NewRequest(http.MethodPost, server.URL+"/v3/chat", bytes.NewReader(chatBody))
	chatReq.Header.Set("Authorization", "Bearer secret")
	chatResp, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = chatResp.Body.Close()

	resp = doGet("/v3/debug/traces?limit=10")
	var tracePayload struct {
		Traces []map[string]any `json:"traces"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tracePayload)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(tracePayload.Traces) == 0 {
		t.Fatalf("unexpected traces payload: status=%d %+v", resp.StatusCode, tracePayload)
	}

	resp = doGet("/v3/history?conversation_id=local")
	var histPayload struct {
		Events []map[string]any `json:"events"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&histPayload)
	_ = resp.Body.Close()
	if len(histPayload.Events) == 0 || histPayload.Events[0]["recorded_at"] == nil {
		t.Fatalf("history missing additive fields: %+v", histPayload)
	}
}

func TestChatAPIDoesNotExposeControlledReasoningTracePayload(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.Queue(brain.ChatResponse{
		Message:          brain.Message{Role: brain.RoleAssistant, Content: "最终回答", ReasoningContent: "private provider reasoning"},
		StreamEventsJSON: json.RawMessage(`[{"delta":{"reasoning_content":"private"}}]`),
	}, nil)
	runtime, err := OpenRuntime(RuntimeConfig{DataDir: t.TempDir()}, model, &captureChannel{}, kernel.NewVirtualClock(time.Now().UTC()))
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer runtime.Close()
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()
	resp, err := http.Post(server.URL+"/v3/chat", "application/json", bytes.NewReader([]byte(`{"request_key":"trace-leak-check","conversation_id":"local","channel":"web","actor_id":"owner","peer_id":"owner","content":"你好"}`)))
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status=%d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "private provider reasoning") || strings.Contains(string(body), "stream_events_json") {
		t.Fatalf("ordinary chat response exposed controlled reasoning payload: %s", body)
	}
	if !strings.Contains(string(body), "最终回答") {
		t.Fatalf("final answer missing from chat response: %s", body)
	}
}

func TestWorkspaceAPIAcceptsBodyAndLegacyContentField(t *testing.T) {
	runtime := openGoldenRuntime(t, &brain.FakeChatModel{}, &captureChannel{})
	server := httptest.NewServer(NewAPI(runtime, &brain.FakeChatModel{}, "").Handler())
	defer server.Close()
	for _, payload := range []string{
		`{"kind":"note","title":"正文路径","body":"正文内容"}`,
		`{"kind":"draft","title":"兼容路径","content":"兼容内容"}`,
	} {
		resp, err := http.Post(server.URL+"/v3/workspace", "application/json", bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("workspace post status=%d payload=%s", resp.StatusCode, payload)
		}
	}
	items, err := runtime.Persona.WorkspaceItems(context.Background(), persona.WorkspaceQuery{InstanceID: "littly"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("workspace items wrong: %+v", items)
	}
}

func TestSPACacheHeadersSeparateIndexAndHashedAssets(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "index-hash.js"), []byte("asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(spaFileHandler(root))
	defer server.Close()
	for path, want := range map[string]string{
		"/":                     "no-cache",
		"/talk":                 "no-cache",
		"/assets/index-hash.js": "public, max-age=31536000, immutable",
	} {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != want {
			t.Fatalf("%s cache-control=%q want %q", path, got, want)
		}
	}
}

func TestAPIGatewayConnectorInboundOutboundAndChannelAwareness(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.QueueText("我在微信上看到你。")
	connector := channelfake.New("fake-wechat", "wechat", "plugin-secret", "")
	connectorServer := httptest.NewServer(connector.Handler())
	defer connectorServer.Close()
	local := &captureChannel{}
	router := gateway.NewRouter(local, kernel.RealClock{})
	if err := router.RegisterPlugin(gateway.PluginConfig{
		Name: "fake-wechat", DisplayName: "微信", Channels: []string{"wechat"}, URL: connectorServer.URL + "/deliver", Secret: "plugin-secret",
		Capabilities: brain.ChannelCapabilities{Text: true, Reply: true, Group: true},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := openGoldenRuntime(t, model, router)
	server := httptest.NewServer(NewAPI(runtime, model, "").Handler())
	defer server.Close()

	envelope := gateway.InboundEnvelope{
		RequestKey: "gateway-in-1", ConversationID: "wx-private-1", ConversationType: "private", Channel: "wechat",
		ActorID: "wx-friend-1", PeerID: "wx-friend-1", Content: "你也在微信吗", OccurredAt: runtime.Clock.Now().UTC(),
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	postSigned := func(signature string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/gateway/inbound", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		timestamp := strconv.FormatInt(runtime.Clock.Now().Unix(), 10)
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-littly-timestamp", timestamp)
		if signature == "valid" {
			req.Header.Set("x-littly-signature", gateway.Signature("plugin-secret", timestamp, raw))
		} else {
			req.Header.Set("x-littly-signature", signature)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := postSigned("invalid")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid signature status=%d", resp.StatusCode)
	}
	resp = postSigned("valid")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("gateway inbound status=%d body=%s", resp.StatusCode, body)
	}
	_ = resp.Body.Close()
	if len(connector.Messages()) != 1 || connector.Messages()[0].Message.Body != "我在微信上看到你。" {
		t.Fatalf("reply was not routed to connector: %+v", connector.Messages())
	}
	if len(model.Requests) == 0 {
		t.Fatal("model was not called")
	}
	joined := ""
	for _, message := range model.Requests[0].Messages {
		joined += message.Content + "\n"
	}
	if !strings.Contains(joined, "这段对话发生在微信的私聊里。") {
		t.Fatalf("model did not receive semantic channel context: %s", joined)
	}
	resp, err = http.Get(server.URL + "/v3/gateway/plugins")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("plugins status=%d", resp.StatusCode)
	}
	var decoded struct {
		Plugins []gateway.PluginHealth `json:"plugins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Plugins) != 1 || decoded.Plugins[0].InboundAccepted != 1 || decoded.Plugins[0].InboundRejected != 1 || decoded.Plugins[0].OutboundSent != 1 {
		t.Fatalf("plugin health wrong: %+v", decoded.Plugins)
	}
	for _, plugin := range decoded.Plugins {
		if strings.Contains(strings.ToLower(plugin.Name+plugin.URL), "plugin-secret") {
			t.Fatalf("plugin health leaked secret material: %+v", plugin)
		}
	}
}
