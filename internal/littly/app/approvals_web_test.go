package app

import (
	"github.com/felinics/memoh/internal/littly/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/labstack/echo/v4"
)

// A pending approval has to be visible and answerable from the product, and
// approving must actually run the stored command.
func TestApprovalIsVisibleInTodayAndApprovable(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowShell = true }); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	approval := s.requestApproval("echo approved-ok", "写点东西")

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/today", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), approval.ID) {
		t.Fatalf("today does not show the pending approval: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/approvals/"+approval.ID+"/approve", nil))
	if rec.Code != 200 {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "approved-ok") {
		t.Fatalf("command output missing: %s", rec.Body.String())
	}
	if pending := s.ListApprovals(); len(pending) != 0 {
		t.Fatalf("approval still pending: %+v", pending)
	}
}

func TestApprovalDenyDoesNotExecute(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	approval := s.requestApproval("echo should-not-run", "测试拒绝")

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/approvals/"+approval.ID+"/deny", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"denied"`) {
		t.Fatalf("deny: %d %s", rec.Code, rec.Body.String())
	}
	for _, a := range s.st.Snapshot().Approvals {
		if a.ID == approval.ID && strings.Contains(a.Output, "should-not-run") {
			t.Fatalf("denied command produced output: %+v", a)
		}
	}
}

// Turning shell access off after the request means approval must refuse rather
// than execute through the brake.
func TestApprovalRespectsShellSwitch(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowShell = false }); err != nil {
		t.Fatal(err)
	}
	approval := s.requestApproval("echo nope", "测试")
	got, err := s.ResolveApproval(t.Context(), approval.ID, true)
	if err == nil {
		t.Fatal("approval executed while shell is disabled")
	}
	if got.Status != "failed" || !strings.Contains(got.Output, "shell is disabled") {
		t.Fatalf("approval=%+v", got)
	}
}

func TestConcurrentApprovalExecutesExactlyOnce(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowShell = true }); err != nil {
		t.Fatal(err)
	}
	a := s.requestApproval("printf 'executed\\n' >> approval-count.txt", "test")
	const callers = 8
	var wg sync.WaitGroup
	results := make(chan error, callers)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, err := s.ResolveApproval(t.Context(), a.ID, true); results <- err }()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("successful approvals=%d, want 1", winners)
	}
	data, err := os.ReadFile(filepath.Join(s.Config().Workbench.Dir, "approval-count.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "executed\n" {
		t.Fatalf("command executed more than once: %q", data)
	}
}

func TestApprovalRestartPreservesUnknownOutcome(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	a := first.requestApproval("echo must-not-repeat", "test")
	if err := first.st.Mutate(func(st *store.State) error { st.Approvals[0].Status = "executing"; return nil }); err != nil {
		t.Fatal(err)
	}
	first.Stop()
	second := newServiceAt(t, dir)
	defer second.Stop()
	got := second.st.Snapshot().Approvals[0]
	if got.Status != "unknown" || got.ResolvedAt == nil {
		t.Fatalf("interrupted approval=%+v", got)
	}
	if _, err := second.ResolveApproval(t.Context(), a.ID, true); err == nil {
		t.Fatal("interrupted command was allowed to execute again")
	}
}
