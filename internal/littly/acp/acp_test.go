package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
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

func TestNetworkTaskCannotStepBeforeApproval(t *testing.T) {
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
	if _, _, err := coordinator.Step(context.Background(), contract.ID, Action{Kind: "read", Target: "docs"}); err == nil {
		t.Fatal("network task stepped before approval")
	}
	if executor.calls != 0 {
		t.Fatal("executor ran before approval")
	}
	if _, err := coordinator.Approve(context.Background(), contract.ID); err != nil {
		t.Fatal(err)
	}
	updated, result, err := coordinator.Step(context.Background(), contract.ID, Action{Kind: "read", Target: "docs"})
	if err != nil || updated.Status != store.WorkSucceeded || !result.Done {
		t.Fatalf("approved step wrong: %+v %+v err=%v", updated, result, err)
	}
	receipts, err := events.WorkReceipts(context.Background(), contract.ID)
	if err != nil || len(receipts) != 1 {
		t.Fatalf("receipt missing: %+v err=%v", receipts, err)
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

func TestWorkspaceExecutorConfinesPathsAndCommands(t *testing.T) {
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
	if _, err := executor.ExecuteStep(context.Background(), store.WorkContract{}, Action{Kind: "run_command", Parameters: map[string]string{"command": "rm -rf ."}}); err == nil {
		t.Fatal("non-allowlisted command accepted")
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
