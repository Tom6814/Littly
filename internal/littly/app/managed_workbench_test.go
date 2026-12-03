package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/workbench"
	"github.com/labstack/echo/v4"
)

type managedComputerFixture struct {
	files    map[string][]byte
	commands []string
	failure  error
}

func (*managedComputerFixture) Mode() string { return "managed-test" }
func (f *managedComputerFixture) List(context.Context, string) ([]workbench.Entry, error) {
	return []workbench.Entry{}, f.failure
}
func (f *managedComputerFixture) Read(_ context.Context, path string, _ int64) ([]byte, error) {
	if f.failure != nil {
		return nil, f.failure
	}
	return f.files[path], nil
}
func (f *managedComputerFixture) Write(_ context.Context, path string, data []byte) error {
	if f.failure != nil {
		return f.failure
	}
	f.files[path] = append([]byte{}, data...)
	return nil
}
func (f *managedComputerFixture) Exec(_ context.Context, command string, _ time.Duration) (workbench.Result, error) {
	f.commands = append(f.commands, command)
	return workbench.Result{Stdout: "workspace-only"}, f.failure
}

func TestLittlyManagedActivityAndArtifactDownloadUseSameComputer(t *testing.T) {
	s := newTestService(t)
	computer := &managedComputerFixture{files: map[string][]byte{}}
	s.computer = computer
	activity, err := s.RunSoloActivity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if activity.Status != "done" || len(activity.ArtifactIDs) != 1 {
		t.Fatalf("activity=%+v", activity)
	}
	st := s.st.Snapshot()
	artifact := st.Artifacts[len(st.Artifacts)-1]
	if artifact.ActivityID != activity.ID {
		t.Fatalf("managed workspace artifact is not linked to its activity: artifact=%+v activity=%+v", artifact, activity)
	}
	if string(computer.files[artifact.Path]) == "" {
		t.Fatal("activity product not written to managed computer")
	}
	if _, err := os.Stat(filepath.Join(s.Config().Workbench.Dir, artifact.Path)); !os.IsNotExist(err) {
		t.Fatalf("activity unexpectedly wrote on host: %v", err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/files/raw?path="+artifact.Path, nil))
	if rec.Code != 200 || rec.Body.String() != string(computer.files[artifact.Path]) {
		t.Fatalf("raw download %d %s", rec.Code, rec.Body.String())
	}
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowShell = true }); err != nil {
		t.Fatal(err)
	}
	out, err := s.RunTerminalCommand(t.Context(), "printf managed")
	if err != nil || out != "workspace-only" || len(computer.commands) != 1 {
		t.Fatalf("command did not use computer: out=%s err=%v commands=%v", out, err, computer.commands)
	}
	if _, err := s.workspacePath("anything"); err == nil {
		t.Fatal("managed mode exposed a host workspace path")
	}
}

func TestManagedCommandFailureNeverRunsHostShell(t *testing.T) {
	s := newTestService(t)
	s.computer = &managedComputerFixture{failure: errors.New("container unavailable")}
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowShell = true }); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(s.Config().Workbench.Dir, "host-marker")
	_, err := s.RunTerminalCommand(t.Context(), "touch host-marker")
	if err == nil || !strings.Contains(err.Error(), "container unavailable") {
		t.Fatalf("missing managed failure: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("failed managed command fell back to host")
	}
}

type persistentBrowserFixture struct {
	hostToolFixture
	calls []string
}

func (f *persistentBrowserFixture) Execute(_ context.Context, name string, args json.RawMessage, mode string) (string, error) {
	var request struct {
		Group     string         `json:"group"`
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(args, &request); err != nil {
		return "", err
	}
	if name != "host_runtime_tools" || request.Group != "browser" {
		return "", errors.New("wrong browser authority")
	}
	f.calls = append(f.calls, request.Tool)
	if request.Arguments["observe"] == "screenshot" {
		return `{"path":"/data/.memoh/screenshots/fixture.png"}`, nil
	}
	if request.Tool == "browser_observe" {
		return `{"content":"persistent workspace page"}`, nil
	}
	return `{"navigated":true}`, nil
}
func TestWorkbenchBrowserUsesNativePersistentAuthority(t *testing.T) {
	s := newTestService(t)
	host := &persistentBrowserFixture{}
	s.hostTools = host
	result, err := s.browseHostWorkspace(t.Context(), "https://fixture.test/", true)
	if err != nil || result["text"] != "persistent workspace page" || result["workspace_screenshot"] != "/data/.memoh/screenshots/fixture.png" || result["persistent"] != true {
		t.Fatalf("browser result=%+v err=%v", result, err)
	}
	if len(host.calls) != 3 || host.calls[0] != "browser_action" {
		t.Fatalf("native actions=%v", host.calls)
	}
	if _, _, err := s.openBrowserTarget(t.Context()); err == nil {
		t.Fatal("server browser fell back to standalone Chrome")
	}
	for _, tool := range s.toolSpecs() {
		if tool.Function.Name == "browser_open" {
			t.Fatal("standalone browser advertised in server mode")
		}
	}
}
