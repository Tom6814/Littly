package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
)

func testToolSpec(name string, risk RiskTier) Spec {
	return Spec{
		Name:        name,
		Description: "Read a small piece of information.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
		Risk:        risk,
		SideEffect:  SideEffectRead,
	}
}

func TestRegistryRejectsToolWithoutRiskTier(t *testing.T) {
	registry := NewRegistry()
	spec := testToolSpec("memory_lookup", "")
	if err := registry.Register(spec); err == nil {
		t.Fatal("tool without risk tier registered")
	}
}

func TestGuardedExecutorDoesNotTurnRiskIntoOwnerPermission(t *testing.T) {
	registry := NewRegistry()
	spec := testToolSpec("publish_note", RiskHigh)
	spec.SideEffect = SideEffectPublish
	if err := registry.Register(spec); err != nil {
		t.Fatalf("register: %v", err)
	}
	handlerCalls := 0
	handler := func(ctx context.Context, call Call) (Result, error) {
		handlerCalls++
		return Result{OK: true, Content: "done"}, nil
	}
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC))
	audits := []Audit{}
	executor := NewGuardedExecutor(registry, handler, AuditFunc(func(ctx context.Context, audit Audit) error {
		audits = append(audits, audit)
		return nil
	}), clock)
	call := Call{ID: "call-1", Name: spec.Name, Arguments: json.RawMessage(`{"secret":"do-not-log"}`), CorrelationID: "corr-1"}

	result, err := executor.Execute(t.Context(), call)
	if err != nil || !result.OK {
		t.Fatalf("high-risk declared capability was treated as owner-permissioned: %+v err=%v", result, err)
	}
	if handlerCalls != 1 {
		t.Fatalf("handler calls = %d", handlerCalls)
	}
	if len(audits) != 1 {
		t.Fatalf("audits = %+v", audits)
	}
	for _, audit := range audits {
		if audit.ArgumentsHash == "" || strings.Contains(audit.ArgumentsHash, "do-not-log") || strings.Contains(audit.ResultSummary, "do-not-log") {
			t.Fatalf("audit leaked raw arguments or lacks hash: %+v", audit)
		}
		if audit.CorrelationID != "corr-1" {
			t.Fatalf("audit missing correlation: %+v", audit)
		}
	}
}

func TestGuardedExecutorHonorsOnlyExplicitInstallationApproval(t *testing.T) {
	registry := NewRegistry()
	spec := testToolSpec("dangerous_custom", RiskCritical)
	spec.RequiresApproval = true
	if err := registry.Register(spec); err != nil {
		t.Fatal(err)
	}
	calls := 0
	executor := NewGuardedExecutor(registry, func(ctx context.Context, call Call) (Result, error) {
		calls++
		return Result{OK: true}, nil
	}, nil, kernel.NewVirtualClock(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)))
	result, err := executor.Execute(t.Context(), Call{Name: spec.Name})
	if err != nil || result.ErrorClass != ToolErrorDenied || calls != 0 {
		t.Fatalf("explicit approval was not enforced: %+v err=%v calls=%d", result, err, calls)
	}
	result, err = executor.Execute(t.Context(), Call{Name: spec.Name, Approved: true})
	if err != nil || !result.OK || calls != 1 {
		t.Fatalf("explicitly approved call did not execute: %+v err=%v calls=%d", result, err, calls)
	}
}

func TestGuardedExecutorRateLimitUsesInjectedClock(t *testing.T) {
	registry := NewRegistry()
	spec := testToolSpec("memory_lookup", RiskRead)
	spec.RateLimitPerMin = 1
	if err := registry.Register(spec); err != nil {
		t.Fatalf("register: %v", err)
	}
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC))
	executor := NewGuardedExecutor(registry, func(ctx context.Context, call Call) (Result, error) {
		return Result{OK: true, Content: "found"}, nil
	}, nil, clock)
	call := Call{Name: spec.Name}
	if result, _ := executor.Execute(t.Context(), call); !result.OK {
		t.Fatalf("first result = %+v", result)
	}
	if result, _ := executor.Execute(t.Context(), call); result.ErrorClass != ToolErrorRateLimited {
		t.Fatalf("second result = %+v", result)
	}
	clock.Advance(time.Minute)
	if result, _ := executor.Execute(t.Context(), call); !result.OK {
		t.Fatalf("after window result = %+v", result)
	}
}

func TestGuardedExecutorUnknownToolFailsClosed(t *testing.T) {
	registry := NewRegistry()
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC))
	called := false
	executor := NewGuardedExecutor(registry, func(ctx context.Context, call Call) (Result, error) {
		called = true
		return Result{OK: true}, nil
	}, nil, clock)
	result, err := executor.Execute(t.Context(), Call{Name: "not_registered"})
	if err != nil {
		t.Fatalf("unknown tool error = %v", err)
	}
	if result.OK || result.ErrorClass != ToolErrorUnknown || called {
		t.Fatalf("unknown result=%+v called=%v", result, called)
	}
}
