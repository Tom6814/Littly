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

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/llm"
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
}
