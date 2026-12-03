# 23 · Memoh 可复用基础设施清单（含取舍）

> 状态：**评估结论 v1.0（2026-11-14）** · 排序即优先级
> 前提：v2 是 Memoh 的硬分叉（决策 D2/D4），同库同进程，**复用是默认选项，重写要写理由**
> 判定口径：`价值` = 她这个产品缺不缺；`成本` = 不改上游能不能接；`风险` = 接错会不会制造第二份真相

---

## 0. 总表

| # | 模块 | 它解决什么 | Littly 现状 | 决定 |
|---|---|---|---|---|
| 1 | `providers` + `models` + `modelcatalog` + `providertemplates` + `registry` | 供应商/模型三层拆分、目录导入、连接测试、OAuth | 一条 `config.Brain` + 两份副本 | **采纳**（细节见 `22`） |
| 2 | `agent/context/fragment`（contextfrag） | 上下文账本：token 估算、编译、优先级、信任级、repair | 无整请求预算，只有 24k/4k 滚动摘要 | **采纳**（骨架） |
| 3 | `models/prompt_cache.go` | 稳定前缀缓存断点 + TTL 策略 | 无；每次全量重发 | **采纳**（钱） |
| 4 | `models/modelretry` | 5 次重试、首次立即、1s→8s 抖动 | **零重试** | **采纳** |
| 5 | `redact` | 凭证 redaction 注册表 | 无；key 会进日志 | **采纳** |
| 6 | 用量记账（`messages.usage` + `bot_memory_usage` + 报表） | 输入/输出/缓存命中率，按模型、按作业类型 | 解析了 `Usage` 但无人读 | **采纳** |
| 7 | `apperror` | 343 个错误码目录 + HTTP 映射 + 稳定 code | `consoleError(501)` 满地 | **采纳（裁剪）** |
| 8 | `timezone` | DST 正确的位置解析 | 自己 `time.Parse("15:04")` | **采纳** |
| 9 | `contextview` | 声明式上下文组装（collector/selector/placer/renderer + 能力门） | 提示词靠字符串拼接 | **暂缓**（fragment 先落地） |
| 10 | `botbackup` | 版本化导出/导入 + 冲突报告 | `state.json` 裸拷 | **借语义，不借包** |
| 11 | `hooks` | 生命周期事件名表（36 个点位） | 无扩展点 | **借设计，不接执行器** |
| 12 | `agent/toolexec` | 工具参数解码 + JSON schema 校验 | 手写 map 断言 | **暂缓** |
| 13 | `runtimefence` | 会话持久化独占围栏 (bot,session,token) | 单进程 + store CAS | **暂缓** |
| 14 | `schedule` | at-most-once 定时、RFC3339、时区感知 | `consoleState.Schedules` | **借语义** |
| 15 | `skills` | 技能发现/安装/布局 | 无 | **暂缓** |
| 16 | `internal/mcp` 工具网关 | MCP server 生命周期 + 工具聚合 | `mcp_list_tools`/`mcp_call` | **暂缓** |
| 17 | twilight wire 层（`models.NewSDKChatModel`） | 7 种 LLM 协议 + reasoning + cache | `internal/littly/llm` 4 种 | **暂缓**（见 `22` §8.2） |
| 18 | `acl` | team/bot 级 ACL | `Viewer.Allows` 单人模型 | **拒绝** |
| 19 | `i18n` | 多语言 | 中文单语 | **拒绝** |
| 20 | `botagents`/`copilot`/`supermarket`/`workspacedeps`/`container`/`team`/`video` | 多 bot、云电脑、插件市场 | 单实例一个人 | **拒绝** |
| 21 | `chat/message` 消息服务 | 多段消息 + turn 状态机 | 自己的 turn/pieces | **拒绝**（只借 `usage` 落点） |

---

## 1. 采纳项详解

### 1.1 供应商与模型（→ 独立文档）

见 `22-PROVIDER-MODEL-BINDING.md`。这里只记一条重点：**这是唯一一个"不做会持续付利息"的项**——每多一个用途（视觉、嵌入、TTS、判断）就多一份连接副本，现在已经是 4 份（chat / vision / growth / embedding）。

---

### 1.2 `agent/context/fragment`（上下文账本）

**它解决什么**：把"这一轮到底发了多少 token、超了砍谁、砍完还剩多少"变成可计算的对象，而不是靠字数估算。

包内已有的关键件（`internal/agent/context/fragment/`）：

| 文件 | 提供 |
|---|---|
| `tokens.go` | `EstimateBytesPerToken = 4`；provider 预算估算器 `bytes_ceil_div4_margin_v1`；**×125% 安全系数**；`EstimateImageTokens = 1500`（图像平摊，不把 base64 当文本） |
| `precedence.go` | 信任级排序（system > workspace > user > external，未知按 external）；作用域具体度排序（session > chat > bot > global，"最近者胜"） |
| `compile.go` / `render.go` | 片段编译与按目标渲染 |
| `repair.go` | 超预算时的修复（不是直接截断） |
| `lifecycle.go` | 片段生命周期与 mutation 记账 |
| `hash.go` | 片段内容哈希（配合缓存） |

**为什么必须采纳**：`17` 的长期记忆会把人物卡、关系、相关记忆、世界书、历史、工具结果全塞进一个请求；没有这一层，任何"预算目标"都是口号。而且它已经想清楚了两件我此前没答好的事：**图像按平摊 1500 token 计**、**未知信任级降级为 external**（防止未标注来源获得权威）。

**接入方式**：不整体搬 runtime。Littly 的 `promptContext` / `SystemPromptForTurnWithTime` / `historyMessages` 产出的每一段，标上 `(trust, scope, priority, target)`，交给 fragment 编译；预算来自 `models.config.context_window`（见 `22` §9）。压缩仍在 Littly 自己手里，fragment 只负责账本与修复建议。

**风险**：fragment 与 native runtime 的 `RunConfig` 有耦合点（`ContextBudgetMaxTokens`、`ContextManifest`）。只取"片段类型 + 估算 + 编译 + repair"，**不要**把 `RunConfig` 一起搬进来，否则等于把整个 agent runtime 搬进 Littly。

---

### 1.3 prompt cache（`models/prompt_cache.go`）

**它解决什么**：把稳定前缀标成可缓存段，让上游按缓存价计费。

已有事实：TTL 三档 `5m`/`1h`/`off`（默认 `5m`）；`MinCacheablePrefixTokens = 256` 只用于**不虚报**缓存前缀（注释明确说：字节启发式会低估中文，所以阈值远低于 provider 的最低值，宁可少报也不多报）；目前只有 Anthropic Messages 真正实现装饰，API 保持厂商中立。

**为什么必须采纳**：她 24/7 在跑，而 `20` 定的提示词分层（persona → self → boundaries → relationship → memories → worldbook → history）**天然就是一个从稳定到易变的前缀栈**。不标断点，等于给每一轮的长人设付全价。

**前置条件**：提示词顺序必须真正"稳定段在前、易变段在后"。`20` 的层表已经满足；但 `prompt_layers.go` 把 worldbook 插在 `<self>` 前、whisper 插在 `<memories>` 前——**插入位置一变，前缀哈希就变，缓存全废**。所以这条依赖 `20` 的"层顺序冻结"。

---

### 1.4 `modelretry`

**它解决什么**：让"上游抖一下"不等于"她这一轮没说话"。

事实：默认 5 次尝试，第 1 次重试立即（吸收网络抖动和瞬时拒绝），之后 1s→8s 抖动退避；只重试可重试错误（`Retryable` 分类基于 `errlog`/网络错误/sdk 错误类型）。

**现状缺口**：`grep -rn "retry" internal/littly/` → 无。所有 `client.Chat` 一次失败即返回错误：一轮对话丢、一次 Dream 丢、一次摘要丢。**这是当前最高性价比的修复。**

**接入方式**：包一层 `llm.Client` 装饰器即可，不动调用点。注意：**带副作用的调用不能盲目重试**——`agentloop` 里的工具循环如果重试整轮，已执行的工具会重复执行。正确做法是只在**单次 `Chat`** 层面重试，工具执行结果由 `20` 的 `tool_call_id` 幂等保证。

---

### 1.5 `redact`

**它解决什么**：日志/错误/上报里不出现凭证。

事实：全局注册表 `SetSecrets(key, variants)`，重复调用即替换（天然支持轮换）；去重后按最长优先排序匹配。

**现状缺口**：Littly 把 `providers` 的 api_key 存在 `config.json`（`RedactedForSave` 是恒等函数，见 `config.go:399-400`），并且多处 `consoleInternal(err)` 直接把上游错误原文返回。一旦上游错误里带 query 参数里的 key（部分中转会），就泄了。

**接入方式**：`FetchProviderByID` 同款——加载 provider 时 `redact.SetSecrets("provider:"+id, apiKey)`；错误出口统一过滤。这条和 `22` §6 是同一件事。

---

### 1.6 用量记账

**它解决什么**：知道钱花在哪。

Memoh 的两层落点：

| 层 | 落点 | 覆盖 |
|---|---|---|
| 消息级 | `messages.usage` JSONB，每条消息带 provider 真实计数 | 对话、工具轮 |
| 作业级 | `bot_memory_usage` 表（`0162_memory_llm_model_and_usage`），按 `operation`（extract/decide/compact）+ `model_id` 记账 | 记忆类后台作业 |

报表层（`apps/web/src/pages/usage/index.vue`）：时间范围、会话类型（chat/discuss/acp/schedule/memory）、按模型筛选、总输入/输出 token、**平均缓存命中率**。

**现状缺口**：Littly 解析 `Usage` 之后全项目无人读取。跑一天不知道花了多少。

**为什么重要**：`17` 的长期记忆 + `20` 的多用途模型会让调用次数翻几倍；没有按用途的记账，无法判断"记忆整理该不该用便宜模型"。这条和 `22` 的 purpose binding 是互补的：**绑定决定用哪个模型，记账告诉你换得值不值**。

**接入方式**：llm 装饰器里读 `Usage` 后写一张 `littly_model_usage(purpose, provider_id, model_id, input_tokens, output_tokens, cached_tokens, at)`；报表先做最粗的三行（今日输入/输出/成本估算），不要一上来做仪表盘。

---

### 1.7 `apperror`（裁剪采纳）

**它解决什么**：错误有稳定 code、有 HTTP 映射、有 catalog 一致性守卫（`catalog_guard_test.go`、`field_guard_test.go` 会强制每个 code 都有元数据）。

事实：343 个 code，`Code` 是 `domain.reason` 形态（如 `compaction.model_unavailable`），并且**保留已废弃 code 不删**（注释：kept because it was published）——这是对客户端兼容的正确态度。

**现状缺口**：`consoleError(400|404|405|501)` 满地，UI 只能显示状态码，用户不知道下一步做什么（`22` §10.3 就是这个问题）。

**裁剪方式**：**不要**把 343 个 code 搬过来。定义 Littly 自己的 ~30 个 code，但**照抄三个机制**：
1. code = `domain.reason` 点分命名；
2. 每个 code 必须登记 HTTP 状态 + 人类可读标题 + 下一步动作；
3. 废弃 code 永不删除，只标记。

---

### 1.8 `timezone`

**现状缺口**：`config.Security.QuietStart` 用 `time.Parse("15:04")` 再拼 `time.Date(2000,1,1,...)`；`18-TIME-CONTEXT.md` 的"她现在是几点/在做什么"全靠这套。跨 DST 时会错一小时（中国无 DST，但部署地/用户时区不一定）。

**接入方式**：直接用 `timezone.Resolve(name)` 拿 `*time.Location`，所有"她那边几点"的换算都走它。小改动，去掉一类难查的 bug。

---

## 2. 借语义不借包

### 2.1 `botbackup` 的版本化导入

值得借的三件事：
1. **manifest 带 `schema_version`**，不支持的版本显式拒绝（不是尽力而为）；
2. **导入返回冲突报告**（`ImportResult.Conflicts`），而不是覆盖或静默跳过；
3. **旧版本字段的升级函数在 UnmarshalJSON 里**（`import.go:761`），旧备份永远可读。

**用在 Littly**：`state.json` 现在就是裸文件，备份=拷文件，恢复=覆盖，跨版本恢复必然出事。建议给 `state.json` 加 `schema_version` + 升级链，`console.v1` 这类 Meta 键的迁移走同一套。

### 2.2 `hooks` 的事件名表

`internal/hooks/types.go` 列了 36 个点位：`PreToolUse`/`PostToolUse`/`ToolError`/`BeforePromptBuild`/`AfterPromptBuild`/`BeforeModelCall`/`AfterModelCall`/`BeforeMemorySearch`/`BeforeMemoryWrite`/`MemoryExtracted`/`TurnEnd`/`TurnError`…

**不接执行器**（外部脚本钩子是给多租户平台用的，单实例是攻击面），**但借这张表当"改造清单"**：它精确指出了 agent 生命周期里哪些点是"值得插东西"的。`20` 的提示词/工具改造如果要在某些点插入行为，先看这张表，别自己发明点位名。

### 2.3 `schedule` 的 at-most-once 语义

Littly 的电话承诺/日程存在 `consoleState.Schedules`，重启后靠 store 恢复。Memoh 的 schedule service 明确处理了：RFC3339 + 时区、错过的触发只补最近一次、durable 保证 at-most-once。

**借语义**：她的"答应了几点打电话"如果重启后触发两次，是真实的体验事故。至少要明确"错过就补一次，绝不补两次"。

---

## 3. 暂缓项与触发条件

| 项 | 触发条件 | 为什么现在不做 |
|---|---|---|
| `contextview` 声明式组装 | fragment 落地后提示词仍然乱 | 它依赖 fragment 的片段模型；两层一起上等于一次重构两个抽象 |
| `agent/toolexec` | 工具参数校验开始出 bug | 现在 `20` 正在收敛工具数，先收敛再说 |
| `runtimefence` | 出现两个进程同时写同一份 store | 单进程 + store CAS 已够；围栏是分布式问题的解 |
| `skills` | 确定"她要能装技能" | 这是产品决策，不是基础设施决策 |
| `internal/mcp` 网关 | MCP server 超过 2 个或需要生命周期管理 | 现在 `mcp_list_tools`/`mcp_call` 够用 |
| twilight wire 层 | 需要 OAuth 供应商 / 推理档位 / prompt cache | 见 `22` §8.2；`llm.Client` 接口隔离住了，随时可换 |

---

## 4. 明确拒绝及理由

| 项 | 拒绝理由 |
|---|---|
| `acl` | 它是 team/bot/资源三级 ACL，服务于多租户。Littly 的可见性是 `Viewer.Allows`（主体/受众/渠道），语义完全不同；套 ACL 会把"她愿意让谁看见"变成"谁有权限"。**这是产品语义，不是权限** |
| `i18n` | 中文单语。引入 i18n 会让每条提示词多一层 key 间接，收益为零 |
| `chat/message` 消息服务 | 它承载 turn 状态机 + 多段消息 + ACP 会话类型，而 `20` 已经把 Littly 的 turn/片段语义定下来了。两套消息模型并存是最坏情况。**只借一件事**：`usage` 挂在消息行上 |
| `botagents`/`copilot`/`supermarket`/`workspacedeps`/`container`/`desktop`/`team`/`video` | 多 bot、云电脑、插件市场、容器编排——与"她是一个人"直接冲突，且是攻击面与运维成本 |
| `prompt_cache` 之外的多厂商优化 | 先把 Anthropic 那条跑通，别为不存在的需求写抽象 |

---

## 5. 对我此前建议的三处修正

诚实记录，避免实现 Agent 拿着旧结论跑偏：

| 早前建议 | 修正 | 依据 |
|---|---|---|
| "加设置：上下文窗口 / 工作上限 / 输出预留 / 自动压缩开关 + 75%/90% 高低水位" | **撤回**。不暴露任何预算旋钮，全部由 `models.config.context_window` 推导 | Memoh 连续三个迁移（`0067`/`0167`/`0169`）删掉了同类字段，注释写明"a run compacts only when its request does not fit" |
| "压缩后目标 50–60%" | **改为不设百分比**：压到放得下为止，压不下去就结束这一轮并报错 | 百分比目标在长人设 + 大工具结果下会把"确定放不下"变成"反复裁剪"，`providerAttemptEnvelopeOverflow` 的做法是超了就 fail，不是继续削 |
| "字符数 ≠ token，要估算" | **补具体常数**：4 bytes/token 起步、provider 预算再 ×1.25、图像平摊 1500 token/张 | `contextfrag/tokens.go` 的既有取值，别自己拍 |

---

## 6. 本轮接入顺序（建议）

```
第 1 步：供应商与模型（22）           ← 解锁一切后续配置
第 2 步：modelretry 装饰器            ← 一行包一层，立刻止血
第 3 步：redact 接入 provider 加载    ← 与第 1 步同一批代码
第 4 步：用量记账（三行报表）
第 5 步：contextfrag 账本 + 现有摘要对接
第 6 步：prompt cache 断点            ← 依赖 20 的层顺序冻结
第 7 步：apperror 30 个 code + timezone
```

第 1–4 步之间没有依赖，可以并行；第 5 步必须在第 1 步之后（要 `context_window`）；第 6 步必须在 `20` 的提示词分层落地之后。

---

## 7. 与其它文档的关系

- `22-PROVIDER-MODEL-BINDING.md`：本清单第 1 项的落地细节。
- `17-LONG-LIFE-MEMORY-DESIGN.md`：第 2、5 项为它的"工作上下文"提供账本。
- `20-COGNITION-PROMPTS-TOOLS-REFACTOR.md`：第 6 项依赖它的提示词层顺序；`hooks` 事件表可作为改造清单。
- `09-CONFIG-SECURITY.md`：第 3、7 项（redact、apperror）补强其中的安全与错误契约。
