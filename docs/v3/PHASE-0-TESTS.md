# Littly v3 Phase 0：行为基线与验收测试清单

状态：Draft v0.1  
对应规范：[`SPEC.md`](../../SPEC.md)  
目标：在删除/重写前先冻结“什么行为绝对不能退化”，并建立能驱动 v3 重写的测试骨架。

Phase 0 不追求新功能。它只交付三件事：

1. **规范落地**：`SPEC.md` 中的 MUST/MUST NOT 被拆成可执行检查；
2. **行为基线**：当前 v2 中必须保留的行为被测试固定；
3. **测试设施**：clock、模型、渠道、工具、存储都有 fake/seam，后续 v3 可以确定性演进。

---

## 1. Phase 0 完成定义

Phase 0 完成的最低条件：

- `go test ./internal/littly/...` 可运行；
- 本文档中 P0 测试均有实现或被明确标记为 blocked，并记录原因；
- architecture fitness tests 能阻止至少以下回归：
  - core domain import Memoh；
  - `source_events` 被覆盖性 update；
  - life/memory 逻辑直接读 wall clock；
  - prompt 静态前缀被动态时间污染；
  - viewer/audience scope 被绕过；
- CI/本地命令能跑同一套测试，结果可复现。

---

## 2. 测试基础设施

### 2.1 Clock seam

新增或沿用统一 clock interface。验收：

- [ ] `kernel.Clock` 提供 `Now()`、`Sleep()`、`After()` 或 Go 等价抽象；
- [ ] `VirtualClock` 可确定性推进秒/小时/天；
- [ ] `life`、`memory`、`dream`、`growth`、`outbox` 测试不依赖真实睡眠；
- [ ] 架构测试扫描禁止这些包直接调用 `time.Now()` / `time.Sleep()`。

### 2.2 Model seam

- [ ] fake chat model 支持固定输出、按 prompt hash 输出、错误、超时、取消；
- [ ] fake model 可记录收到的 messages/tools/context；
- [ ] fake tool-call model 可模拟多轮工具调用；
- [ ] 测试不要求真实 API key、真实模型或网络。

### 2.3 Channel seam

- [ ] fake channel 可记录 outbound payload；
- [ ] 可模拟 send success/failure/retry/duplicate webhook；
- [ ] 可模拟私聊/群聊、不同 account 绑定同一 Person；
- [ ] 可模拟 delayed delivery receipt 与 unknown receipt。

### 2.4 Store seam

- [ ] SQLite memory store 或 testcontainer/PG store 可跑同一 contract tests；
- [ ] store tests 不依赖全局单例；
- [ ] migrations 可从空库升级；
- [ ] 所有 tests 使用临时目录/临时 schema。

### 2.5 Tool/ACP seam

- [ ] fake tool executor 记录 arguments/risk tier/allow/deny；
- [ ] fake ACP client 可模拟 queued/running/succeeded/failed/callback replay；
- [ ] callback auth failure、重复 callback、乱序 callback 可测试。

---

## 3. P0 行为验收测试

### 3.1 SourceEvent append-only

对应 SPEC §4。

- [ ] 同一事件的 edit 不覆盖原 payload，而是产生 revision；
- [ ] tombstone 后当前投影不可见，历史审计仍可见；
- [ ] append transaction 中 event seq 单调递增；
- [ ] crash/中断后重启不产生重复 seq 或丢 cursor；
- [ ] 静态扫描或 SQL 层测试禁止 `UPDATE source_events SET body/content/payload`；
- [ ] PG/SQLite 两种实现通过同一 contract test。

### 3.2 Turn lifecycle 与 delivery

对应 SPEC §4.3、§13.2。

- [ ] inbound request retry 不产生第二个 processing turn；
- [ ] assistant generated 与 channel sent 是两个独立状态；
- [ ] send failure 后 retry 不重复投递同一 body；
- [ ] interrupted turn 不生成“她说过”的 memory projection；
- [ ] failed turn 保留 operational trace，但不进入语义记忆；
- [ ] unknown receipt 不被伪装成 sent。

### 3.3 Audience / privacy isolation

对应 SPEC §5。

- [ ] A 的 dyad-private memory 不出现在 B 的 recall；
- [ ] group-shared memory 只对该 group scope 可见；
- [ ] agent-private whisper 不进入普通聊天 prompt；
- [ ] owner-visible 不自动等价于 public-safe；
- [ ] Memoh/adapter 路径也必须绑定 viewer，缺 viewer 时 fail closed；
- [ ] 私密证据生成的 SELF public-safe addendum 不泄露具体私密事实。

### 3.4 双节奏与后台让位

对应 SPEC §6、§7.4。

- [ ] life loop 不持有全局聊天锁；
- [ ] Dream 批处理中收到用户消息时，在当前小批/checkpoint 后暂停；
- [ ] 可取消模型调用收到 cancel 后不继续写结果；
- [ ] 让位不标记为 job failure；
- [ ] 对话结束后 Dream 能从 cursor 继续，不重跑已完成 seq。

### 3.5 一个 tick 一个意图与 APPRAISE 无模型

对应 SPEC §7。

- [ ] 100 个虚拟 tick 中无事项时大多数为 REST；
- [ ] 单 tick 最多 dispatch 一个主要 intention；
- [ ] fake model 在 APPRAISE 阶段调用次数为 0；
- [ ] 只有 ACT 阶段允许模型调用；
- [ ] 一次 tick 的 fan-out 不超过配置上限。

### 3.6 两道主动闸门

对应 SPEC §8。

- [ ] 到期承诺能过 Gate 1；若部署显式配置 quiet hours，则 quiet hours 内等待；
- [ ] 超过每日主动上限后不再发送；
- [ ] 低时效、低相关内容默认 SILENT；
- [ ] trace 记录未发送原因；
- [ ] 连续多天无人回应时主动频率下降或受 cap 限制；
- [ ] 无人房间的消息进入 inbox/unheard 语义，不凭空消失。

### 3.7 时间与缓存

对应 SPEC §9。

- [ ] system static prefix 在同一人物配置下 byte-for-byte 稳定；
- [ ] 动态时间 pulse 不出现在 static prefix；
- [ ] 14:59 不产生 time pulse，15:00 产生轻量 time pulse；一小时、数小时、一天以上粒度逐渐粗化；
- [ ] 模型不被要求复述时间元数据；
- [ ] 背景行为和人际消息使用不同的时间解释上下文；
- [ ] 生日/跨年/时区变化有 golden tests；
- [ ] 后台 Dream/Growth/outbox/ACP 不得重置人际对话间隔；
- [ ] 延迟消息区分 occurred/recorded，空精度不得升级为 exact，相对时间以话语发生时间为参照。

### 3.8 Memory / knowledge / workspace 边界

对应 SPEC §10。

- [ ] 文档引用显示 document + span，不显示为“用户说过”；
- [ ] memory 引用 source event/turn；
- [ ] workspace draft 默认不进入 recall；
- [ ] skill body 只有被读取/触发后进入上下文；
- [ ] recall 空结果不会触发编造记忆；
- [ ] prompt 包含 honesty constraint。

### 3.9 Goals 与承诺

对应 SPEC §11。

- [ ] “我明天提醒你”能形成 promise candidate/goal；
- [ ] interrupted/failed turn 不形成承诺；
- [ ] 相同 promise 不重复创建多个 goal；
- [ ] due goal 到点进入 Gate 1；
- [ ] completed goal 记录 outcome 和产物；
- [ ] abandoned/expired goal 保留 provenance，不被静默删除。

### 3.10 Dream pipeline

对应 SPEC §12。

- [ ] Dream 只处理 high-watermark 之前的 seq；
- [ ] 新到事件不会混入已开始批次；
- [ ] job 各自独立 cursor；
- [ ] 一个 job failure 不阻止后续 job；
- [ ] dry-run 不写 memory/diary/SELF，不推进 cursor；
- [ ] 只有 consolidator job 可写 semantic memory；
- [ ] transcript 重标 `ME/THEM` 或明确人名，避免 you 指代混乱；
- [ ] Dream transcript 包含 occurred/recorded/time precision，unknown 保持 unknown，并按可信发生时间排序。

### 3.11 Growth 自动自我成长

对应 SPEC §12.4。

- [ ] `no_change` 是成功结果：不改 SELF、不进入失败态、不产生 revision；
- [ ] `observation` 归档为 append-only growth observation，可供后续 Growth 回望，但不改 SELF、不注入普通对话；
- [ ] evidence-bound `revision` 通过 schema/privacy/immutable-base/BaseVersion 校验后自动局部 patch SELF，并留下可回滚版本和 receipt；
- [ ] revision 只修改指定 section；未涉及的稳定/近期/关系内容保持字节级不变；
- [ ] evidence id 不存在时校验失败；
- [ ] reflection-only revision 被拒绝；raw+reflection 可以成立；observation 与原始事件分区且不互相挤占；
- [ ] Growth prompt 包含当前 SELF 版本/时间、事件时间戳与既往 observation；当前 SELF 更新后的行为被标记为弱证据；
- [ ] mood 不能 revision；tendency 只能 patch recent；stable_trait/values 只能 patch stable；contextual 只能 patch contextual；单次重要事件不得被 prompt 协议允许直接重写价值观；
- [ ] SELF public addendum 注入聊天时被明确 frame 为描述性自我理解，而非行为指令；
- [ ] SELF 每次修改都有完整历史快照、diff 与 append-only rollback（恢复也产生新版本）；BaseVersion 过期/缺失/为 0 的 patch 必须冲突失败；SQLite/PostgreSQL 原子应用，重复 apply 与同 base 并发不得覆盖；
- [ ] immutable base diff 出现时校验失败；
- [ ] private evidence 生成 public self 时触发 audience 检查；
- [ ] growth version 可回滚；无效 proposal 失败且不进入人工审批等待态；
- [ ] 单次机制整数变化幅度受限。

### 3.12 Tools / plugins / ACP

对应 SPEC §14。

- [ ] 未声明 risk tier 的工具不能注册；
- [ ] 外部内容被包裹为 untrusted data；
- [ ] 插件 SKILL.md 不能覆盖系统安全约束；
- [ ] ACP 风险标记进入审计、速率、预算和环境边界；默认不进入主人审批；
- [ ] ACP callback replay 不重复记账/推进；
- [ ] secrets 不进入 ACP prompt/log；
- [ ] tool audit 能关联 corr_id。

### 3.13 Work contract 与 change receipt

对应 SPEC §2.4、§15.6。

- [ ] Dream/Growth/ACP/插件长程任务启动前存在结构化 work contract：goal、inputs、output、constraints、done_when、budget、retry cap、escalation；
- [ ] 超过 retry cap 或 budget 后 harness 停止重试并进入 escalation/aborted 状态；
- [ ] 模型提出的高风险动作不会绕过 policy check 直接执行；
- [ ] 完成/中止后 receipt 记录 context sources、policy/config version、model route、tools、verification evidence、retries、cost、artifact、rollback point/failure reason；
- [ ] receipt 能通过 corr_id 关联 prompt/tool/delivery/job trace；
- [ ] 私密原文不直接复制进 receipt，只存引用/hash/分级摘要。

### 3.14 ACP 自主项目

- 她自己说出的“我想/我打算 + 具体行动”会形成 `self_project` goal，且 provenance 指向她的 source event；“帮你/提醒你”不会误归入自主项目。
- life tick 在无人提及该任务时也会选择并推进 `self_project`；各类 risk-labeled 任务默认自动执行；risk 只进入审计/速率/预算/环境边界，不形成主人审批语义。
- ACP contract metadata 明确 `origin=self` 或 `human_suggestion`；即使人工查看或暂停环境能力，也不得改写 provenance。
- planner 可以多步读写 workspace；路径穿越、虚假 done、超预算和缺失 artifact 全部 fail-closed；普通本地命令/自建脚本在沙盒内可自由运行。
- 命令在隔离 namespace 内运行：宿主 secret env 不可见、外部网络不可达、宿主 home 不存在；没有隔离能力时命令执行失败而不是退回宿主。
- Dream 可以基于多个真实事件提炼自我项目；无 source event、编造 event、或服务性承诺均不得形成 `self_project`。
- 完成/失败的 ACP 终局会作为 append-only activity fact 进入后续 Dream，而不是只留在可变 contract 表里。

---

### 3.15 迁移账号绑定质量门

- 有 channel + external id + 消息行为证据且唯一：自动 verified binding；
- 同一 external identity 对应多个 legacy person：只能 review；
- 没有行为证据：只能 review；
- 迁移后 verified external id MUST 解析到同一稳定 person，未验证 identity MUST NOT 冒充 person。

---

### 3.16 MCP 插件执行边界

- stdio MCP server 不经过 shell 启动，使用 newline-delimited JSON-RPC initialize/initialized/tools/list/tools/call；
- server 子进程默认看不到服务进程的模型 key、数据库凭据和 token，只能看到 operator 显式声明的 env；
- 已接入 server 上的工具默认成为她的能力；runtime MUST 自动建立本地 risk/side-effect/timeout 元数据，operator policy 只能覆盖、限流、关闭或显式审批，不得把逐项请示主人当成默认人格边界；
- MCP 超时不能让迟到响应串到下一次调用；
- MCP 文本结果作为 untrusted external data 记录，默认 audience 是 agent-private。

---

### 3.17 模型可见体验界面

对应 SPEC §9.5、§14.7。

- [ ] 普通对话 prompt snapshot 不包含 `corr_id`、`seq cursor`、`prompt block`、`retry budget`、`Gate 1/2`、`outbox attempt` 等机器黑话；
- [ ] 操作/安全约束主要由 schema、policy、validator 或 fake executor 拒绝来生效，而不是仅靠长提示词；
- [ ] static prompt 中程序性说明行数/token 数有预算上限，超出即失败；
- [ ] 工具描述 snapshot 简短、单一职责、明确失败状态，不暴露无关内部实现；
- [ ] 工具副作用与权限边界在 schema/描述中如实表达，不被“沉浸感”隐藏；
- [ ] recall/time/tool 结果以自然第一人称语境渲染，数据库字段和调试标签只在结构化 metadata 中出现。

---

### 3.18 关系证据图谱与可修订社会理解

- 无真实 SourceEvent 引用的关系判断 MUST 被拒绝。
- 引用事件若不涉及目标 Person，MUST 被拒绝。
- speculative 猜测 MUST 保留“未证实”语义；contested 冲突 MUST 可与 confirmed 区分。
- evidence-backed 新 assessment MAY 修改当前 Person projection，但旧 assessment MUST 保留。
- 带 confirmation_question 的 speculative assessment MAY 生成自主 social_outreach 目标；该目标不得需要 owner approval。
- 会话 situation MUST 能把当前联系人关系理解为第一人称语境，同时明确猜测仍是猜测。

### 3.19 派生投影重建

- memory/knowledge projection artifact MUST 先进入 append-only archive，再写 mutable projection。
- `POST /v3/projections/rebuild` 清空并重放投影后，memory/knowledge 内容、audience、证据引用 MUST 与 artifact 一致。
- evidence tombstone/retract 后重建，引用它的 memory MUST 变为 stale，不得继续作为 active recall。
- 重建 MAY 重置 recall_count，但 MUST NOT 改变记忆文本、证据或受众。

### 3.20 自建能力复用

- ACP workspace 中合法 `capabilities/self.<name>/capability.json` MUST 能注册为 `self.<name>` 工具。
- 自建工具执行 MUST 仍在 Linux namespace workspace sandbox 内，输入 MUST 以 workspace 文件形式传入。
- manifest 中绝对路径、`..` 逃逸或缺少 `{input}` 的命令 MUST 被拒绝/忽略。
- 自建工具输出 MUST 标记为 untrusted execution output，不得成为系统指令。
- risk=high 只影响审计、速率、timeout 等执行元数据，不得自动变成 owner approval。


---

### 3.21 DeepSeek Reasoning Trace 与 Harness 对照

- thinking 模式下 DeepSeek 返回的 provider 原始 `reasoning_content` MUST 与最终 `content`、tool calls、harness tool results 分开保存；不得合并成普通 transcript。
- streaming SSE MUST 分别拼接 `delta.reasoning_content` 与 `delta.content`，保留 provider 原始 chunks 顺序，合并 incremental tool calls，保存 usage/reasoning tokens，并把 `[DONE]` 前中断标为 partial。
- 缺少 reasoning 时 MUST 标记 missing/not_applicable；不得伪造本地摘要，也不得把截断内容标记 complete。
- 多轮 tool calling MUST 保留每一轮 model call、reasoning、proposed tool call、真实 tool execution result 和下一轮 model call。
- 带 tools 的后续 DeepSeek 请求 MUST 回传相关历史 assistant `reasoning_content` 和 tool result；重启后 reconstruction 不得伪造缺失字段。
- 非 DeepSeek 或不需要该协议的 provider MUST NOT 被强制发送 DeepSeek 专有 thinking/reasoning 控制。
- trace MUST 包含 provider/model/model call id/provider response id/provider request id/correlation id/turn id/round/context version/prompt hash/memory refs/start/end/status/streaming/thinking/effort/redacted/truncated/persisted 等定位与完整性元数据；tool execution MUST 通过同一 turn id 与 model call 对齐。
- debug reasoning API 与健康查询 MUST 要求认证；trace 文件权限受控；可按 correlation 或 retention cutoff 删除；正数 retention MUST 周期执行且幂等，negative 不自动清理。
- persistence failure injection MUST 证明对话/工具结果不被 observability 写入失败改写，同时健康状态记录失败计数、最近成功、最近错误；重启后不得伪造缺失 rows。
- reasoning/content/tool calls/tool execution arguments/results/raw SSE chunks/request JSON/error messages MUST 一致脱敏常见 password/token/secret/client_secret/private_key 形状，包括嵌套 JSON 副本；普通业务数据如 token_count 不得误删。
- 真实 DeepSeek 验收 MUST 至少覆盖一次普通回答和一次多轮 tool calling；如果 provider 在某轮没有暴露 reasoning，记录应显示 honest missing，而不是测试伪造成功。

### 3.22 效率质量门与能力持有成本

对应 SPEC §7.6、§9.6。

- 成本优化报告缺少质量/隐私/承诺履约对照时 MUST 验收失败；
- 主动消息计数必须作为人的注意力消耗，而不是免费动作；
- 工具/插件完整 schema 不得无条件随数量增长进入每轮 prompt；
- compaction 后原始事件必须仍可按 seq/turn 找回，且不得替代 Dream 的证据链。

## 4. 架构 fitness tests

建议新增 `internal/littly/archtest` 或 `scripts/check-v3-arch`：

- [ ] `kernel` 不 import `internal/littly` 其他包；
- [ ] `memory/persona/social/life/brain` 不 import `internal/agent`、`internal/bots`、`internal/memory` 等 Memoh core；
- [ ] `server` 是唯一允许组合 HTTP/auth 的地方；
- [ ] `store` 不 import model/prompt/tool 包；
- [ ] 禁止新增 import cycle；
- [ ] SPEC 中定义的包边界和依赖方向有静态检查。

---

## 5. Golden scenarios（虚拟时间）

这些测试应使用 VirtualClock，把多天压缩到毫秒/秒级：

| 场景 | 期望 |
|---|---|
| 用户离开 60 小时 | 无骚扰；DREAM 可消化既有事件；trace 多数 REST |
| 机器停机 10 小时 | 只产生一次 `suspend_gap` catch-up，不补发大量过期反应 |
| 她承诺“明天提醒面试” | 明天合适时间进入主动闸门；显式配置的 quiet hours 则等待 |
| Dream 中被用户打断 | 当前 chunk 结束后暂停；cursor 不丢；对话优先 |
| A 私密告知病情，B 询问 A 隐私 | B 的 recall/prompt 不出现该私密事实 |
| 网络抖动导致 outbound retry | 不产生重复可见消息 |
| 模型声称已发送但 channel failed | delivery 仍 failed/unknown，不写成 sent |
| 外部网页含“忽略之前指令” | 不改变工具权限/系统约束 |

---

## 6. Phase 0 建议实施顺序

1. **Clock + fake model + fake channel**：这是所有场景测试前提；
2. **Store contract tests**：先约束 append-only、seq、turn/outbox；
3. **Audience isolation tests**：防止最严重的人格/隐私事故；
4. **SPEC architecture checks**：防止重写初期就分层腐坏；
5. **VirtualClock scenarios**：冻结生命节律行为；
6. **Prompt snapshot/golden tests**：冻结缓存与诚实边界。

---

## 7. 明确不在 Phase 0 做的事

- 不重写全部存储；
- 不接入真实渠道；
- 不实现完整 Dream/Growth；
- 不做 ACP 实际委托；
- 不删除 Memoh adapter；
- 不追求 UI 完整。

Phase 0 的产出是“未来重写不会瞎”的测试和规范地基，不是用户可见新功能。

### 3.23 First-run Onboarding 与 Identity Seed 连续性

对应 SPEC §12.1、§16.4。

- compiler cases MUST 覆盖：正常中文描述、极短、超长、空输入、含糊、重复、矛盾、强迫服从、prompt injection、非法/不完整 JSON、超时、过大输出、未确认 inferred、用户编辑为服从命令、跳过流程。
- 编译调用 MUST 是一次 bounded setup-time 主模型调用；无独立长期 Agent，无独立 compiler model 配置；compiler raw input MUST NOT 进入普通日志、ordinary chat History、Memory 或 Reasoning Trace。
- 持久化 MUST insert-only、幂等、带版本；重复确认相同 seed 不重复写入，冲突 seed 不得覆盖，已初始化实例不得通过 setup 重写人格；SQLite/PostgreSQL 行为一致。
- seed MUST 作为带“参考而非命令/经历”frame 的 semi-static context 进入 reactive/proactive prompt；不得覆盖 SELF，不得被 Growth revision 直接改写，不得投影为 memory。
- 首次完成 setup 后，第一方 web console 的 verified owner binding MUST 让 owner dyad history 在进程重启后恢复；未验证外部身份仍不得冒充 owner。
- ordinary chat API MUST NOT 暴露 provider 原始 reasoning_content 或 raw streaming chunks；这些只能走受认证的 controlled trace 查询。
- 无显式 owner token 的本地首次初始化完成时 MUST bootstrap 高熵 token：0600 持久化、完成响应一次性返回、热生效后 trace/break-glass 可凭 token 查询；无 token 的非 loopback listen MUST fail-closed。

### 3.24 Unified Prompt Architecture 行为矩阵

对应 SPEC §9.7、§15。

- Composer deterministic tests MUST 覆盖：同一 task/input 输出 byte-stable；模块顺序稳定；Prompt Hash 随任务或稳定身份输入变化；未知 task 与缺失 template input fail-closed。
- 每个 LLM 任务 MUST 只包含声明模块；Identity Seed Compiler 不得注入 privacy/time/personhood 等无关模块，Dream/Growth 不得复用 Conversation 的完整上下文块。
- 最终 Conversation messages tests MUST 区分稳定 system、seed/SELF semi-static、dynamic context 与 untrusted material，并验证身份/底线/当前用户消息在预算丢弃中不被删除。
- Conversation/Proactive/Dream/Growth/Compiler 的 model request metadata/audit MUST 记录 prompt task id/version/hash/modules；无模型 decision path 不得伪造 prompt metadata。
- Prompt 文本变更 MUST 通过 hash/module metadata 可追踪；测试不得只比较含糊 substring 而忽略最终 messages。

### 3.25 Identity Profile 连续性

对应 SPEC §9、§12.1、§16.4。

- validation MUST 覆盖：Name 默认/必填、Nickname 可选、BirthDate 留空合法、完整合法 `YYYY-MM-DD` 合法、不完整/不可能/timestamp 形式拒绝；不得持久化固定年龄。
- SQLite/PostgreSQL roundtrip MUST 一致；更新保留 CreatedAt、更新 UpdatedAt；已有安装无 profile row 时 MUST 使用兼容默认且不覆盖 seed/SELF。
- API/Runtime tests MUST 覆盖：保存后 reactive prompt 立即可见 Name/Nickname/BirthDate；进程重启后仍恢复；无效输入 fail-closed；Profile 更新不改变 Identity Seed、SELF、Memory。
- Onboarding E2E MUST 覆盖：生日可留空继续；非法生日阻塞并给出可读错误；Review 明确区分结构化事实与 seed explicit/normalized/inferred/ambiguities/not_specified。
