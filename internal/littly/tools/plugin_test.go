package tools

import (
	"encoding/json"
	"testing"
)

func validPluginSpec() Spec {
	return Spec{
		Name: "plugin.read", Description: "读取外部资料。", Parameters: json.RawMessage(`{"type":"object"}`),
		Risk: RiskRead, SideEffect: SideEffectNetwork,
	}
}

func TestValidatePluginManifestRejectsUndeclaredSideEffect(t *testing.T) {
	manifest := PluginManifest{Name: "reader", Version: "0.1.0", Description: "阅读插件", Tools: []Spec{validPluginSpec()}}
	if err := ValidatePluginManifest(manifest); err == nil {
		t.Fatal("expected undeclared network permission rejection")
	}
	manifest.Permissions = []SideEffectClass{SideEffectNetwork}
	if err := ValidatePluginManifest(manifest); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
}

func TestRegistryCatalogAndLazySchemaMaterialization(t *testing.T) {
	registry := NewRegistry()
	for _, spec := range []Spec{validPluginSpec(), {
		Name: "plugin.write", Description: "写入外部资料。", Parameters: json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}}}`),
		Risk: RiskHigh, SideEffect: SideEffectWrite,
	}} {
		if err := registry.Register(spec); err != nil {
			t.Fatal(err)
		}
	}
	catalog := registry.Catalog()
	if len(catalog) != 2 || catalog[0].SchemaBytes == 0 {
		t.Fatalf("catalog wrong: %+v", catalog)
	}
	selected := registry.SpecsForNames([]string{"plugin.write"})
	if len(selected) != 1 || len(selected[0].Parameters) == 0 {
		t.Fatalf("lazy schema materialization wrong: %+v", selected)
	}
}
