# Littly 交接提示词（2026-11-20）

> 直接复制下面整段给下一个 agent。它假设接收方对仓库一无所知。

---

你在 `/Users/sliverwhale/littly-v2` 工作（Go 1.27 / Echo / pgx，前端 `littly-ui` Vue3+Vite）。

先读 `AGENTS.md`，再读 `docs/v2/20-COGNITION-PROMPTS-TOOLS-REFACTOR.md`（本轮需求的权威文档）和 `docs/v2/19-LONG-LIFE-MEMORY-EXECUTION.md`（已完成工作的执行记录，**§5 是当前状态快照，先看它**）。

## 已完成的，不要重做

- **AI 接入四协议**：`openai`(chat/completions) / `responses` / `anthropic` / `google`(Gemini)。设置页「接口格式」「视觉接口格式」两个下拉，已在真实浏览器验证切换并保存。
- **阶段 1**：统一写入路径 `SubmitMemory`，去重、幂等、来源校验、只读重复诊断。
- **阶段 2**：`profile_item`（来源/置信度/时效/三种反馈）、重点关系 1+3（Postgres 触发器保证容量）、关系核心投影。
- **阶段 3**：`TurnContext` 单入口装配、真实回合时间、群聊说话者归属、心跳三段时间分别标注。
- **阶段 4**：工具失败原因码、预约 strictness 三档、心迹、洞见静默保存、自动附件不重复 Markdown。

`go build ./...`、`go vet ./internal/littly/...`、`go test -count=1 ./internal/littly/...` 必须保持全绿（6 个包有测试，`memoryapi` 无测试文件）。

## 你要做的三件事

### 1. 给洞见界面补验证（最重要）

洞见的**服务端、管理端 API、单元测试都已完成**。UI 我刚加在 `littly-ui/src/pages/her/GrowthPage.vue` 的「洞见」区块（客户端在 `littly-ui/src/pages/her/api.ts` 的 `insightsApi`）。

**它没有经过浏览器验证**，因为本会话的浏览器工具坏了（见下）。你要做的是：起实例、种入数据、打开成长页、确认「洞见」区块显示真实卡片、点「标记为分享过」和「收起」各一次并确认状态变化。

起实例的方式（本会话验证过可用）：

```bash
cd /Users/sliverwhale/littly-v2
go build -o /tmp/lv ./cmd/littly
rm -rf /tmp/lv-data && mkdir -p /tmp/lv-data
# 写入种子状态，关键字段是 insight_cards（类型化字段，见 store/relationship.go）
LITTLY_DATA_DIR=/tmp/lv-data LITTLY_ADMIN_TOKEN=lv \
  LITTLY_UI_DIST="$PWD/littly-ui/dist" LITTLY_ADDR=127.0.0.1:18099 \
  /tmp/lv
# 增长页路由：http://127.0.0.1:18099/littly/#/her/growth （用 admin token 登录，用户名 admin）
```

洞见卡片字段：`id / title / body / people_ids / evidence_ids / status(saved|shared|dismissed) / created_at`，放在 `state.json` 的 `insight_cards` 数组里。

### 2. 验证两个按钮的点击

「锁定开关」「移出重点关系」在联系人详情页（`ContactsPage.vue`）。接口已实测通过，但按钮绑定没有点击证据。

种子：`state.json` 的 `relationship_focus` 放一条 `category:"priority", state:"active", locked:false`。进入联系人 → 详情 → 点开关（应变为锁定）→ 再点「移出重点关系」（锁定时应禁用并显示"已锁定，需先解锁"）。

### 3. 浏览器工具为什么坏

`mcp__rea__capture_browser_scenario` 在本会话 **launch 模式 4 次、connect 模式 1 次全部超时**；只有 7 步以内的场景成功过，9–15 步稳定超时。清理僵尸 Chrome 无效；自起 Chrome（`--remote-debugging-port=9333`）+ connect 模式也一样超时。

所以判断问题在该工具本身（MCP 请求期限或内部等待），不在环境。你可以：
- 先试 6 步以内的最小场景确认工具是否恢复；
- 或改用 Playwright 独立脚本；
- 或搭组件级测试（当前 `littly-ui` 没有测试基建）。

## 必须遵守的约束

- **不要** `git commit` / `git push`。
- **不要**清空真实数据库、不要按相似度批量删记忆、不要向真实联系人发测试消息。
- 工作区有 ~230 处改动（多数来自其他 agent 的在途工作），**不要** `git reset` / `git clean` / 覆盖别人的文件。
- 验证一律用一次性数据目录 + 随机端口的隔离实例，用完清理。
- **不要把"看起来对"当成"验证过"。** 本会话有个教训：管理端接口路径少写 `/littly` 前缀导致全部 404，而错误被 `catch` 成空数组，界面一直显示空态、看起来完全正常。界面验证必须看到**非空数据**。

## 两个已知的坑（已修复，勿引回）

1. `littly-ui` 的 `API_BASE` 为空，管理端接口路径必须写全 `/littly/api/console/...`。
2. 界面空态不能作为数据链路可用的证据。

## 收尾标准

三件事都有证据（截图或可复现的点击序列）后，更新 `docs/v2/19-LONG-LIFE-MEMORY-EXECUTION.md` 的 §5 状态快照，写明哪些验证过、哪些没有。不要把没验证的写成已验证。
