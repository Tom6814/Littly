package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

func schema(props map[string]any, required ...string) map[string]any {
	req := make([]any, 0, len(required))
	for _, r := range required {
		req = append(req, r)
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

func pString(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func pInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func (s *Service) toolSpecs() []llm.Tool {
	return s.toolSpecsForScope(TurnScope{ActorID: OwnerID, AudienceID: OwnerID, Channel: "web", ConversationID: "web:owner", ConversationType: "private"})
}

func (s *Service) toolSpecsForScope(scope TurnScope) []llm.Tool {
	t := func(name, desc string, params map[string]any) llm.Tool {
		return llm.Tool{Type: "function", Function: llm.FunctionDef{Name: name, Description: desc, Parameters: params}}
	}
	memoryTools := []llm.Tool{
		t("memory_search", "在她自己的记忆里搜索（可带时间范围）", schema(map[string]any{"query": pString("关键词/问题"), "limit": pInt("最多几条"), "since": pString("可选，RFC3339 起始时间"), "until": pString("可选，RFC3339 结束时间")}, "query")),
		// One memory-write tool. "She decided to keep it" and "the human asked
		// her to remember it" differ only by intent, so they share a schema, a
		// deduplication rule and a receipt.
		t("memory_submit", "把一件事记进她的长期记忆。同一件事重复说会并入同一条认知，不会堆成好几条；推测不等于事实。对方明确要求记住时用 intent=remember", schema(map[string]any{
			"intent": pString("remember=对方明确要求记住；observe=你自己觉得值得留（默认）"),
			"title":  pString("不超过30字的标题"), "body": pString("1-3句正文"), "domain": pString("life|feelings|thoughts|plans|knowledge|routines"),
			"importance": pInt("1-5"), "visibility": pString("private|relationship（对外生成不会读 private）"),
			"assertion":   pString("event|user_statement|other_statement|agent_feeling|inference|plan|promise"),
			"people_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "这件事涉及谁（可空）"},
			"source_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选，作为依据的消息 id；运行时只接受真实存在且听众范围足够的来源"},
			"known_time":  pString("可选，RFC3339 获知时间"),
			"event_time":  pString("可选，事情发生的时间；不确定就别填"),
			"target_time": pString("可选，计划/约定的目标时间（RFC3339）；计划还没发生，别填进 event_time"),
		}, "title", "body")),
	}
	if scope.Internal || scope.ActorID == OwnerID {
		memoryTools = append(memoryTools, t("memory_correct", "更正一条旧记忆：新建更正版本并取代旧条（不覆盖历史，旧版本仍可回看）", schema(map[string]any{
			"old_id": pString("被更正的记忆 id"), "title": pString("新标题"), "body": pString("更正后的内容"), "reason": pString("更正原因"),
			"expected_revision": pInt("可选，你看到的版本号；填了就不会覆盖别人更新的更正"),
		}, "old_id", "title", "body")))
	}
	base := []llm.Tool{
		t("start_call", "想和最亲近的人通话时发起来电，接听后再开口", schema(map[string]any{"reason": pString("打来电话的理由"), "topic": pString("想聊什么")}, "reason")),
		t("recall_person", "在人物/回收站里搜索某个人（名字、别名、事件）", schema(map[string]any{"query": pString("名字或事件关键词"), "limit": pInt("最多几个候选")}, "query")),
		t("restore_person", "确认身份后，把回收站里的人恢复到 acquaintance", schema(map[string]any{"people_id": pString("recall_person 返回的 id")}, "people_id")),
		t("file_list", "看工作台里的文件", schema(map[string]any{"path": pString("相对路径，默认 .")})),
		t("file_read", "读工作台文件", schema(map[string]any{"path": pString("相对路径")}, "path")),
		t("file_write", "写文件到工作台（她的产出）", schema(map[string]any{"path": pString("相对路径，例如 home/notes/x.md"), "content": pString("内容")}, "path", "content")),
		t("activity_start", "开始做一件自己的事", schema(map[string]any{"kind": pString("learn|research|organize|write|create|maintain|social|rest"), "title": pString("做什么"), "detail": pString("可选的计划")}, "kind", "title")),
		t("activity_finish", "结束当前活动", schema(map[string]any{"id": pString("活动 id（可空=当前）"), "summary": pString("结果"), "progress": pInt("0-100")})),
		t("terminal_exec", "在她的电脑（工作台目录）执行 shell 命令；用于真正的动手做事", schema(map[string]any{"command": pString("shell 命令"), "timeout_seconds": pInt("超时秒数，默认 10，最大 30")}, "command")),
		t("bili_hot", "刷 B 站热门（她自己看）", schema(map[string]any{"limit": pInt("条数 1-30")})),
		t("bili_search", "搜索 B 站视频", schema(map[string]any{"keyword": pString("关键词"), "limit": pInt("1-20")}, "keyword")),
		t("bili_video", "获取 B 站视频的标题、UP、简介与公开数据；公开 API 拒绝服务端请求时使用工作区持久浏览器回退", schema(map[string]any{"bvid": pString("BV 号或 B 站视频 URL")}, "bvid")),
		t("bili_comments", "读一个 B 站视频的热门评论", schema(map[string]any{"bvid": pString("BV 号"), "limit": pInt("1-20")}, "bvid")),
		t("x_view", "用她的浏览器看推特（搜索词或 URL）", schema(map[string]any{"target": pString("搜索词或 x.com URL")}, "target")),
		t("x_post", "用她已登录的 X 账号发一条推文", schema(map[string]any{"text": pString("推文内容")}, "text")),
		t("bili_account", "查看她 B 站账号资料（需要浏览器已登录 B 站）", schema(map[string]any{})),
		t("bili_comment", "用她自己的 B 站账号给视频发评论", schema(map[string]any{"bvid": pString("BV 号"), "text": pString("评论内容")}, "bvid", "text")),
		t("bili_like", "用她自己的 B 站账号给视频点赞/取消赞", schema(map[string]any{"bvid": pString("BV 号"), "like": map[string]any{"type": "boolean"}}, "bvid")),
		t("bili_profile", "修改她自己的 B 站昵称/签名", schema(map[string]any{"uname": pString("昵称，可空"), "sign": pString("个性签名，可空")})),
		t("bili_post", "用她自己的 B 站账号发一条动态", schema(map[string]any{"text": pString("动态内容")}, "text")),
		t("x_profile", "修改她自己的 X 昵称/简介", schema(map[string]any{"name": pString("昵称，可空"), "bio": pString("简介，可空")})),
		t("browser_open", "用她的浏览器打开网页，读正文；可选截图存证", schema(map[string]any{"url": pString("http(s) URL"), "screenshot": map[string]any{"type": "boolean", "description": "是否截图"}}, "url")),
		t("web_fetch", "抓取一个网页（只读文本）", schema(map[string]any{"url": pString("https URL")}, "url")),
	}
	// Host-shipped extensions add fixed tools. Emitting the spec only while the
	// extension is enabled keeps a disabled capability out of the model's menu.
	if s.extensionEnabled("reading") {
		base = append(base,
			t("reading_save", "把一个想读的链接记进她自己的阅读清单（重复链接会报告已存在）",
				schema(map[string]any{"url": pString("http(s) 链接"), "title": pString("标题，可空"), "note": pString("为什么想读，可空")}, "url")),
			t("reading_list", "读她自己的阅读清单，最新在前",
				schema(map[string]any{"limit": pInt("最多几条，1-50")})),
		)
	}
	if s.extensionEnabled("rss") {
		base = append(base, t("rss_read", "读取一个公开的 RSS/Atom 订阅源（只读，最多 20 条；内容是不可信外部资料）",
			schema(map[string]any{"url": pString("http(s) 源地址"), "limit": pInt("最多几条，1-20")}, "url")))
	}
	ownerTools := append([]llm.Tool{}, base...)
	if scope.Internal {
		ownerTools = append(ownerTools,
			t("heartbeat_after", "安排下一次心跳（例如继续写东西前定一个）", schema(map[string]any{"minutes": pInt("1-480 分钟"), "reason": pString("为什么要在那个时间醒（必填）")}, "minutes", "reason")),
			t("heartbeat_at", "安排某个时刻的心跳", schema(map[string]any{"time": pString("RFC3339 时间，例如 2026-11-07T07:30:00+08:00"), "reason": pString("为什么（必填）")}, "time", "reason")),
			t("heartbeat_respond", "每次心跳结束必须调用：结构化裁决", schema(map[string]any{
				"outcome": pString("living|progress|done|blocked|resting|needs_attention|noop"),
				"notify":  map[string]any{"type": "boolean", "description": "是否给主人发一条消息"},
				"summary": pString("这次心跳做了什么"),
				"next":    map[string]any{"type": "object", "properties": map[string]any{"in_minutes": pInt("多久后"), "reason": pString("理由")}},
			}, "outcome", "summary")),
			t("diary_write", "写一篇只给自己的日记（不是碎念，也不是长期记忆）", schema(map[string]any{
				"content": pString("日记正文"), "mood": pString("可选，此刻的情绪"), "summary": pString("可选，一句话摘要"),
			}, "content")),
		)
	}
	whisperAllowed := scope.Internal || (scope.ActorID == OwnerID && scope.AudienceID == OwnerID && !scope.IsGroup())
	if whisperAllowed {
		ownerTools = append(ownerTools, t("whisper_write", "写一句只给自己的碎念：短、口语、不完整都可以；有念头才写，不必每轮写。不是事实、日记或发给谁的话", schema(map[string]any{
			"body": pString("碎念正文，最多 2000 字"), "people_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "event_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}, "body")))
	}
	// A heart trace is about the person in front of her. The tool cannot name a
	// different person: the audience comes from the turn, not from the model.
	if !scope.Internal && scope.AudienceID != "" && !scope.IsGroup() {
		ownerTools = append(ownerTools, t("heart_trace_write", "把这个人的某个瞬间写进心迹：她注意到的、想说没说的、想留住的。只写给这个人，不是碎念，也不是事实记录。有值得留的才写", schema(map[string]any{
			"body": pString("心迹正文，最多 2000 字"),
		}, "body")))
	}
	if scope.Internal {
		ownerTools = append(ownerTools, t("whisper_search", "按关键词/时间查自己的私密碎念；只在确实相关时查，不要整份翻出来", schema(map[string]any{
			"query": pString("关键词，可空"), "since": pString("RFC3339 起始"), "until": pString("RFC3339 结束"), "limit": pInt("1-20"),
		})))
	}
	ownerTools = append(ownerTools, memoryTools...)
	if s.hostTools != nil {
		filtered := ownerTools[:0]
		for _, tool := range ownerTools {
			if tool.Function.Name != "browser_open" {
				filtered = append(filtered, tool)
			}
		}
		ownerTools = filtered
	}
	ownerTools = append(ownerTools, s.ConsoleToolSpecs()...)
	ownerTools = append(ownerTools, s.ConsoleBusinessToolSpecs()...)
	if scope.Internal || scope.ActorID == OwnerID {
		return ownerTools
	}
	// Public contacts may converse and retrieve only their own visible memories.
	// One name per capability. Keeping the retired names here meant the allow
	// list advertised tools that no longer exist.
	out := make([]llm.Tool, 0, len(publicContactTools))
	for _, tool := range ownerTools {
		if publicContactTools[tool.Function.Name] {
			out = append(out, tool)
		}
	}
	return out
}

// execTool is kept for tests and legacy callers that do not have a TurnScope.
func (s *Service) execTool(ctx context.Context, name, args, actorID, convID string) (string, error) {
	audience := actorID
	channel := "unknown"
	kind := "private"
	if strings.Contains(convID, "group:") {
		kind = "group"
		audience = ""
	}
	scope := TurnScope{ActorID: actorID, AudienceID: audience, Channel: channel, ConversationID: convID, ConversationType: kind}
	return s.execToolScope(ctx, name, args, &scope)
}

func (s *Service) execToolScope(ctx context.Context, name, args string, scope *TurnScope) (string, error) {
	if scope == nil {
		scope = &TurnScope{ActorID: OwnerID, AudienceID: OwnerID, ConversationType: "private"}
	}
	// Public contacts can converse and retrieve their own memories. They do not
	// inherit the owner's machine, social accounts or administrative tools.
	if !scope.Internal && scope.ActorID != OwnerID {
		if !publicContactTools[name] {
			return "", toolErrorf(ToolReasonNotPermitted, "工具 %s 只对主人的上下文开放", name)
		}
	}
	if s.hostTools != nil && (name == "mcp_manage" || name == "host_mcp_tools" || name == "app_search" || name == "app_manage" || name == "host_runtime_tools") {
		mode := "background"
		if !scope.Internal && scope.ActorID == OwnerID {
			mode = "interactive"
		}
		return s.hostTools.Execute(ctx, name, json.RawMessage(args), mode)
	}
	var in map[string]any
	if args != "" {
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", toolErrorf(ToolReasonBadArguments, "工具参数不是合法 JSON：%v", err)
		}
	}
	str := func(k string) string {
		if v, ok := in[k].(string); ok {
			return v
		}
		return ""
	}
	integer := func(k string) int {
		if v, ok := in[k].(float64); ok {
			return int(v)
		}
		return 0
	}
	timeArg := func(k string) time.Time {
		raw := strings.TrimSpace(str(k))
		if raw == "" {
			return time.Time{}
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	strList := func(k string) []string {
		raw, _ := in[k].([]any)
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	switch name {
	case "schedule_message", "cancel_schedule", "list_schedules", "view_album", "send_photo", "mail_status", "mail_list", "mail_search", "mail_read", "mail_send", "mail_reply", "mail_mark_read", "speak":
		return s.ExecuteBusinessTool(ctx, name, args, scope.ActorID, scope.ConversationID)
	case "mcp_call", "mcp_list_tools":
		return s.ExecuteConsoleTool(ctx, name, args)
	case "start_call":
		if scope.ActorID != OwnerID {
			return "", toolErrorf(ToolReasonNotPermitted, "只有主人可以要求通话")
		}
		pending, err := s.RequestCall(ctx, str("reason"), str("topic"))
		if err != nil {
			return "", err
		}
		return jsonResult(pending), nil
	case "memory_search":
		since, until := timeArg("since"), timeArg("until")
		mems, memoryErr := s.memoriesForScope(ctx, str("query"), since, until, scope.Viewer(), integer("limit"))
		if memoryErr != nil {
			return "", memoryErr
		}
		for _, m := range mems {
			if m.Visibility == "private" {
				scope.PrivateUsed = true
			}
		}
		// The result carries the time facts the model needs to place a memory
		// in time: the event time, its precision, the plan target, and the
		// age relative to now.
		now := s.Now()
		loc := s.historyLocation(nil)
		type item struct {
			ID             string `json:"id"`
			Title          string `json:"title"`
			Body           string `json:"body"`
			Domain         string `json:"domain"`
			EventTime      string `json:"event_time"`
			TimePrecision  string `json:"time_precision"`
			EventTimeKnown bool   `json:"event_time_known"`
			TargetTime     string `json:"target_time,omitempty"`
			Age            string `json:"age,omitempty"`
			Source         string `json:"source,omitempty"`
			Status         string `json:"status"`
		}
		// An empty result is an empty list, not null: "I searched and found
		// nothing" must not look like "no answer was produced".
		out := []item{}
		for _, m := range mems {
			row := item{ID: m.ID, Title: m.Title, Body: m.Body, Domain: m.Domain, Status: m.Status, Source: m.Source}
			if memoryEventTimeKnown(m) {
				row.EventTime = formatAbsoluteMoment(m.EventTime, loc)
				row.EventTimeKnown = true
				row.Age = formatAge(m.EventTime, now)
			} else {
				row.EventTime = "时间未知"
				row.TimePrecision = store.PrecisionUnknown
			}
			if row.TimePrecision == "" {
				row.TimePrecision = m.TimePrecision
			}
			if m.TargetTime != nil && !m.TargetTime.IsZero() {
				row.TargetTime = formatAbsoluteDate(*m.TargetTime, loc)
			}
			out = append(out, row)
		}
		return jsonResult(out), nil
	case "memory_submit":
		// A group conversation is a shared audience. Writing a dyad memory from
		// it would attribute one participant's remark to the whole room.
		if scope.IsGroup() {
			return "", fmt.Errorf("群聊里不能把对话写成关系记忆")
		}
		intent := MemoryIntent(strings.TrimSpace(str("intent")))
		if intent == "" {
			intent = IntentObserve
		}
		if intent == IntentRemember && scope.ActorID != OwnerID {
			// Only the person she is talking to can ask her to remember
			// something; a group or an unknown actor cannot.
			intent = IntentObserve
		}
		visibility := memoryVisibility(str("visibility"))
		if intent == IntentRemember {
			visibility = "relationship"
		}
		if scope.Internal {
			visibility = "private"
		}
		if scope.ActorID != OwnerID && visibility == "public" {
			visibility = "relationship"
		}
		assertion := strings.TrimSpace(str("assertion"))
		if intent == IntentRemember {
			assertion = "user_statement"
		}
		if assertion == "" {
			if scope.Internal {
				assertion = "agent_feeling"
			} else {
				assertion = "user_statement"
			}
		}
		people := strList("people_ids")
		visibilityPerson := scope.ActorID
		if scope.Internal {
			visibilityPerson = ""
		}
		if scope.ActorID == OwnerID && visibility == "relationship" {
			people = []string{OwnerID}
		}
		// The event time of a written memory is the moment it was written,
		// unless the caller states a different one. A plan keeps its target
		// date separate: a plan is not an occurrence.
		eventAt := s.Now()
		precision := store.PrecisionMinute
		if raw := strings.TrimSpace(str("event_time")); raw != "" {
			if parsed, _, ok := parseDreamTime(raw, s.historyLocation(nil)); ok {
				eventAt = parsed
			}
		}
		var target *time.Time
		if raw := strings.TrimSpace(str("target_time")); raw != "" {
			if parsed, _, ok := parseDreamTime(raw, s.historyLocation(nil)); ok {
				t := parsed
				target = &t
			}
		}
		origin := "tool"
		if scope.Internal {
			origin = "heartbeat"
		}
		receipt, err := s.SubmitMemory(ctx, MemoryCommand{
			Intent: intent, Title: str("title"), Body: str("body"),
			Domain: str("domain"), Kind: "episodic", Assertion: assertion,
			Importance: integer("importance"), Visibility: visibility, VisibilityPeopleID: visibilityPerson,
			PeopleIDs: people, SourceIDs: strList("source_ids"),
			EventTime: eventAt, EventTimeKnown: precision != store.PrecisionUnknown,
			TimePrecision: precision, KnownTime: timeArg("known_time"), TargetTime: target,
			RequestKey: scope.requestKey("memory_submit"), Origin: origin,
		})
		if err != nil {
			return "", err
		}
		return jsonResult(receipt), nil
	case "memory_correct":
		if !scope.Internal && scope.ActorID != OwnerID {
			return "", toolErrorf(ToolReasonNotPermitted, "更正记忆只对主人或内部思考开放")
		}
		receipt, err := s.SubmitMemory(ctx, MemoryCommand{
			Intent: IntentCorrect, Title: str("title"), Body: str("body"),
			TargetMemoryID: str("old_id"), ExpectedRevision: integer("expected_revision"),
			RequestKey: scope.requestKey("memory_correct"), Origin: "tool",
		})
		if err != nil {
			return "", err
		}
		return jsonResult(receipt), nil
	case "heart_trace_write":
		if scope.Internal || scope.AudienceID == "" || scope.IsGroup() {
			// A group has no single counterparty, so there is nobody this trace
			// could belong to.
			return "", toolErrorf(ToolReasonUnsupportedSurface, "心迹只写给具体的人，群聊和内部思考里没有这个对象")
		}
		trace, err := s.AppendHeartTrace(ctx, scope.AudienceID, str("body"), nil)
		if err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"ok": true, "id": trace.ID, "note": "只写给这个人，不用说出来"}), nil
	case "whisper_write":
		if !scope.Internal && !(scope.ActorID == OwnerID && scope.AudienceID == OwnerID && !scope.IsGroup()) {
			return "", fmt.Errorf("碎念只对她自己或主人一对一会话开放")
		}
		entry, err := s.AppendWhisper(str("body"), strList("people_ids"), strList("event_ids"))
		if err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"ok": true, "id": entry.ID, "at": entry.AtText, "note": "只记下了，不用回复谁"}), nil
	case "whisper_search":
		if !scope.Internal {
			return "", fmt.Errorf("whisper search is internal only")
		}
		entries, err := s.whisperSearch(str("query"), timeArg("since"), timeArg("until"), integer("limit"))
		if err != nil {
			return "", err
		}
		scope.PrivateUsed = true
		now := s.Now()
		loc := s.historyLocation(nil)
		type item struct {
			ID   string `json:"id"`
			At   string `json:"at"`
			Age  string `json:"age,omitempty"`
			Body string `json:"body"`
		}
		out := make([]item, 0, len(entries))
		for _, e := range entries {
			row := item{ID: e.ID, At: e.AtText, Body: truncate(e.Body, 400)}
			if !e.At.IsZero() {
				row.At = formatTimeLabel(e.At, store.PrecisionMinute, loc)
				row.Age = formatAge(e.At, now)
			}
			out = append(out, row)
		}
		return jsonResult(map[string]any{"entries": out, "count": len(out)}), nil
	case "recall_person":
		return jsonResult(s.RecallFor(str("query"), scope.ActorID, integer("limit"))), nil
	case "restore_person":
		p, err := s.Restore(str("people_id"))
		if err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"restored": true, "tier": p.Tier, "name": p.DisplayName}), nil
	case "diary_write":
		if !scope.Internal {
			return "", fmt.Errorf("diary_write is internal only")
		}
		content := strings.TrimSpace(str("content"))
		if content == "" {
			return "", fmt.Errorf("日记不能为空")
		}
		d, err := s.addDiary(truncate(content, 8000), str("mood"), str("summary"))
		if err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"ok": true, "id": d.ID, "day": d.Day}), nil
	case "heartbeat_after":
		reason := strings.TrimSpace(str("reason"))
		if len([]rune(reason)) < 5 {
			return "", fmt.Errorf("reason is required (>=5 chars)")
		}
		minutes := integer("minutes")
		if minutes < 1 || minutes > 480 {
			minutes = 20
		}
		if err := s.scheduleSelfHeartbeat(time.Duration(minutes)*time.Minute, reason); err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"ok": true, "in_minutes": minutes, "reason": reason}), nil
	case "heartbeat_at":
		reason := strings.TrimSpace(str("reason"))
		if len([]rune(reason)) < 5 {
			return "", fmt.Errorf("reason is required (>=5 chars)")
		}
		t, err := time.Parse(time.RFC3339, str("time"))
		if err != nil {
			return "", fmt.Errorf("bad time: %w", err)
		}
		if time.Until(t) > 8*time.Hour || time.Until(t) <= 0 {
			return "", fmt.Errorf("heartbeat_at must be within 8 hours and in the future")
		}
		if err := s.scheduleSelfHeartbeatAt(t, reason); err != nil {
			return "", err
		}
		return jsonResult(map[string]any{"ok": true, "at": t.Format(time.RFC3339), "reason": reason}), nil
	case "heartbeat_respond":
		return "recorded", nil
	case "file_list":
		return s.toolFileList(str("path"))
	case "file_read":
		return s.toolFileRead(str("path"))
	case "file_write":
		return s.toolFileWrite(str("path"), str("content"))
	case "activity_start":
		return s.toolActivityStart(str("kind"), str("title"), str("detail"))
	case "activity_finish":
		return s.toolActivityFinish(str("id"), str("summary"), integer("progress"))
	case "terminal_exec":
		return s.runTerminal(ctx, str("command"), integer("timeout_seconds"))
	case "bili_hot":
		return s.biliHot(ctx, integer("limit"))
	case "bili_search":
		return s.biliSearch(ctx, str("keyword"), integer("limit"))
	case "bili_video":
		return s.biliVideo(ctx, str("bvid"))
	case "bili_comments":
		return s.biliComments(ctx, str("bvid"), integer("limit"))
	case "x_view":
		return s.xView(ctx, str("target"))
	case "x_post":
		return s.xPost(ctx, str("text"))
	case "bili_account":
		return s.biliAccount(ctx)
	case "bili_comment":
		return s.biliComment(ctx, str("bvid"), str("text"))
	case "bili_like":
		like := true
		if v, ok := in["like"].(bool); ok {
			like = v
		}
		return s.biliLike(ctx, str("bvid"), like)
	case "bili_profile":
		return s.biliProfile(ctx, str("uname"), str("sign"))
	case "bili_post":
		return s.biliPost(ctx, str("text"))
	case "x_profile":
		return s.xProfile(ctx, str("name"), str("bio"))
	case "browser_open":
		out, err := s.Browse(ctx, str("url"), in["screenshot"] == true)
		if err != nil {
			return "", err
		}
		return jsonResult(out), nil
	case "web_fetch":
		return s.toolWebFetch(ctx, str("url"))
	case "rss_read":
		return s.toolRSSRead(ctx, str("url"), integer("limit"))
	case "reading_save":
		return s.toolReadingSave(str("url"), str("title"), str("note"))
	case "reading_list":
		return s.toolReadingList(integer("limit"))
	default:
		return "", toolErrorf(ToolReasonUnsupportedSurface, "没有名为 %s 的工具", name)
	}
}

func (s *Service) workspacePath(rel string) (string, error) {
	if s.computer != nil {
		return "", fmt.Errorf("this operation requires the managed workspace API; host paths are unavailable")
	}

	root := s.Config().Workbench.Dir
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute paths are not allowed")
	}
	if strings.Contains(rel, "..") || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("path denied")
	}
	clean := path.Clean("/" + rel)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("path denied")
	}
	full := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	relCheck, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", fmt.Errorf("path denied")
	}
	return full, nil
}

func (s *Service) toolFileList(rel string) (string, error) {
	if s.computer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		entries, err := s.computer.List(ctx, rel)
		if err != nil {
			return "", err
		}
		return jsonResult(entries), nil
	}

	full, err := s.workspacePath(rel)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return "", err
	}
	type item struct {
		Name string `json:"name"`
		Dir  bool   `json:"dir"`
		Size int64  `json:"size,omitempty"`
	}
	var out []item
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, _ := e.Info()
		size := int64(0)
		if info != nil {
			size = info.Size()
		}
		out = append(out, item{e.Name(), e.IsDir(), size})
	}
	return jsonResult(out), nil
}

func (s *Service) toolFileRead(rel string) (string, error) {
	if s.computer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		data, err := s.computer.Read(ctx, rel, s.Config().Workbench.MaxFileBytes)
		return string(data), err
	}

	full, err := s.workspacePath(rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if int64(len(b)) > s.Config().Workbench.MaxFileBytes {
		b = b[:s.Config().Workbench.MaxFileBytes]
	}
	return string(b), nil
}

func (s *Service) toolFileWrite(rel, content string) (string, error) {
	if s.computer != nil {
		if int64(len(content)) > s.Config().Workbench.MaxFileBytes {
			return "", fmt.Errorf("file too large")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := s.computer.Write(ctx, rel, []byte(content)); err != nil {
			return "", err
		}
		art := store.Artifact{ID: store.NewID("art"), Kind: "file", Title: filepath.Base(rel), Path: filepath.ToSlash(rel), Mime: mimeOf(rel), Bytes: int64(len(content)), CreatedAt: s.Now()}
		if err := s.st.Mutate(func(st *store.State) error {
			if id := st.Runtime.CurrentActivityID; id != "" {
				art.ActivityID = id
				for i := range st.Activities {
					if st.Activities[i].ID == id {
						st.Activities[i].ArtifactIDs = append(st.Activities[i].ArtifactIDs, art.ID)
					}
				}
			}
			st.Artifacts = append(st.Artifacts, art)
			return nil
		}); err != nil {
			return "", fmt.Errorf("file written but artifact registration failed: %w", err)
		}
		return jsonResult(map[string]any{"path": art.Path, "artifact_id": art.ID, "bytes": art.Bytes, "workspace": s.computer.Mode()}), nil
	}

	full, err := s.workspacePath(rel)
	if err != nil {
		return "", err
	}
	if int64(len(content)) > s.Config().Workbench.MaxFileBytes {
		return "", fmt.Errorf("file too large")
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	relSlash := filepath.ToSlash(strings.TrimPrefix(full, s.Config().Workbench.Dir+string(os.PathSeparator)))
	art := store.Artifact{ID: store.NewID("art"), Kind: "file", Title: filepath.Base(full), Path: relSlash, Mime: mimeOf(full), Bytes: int64(len(content)), CreatedAt: s.Now().UTC()}
	if err := s.st.Mutate(func(st *store.State) error {
		if rt := st.Runtime.CurrentActivityID; rt != "" {
			art.ActivityID = rt
			for i := range st.Activities {
				if st.Activities[i].ID == rt {
					st.Activities[i].ArtifactIDs = append(st.Activities[i].ArtifactIDs, art.ID)
				}
			}
		}
		st.Artifacts = append(st.Artifacts, art)
		st.Events = append(st.Events, store.Event{ID: store.NewID("evt"), At: nowUTC(), Kind: "artifact", Title: "写了 " + art.Title, Detail: relSlash, ActivityID: art.ActivityID})
		return nil
	}); err != nil {
		// The bytes are on disk but no artifact exists. Say so instead of
		// returning an id nothing can resolve.
		return "", fmt.Errorf("file written to %s but artifact registration failed: %w", relSlash, err)
	}
	return jsonResult(map[string]any{"path": relSlash, "bytes": len(content), "artifact_id": art.ID}), nil
}

func (s *Service) toolActivityStart(kind, title, detail string) (string, error) {
	if kind == "" {
		kind = "write"
	}
	if title == "" {
		return "", fmt.Errorf("title required")
	}
	now := nowUTC()
	a := store.Activity{ID: store.NewID("act"), Kind: kind, Title: title, Detail: detail, Status: "running", Progress: 5, StartedAt: &now, CreatedAt: now, UpdatedAt: now}
	err := s.st.Mutate(func(st *store.State) error {
		// pause any other running activity
		for i := range st.Activities {
			if st.Activities[i].Status == "running" {
				st.Activities[i].Status = "paused"
			}
		}
		st.Activities = append(st.Activities, a)
		st.Runtime.CurrentActivityID = a.ID
		st.Runtime.Attention = "正在" + title
		s.st.AppendEvent(st, "activity", "开始："+title, "", "", a.ID)
		return nil
	})
	if err != nil {
		return "", err
	}
	return jsonResult(map[string]string{"activity_id": a.ID}), nil
}

func (s *Service) toolActivityFinish(id, summary string, progress int) (string, error) {
	now := nowUTC()
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.Activities {
			a := &st.Activities[i]
			if (id != "" && a.ID == id) || (id == "" && a.ID == st.Runtime.CurrentActivityID) {
				a.Status = "done"
				a.Progress = 100
				if progress > 0 {
					a.Progress = progress
				}
				a.Summary = summary
				a.EndedAt = &now
				a.UpdatedAt = now
				if st.Runtime.CurrentActivityID == a.ID {
					st.Runtime.CurrentActivityID = ""
					st.Runtime.Attention = ""
				}
				s.st.AppendEvent(st, "activity", "完成："+a.Title, summary, "", a.ID)
				return nil
			}
		}
		return fmt.Errorf("activity not found")
	})
	if err != nil {
		return "", err
	}
	return jsonResult(map[string]string{"ok": "done"}), nil
}

func (s *Service) toolWebFetch(ctx context.Context, rawurl string) (string, error) {
	if !s.Config().Workbench.AllowNetwork {
		return "", fmt.Errorf("network is disabled")
	}
	if !strings.HasPrefix(rawurl, "http://") && !strings.HasPrefix(rawurl, "https://") {
		return "", fmt.Errorf("only http(s) urls are allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 200<<10))
	return fmt.Sprintf("status=%d content-type=%s\n<untrusted_external_data>\n%s\n</untrusted_external_data>", resp.StatusCode, resp.Header.Get("Content-Type"), string(b)), nil
}

func mimeOf(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".html":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js":
		return "text/javascript"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	default:
		return "text/plain"
	}
}

// runTerminal executes a shell command inside her workspace. It is gated by
// workbench.allow_shell, bounded by a timeout and an output cap. This is not a
// security sandbox: it is her own computer, local single-person mode.
func (s *Service) runTerminal(ctx context.Context, command string, timeoutSeconds int) (string, error) {
	if !s.Config().Workbench.AllowShell {
		return "", fmt.Errorf("shell is disabled (workbench.allow_shell=false)")
	}
	command = strings.TrimSpace(command)
	if reason, risky := riskyCommand(command); risky {
		if existing := s.pendingApproval(command); existing != nil {
			return "[等待主人批准] " + reason, nil
		}
		a := s.requestApproval(command, reason)
		return "[等待主人批准] " + reason + "（approval=" + a.ID + "）", nil
	}
	return s.executeTerminal(ctx, command, timeoutSeconds)
}

func (s *Service) executeTerminal(ctx context.Context, command string, timeoutSeconds int) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", fmt.Errorf("empty command")
	}
	if len([]rune(command)) > 4000 {
		return "", fmt.Errorf("command too long")
	}
	if timeoutSeconds <= 0 || timeoutSeconds > 30 {
		timeoutSeconds = 10
	}
	if s.computer != nil {
		result, err := s.computer.Exec(ctx, command, time.Duration(timeoutSeconds)*time.Second)
		if err != nil {
			return "", err
		}
		text := result.Stdout + result.Stderr
		if len(text) > 16000 {
			text = text[:16000] + "\n...[output truncated]"
		}
		if result.ExitCode != 0 {
			return text, fmt.Errorf("workspace command exited with code %d", result.ExitCode)
		}
		return text, nil
	}
	if err := os.MkdirAll(s.Config().Workbench.Dir, 0o755); err != nil {
		return "", err
	}
	c, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, "sh", "-c", command)
	cmd.Dir = s.Config().Workbench.Dir
	out, err := cmd.CombinedOutput()
	text := string(out)
	if len(text) > 16000 {
		text = text[:16000] + "\n...[output truncated]"
	}
	if c.Err() == context.DeadlineExceeded {
		text += "\n[timeout]"
	}
	if err != nil && c.Err() != context.DeadlineExceeded {
		text += "\n[exit: " + err.Error() + "]"
	}
	return text, nil
}

// RunTerminalCommand is the UI/API entry point.
func (s *Service) RunTerminalCommand(ctx context.Context, command string) (string, error) {
	return s.runTerminal(ctx, command, 15)
}

// publicContactTools is the one list of what a public contact may call.
//
// It used to exist twice: once to build the loadout and once to guard execution.
// Adding a tool to one and not the other produced a tool that was offered but
// always refused — a failure that only shows up at runtime.
var publicContactTools = map[string]bool{
	"memory_search": true,
	"memory_submit": true,
	// A contact is exactly who a heart trace is about, so this is the one write
	// a public contact may perform.
	"heart_trace_write": true,
	"bili_hot":          true,
	"bili_search":       true,
	"bili_video":        true,
	"bili_comments":     true,
	"web_fetch":         true,
}
