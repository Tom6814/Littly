package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/tools"
)

func TestLazyToolSelectorKeepsPluginSchemasOutOfOrdinaryTurns(t *testing.T) {
	registry := tools.NewRegistry()
	core := tools.Spec{Name: "update_now", Description: "更新此刻状态", Parameters: json.RawMessage(`{"type":"object"}`), Risk: tools.RiskLow, SideEffect: tools.SideEffectWrite}
	plugin := tools.Spec{Name: "reader.search", Description: "搜索并读取外部资料", Parameters: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`), Risk: tools.RiskRead, SideEffect: tools.SideEffectNetwork}
	if err := registry.Register(core); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(plugin); err != nil {
		t.Fatal(err)
	}
	selector := lazyToolSelector{registry: registry, core: []string{"update_now"}, max: 4}
	selected := selector.SelectTools(context.Background(), brain.IncomingMessage{Content: "今天过得怎么样"})
	if len(selected) != 1 || selected[0].Name != "update_now" {
		t.Fatalf("ordinary turn paid plugin schema cost: %+v", selected)
	}
	selected = selector.SelectTools(context.Background(), brain.IncomingMessage{Content: "帮我搜索一下资料"})
	found := false
	for _, spec := range selected {
		if spec.Name == "reader.search" {
			found = true
		}
	}
	if !found {
		t.Fatalf("relevant read/search capability was not materialized: %+v", selected)
	}
}

func TestWebReadIsAFirstClassReadOnlyCapability(t *testing.T) {
	spec := webReadToolSpec()
	if err := tools.ValidateSpec(spec); err != nil {
		t.Fatal(err)
	}
	if spec.RequiresApproval || spec.Risk != tools.RiskRead || spec.SideEffect != tools.SideEffectNetwork {
		t.Fatalf("web.read should be autonomous read-only curiosity: %+v", spec)
	}
}
