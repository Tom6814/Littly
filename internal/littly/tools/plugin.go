package tools

import (
	"fmt"
	"strings"
)

// PluginManifest is the install-time authority boundary for a plugin package.
// Skill text may explain how to use a capability, but it cannot invent side
// effects or permissions that the manifest did not declare.
type PluginManifest struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	Permissions []SideEffectClass `json:"permissions"`
	Tools       []Spec            `json:"tools"`
	Skills      []string          `json:"skills,omitempty"`
}

func ValidatePluginManifest(manifest PluginManifest) error {
	if !validToolName(manifest.Name) {
		return fmt.Errorf("plugin name %q is invalid", manifest.Name)
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return fmt.Errorf("plugin %q version is required", manifest.Name)
	}
	if strings.TrimSpace(manifest.Description) == "" {
		return fmt.Errorf("plugin %q description is required", manifest.Name)
	}
	permissions := map[SideEffectClass]bool{}
	for _, permission := range manifest.Permissions {
		permissions[permission] = true
	}
	seen := map[string]bool{}
	for _, spec := range manifest.Tools {
		if err := ValidateSpec(spec); err != nil {
			return fmt.Errorf("plugin %q tool: %w", manifest.Name, err)
		}
		if seen[spec.Name] {
			return fmt.Errorf("plugin %q duplicate tool %q", manifest.Name, spec.Name)
		}
		seen[spec.Name] = true
		if spec.SideEffect != SideEffectNone && spec.SideEffect != SideEffectRead && !permissions[spec.SideEffect] {
			return fmt.Errorf("plugin %q tool %q side effect %q is not declared in permissions", manifest.Name, spec.Name, spec.SideEffect)
		}
	}
	return nil
}

// RegisterPlugin installs manifest tools into a registry after validation.
// Installation is an owner/admin action; runtime model text cannot activate it.
func RegisterPlugin(registry *Registry, manifest PluginManifest) error {
	if registry == nil {
		return fmt.Errorf("nil tool registry")
	}
	if err := ValidatePluginManifest(manifest); err != nil {
		return err
	}
	for _, spec := range manifest.Tools {
		if err := registry.Register(spec); err != nil {
			return err
		}
	}
	return nil
}
