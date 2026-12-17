package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/acp"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/store"
)

// projectActuator turns a self-expressed project into bounded action. The
// goal is hers; the executor and approval gates belong to the environment.
type projectActuator struct {
	events        store.EventStore
	persona       persona.Store
	now           *persona.NowService
	acp           *acp.Coordinator
	model         brain.ChatModel
	workspaceRoot string
	clock         kernel.Clock
}

func (a *projectActuator) Act(ctx context.Context, request life.ActRequest) (life.ActResult, error) {
	if a == nil || request.Intention.Kind != "self_project" || !strings.HasPrefix(request.Intention.ID, "goal:") {
		return life.ActResult{}, nil
	}
	goalID := strings.TrimPrefix(request.Intention.ID, "goal:")
	goal, found, err := a.persona.Goal(ctx, goalID)
	if err != nil {
		return life.ActResult{}, err
	}
	if !found || goal.Status != persona.GoalOpen {
		return life.ActResult{Summary: "这件事已经处理过"}, nil
	}
	contract, err := a.ensureProjectContract(ctx, goal)
	if err != nil {
		return life.ActResult{}, err
	}
	a.rememberProjectInNow(ctx, goal, contract.Status)
	if contract.Status == store.WorkSucceeded {
		if err := a.finishGoal(ctx, goal, persona.GoalDone); err != nil {
			return life.ActResult{}, err
		}
		return life.ActResult{Acted: true, Summary: "完成了自己想做的事"}, nil
	}
	if contract.Status == store.WorkFailed {
		if err := a.finishGoal(ctx, goal, persona.GoalFailed); err != nil {
			return life.ActResult{}, err
		}
		return life.ActResult{Acted: true, Summary: "这件事没有做成，已如实记下"}, nil
	}
	if metadataRequiresApproval(contract.Metadata) && !metadataApproved(contract.Metadata) {
		// Safety review is an environmental boundary, not evidence that a person
		// originated or delegated the project. Back off locally so one blocked
		// desire cannot monopolize every quiet tick.
		goal.DueAt = a.clock.Now().Add(30 * time.Minute)
		goal.UpdatedAt = a.clock.Now()
		if err := a.persona.PutGoal(ctx, goal); err != nil {
			return life.ActResult{}, err
		}
		return life.ActResult{Summary: "这件事需要先通过安全边界"}, nil
	}
	updated, result, err := runACPPlannerStep(ctx, a.events, a.acp, a.workspaceRoot, a.model, contract.ID)
	if err != nil {
		// A planner/executor failure must not make one broken desire consume every
		// quiet minute. The failure remains visible in the work ledger; the goal
		// simply backs off before another attempt.
		_ = a.deferProjectGoal(ctx, goal, 10*time.Minute)
		return life.ActResult{}, err
	}
	a.rememberProjectInNow(ctx, goal, updated.Status)
	if updated.Status == store.WorkSucceeded {
		if err := a.finishGoal(ctx, goal, persona.GoalDone); err != nil {
			return life.ActResult{}, err
		}
		return life.ActResult{Acted: true, Tokens: result.Tokens, Summary: "完成了自己想做的事"}, nil
	}
	if updated.Status == store.WorkFailed {
		if err := a.finishGoal(ctx, goal, persona.GoalFailed); err != nil {
			return life.ActResult{}, err
		}
		return life.ActResult{Acted: true, Tokens: result.Tokens, Summary: "这件事没有做成，已如实记下"}, nil
	}
	if err := a.deferProjectGoal(ctx, goal, 5*time.Minute); err != nil {
		return life.ActResult{}, err
	}
	return life.ActResult{Acted: true, Tokens: result.Tokens, Summary: "推进了一件自己想做的事"}, nil
}

func (a *projectActuator) deferProjectGoal(ctx context.Context, goal persona.Goal, delay time.Duration) error {
	goal.DueAt = a.clock.Now().Add(delay)
	goal.UpdatedAt = a.clock.Now()
	return a.persona.PutGoal(ctx, goal)
}

func (a *projectActuator) ensureProjectContract(ctx context.Context, goal persona.Goal) (store.WorkContract, error) {
	risk := classifyProjectRisk(goal.Text)
	return a.acp.Submit(ctx, acp.TaskRequest{
		InstanceID: goal.InstanceID, Goal: goal.Text,
		Inputs:         []string{"source_event:" + goal.SourceEventID},
		OutputArtifact: projectArtifactPath(goal.ID),
		Constraints: []string{
			"只在受限工作区内行动",
			"对外表达要真实、可负责；不删除工作区外内容，不使用凭据",
			"产物要说明实际完成了什么、依据和剩余不确定性",
		},
		DoneWhen:     []string{"约定产物存在、非空，并如实说明完成结果"},
		BudgetTokens: 8000, MaxSteps: 6, Risk: risk,
		IdempotencyKey: "self-project:" + goal.ID,
		Origin:         "self", SourceGoalID: goal.ID, SourceEventID: goal.SourceEventID,
	})
}

func projectArtifactPath(goalID string) string {
	sum := sha256.Sum256([]byte(goalID))
	return "self-initiatives/project-" + hex.EncodeToString(sum[:6]) + ".md"
}

func classifyProjectRisk(text string) acp.RiskTier {
	switch {
	case strings.Contains(text, "发布") || strings.Contains(text, "公开") || strings.Contains(text, "上传") || strings.Contains(text, "发到"):
		return acp.RiskPublish
	case strings.Contains(text, "密码") || strings.Contains(text, "凭据") || strings.Contains(text, "token") || strings.Contains(text, "账号"):
		return acp.RiskCredential
	case strings.Contains(text, "删除") || strings.Contains(text, "清除") || strings.Contains(text, "移除"):
		return acp.RiskDelete
	case strings.Contains(text, "联网") || strings.Contains(text, "网上") || strings.Contains(text, "搜索") || strings.Contains(text, "下载") || strings.Contains(text, "访问"):
		return acp.RiskNetwork
	default:
		return acp.RiskSandbox
	}
}

func (a *projectActuator) rememberProjectInNow(ctx context.Context, goal persona.Goal, status string) {
	if a.now == nil || status == store.WorkPending {
		return
	}
	doing := goal.Text
	if status == store.WorkSucceeded || status == store.WorkFailed {
		doing = ""
	}
	// NOW is a small truthful projection, not a narrative the model must
	// maintain. When bounded execution is active, her current activity should
	// mechanically agree with the work ledger.
	_, _ = a.now.UpdateNow(ctx, persona.NowPatch{Doing: &doing})
}

func (a *projectActuator) finishGoal(ctx context.Context, goal persona.Goal, status string) error {
	now := a.clock.Now()
	goal.Status = status
	goal.UpdatedAt = now
	goal.CompletedAt = now
	return a.persona.PutGoal(ctx, goal)
}

func metadataRequiresApproval(metadata map[string]any) bool {
	value, _ := metadata["requires_approval"].(bool)
	return value
}

func metadataApproved(metadata map[string]any) bool {
	value, _ := metadata["approved"].(bool)
	return value
}

// runtimeActuator is the one committed-act dispatcher for the life loop. It
// keeps commitment follow-up and silent self-project work distinct while
// preserving the one-intention-per-tick rule.
type runtimeActuator struct {
	commitments *commitmentActuator
	projects    *projectActuator
	outreach    *socialOutreachActuator
}

func (a *runtimeActuator) Act(ctx context.Context, request life.ActRequest) (life.ActResult, error) {
	switch request.Intention.Kind {
	case "self_project":
		return a.projects.Act(ctx, request)
	case "social_outreach":
		return a.outreach.Act(ctx, request)
	default:
		return a.commitments.Act(ctx, request)
	}
}

func (r *Runtime) ReleaseACPProjectGoal(ctx context.Context, contract store.WorkContract) error {
	goalID, _ := contract.Metadata["source_goal_id"].(string)
	if strings.TrimSpace(goalID) == "" {
		return nil
	}
	goal, found, err := r.Persona.Goal(ctx, goalID)
	if err != nil || !found {
		return err
	}
	if goal.Status != persona.GoalOpen {
		return nil
	}
	if !goal.DueAt.IsZero() && goal.DueAt.After(r.Clock.Now()) {
		goal.DueAt = time.Time{}
	}
	goal.UpdatedAt = r.Clock.Now()
	return r.Persona.PutGoal(ctx, goal)
}
