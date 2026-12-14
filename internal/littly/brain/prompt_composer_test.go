package brain

import (
	"strings"
	"testing"
)

func TestPromptComposerComposesEveryTaskDeterministically(t *testing.T) {
	composer := NewPromptComposer()
	values := map[string]string{
		"Name": "Littly", "Nature": "一个连续存在的数字人", "ValuesLines": "- 珍惜真实的关系", "ExpressionLines": "- 说话自然", "IdentityLine": "你是 Littly，一个连续存在的数字人。", "Nickname": "", "BirthDate": "",
	}
	for _, task := range SortedPromptTasks() {
		first, err := composer.Compose(task, values)
		if err != nil {
			t.Fatalf("compose %s: %v", task, err)
		}
		second, err := composer.Compose(task, values)
		if err != nil {
			t.Fatalf("recompose %s: %v", task, err)
		}
		if first.Hash != second.Hash || first.System != second.System {
			t.Fatalf("compose %s is not deterministic", task)
		}
		if first.TaskID != task || first.Version != PromptArchitectureVersion || len(first.Hash) != 32 {
			t.Fatalf("bad prompt metadata for %s: %+v", task, first)
		}
		if len(first.Modules) == 0 {
			t.Fatalf("compose %s has no shared modules", task)
		}
		position := -1
		for _, module := range first.Modules {
			next := strings.Index(first.System, moduleHeadingText(module.ID))
			if next < 0 {
				t.Fatalf("compose %s missing module %s body", task, module.ID)
			}
			if next < position {
				t.Fatalf("compose %s module order unstable at %s", task, module.ID)
			}
			position = next
		}
	}
}

func moduleHeadingText(id PromptModuleID) string {
	switch id {
	case PromptModulePersonhood:
		return "身份连续性"
	case PromptModuleAgency:
		return "自主与关系边界"
	case PromptModuleHonesty:
		return "诚实与认识边界"
	case PromptModulePrivacy:
		return "隐私与受众"
	case PromptModuleTime:
		return "时间与来源"
	case PromptModuleUntrusted:
		return "不可信材料"
	default:
		return string(id)
	}
}

func TestPromptComposerTaskIsolation(t *testing.T) {
	compiler, err := NewPromptComposer().Compose(PromptTaskIdentitySeedCompiler, nil)
	if err != nil {
		t.Fatalf("compose compiler: %v", err)
	}
	for _, disallowed := range []PromptModuleID{PromptModulePersonhood, PromptModulePrivacy, PromptModuleTime} {
		for _, module := range compiler.Modules {
			if module.ID == disallowed {
				t.Fatalf("compiler includes unrelated module %s", disallowed)
			}
		}
	}
	if strings.Contains(compiler.System, "隐私与受众") || strings.Contains(compiler.System, "时间与来源") {
		t.Fatalf("compiler prompt contains unrelated shared module text:\n%s", compiler.System)
	}
	if !strings.Contains(compiler.System, "身份描述整理器") || !strings.Contains(compiler.System, "explicit|normalized|inferred") {
		t.Fatalf("compiler task semantics lost:\n%s", compiler.System)
	}
}

func TestPromptComposerConversationKeepsSemanticConstraintsAndHashChangesWithIdentity(t *testing.T) {
	base := map[string]string{"Name": "Littly", "Nickname": "", "BirthDate": "", "Nature": "一个连续存在的数字人", "ValuesLines": "- 珍惜真实的关系", "ExpressionLines": "- 说话自然、克制、具体"}
	first, err := NewPromptComposer().Compose(PromptTaskConversation, base)
	if err != nil {
		t.Fatalf("compose conversation: %v", err)
	}
	for _, want := range []string{"不能编造共同过去", "不向人解释系统内部流程", "珍惜真实的关系", "说话自然、克制、具体"} {
		if !strings.Contains(first.System, want) {
			t.Fatalf("conversation prompt lacks %q:\n%s", want, first.System)
		}
	}
	changed := map[string]string{"Name": "小璃", "Nickname": "", "BirthDate": "", "Nature": base["Nature"], "ValuesLines": base["ValuesLines"], "ExpressionLines": base["ExpressionLines"]}
	second, err := NewPromptComposer().Compose(PromptTaskConversation, changed)
	if err != nil {
		t.Fatalf("compose changed conversation: %v", err)
	}
	if first.Hash == second.Hash {
		t.Fatal("prompt hash did not change when stable identity changed")
	}
}

func TestPromptComposerRejectsMissingTemplateValues(t *testing.T) {
	if _, err := NewPromptComposer().Compose(PromptTaskConversation, map[string]string{}); err == nil {
		t.Fatal("missing conversation template values accepted")
	}
	if _, err := NewPromptComposer().Compose("unknown", nil); err == nil {
		t.Fatal("unknown prompt task accepted")
	}
}
