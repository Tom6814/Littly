package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/felinics/memoh/internal/littly/acp"
	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

// RunACPPlannerStep advances a bounded work contract by exactly one planner
// chosen workspace action. The planner may decide what the next artifact-
// producing action should be; only the workspace executor may execute it.
func (r *Runtime) RunACPPlannerStep(ctx context.Context, model brain.ChatModel, taskID string) (store.WorkContract, acp.StepResult, error) {
	return runACPPlannerStep(ctx, r.Events, r.ACP, r.WorkspaceRoot, model, taskID)
}

func runACPPlannerStep(ctx context.Context, events store.EventStore, coordinator *acp.Coordinator, workspaceRoot string, model brain.ChatModel, taskID string) (store.WorkContract, acp.StepResult, error) {
	contract, found, err := events.WorkContract(ctx, taskID)
	if err != nil {
		return store.WorkContract{}, acp.StepResult{}, err
	}
	if !found {
		return store.WorkContract{}, acp.StepResult{}, fmt.Errorf("acp task %q not found", taskID)
	}
	if contract.Status == store.WorkSucceeded || contract.Status == store.WorkFailed {
		return contract, acp.StepResult{}, nil
	}
	if contract.OutputArtifact == "" {
		return contract, acp.StepResult{}, fmt.Errorf("acp task %q has no output artifact", taskID)
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	response, err := model.Chat(ctx, brain.ChatRequest{
		Route: "acp_workspace_step",
		Messages: []brain.Message{
			{Role: brain.RoleSystem, Content: "你在为一个受限工作区任务选择下一步。只输出一个 JSON 动作：{\"kind\":\"read_file|write_file|run_command\",\"target\":\"相对路径\",\"content\":\"write_file 的内容\",\"command\":\"run_command 的命令\",\"evidence\":\"这一步为什么有用\",\"done\":false}。不要用 shell 操作符，不要假装执行过动作；只有约定产物已经完整且非空时才能把 done 设为 true。"},
			{Role: brain.RoleUser, Content: acpPlannerPrompt(contract, workspaceSnapshot(workspaceRoot, contract.OutputArtifact))},
		},
		Metadata: map[string]string{"phase": "acp_step", "correlation_id": corrID},
	})
	if err != nil {
		return contract, acp.StepResult{}, err
	}
	action, err := plannerAction(response.Message.Content, contract, workspaceRoot)
	if err != nil {
		return contract, acp.StepResult{}, err
	}
	if action.Parameters == nil {
		action.Parameters = map[string]string{}
	}
	action.Parameters["planner_tokens"] = strconv.FormatInt(response.Usage.TotalTokens, 10)
	return coordinator.Step(ctx, taskID, action)
}

func acpPlannerPrompt(contract store.WorkContract, workspace string) string {
	return fmt.Sprintf("目标：%s\n输入：%s\n约束：%s\n完成条件：%s\n约定产物：%s\n当前工作区：\n%s",
		contract.Goal, strings.Join(contract.Inputs, "\n"), strings.Join(contract.Constraints, "\n"), strings.Join(contract.DoneWhen, "\n"), contract.OutputArtifact, workspace)
}

type plannerActionJSON struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Content  string `json:"content"`
	Command  string `json:"command"`
	Evidence string `json:"evidence"`
	Done     bool   `json:"done"`
}

func plannerAction(raw string, contract store.WorkContract, workspaceRoot string) (acp.Action, error) {
	if jsonText, ok := llm.ExtractJSON(raw); ok {
		var decoded plannerActionJSON
		if err := json.Unmarshal([]byte(jsonText), &decoded); err == nil && strings.TrimSpace(decoded.Kind) != "" {
			return validatePlannerAction(decoded, contract, workspaceRoot)
		}
	}
	// Backward-compatible fallback for a planner that only returns artifact
	// content. This keeps simple local models useful without weakening action
	// validation for planners that do choose a structured action.
	artifact, evidence := acpArtifactDraft(raw)
	if strings.TrimSpace(artifact) == "" {
		return acp.Action{}, fmt.Errorf("acp planner produced empty artifact")
	}
	action := acp.Action{Kind: "write_file", Target: contract.OutputArtifact, Parameters: map[string]string{"content": artifact, "done": "true"}}
	if evidence != "" {
		action.Parameters["evidence"] = evidence
	}
	return action, nil
}

func validatePlannerAction(decoded plannerActionJSON, contract store.WorkContract, workspaceRoot string) (acp.Action, error) {
	kind := strings.TrimSpace(decoded.Kind)
	action := acp.Action{Kind: kind, Target: strings.TrimSpace(decoded.Target), Parameters: map[string]string{}}
	if decoded.Evidence = strings.TrimSpace(decoded.Evidence); decoded.Evidence != "" {
		action.Parameters["evidence"] = decoded.Evidence
	}
	if decoded.Done {
		action.Parameters["done"] = "true"
	}
	switch kind {
	case "read_file":
		if action.Target == "" {
			return acp.Action{}, fmt.Errorf("read_file target is required")
		}
		if _, err := acp.ResolveWorkspacePath(workspaceRoot, action.Target); err != nil {
			return acp.Action{}, err
		}
	case "write_file":
		if action.Target == "" {
			return acp.Action{}, fmt.Errorf("write_file target is required")
		}
		if _, err := acp.ResolveWorkspacePath(workspaceRoot, action.Target); err != nil {
			return acp.Action{}, err
		}
		if strings.TrimSpace(decoded.Content) == "" {
			return acp.Action{}, fmt.Errorf("write_file content is required")
		}
		if len(decoded.Content) > 32*1024 {
			return acp.Action{}, fmt.Errorf("write_file content exceeds planner step limit")
		}
		action.Parameters["content"] = decoded.Content
	case "run_command":
		command := strings.TrimSpace(decoded.Command)
		if command == "" {
			return acp.Action{}, fmt.Errorf("run_command command is required")
		}
		if strings.ContainsAny(command, "\n\r;|&<>") {
			return acp.Action{}, fmt.Errorf("run_command must be one simple argv command")
		}
		action.Parameters["command"] = command
	default:
		return acp.Action{}, fmt.Errorf("acp planner action kind %q is not allowed", kind)
	}
	if decoded.Done && !plannerDoneIsHonest(action, contract, workspaceRoot) {
		return acp.Action{}, fmt.Errorf("planner marked done before the contracted artifact exists")
	}
	return action, nil
}

func plannerDoneIsHonest(action acp.Action, contract store.WorkContract, workspaceRoot string) bool {
	if action.Kind == "write_file" && filepath.ToSlash(action.Target) == filepath.ToSlash(contract.OutputArtifact) {
		return true
	}
	path, err := acp.ResolveWorkspacePath(workspaceRoot, contract.OutputArtifact)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func workspaceSnapshot(root, artifact string) string {
	if strings.TrimSpace(root) == "" {
		return "（工作区不可用）"
	}
	type entry struct {
		path string
		size int64
	}
	entries := []entry{}
	_ = filepath.WalkDir(root, func(path string, item os.DirEntry, err error) error {
		if err != nil || item.IsDir() || len(entries) >= 20 {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		info, infoErr := item.Info()
		if infoErr != nil {
			return nil
		}
		entries = append(entries, entry{path: filepath.ToSlash(rel), size: info.Size()})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	var out strings.Builder
	if len(entries) == 0 {
		out.WriteString("（空工作区）")
	} else {
		for _, item := range entries {
			fmt.Fprintf(&out, "- %s (%d bytes)\n", item.path, item.size)
		}
	}
	if artifact != "" {
		if path, err := acp.ResolveWorkspacePath(root, artifact); err == nil {
			if raw, readErr := os.ReadFile(path); readErr == nil {
				content := string(raw)
				if len(content) > 1800 {
					content = content[:1800] + "\n…"
				}
				fmt.Fprintf(&out, "\n当前约定产物开头：\n%s", content)
			}
		}
	}
	return out.String()
}

func acpArtifactDraft(raw string) (artifact, evidence string) {
	if jsonText, ok := llm.ExtractJSON(raw); ok {
		var decoded struct {
			ArtifactContent string `json:"artifact_content"`
			Evidence        string `json:"evidence"`
		}
		if err := json.Unmarshal([]byte(jsonText), &decoded); err == nil {
			return decoded.ArtifactContent, decoded.Evidence
		}
	}
	return raw, "planner returned unstructured artifact content"
}
