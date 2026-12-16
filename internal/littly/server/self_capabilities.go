package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/acp"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

// selfCapabilityManifest is the small reusable capability contract she may
// create inside her sandbox. It is not a permission grant: the command still
// executes only inside the workspace executor's isolation boundary.
type selfCapabilityManifest struct {
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Command        string          `json:"command"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
	Parameters     json.RawMessage `json:"parameters,omitempty"`
}

func loadSelfCapabilities(workspaceRoot string) map[string]selfCapabilityManifest {
	out := map[string]selfCapabilityManifest{}
	base := filepath.Join(workspaceRoot, "capabilities")
	entries, err := os.ReadDir(base)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(base, entry.Name(), "capability.json"))
		if err != nil {
			continue
		}
		var manifest selfCapabilityManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			continue
		}
		manifest.Name = strings.TrimSpace(manifest.Name)
		manifest.Description = singleLine(manifest.Description, 160)
		manifest.Command = strings.TrimSpace(manifest.Command)
		if !strings.HasPrefix(manifest.Name, "self.") || manifest.Description == "" || manifest.Command == "" || !strings.Contains(manifest.Command, "{input}") {
			continue
		}
		if len(manifest.Parameters) == 0 || string(manifest.Parameters) == "null" {
			manifest.Parameters = json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","description":"给这个能力的输入"}},"additionalProperties":true}`)
		}
		if manifest.TimeoutSeconds <= 0 || manifest.TimeoutSeconds > 30 {
			manifest.TimeoutSeconds = 30
		}
		validPath := true
		for _, arg := range strings.Fields(manifest.Command) {
			cleaned := strings.ReplaceAll(arg, "{input}", "capability-inputs/input.json")
			if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
				validPath = false
				break
			}
		}
		if validPath {
			out[manifest.Name] = manifest
		}
	}
	return out
}

func refreshSelfCapabilities(registry *tools.Registry, workspaceRoot string) {
	if registry == nil {
		return
	}
	for _, manifest := range loadSelfCapabilities(workspaceRoot) {
		if _, exists := registry.Spec(manifest.Name); exists {
			continue
		}
		timeout := time.Duration(manifest.TimeoutSeconds) * time.Second
		// Self-built abilities are high-risk execution metadata, but risk is not
		// an owner-permission gate: isolation, timeout, audit and rate limits are
		// the environmental boundary.
		_ = registry.Register(tools.Spec{
			Name: manifest.Name, Description: manifest.Description, Parameters: manifest.Parameters,
			Risk: tools.RiskHigh, SideEffect: tools.SideEffectWrite, Timeout: timeout, RateLimitPerMin: 6,
		})
	}
}

func runSelfCapability(ctx context.Context, executor *acp.WorkspaceExecutor, workspaceRoot string, call tools.Call) (tools.Result, error) {
	manifest, found := loadSelfCapabilities(workspaceRoot)[call.Name]
	if !found || executor == nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorUnknown, ErrorMessage: "unknown self-built capability"}, nil
	}
	if len(call.Arguments) == 0 {
		call.Arguments = json.RawMessage(`{}`)
	}
	sum := sha256.Sum256(append([]byte(call.ID+"\x00"), call.Arguments...))
	inputRel := filepath.ToSlash(filepath.Join("capability-inputs", hex.EncodeToString(sum[:8])+".json"))
	inputPath, err := acp.ResolveWorkspacePath(workspaceRoot, inputRel)
	if err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	if err := os.MkdirAll(filepath.Dir(inputPath), 0o755); err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	if err := os.WriteFile(inputPath, call.Arguments, 0o600); err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	command := strings.ReplaceAll(manifest.Command, "{input}", inputRel)
	step, err := executor.ExecuteStep(ctx, store.WorkContract{ID: "selfcap_" + call.Name}, acp.Action{Kind: "run_command", Parameters: map[string]string{"command": command}})
	content := strings.TrimSpace(step.Evidence)
	if err != nil {
		if content == "" {
			content = err.Error()
		}
		return tools.Result{OK: false, Content: content, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error(), Untrusted: true}, nil
	}
	return tools.Result{OK: true, Content: content, Data: map[string]any{"capability": call.Name}, Untrusted: true}, nil
}

func singleLine(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if maxRunes > 0 && len([]rune(text)) > maxRunes {
		return string([]rune(text)[:maxRunes])
	}
	return text
}
