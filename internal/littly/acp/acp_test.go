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
