package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/llm"
	"github.com/tom6814/littly/internal/littly/store"
)

func TestSetupOnboardingLifecycleAndKeySecurity(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()

	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatOpenAI})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()

	// 1. Initial status is uninitialized and exposes real backend providers
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/v3/setup/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var st SetupStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if len(st.Providers) < 4 {
		t.Fatalf("expected backend provider descriptors, got %d", len(st.Providers))
	}

	// 2. Save config with API key -> response must NEVER contain plaintext key
	secretKey := "sk-super-secret-onboarding-9876"
	body := `{"main_model":{"format":"local","model":"local-dev","api_key":"` + secretKey + `"}}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("save config failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretKey) {
		t.Fatalf("plaintext API key leaked in HTTP response")
	}

	// Verify file permissions are 0600
	info, err := os.Stat(filepath.Join(dir, "setup.json"))
	if err != nil {
		t.Fatalf("stat setup.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on setup.json, got %o", info.Mode().Perm())
	}

	// 3. Partial update without api_key must preserve saved key
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(`{"main_model":{"format":"local","model":"local-dev-2"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("partial save failed: %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode partial save: %v", err)
	}
	if !st.MainModel.HasAPIKey || st.MainModel.APIKeySource != "saved" {
		t.Fatalf("expected saved API key to be preserved, got %+v", st.MainModel)
	}

	// 4. Complete before running connection test should fail if uninitialized
	if !st.Initialized {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/complete", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 when completing before verification, got %d", rec.Code)
		}
	}

	// 5. Run real test against local format -> passes & enables completion
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/test", bytes.NewBufferString(`{"verify_tools":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("test connection failed: %d %s", rec.Code, rec.Body.String())
	}
	var report SetupTestReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode test report: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected local test to succeed, got %+v", report)
	}

	// 6. Complete onboarding -> succeeds and hot-swapped model works
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/complete", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := swap.Chat(t.Context(), brain.ChatRequest{Messages: []brain.Message{{Role: brain.RoleUser, Content: "ping"}}}); err != nil {
		t.Fatalf("expected hot-swapped model to answer, got %v", err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/identity-seed/parse", bytes.NewBufferString(`{"description":"安静、好奇，不要像客服。"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("local model identity seed parse failed: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "quiet") && !strings.Contains(rec.Body.String(), "安静") {
		t.Fatalf("local model identity seed parse lacks source meaning: %s", rec.Body.String())
	}

	seedResp, err := mgr.IdentitySeed(t.Context())
	if err != nil || !seedResp.Found {
		t.Fatalf("skipping identity input should still persist default seed: %+v err=%v", seedResp, err)
	}
	if seedResp.Seed.Summary == "" || len(seedResp.Seed.NotSpecified) == 0 {
		t.Fatalf("default seed incomplete: %+v", seedResp.Seed)
	}

	account, found, err := rt.Social.AccountByExternal(t.Context(), "littly", "web", "local-console-owner")
	if err != nil || !found || !account.Verified || account.PersonID != "owner" {
		t.Fatalf("first-run completion did not bind local console owner: %+v found=%v err=%v", account, found, err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/chat", bytes.NewBufferString(`{"request_key":"first-console-chat","conversation_id":"local","conversation_type":"private","channel":"web","actor_id":"local-console-owner","peer_id":"local-console-owner","content":"你好"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("first console chat failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/v3/history?conversation_id=local&limit=20", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "你好") {
		t.Fatalf("first console chat hidden from owner history: %d %s", rec.Code, rec.Body.String())
	}

	// Creating the owner person must not make the bare string "owner" magical:
	// it remains an unverified external id unless a verified binding exists for
	// that exact channel identity.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/chat", bytes.NewBufferString(`{"request_key":"bare-owner-impersonation-probe","conversation_id":"local","conversation_type":"private","channel":"web","actor_id":"owner","peer_id":"owner","content":"探针"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("bare owner probe failed: %d %s", rec.Code, rec.Body.String())
	}
	events, err := rt.Events.CurrentEvents(t.Context(), store.EventQuery{ConversationID: "local", Limit: 20})
	if err != nil {
		t.Fatalf("events after probe: %v", err)
	}
	for _, event := range events {
		if event.Content == "探针" && event.Role == "user" && event.ActorID == "owner" {
			t.Fatalf("bare owner input impersonated verified owner after setup: %+v", event)
		}
	}
}

func TestSetupManagerRestoresSavedModelAfterProcessRestart(t *testing.T) {
	dir := t.TempDir()
	stored := StoredSetup{Initialized: true, MainModel: StoredModelConfig{Format: llm.FormatLocal, Model: "local-dev"}}
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "setup.json"), raw, 0o600); err != nil {
		t.Fatalf("write setup fixture: %v", err)
	}
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	_ = NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatOpenAI})
	if _, err := swap.Chat(t.Context(), brain.ChatRequest{Messages: []brain.Message{{Role: brain.RoleUser, Content: "ping"}}}); err != nil {
		t.Fatalf("saved model was not restored after restart: %v", err)
	}
}

func TestFreshEnvConfiguredInstallStillCompletesFirstRunSetup(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatLocal, Model: "local-dev"})
	if mgr.Status().Initialized {
		t.Fatal("fresh env-configured install skipped first-run initialization semantics")
	}
}

func TestSetupCompletionBootstrapsOwnerTokenForControlledTraces(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatLocal, Model: "local-dev"})
	tokenStore := NewOwnerTokenStore(dir)
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).WithOwnerTokenStore(tokenStore).Handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(`{"main_model":{"format":"local","model":"local-dev"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("save config: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/test", bytes.NewBufferString(`{"verify_tools":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("test config: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/complete", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body.String())
	}
	var completion struct {
		OwnerToken string `json:"owner_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &completion); err != nil {
		t.Fatal(err)
	}
	if len(completion.OwnerToken) != 64 {
		t.Fatalf("owner token missing or malformed: %q", completion.OwnerToken)
	}
	info, err := os.Stat(filepath.Join(dir, "owner_token"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("owner token permissions=%o", info.Mode().Perm())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/v3/debug/reasoning/health", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("trace health without bearer status=%d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/v3/debug/reasoning/health", nil)
	req.Header.Set("Authorization", "Bearer "+completion.OwnerToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("trace health with bootstrap token status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSetupConfigCanClearKeysAndManageGrowthModel(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatOpenAI})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()

	mainSecret := "sk-main-secret-clear-test"
	growthSecret := "sk-growth-secret-clear-test"
	body := `{"main_model":{"format":"local","model":"main-local","api_key":"` + mainSecret + `"},"growth_model":{"enabled":true,"format":"local","model":"growth-local","api_key":"` + growthSecret + `"}}`
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("save growth config: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), mainSecret) || strings.Contains(rec.Body.String(), growthSecret) {
		t.Fatal("plaintext model key leaked in save response")
	}
	var stored StoredSetup
	raw, err := os.ReadFile(filepath.Join(dir, "setup.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.MainModel.APIKey != mainSecret || stored.GrowthModel == nil || stored.GrowthModel.APIKey != growthSecret {
		t.Fatalf("stored model keys did not round trip safely: %+v", stored)
	}

	body = `{"main_model":{"format":"local","model":"main-local","clear_api_key":true},"growth_model":{"enabled":true,"format":"local","model":"growth-local","clear_api_key":true}}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear keys: %d %s", rec.Code, rec.Body.String())
	}
	raw, err = os.ReadFile(filepath.Join(dir, "setup.json"))
	if err != nil {
		t.Fatal(err)
	}
	stored = StoredSetup{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.MainModel.APIKey != "" || stored.GrowthModel == nil || stored.GrowthModel.APIKey != "" {
		t.Fatalf("clear_api_key did not clear stored keys: %+v", stored)
	}

	body = `{"main_model":{"format":"local","model":"main-local"},"growth_model":{"enabled":false}}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable growth: %d %s", rec.Code, rec.Body.String())
	}
	var st SetupStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.GrowthModel != nil {
		t.Fatalf("disabled growth model remained visible: %+v", st.GrowthModel)
	}
}

func TestEffectiveGrowthConfigInheritsBlankConnectionFields(t *testing.T) {
	main := StoredModelConfig{Format: llm.FormatOpenAI, BaseURL: "https://main.example", Model: "main", APIKey: "main-key"}
	growth := effectiveGrowthConfig(main, StoredModelConfig{Format: llm.FormatOpenAI, Model: "growth"})
	if growth.BaseURL != main.BaseURL || growth.APIKey != main.APIKey {
		t.Fatalf("blank growth connection fields did not inherit main config: %+v", growth)
	}
	explicit := effectiveGrowthConfig(main, StoredModelConfig{Format: llm.FormatOpenAI, BaseURL: "https://growth.example", Model: "growth", APIKey: "growth-key"})
	if explicit.BaseURL != "https://growth.example" || explicit.APIKey != "growth-key" {
		t.Fatalf("explicit growth connection fields were overwritten: %+v", explicit)
	}
	differentEndpoint := effectiveGrowthConfig(main, StoredModelConfig{Format: llm.FormatOpenAI, BaseURL: "https://growth.example", Model: "growth"})
	if differentEndpoint.APIKey != "" {
		t.Fatalf("main key inherited by a different growth endpoint: %+v", differentEndpoint)
	}
	crossProvider := effectiveGrowthConfig(main, StoredModelConfig{Format: llm.FormatAnthropic, Model: "growth"})
	if crossProvider.BaseURL != "" || crossProvider.APIKey != "" {
		t.Fatalf("main connection or key inherited across providers: %+v", crossProvider)
	}
}

func TestSetupConfigInvalidGrowthDoesNotMutateMainModel(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatOpenAI})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()

	good := `{"main_model":{"format":"local","model":"main-before"}}`
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(good)))
	if rec.Code != http.StatusOK {
		t.Fatalf("seed config: %d %s", rec.Code, rec.Body.String())
	}
	bad := `{"main_model":{"format":"local","model":"main-after"},"growth_model":{"enabled":true,"format":"not-a-provider","model":"growth"}}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(bad)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid growth status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/v3/setup/status", nil))
	var st SetupStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.MainModel.Model != "main-before" {
		t.Fatalf("invalid growth save mutated main model in memory: %+v", st.MainModel)
	}
}

func TestSetupModelEditRequiresFreshVerification(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{Format: llm.FormatLocal, Model: "local-dev"})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewBufferString(body)))
		return rec
	}
	if rec := post("/v3/setup/config", `{"main_model":{"format":"local","model":"local-dev"}}`); rec.Code != http.StatusOK {
		t.Fatalf("save config: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/v3/setup/test", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("test config: %d %s", rec.Code, rec.Body.String())
	}
	st := mgr.Status()
	if st.VerificationStale || st.LastTest == nil || !st.LastTest.OK {
		t.Fatalf("successful local verification did not clear stale state: %+v", st)
	}
	if rec := post("/v3/setup/config", `{"main_model":{"format":"local","model":"local-dev"}}`); rec.Code != http.StatusOK {
		t.Fatalf("resave same config: %d %s", rec.Code, rec.Body.String())
	}
	st = mgr.Status()
	if st.VerificationStale || st.LastTest == nil {
		t.Fatalf("identical save erased verification: stale=%v last=%+v", st.VerificationStale, st.LastTest)
	}
	if rec := post("/v3/setup/config", `{"main_model":{"format":"local","model":"local-dev-edited"}}`); rec.Code != http.StatusOK {
		t.Fatalf("edit config: %d %s", rec.Code, rec.Body.String())
	}
	st = mgr.Status()
	if !st.VerificationStale || st.LastTest != nil {
		t.Fatalf("material edit did not require fresh verification: %+v", st)
	}
	foundChecklist := false
	for _, item := range st.Checklist {
		if item.ID == "connection_test" {
			foundChecklist = true
			if item.Status != "pending" || !strings.Contains(item.Detail, "重新验证") {
				t.Fatalf("stale verification checklist wrong: %+v", item)
			}
		}
	}
	if !foundChecklist {
		t.Fatal("connection checklist missing")
	}
	if rec := post("/v3/setup/test", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("retest edited config: %d %s", rec.Code, rec.Body.String())
	}
	st = mgr.Status()
	if st.VerificationStale {
		t.Fatalf("fresh successful verification did not clear stale state: %+v", st)
	}
}

func TestSetupExplicitDefaultsDoNotCountAsModelEdit(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, nil, StoredModelConfig{Format: llm.FormatLocal, Model: "local-dev"})
	handler := NewAPI(rt, swap, "").WithSetupManager(mgr).Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewBufferString(body)))
		return rec
	}
	if rec := post("/v3/setup/config", `{"main_model":{"format":"local","model":"local-dev"}}`); rec.Code != http.StatusOK {
		t.Fatalf("save minimal config: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/v3/setup/test", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("test minimal config: %d %s", rec.Code, rec.Body.String())
	}
	full := `{"main_model":{"format":"local","base_url":"","model":"local-dev","thinking":"enabled","reasoning_effort":"high","stream":"auto","timeout_seconds":90}}`
	if rec := post("/v3/setup/config", full); rec.Code != http.StatusOK {
		t.Fatalf("save explicit defaults: %d %s", rec.Code, rec.Body.String())
	}
	st := mgr.Status()
	if st.VerificationStale || st.LastTest == nil {
		t.Fatalf("explicit effective defaults were treated as material edit: stale=%v last=%+v", st.VerificationStale, st.LastTest)
	}
}

func TestGrowthCrossEndpointDoesNotUseGenericEnvironmentKey(t *testing.T) {
	t.Setenv("LITTLY_API_KEY", "sk-main-environment")
	t.Setenv("LITTLY_GROWTH_API_KEY", "")
	mgr := &SetupManager{}
	main := StoredModelConfig{Format: llm.FormatOpenAI, BaseURL: "https://main.example", Model: "main", APIKey: "sk-main"}
	growth := effectiveGrowthConfig(main, StoredModelConfig{Format: llm.FormatAnthropic, BaseURL: "https://growth.example", Model: "growth"})
	cfg := mgr.buildGrowthBrainConfig(main, growth)
	if cfg.APIKey != "" {
		t.Fatalf("generic environment key substituted for cross-endpoint growth")
	}
	if _, err := llm.New(cfg); !errors.Is(err, llm.ErrMissingKey) {
		t.Fatalf("cross-endpoint growth without explicit key error=%v", err)
	}

	t.Setenv("LITTLY_GROWTH_API_KEY", "sk-growth-scoped")
	cfg = mgr.buildGrowthBrainConfig(main, growth)
	if cfg.APIKey != "sk-growth-scoped" {
		t.Fatalf("growth-scoped environment key was not used")
	}
}

func TestSetupGrowthEndpointEditRequiresFreshVerification(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewBufferString(body)))
		return rec
	}
	initial := `{"main_model":{"format":"local","model":"main"},"growth_model":{"enabled":true,"format":"local","base_url":"http://growth-a.local","model":"growth"}}`
	if rec := post("/v3/setup/config", initial); rec.Code != http.StatusOK {
		t.Fatalf("save growth config: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/v3/setup/test", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("test growth config: %d %s", rec.Code, rec.Body.String())
	}
	edited := strings.Replace(initial, "http://growth-a.local", "http://growth-b.local", 1)
	if rec := post("/v3/setup/config", edited); rec.Code != http.StatusOK {
		t.Fatalf("edit growth endpoint: %d %s", rec.Code, rec.Body.String())
	}
	st := mgr.Status()
	if !st.VerificationStale || st.LastTest != nil {
		t.Fatalf("growth endpoint edit did not require fresh verification: %+v", st)
	}
}

func TestSetupDeletedKeyFailsClosedInsteadOfKeepingOldClient(t *testing.T) {
	dir := t.TempDir()
	swap := NewSwappableModel(nil)
	growthSwap := NewSwappableModel(nil)
	rt, err := OpenRuntime(RuntimeConfig{DataDir: dir, InstanceID: "littly"}, swap, NewLocalChannel(kernel.RealClock{}), kernel.RealClock{})
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	defer rt.Close()
	mgr := NewSetupManager(dir, rt, swap, growthSwap, StoredModelConfig{})
	handler := NewAPI(rt, swap, "").WithGrowthModel(growthSwap).WithSetupManager(mgr).Handler()
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v3/setup/config", bytes.NewBufferString(body)))
		return rec
	}
	if rec := post(`{"main_model":{"format":"openai","model":"remote-model","api_key":"sk-delete-me"},"growth_model":{"enabled":true,"format":"anthropic","base_url":"https://growth.example","model":"growth-model","api_key":"sk-independent-growth"}}`); rec.Code != http.StatusOK {
		t.Fatalf("save keyed config: %d %s", rec.Code, rec.Body.String())
	}
	if swap.Current() == nil {
		t.Fatal("keyed config did not activate a client")
	}
	if rec := post(`{"main_model":{"format":"openai","model":"remote-model","clear_api_key":true},"growth_model":{"enabled":true,"format":"anthropic","base_url":"https://growth.example","model":"growth-model"}}`); rec.Code != http.StatusOK {
		t.Fatalf("clear key config: %d %s", rec.Code, rec.Body.String())
	}
	if swap.Current() != nil {
		t.Fatal("deleted key remained active through stale client")
	}
	if growthSwap.Current() == nil {
		t.Fatal("independent growth client was cleared with the main key")
	}
}

func TestOlderConnectionTestDoesNotOverwriteCurrentVerification(t *testing.T) {
	mgr := &SetupManager{path: filepath.Join(t.TempDir(), "setup.json")}
	mgr.stored.ConfigVersion = 2
	current := SetupTestReport{OK: true, Summary: "current", ModelConfigVersion: 2}
	mgr.recordTest(current)
	older := SetupTestReport{OK: false, Summary: "older", ModelConfigVersion: 1}
	mgr.recordTest(older)
	if mgr.stored.LastTest == nil || mgr.stored.LastTest.Summary != "current" {
		t.Fatalf("older test overwrote current verification: %+v", mgr.stored.LastTest)
	}
}

func TestRuntimeGrowthConfigDoesNotMoveAcrossBlankProviderDefaults(t *testing.T) {
	growth := &StoredModelConfig{Format: llm.FormatAnthropic, Model: "growth"}
	implicitMain := canonicalRuntimeModel(StoredModelConfig{Format: llm.FormatOpenAI, Model: "main"})
	explicitMain := implicitMain
	explicitMain.BaseURL = llm.DefaultBaseURL(llm.FormatOpenAI)

	before := runtimeGrowthConfig(implicitMain, growth)
	after := runtimeGrowthConfig(explicitMain, growth)
	if before == nil || after == nil || *before != *after {
		t.Fatalf("explicitly writing the main default endpoint moved an independent growth endpoint: before=%+v after=%+v", before, after)
	}
	if after.BaseURL != llm.DefaultBaseURL(llm.FormatAnthropic) {
		t.Fatalf("growth endpoint drifted away from its own provider default: %+v", after)
	}
}
