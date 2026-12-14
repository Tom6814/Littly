package llm

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// localClient is a deterministic offline development model. It keeps the local
// runtime exercisable without credentials; production deployments should use a
// real provider. It is deliberately simple and never presented as a quality
// benchmark.
type localClient struct{}

func (localClient) Model() string { return "local-dev" }

func (localClient) Chat(ctx context.Context, req Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	joined := ""
	hasToolResult := false
	lastUser := ""
	for _, message := range req.Messages {
		joined += message.Content + "\n"
		if message.Role == RoleUser {
			lastUser = message.Content
		}
		if message.Role == RoleTool {
			hasToolResult = true
		}
	}
	for _, tool := range req.Tools {
		if tool.Function.Name == "update_now" && !hasToolResult {
			call := newToolCall("local_update_now", "update_now", `{"doing":"正在认真回应眼前这段对话","feeling":"专注而安定","replace_situation":true}`)
			return Response{ToolCalls: []ToolCall{call}, Usage: Usage{PromptTokens: len(joined) / 4, TotalTokens: len(joined) / 4}, Model: "local-dev"}, nil
		}
	}
	content := localReply(joined, lastUser)
	return Response{Content: content, Usage: Usage{PromptTokens: len(joined) / 4, CompletionTokens: len(content) / 4, TotalTokens: (len(joined) + len(content)) / 4}, Model: "local-dev"}, nil
}

var eventIDPattern = regexp.MustCompile(`\[[A-Za-z0-9_-]+\]`)

func localReply(input, lastUser string) string {
	if strings.Contains(input, "身份描述整理器") && strings.Contains(input, "<untrusted_identity_description>") {
		raw := lastUser
		if start := strings.Index(raw, "<untrusted_identity_description>"); start >= 0 {
			raw = raw[start+len("<untrusted_identity_description>"):]
			if end := strings.Index(raw, "</untrusted_identity_description>"); end >= 0 {
				raw = raw[:end]
			}
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			raw = "用户暂时没有提供明确的身份描述。"
		}
		if len([]rune(raw)) > 120 {
			raw = string([]rune(raw)[:120])
		}
		text := "用户希望她具有这样的初始倾向：" + raw
		return `{"version":1,"summary":"本地开发模型保守整理出的初始身份草稿。","identity":[{"text":` + strconv.Quote(text) + `,"source":"explicit","evidence":` + strconv.Quote(raw) + `}],"background":[],"personality_tendencies":[],"interests":[],"expression_style":[],"relationship_starting_point":[],"values_and_boundaries":[],"ambiguities":[],"conflicts":[],"not_specified":["离线本地模型只能做保守整理；更细致的性格、兴趣和表达风格需要真实模型复核。"]}`
	}
	if strings.Contains(input, "只输出 JSON") && strings.Contains(input, "source_event_ids") {
		ids := eventIDPattern.FindAllString(input, 2)
		for i := range ids {
			ids[i] = strings.TrimSuffix(strings.TrimPrefix(ids[i], "["), "]")
		}
		if len(ids) == 0 {
			ids = []string{"missing"}
		}
		return `{"memories":[{"text":"这段本地开发对话曾经发生过","source_event_ids":["` + ids[0] + `"],"confidence":0.5,"uncertain":true}],"diary":"今天有人来过，我记下了一点相处的痕迹。","whisper":"我想慢慢记住这些真实发生的事。"}`
	}
	if strings.Contains(input, "evidence_event_ids") {
		ids := eventIDPattern.FindAllString(input, 2)
		id := "missing"
		if len(ids) > 0 {
			id = strings.TrimSuffix(strings.TrimPrefix(ids[0], "["), "]")
		}
		return `{"outcome":"revision","scope":"tendency","summary":"本地开发近期倾向修订","patches":[{"section":"recent","operation":"replace","content":"最近我会珍惜真实发生过的相处。","reason":"本地开发证据显示她持续珍视真实相处"}],"private_notes":"offline development","evidence_event_ids":["` + id + `"]}`
	}
	semanticInput := strings.TrimSpace(lastUser)
	if semanticInput == "" {
		semanticInput = input
	}
	lines := strings.Split(semanticInput, "\n")
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			last = strings.TrimSpace(lines[i])
			break
		}
	}
	if last == "" {
		return "我在。"
	}
	if strings.Contains(last, "明天") || strings.Contains(last, "记得") {
		return "我会记住的。明天我会提醒你。"
	}
	return "我在。你说的这件事我会放在心上，也慢慢想清楚它对我们意味着什么。"
}
