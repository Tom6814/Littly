package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/felinics/memoh/internal/littly/acp"
	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

// RunACPPlannerStep is the deliberately narrow automatic ACP path: one model
// may draft the contracted artifact, but the only execution authority remains
// the bounded workspace executor. This is harness delegation, not her inner
// voice managing machinery.
func (r *Runtime) RunACPPlannerStep(ctx context.Context, model brain.ChatModel, taskID string) (store.WorkContract, acp.StepResult, error) {
	contract, found, err := r.Events.WorkContract(ctx, taskID)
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
			{Role: brain.RoleSystem, Content: "你在为一个受限工作区任务起草约定产物。只输出 JSON：{\"artifact_content\":\"文件内容\",\"evidence\":\"你做了什么\"}。不要假装执行过命令；内容要直接可用。"},
			{Role: brain.RoleUser, Content: fmt.Sprintf("目标：%s\n输入：%s\n约束：%s\n完成条件：%s\n请给出应写入 %s 的内容。", contract.Goal, strings.Join(contract.Inputs, "\n"), strings.Join(contract.Constraints, "\n"), strings.Join(contract.DoneWhen, "\n"), contract.OutputArtifact)},
		},
		Metadata: map[string]string{"phase": "acp_step", "correlation_id": corrID},
	})
	if err != nil {
		return contract, acp.StepResult{}, err
	}
	artifact, evidence := acpArtifactDraft(response.Message.Content)
	if strings.TrimSpace(artifact) == "" {
		return contract, acp.StepResult{}, fmt.Errorf("acp planner produced empty artifact")
	}
	action := acp.Action{Kind: "write_file", Target: contract.OutputArtifact, Parameters: map[string]string{
		"content": artifact, "done": "true", "planner_tokens": strconv.FormatInt(response.Usage.TotalTokens, 10),
	}}
	if evidence != "" {
		action.Parameters["evidence"] = evidence
	}
	return r.ACP.Step(ctx, taskID, action)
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
