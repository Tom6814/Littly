package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
)

type fakeExecutor struct {
	result StepResult
	err    error
	calls  int
}

func (f *fakeExecutor) ExecuteStep(context.Context, store.WorkContract, Action) (StepResult, error) {
	f.calls++
	return f.result, f.err
}

func openStore(t *testing.T) store.EventStore {
	t.Helper()
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = events.Close() })
	return events
}

func validRequest() TaskRequest {
	return TaskRequest{
		InstanceID: "littly", Goal: "修好一个测试", OutputArtifact: "patch", DoneWhen: []string{"测试通过"},
		BudgetTokens: 1000, MaxSteps: 2, Risk: RiskSandbox, IdempotencyKey: "task-1",
	}
}

func TestSubmitIsIdempotentAndSandboxDoesNotNeedApproval(t *testing.T) {
	events := openStore(t)
	executor := &fakeExecutor{}
	coordinator := NewCoordinator(events, executor, kernel.NewVirtualClock(time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)))
	first, err := coordinator.Submit(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	second, err := coordinator.Submit(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || second.Status != store.WorkPending {
		t.Fatalf("idempotent submit wrong: %+v %+v", first, second)
	}
	if metadataBool(second.Metadata, "requires_approval") {
		t.Fatalf("sandbox task must not require approval: %+v", second.Metadata)
	}
}

func TestNetworkPublishingAndCredentialWorkAreAutonomousInsideEnvironmentalBounds(t *testing.T) {
	events := openStore(t)
	executor := &fakeExecutor{result: StepResult{Done: true, ArtifactRef: "patch", Tokens: 10}}
	coordinator := NewCoordinator(events, executor, kernel.NewVirtualClock(time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)))
	request := validRequest()
	request.Risk = RiskNetwork
	request.IdempotencyKey = "network-task"
	contract, err := coordinator.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if metadataBool(contract.Metadata, "requires_approval") {
		t.Fatal("read-only network curiosity must not require human permission")
	}
	updated, result, err := coordinator.Step(context.Background(), contract.ID, Action{Kind: "read", Target: "docs"})
	if err != nil || updated.Status != store.WorkSucceeded || !result.Done || executor.calls != 1 {
		t.Fatalf("autonomous network step wrong: %+v %+v err=%v calls=%d", updated, result, err, executor.calls)
	}

	executor.calls = 0
	request.Risk = RiskPublish
	request.IdempotencyKey = "publish-task"
	publish, err := coordinator.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if metadataBool(publish.Metadata, "requires_approval") {
		t.Fatal("outward expression must not become owner-permission semantics")
	}
	if _, _, err := coordinator.Step(context.Background(), publish.ID, Action{Kind: "read", Target: "docs"}); err != nil || executor.calls != 1 {
		t.Fatalf("autonomous publish project did not step: err=%v calls=%d", err, executor.calls)
	}

	executor.calls = 0
	request.Risk = RiskCredential
	request.IdempotencyKey = "credential-task"
	credential, err := coordinator.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if metadataBool(credential.Metadata, "requires_approval") {
		t.Fatal("credential risk became owner-permission semantics")
	}
	if _, _, err := coordinator.Step(context.Background(), credential.ID, Action{Kind: "read", Target: "docs"}); err != nil || executor.calls != 1 {
		t.Fatalf("credential-labeled bounded work did not step autonomously: err=%v calls=%d", err, executor.calls)
	}

}

func TestMissingArtifactAndBudgetFailClosed(t *testing.T) {
	events := openStore(t)
	executor := &fakeExecutor{result: StepResult{Done: true, Tokens: 10}}
	coordinator := NewCoordinator(events, executor, kernel.NewVirtualClock(time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)))
	contract, err := coordinator.Submit(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := coordinator.Step(context.Background(), contract.ID, Action{Kind: "write", Target: "patch"}); err == nil {
		t.Fatal("missing artifact accepted")
	}
	stored, _, _ := events.WorkContract(context.Background(), contract.ID)
	if stored.Status != store.WorkFailed {
		t.Fatalf("missing artifact not terminal failed: %+v", stored)
	}
}

func TestExecutorFailureLeavesReceipt(t *testing.T) {
	events := openStore(t)
	executor := &fakeExecutor{err: errors.New("boom")}
	coordinator := NewCoordinator(events, executor, kernel.NewVirtualClock(time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)))
	contract, err := coordinator.Submit(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = coordinator.Step(context.Background(), contract.ID, Action{Kind: "run", Target: "tests"})
	receipts, err := events.WorkReceipts(context.Background(), contract.ID)
	if err != nil || len(receipts) != 1 || receipts[0].Outcome != store.WorkFailed {
		t.Fatalf("failure receipt wrong: %+v err=%v", receipts, err)
	}
}

func requireNamespaceSandbox(t *testing.T) {
	t.Helper()
	if err := ProbeNamespaceSandbox(context.Background()); err != nil {
		t.Skipf("namespace sandbox unsupported in this environment: %v", err)
	}
}

func TestWorkspaceExecutorConfinesPathsAndCommands(t *testing.T) {
	requireNamespaceSandbox(t)
	executor, err := NewWorkspaceExecutor(filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(executor.Root, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "read_file", Target: "note.txt"})
	if err != nil || result.Evidence != "hello" {
		t.Fatalf("read file wrong: %+v err=%v", result, err)
	}
	if _, err := executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "read_file", Target: "../outside"}); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "run_command", Parameters: map[string]string{"command": "go test /tmp"}}); err == nil {
		t.Fatal("absolute command target accepted")
	}
	result, err = executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "run_command", Parameters: map[string]string{"command": "printf freedom-ok"}})
	if err != nil || !strings.Contains(result.Evidence, "freedom-ok") {
		t.Fatalf("ordinary local command was unnecessarily restricted: %+v err=%v", result, err)
	}
}

func TestWorkspaceExecutorRefusesFalseDoneAndScratchesProcessEnvironment(t *testing.T) {
	executor, err := NewWorkspaceExecutor(filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	contract := store.WorkContract{OutputArtifact: "report.md"}
	if _, err := executor.ExecuteStep(context.Background(), contract, Action{Kind: "write_file", Target: "draft.md", Parameters: map[string]string{"content": "draft", "done": "true"}}); err == nil {
		t.Fatal("false done accepted before artifact existed")
	}
	if _, err := os.Stat(filepath.Join(executor.Root, "draft.md")); !os.IsNotExist(err) {
		t.Fatalf("false done side effect escaped before validation: %v", err)
	}
	if _, err := executor.ExecuteStep(context.Background(), contract, Action{Kind: "write_file", Target: "report.md", Parameters: map[string]string{"content": "done", "done": "true"}}); err != nil {
		t.Fatalf("honest final artifact rejected: %v", err)
	}
}

func TestWorkspaceExecutorRunsGoTestInsideNamespacedWorkspace(t *testing.T) {
	requireNamespaceSandbox(t)
	t.Setenv("LITTLY_ACP_TEST_SECRET", "must-not-leak")
	if testing.Short() {
		t.Skip("namespace sandbox test")
	}
	executor, err := NewWorkspaceExecutor(filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(executor.Root, "go.mod"), []byte("module workspace.local/acptest\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testSource := `package acptest

import (
	"net"
	"os"
	"testing"
	"time"
)

func TestTruth(t *testing.T) {
	if 1+1 != 2 { t.Fatal("math broke") }
	if os.Getenv("LITTLY_ACP_TEST_SECRET") != "" { t.Fatal("host secret leaked into sandbox") }
	conn, err := net.DialTimeout("tcp", "1.1.1.1:80", 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("network escaped the sandbox")
	}
}
`
	if err := os.WriteFile(filepath.Join(executor.Root, "truth_test.go"), []byte(testSource), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "run_command", Parameters: map[string]string{"command": "go test"}})
	if err != nil {
		t.Fatalf("sandboxed go test failed: %v evidence=%q", err, result.Evidence)
	}
	if result.ArtifactRef != "command:go test" {
		t.Fatalf("command receipt wrong: %+v", result)
	}
}

type fakeURLFetcher struct {
	body        []byte
	contentType string
	err         error
	calls       int
}

func (f *fakeURLFetcher) FetchURL(context.Context, string) ([]byte, string, error) {
	f.calls++
	return f.body, f.contentType, f.err
}

func TestWorkspaceExecutorCanReadURLThroughNarrowFetcher(t *testing.T) {
	executor, err := NewWorkspaceExecutor(filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	fetcher := &fakeURLFetcher{body: []byte("public material"), contentType: "text/plain"}
	executor.fetcher = fetcher
	result, err := executor.ExecuteStep(context.Background(), store.WorkContract{ID: "work_fetch"}, Action{Kind: "fetch_url", Target: "https://example.org/page"})
	if err != nil {
		t.Fatal(err)
	}
	if fetcher.calls != 1 || !strings.Contains(result.Evidence, "public material") || !strings.HasPrefix(result.ArtifactRef, "url-sha256:") {
		t.Fatalf("url step wrong: %+v calls=%d err=%v", result, fetcher.calls, err)
	}
}

func TestWorkspaceExecutorAllowsLocalSelfBuiltPythonInsideSandbox(t *testing.T) {
	requireNamespaceSandbox(t)
	executor, err := NewWorkspaceExecutor(filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(executor.Root, "tool.py"), []byte("print('self-built tool works')"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := executor.ExecuteStep(context.Background(), store.WorkContract{ID: "work_python"}, Action{Kind: "run_command", Parameters: map[string]string{"command": "python3 tool.py"}})
	if err != nil || !strings.Contains(result.Evidence, "self-built tool works") {
		t.Fatalf("self-built python execution wrong: %+v err=%v", result, err)
	}
}
