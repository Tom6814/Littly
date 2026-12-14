package brain

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"sort"
	"strings"
	"text/template"
)

// Prompt assets are embedded resources rather than mutable runtime config.
// Shared principles have one source of truth; task prompts remain small and
// task-owned. The composer is deterministic and never calls a model.
//
//go:embed promptassets/modules/*.md promptassets/tasks/*.md
var promptAssets embed.FS

type PromptModuleID string

const (
	PromptModulePersonhood PromptModuleID = "personhood"
	PromptModuleAgency     PromptModuleID = "agency"
	PromptModuleHonesty    PromptModuleID = "honesty"
	PromptModulePrivacy    PromptModuleID = "privacy"
	PromptModuleTime       PromptModuleID = "time"
	PromptModuleUntrusted  PromptModuleID = "untrusted"
)

type PromptTaskID string

const (
	PromptTaskConversation         PromptTaskID = "conversation"
	PromptTaskProactiveCommitment  PromptTaskID = "proactive_commitment"
	PromptTaskProactiveSelfSocial  PromptTaskID = "proactive_self_initiated_social"
	PromptTaskDreamMemory          PromptTaskID = "dream_memory"
	PromptTaskDreamReflection      PromptTaskID = "dream_reflection"
	PromptTaskDreamArtifact        PromptTaskID = "dream_artifact"
	PromptTaskGrowth               PromptTaskID = "growth"
	PromptTaskIdentitySeedCompiler PromptTaskID = "identity_seed_compiler"
)

const PromptArchitectureVersion = "2026-12-14.v1"

type PromptModuleInfo struct {
	ID      PromptModuleID `json:"id"`
	Version string         `json:"version"`
	Hash    string         `json:"hash"`
}

type ComposedPrompt struct {
	TaskID  PromptTaskID       `json:"task_id"`
	Version string             `json:"version"`
	Hash    string             `json:"hash"`
	Modules []PromptModuleInfo `json:"modules"`
	System  string             `json:"system"`
}

type promptTaskDefinition struct {
	TemplateFile string
	Modules      []PromptModuleID
}

var promptTaskDefinitions = map[PromptTaskID]promptTaskDefinition{
	PromptTaskConversation: {
		TemplateFile: "conversation.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleAgency, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime, PromptModuleUntrusted},
	},
	PromptTaskProactiveCommitment: {
		TemplateFile: "proactive_commitment.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleAgency, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime},
	},
	PromptTaskProactiveSelfSocial: {
		TemplateFile: "proactive_self_initiated.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleAgency, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime},
	},
	PromptTaskDreamMemory: {
		TemplateFile: "dream_memory.md",
		Modules:      []PromptModuleID{PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime, PromptModuleUntrusted},
	},
	PromptTaskDreamReflection: {
		TemplateFile: "dream_reflection.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleAgency, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime},
	},
	PromptTaskDreamArtifact: {
		TemplateFile: "dream_artifact.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime},
	},
	PromptTaskGrowth: {
		TemplateFile: "growth.md",
		Modules:      []PromptModuleID{PromptModulePersonhood, PromptModuleAgency, PromptModuleHonesty, PromptModulePrivacy, PromptModuleTime},
	},
	PromptTaskIdentitySeedCompiler: {
		TemplateFile: "identity_seed_compiler.md",
		Modules:      []PromptModuleID{PromptModuleHonesty, PromptModuleAgency, PromptModuleUntrusted},
	},
}

type PromptComposer struct{}

func NewPromptComposer() PromptComposer { return PromptComposer{} }

func (PromptComposer) Compose(task PromptTaskID, values map[string]string) (ComposedPrompt, error) {
	definition, ok := promptTaskDefinitions[task]
	if !ok {
		return ComposedPrompt{}, fmt.Errorf("unknown prompt task %q", task)
	}
	parts := make([]string, 0, len(definition.Modules)+1)
	modules := make([]PromptModuleInfo, 0, len(definition.Modules))
	for _, moduleID := range definition.Modules {
		path := "promptassets/modules/" + string(moduleID) + ".md"
		raw, err := promptAssets.ReadFile(path)
		if err != nil {
			return ComposedPrompt{}, fmt.Errorf("read prompt module %s: %w", moduleID, err)
		}
		body := strings.TrimSpace(string(raw))
		if body == "" {
			return ComposedPrompt{}, fmt.Errorf("prompt module %s is empty", moduleID)
		}
		modules = append(modules, PromptModuleInfo{ID: moduleID, Version: PromptArchitectureVersion, Hash: shortHash(body)})
		parts = append(parts, body)
	}
	path := "promptassets/tasks/" + definition.TemplateFile
	raw, err := promptAssets.ReadFile(path)
	if err != nil {
		return ComposedPrompt{}, fmt.Errorf("read prompt task %s: %w", task, err)
	}
	taskBody, err := renderPromptTemplate(task, string(raw), values)
	if err != nil {
		return ComposedPrompt{}, err
	}
	parts = append(parts, taskBody)
	system := strings.TrimSpace(strings.Join(parts, "\n\n"))
	return ComposedPrompt{
		TaskID: task, Version: PromptArchitectureVersion, Hash: shortHash(system), Modules: modules, System: system,
	}, nil
}

func renderPromptTemplate(task PromptTaskID, raw string, values map[string]string) (string, error) {
	tpl, err := template.New(string(task)).Option("missingkey=error").Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse prompt task %s: %w", task, err)
	}
	if values == nil {
		values = map[string]string{}
	}
	var out bytes.Buffer
	if err := tpl.Execute(&out, values); err != nil {
		return "", fmt.Errorf("render prompt task %s: %w", task, err)
	}
	body := strings.TrimSpace(out.String())
	if body == "" {
		return "", fmt.Errorf("prompt task %s rendered empty", task)
	}
	return body, nil
}

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:16])
}

func PromptModuleIDs(modules []PromptModuleInfo) []string {
	out := make([]string, 0, len(modules))
	for _, module := range modules {
		out = append(out, string(module.ID))
	}
	return out
}

func SortedPromptTasks() []PromptTaskID {
	out := make([]PromptTaskID, 0, len(promptTaskDefinitions))
	for task := range promptTaskDefinitions {
		out = append(out, task)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
