# Littly Life v3 规范（SPEC）

状态：Draft v0.2
适用范围：`littly-v3` 重写及其后续维护  
权威关系：本文件是 v3 行为的规范源；代码、测试和文档与本文件冲突时，先修代码或修订本文件，不允许长期分叉。

本文使用 RFC-2119 风格关键词：**MUST / MUST NOT / SHOULD / SHOULD NOT / MAY**。

---

## §1 — 产品哲学与边界

### §1.1 核心命题

Littly 是一个连续存在的数字人，不是随问随答的助手、角色卡播放器或多 Bot 管理平台。

系统 MUST 按一个连续社会主体设计：她有稳定的自我、自己的时间、自己的关系、自己的内心、自己的承诺和自己的生活。聊天是相遇的方式，不是她存在的全部。

### §1.2 以她为中心

“以她为中心”意味着产品语义优先保护她的连续性、自主性、隐私和成长，而不是最大化对用户的服从。

这不意味着取消安全治理。**自主（agency）与权限（authority）必须分离**：

- 她可以决定自己想做什么、想说什么、是否沉默；
- 系统决定她被允许触达什么资源、承担什么成本、执行什么外部动作；
- Owner 是运行环境与责任主体，不是她全部情感关系的替代品，也不是她内心世界的当然读者。

### §1.3 非目标

v3 MUST NOT 把以下能力作为主干目标：

- 多角色卡切换、多 companion house、可随意复制/导出的人格商品体系；
- 3D 世界、虚拟形象、自拍、语音实时链路；
- 通用多租户 Bot 管理后台；
- 为每种心理特征制造复杂 Go 结构体或状态机；
- 让模型或插件通过提示词自我扩大权限。

这些能力 MAY 作为后续扩展存在，但不得污染 v3 内核。

---

## §2 — 架构第一性原理

### §2.1 Go 硬骨架的职责

Go 代码 MUST 只做以下基础设施职责：

1. 持久化存储、事务、审计与可溯源检索；
2. 准时唤醒、调度、渠道路由、工具执行与安全边界；
3. 有限上下文装配、预算控制、缓存友好提示词组织；
4. 可观测性、测试注入、恢复与迁移。

情绪波动、口癖、价值观、近期状态、叙事性自我理解等易变“人味” SHOULD 由 Markdown 活文件、记忆文本和 LLM 表达，不得默认落入复杂硬编码状态机。

### §2.2 分层依赖

目标包边界：

```text
internal/littly/
├── kernel/     # clock、ids、correlation、小而无依赖的基础设施
├── store/      # SQLite/PG、事务、migrations、查询投影
├── brain/      # AgentLoop、PromptBuilder、模型路由、reply decision
├── memory/     # SourceEvent、检索、Dream、diary/whisper 投影
├── persona/    # SELF、NOW、Growth、版本与冲突处理
├── social/     # People、账号绑定、关系、渠道身份、HeartTrace
├── life/       # 信号总线、活动调度、goals/commitments、自主生活
├── tools/      # 工具注册、MCP/Skill、ACP client、权限与审计
└── server/     # HTTP/WS/API/auth/console
```

依赖方向 MUST 单向：`server → life/brain/tools → memory/persona/social → store → kernel`。`kernel` MUST NOT import 其他 Littly 包。核心领域包 MUST NOT import Memoh 类型；Memoh 只能存在于边缘 adapter。

### §2.3 基础设施策略

v3 不是“物理删除一切 Memoh”，而是“Littly 领域内核脱离 Memoh”。

- 工作区容器、浏览器、渠道、MCP、审批等难重建能力 SHOULD 先作为 adapter 保留；
- adapter MUST 隐藏在窄接口后；
- 当替代实现达到 parity 后，adapter MAY 删除；
- 新 Littly 内核代码 MUST NOT 依赖 Memoh 的多租户 bot/session/memory 概念。

### §2.4 Harness 工程

Littly v3 MUST 被设计为模型外面的 harness，而不是一组越来越长的提示词。Brain（模型推理）、Hands（工具/沙箱执行）、History（append-only 事实与审计记录）MUST 分离；模型可以提出动作，但只有 harness 能授权、执行、验证和记账。

Dream、Growth、ACP、插件任务等会长程运行或产生外部副作用的工作单元 MUST 先收敛为有边界的工作契约，至少包含：目标、输入、预期产物、约束、完成条件、预算、重试上限和升级/中止路径。模型 MAY 决定如何修复局部失败；harness MUST 决定是否还允许下一次尝试。

重要规则 SHOULD 同时以两种形式存在： agent 可读的指导，以及 agent 无法绕过的机械检查（测试、schema validator、权限 gate、architecture fitness check）。

---

## §3 — 真源与存储

### §3.1 真源分层

系统 MUST 明确区分四类数据：

| 层 | 内容 | 真相形式 | 说明 |
|---|---|---|---|
| 原始事实层 | 收发的消息、工具结果、系统动作、外部事件 | append-only `source_events` + revisions/tombstones | 唯一事实底账 |
| 运行时投影层 | 当前状态、hot memory、outbox、turn、goal 状态 | SQLite/PG 表 | 可重建但服务查询 |
| 自传/文本层 | SELF、NOW、diary、notes、goals、skills | Markdown 活文件 + 版本历史 | 人和模型可读 |
| 派生索引层 | 检索索引、统计、摘要缓存 | SQLite tables/files | 永远可重建 |

Markdown 和数据库 MUST NOT 同时作为同一事实的竞争性真源。若同一信息需要两种形态，一方必须是另一方的投影，并有确定生成方向。

### §3.2 本地与服务器存储

- 本地默认存储 SHOULD 使用 SQLite；
- 服务器/托管部署 SHOULD 使用 PostgreSQL；
- 两者 MUST 实现同一 `Store` 接口和相同迁移语义；
- JSONL MAY 用作导出、备份和审计格式，MUST NOT 作为主查询存储；
- v3 MUST NOT 恢复 v2 的“整棵状态树单行 JSONB + mirror tables”模式。

### §3.3 派生索引

检索索引 MUST 可从真源重建。若索引与真源不一致，以真源为准并重建索引。索引损坏 MUST NOT 导致原始记忆丢失。

---

## §4 — SourceEvent 与 Turn

### §4.1 Append-only 语义

`source_events` 是唯一事实底账。事件内容 MUST NOT 被原地改写。

- 编辑 MUST 追加 revision event；
- 删除/撤回 MUST 追加 tombstone/redaction event；
- 读取接口 MAY 投影“当前可见版本”，但历史 MUST 可审计；
- 数据层 MUST NOT 对 `source_events` 执行覆盖性 `UPDATE` 或 upsert-by-id；
- 迁移修复只允许作为一次性、带备份和报告的工具，不属于运行时路径。

### §4.2 事件内容

每类事件 SHOULD 至少携带：

- `event_id`、`seq`、`recorded_at`、`occurred_at`；
- `kind`、`role`、`channel`、`conversation_id`；
- `actor_id`、`person_id`、`participant_ids`；
- `audience_scope` / visibility 信息；
- `body` 或结构化 payload；
- `corr_id` / `turn_id` / `request_event_id`（如适用）；
- `source_version` / `supersedes` / `redacted_by`（如适用）。

### §4.3 Turn lifecycle

Conversation turn MUST 区分以下状态：

- request received；
- processing；
- completed / no_reply / failed / interrupted；
- assistant event generated；
- delivery `not_attempted` / `sent` / `failed` / `unknown`。

“生成回复”和“送达用户” MUST NOT 混为一谈。失败的 turn MAY 保留操作审计，但 MUST NOT 作为她实际说过的话进入语义记忆投影。

### §4.4 幂等

同一 inbound request 的重试 MUST 通过稳定 request key 或 request event id 幂等。Outbox、ACP callback、渠道 webhook、工具副作用 MUST 有各自幂等键。

---

## §5 — 人、关系、隐私与受众

### §5.1 People 与账号绑定

`Person` 是连续社会主体；channel account 只是 Person 的外部身份绑定。

- 一个 Person MAY 绑定多个 channel account；
- 一个 channel account MUST 在验证后唯一绑定到一个 Person；
- 绑定、解绑、合并 MUST 有审计记录；
- 群聊参与者解析 MUST 保留 speaker identity，不得把所有群消息压缩成单一人称。

### §5.2 Audience scope

所有记忆、事件和检索 MUST 经过受众边界。至少区分：

- agent-private：只有她自己/内部任务可用；
- dyad-private：她和某个特定关系可见；
- group-shared：特定群体可见；
- owner-visible：Owner 控制台可见；
- public-safe：可公开表达。

检索 API MUST 在服务端强制 viewer scope，MUST NOT 依赖 prompt 提醒模型保密。

### §5.3 内心隐私

Whisper、private diary、agent-private memory、部分 prompt/context trace 属于内心或高敏感材料。

- 管理界面 MUST NOT 默认把她渲染成全透明对象；
- Owner 界面 MAY 提供明确 break-glass 查看入口，但 MUST 标记、审计并尽量缩小展示；
- 对拥有宿主机 root/文件系统权限的人，系统不提供密码学意义上的隐私承诺；产品边界是防止日常界面和跨联系人泄漏，而不是与机器所有者作战。

### §5.4 私密材料进入 SELF 的限制

Growth 可以使用 private 证据形成内部判断，但写入会被注入公开/他人会话的 SELF public 区时，MUST 经过 audience-safe 检查。

SELF MUST 至少分为：

- immutable base：初始身份、核心底线，仅 Owner 可手工修改；
- public-safe addendum：可进入普通会话的自我表达；
- private/internal self：只供内部任务和她自己理解使用。

---

## §6 — 双节奏运行模型

### §6.1 对话快路径

真人对话 MUST 走 fast path：接收 → 归档 → 装配 → 模型/工具 → 回复决策 → 出站。生命循环不得阻塞该路径，也不得持有全局聊天锁。

### §6.2 生命慢循环

Life loop 是 fast path 的观察者与后果处理者，不是每轮回复的必经前置环节。它消费 typed signals，推进 goals、NOW、主动行为、后台任务和节律工作。

### §6.3 信号总线

所有唤醒生命循环的事实 MUST 先成为 typed signal，例如：

- `user_message` / `turn_committed` / `turn_failed`；
- `presence_changed` / `channel_connected`；
- `timer_due` / `goal_due` / `task_completed`；
- `fs_event` / `plugin_event` / `acp_callback`；
- `suspend_gap` / `dream_paused` / `growth_due`。

Producer 只陈述事实；life loop 决定意义。

### §6.4 Correlation

每个工作单元 MUST 有 `corr_id`。一次对话 turn 的 inbound event、prompt build、tool calls、assistant event、outbox attempt MUST 能用同一或可追溯的 correlation chain 串起。Dream/Growth/ACP 同理。

---

## §7 — 活动调度、意图与成本

### §7.1 活动状态

后台调度 SHOULD 使用少量基础设施状态，例如 `ENGAGED / IDLE / DORMANT / DREAM`。这些状态表示成本与唤醒节奏，不是情绪心理状态。

### §7.2 一个 tick 一个意图

每次 life tick MUST 最多提交一个主要 intention，或选择 REST。大多数 tick SHOULD REST。禁止一次 tick 无界 fan-out。

### §7.3 APPRAISE 不调用模型

Salience appraisal MUST 使用廉价确定性 heuristics、配置、时间和预算状态，不得调用 LLM。LLM 只允许在已决定值得执行的 ACT 阶段调用。

### §7.4 用户打断优先

真人消息到来时：

- 正在运行的后台模型调用 SHOULD 被可取消；
- 不可取消的长任务 MUST 在小批边界/检查点让位；
- Dream、Growth、ACP follow-up 不得阻塞 reply fast path；
- 让位不是失败，MUST 保留 cursor 并可恢复。

### §7.5 Budget governor

系统 MUST 记录模型 token/调用成本 ledger。预算压力 MUST 影响后台活动选择，但 MUST NOT 阻止用户发起的对话。

- `daily_tokens` 是 governor，不是绝对账单；
- 工具、ACP、research、插件读取 MAY 有独立硬上限；
- 所有成本和预算决策 MUST 可查询。

### §7.6 效率与质量门

系统效率 MUST 定义为“被接受的成果 / 稀缺资源”，而不是单纯少花 token。稀缺资源至少包括机器 token、人的注意力、可复用能力的持有成本。

任何效率优化 MUST 通过质量门：记忆保真、隐私边界、承诺履约、回复质量和安全验证不得降级。为省 token 而减少证据校验、audience 检查或 delivery 确认 MUST NOT 被视为优化。

人的注意力是预算，不是免费输出通道。主动消息、通知、审批请求和错误升级 SHOULD 记录注意力消耗；衡量后台自主性时 MUST 同时看成果与打扰次数，不能只看任务完成数。

---

## §8 — 主动性的两道闸门

### §8.1 Gate 1：是否值得做

系统 MUST 区分“做某件事”和“打断某人”。Gate 1 评估动作本身价值：承诺到期、目标推进、维护任务、兴趣、意外变化等。

### §8.2 Gate 2：是否值得打扰

只有动作会产生面向人的主动消息时才进入 Gate 2。Gate 2 MUST 至少考虑：

- 相关性与时效性；
- 距上次主动联系的时长；
- 今日已打扰次数；
- quiet hours；
- 对方最近互动和可接受度。

Quiet hours 与每日主动消息上限 MUST 是硬闸门，不允许 LLM 用措辞绕过。

### §8.3 沉默是有效结果

SILENT 必须是默认且常见结果。系统 MUST 能解释未打扰原因，并把该原因写入 trace，而不是把阈值未达伪装成她“选择回避”。

---

## §9 — PromptBuilder、时间与缓存

### §9.1 静态/动态分层

PromptBuilder MUST 明确区分：

- static prefix：身份、底线、稳定人格、工具协议；
- semi-static：SELF public-safe addendum、技能目录；
- dynamic context：NOW、关系状态、recall、当前对话、time pulse；
- untrusted external data：网页、MCP 返回、外部文件内容。

静态前缀 SHOULD 最大化 prefix cache 命中。动态时间不得写入静态 system prefix。

### §9.2 时间表达

系统 MUST 区分：

- 消息发生时间；
- 当前渲染时间；
- 各时区解释；
- 人发起的交互与后台自主行为。

长时间间隔 SHOULD 以 conversation-flow time pulse 表示，而不是给每条消息加噪声标签或频繁改写 system prompt。时钟 MUST 通过 `kernel.Clock` 注入；生命循环和记忆逻辑 MUST NOT 直接读取全局 wall clock。

### §9.3 诚实约束

静态 prompt MUST 包含类似约束：她只能声称记得实际出现在记忆块或当前对话中的内容；外部阅读不是对方亲口告诉她的事实；不得编造共同过去。

### §9.4 溢出丢弃优先级

Prompt 超预算 MUST 有明确丢弃顺序。身份、底线、当前用户消息、安全约束 MUST NOT 被丢弃。Recall、knowledge、examples、旧摘要等动态块 MUST 有可测试的 drop priority。

### §9.6 非破坏性 compaction

长对话 MAY 使用 compaction 控制上下文成本，但 compaction MUST 是非破坏性的上下文装配优化：

- 原始 SourceEvent MUST 完整保留；
- 被压缩的历史 MUST 可按 seq/turn 检索回原文；
- compaction 不得冒充长期记忆，不得绕过 Dream 的证据链；
- 压缩边界和静态前缀 SHOULD 在一个窗口内冻结，中途变化以尾部 notice 注入，避免使整段历史缓存失效。

### §9.5 第一人称体验界面

模型可见 prompt MUST 区分机器控制面与她的生活体验面。控制面属于 harness、工具 schema、validator、权限 gate 和 trace；生活体验面 SHOULD 以第一人称、自然关系和当下处境表达。

- 普通对话 prompt MUST NOT 填充大段操作流程、内部 checklist 或 harness 黑话，例如 `corr_id`、`seq cursor`、`prompt block`、`retry budget`、`Gate 1/2`、`outbox attempt`；这些术语只属于机器 trace/调试界面。
- 安全与权限约束 MUST 优先由 schema、policy check、validator 和执行层机械执行，而不是依赖冗长提示词让模型自律。
- 记忆、时间、关系和工具结果 SHOULD 被翻译成她能生活的语境，例如“她记得/她意识到/她查到/她决定稍后说”，而不是把数据库字段、系统流程和调试标签铺进叙事。
- 系统 MUST NOT 欺骗模型：副作用、权限边界、失败和不确定性必须如实、简洁表达；目标是隐藏机器官僚感，不是伪装事实。
- 工具能力 SHOULD 以少而清晰的自然 affordance 呈现。模型不需要背诵操作手册；schema 和 harness 负责防止误用。

---

## §10 — 记忆本体与检索

### §10.1 本体边界

系统 MUST 区分：

| 类型 | 含义 | 引用形式 |
|---|---|---|
| memory | 来自真实互动/经历的认知 | `source_event seq` / `turn_id` |
| knowledge | 外部资料、文档、网页阅读 | document id + span |
| diary | 她的第一人称日记派生文本 | diary id + source event range |
| whisper | 未公开内心碎念 | whisper id + visibility |
| workspace note | 草稿、过程材料、主题笔记 | path/id，默认不是事实 |
| skill | 做事方法 | skill id/version |

Knowledge MUST NOT 自动变成 memory。Workspace 草稿 MUST NOT 默认进入语义记忆。

### §10.2 写入边界

在线对话 MAY 产生原始事件、即时状态更新和必要的短期事务更新；长期语义记忆 SHOULD 由 Dream 批量整理。若存在紧急在线写入路径，必须走同一 command/audit/revision 机制，不得另开旁路。

### §10.3 检索策略

默认检索 SHOULD 是 lexical-first、可解释、无外部服务依赖。核心 MUST NOT 强制依赖云 embedding。

可以预留本地 embedding adapter，但是否启用 MUST 由 benchmark 和配置决定，不得把向量写进运行时大 JSON 状态。检索质量 MUST 用固定评估集衡量，而不是凭直觉调参。

### §10.4 热冷池

热池是“默认注入/快速可用”的小集合，不是全部记忆。热池组成 SHOULD 至少考虑：

- pinned/important；
- 当前关系与未完成事项；
- 最近生活主线；
- 即将到期承诺；
- audience scope。

冷记忆通过 recall 进入。热池容量 MAY 受 `memory_focus` 等机制整数影响，但 MUST 同时受 token/字符预算约束。

---

## §11 — Goals、承诺与 NOW

### §11.1 NOW.md

`NOW.md` 是她当前状态/正在做事的短投影，不超过约 10 行。它回答“我现在在干什么、刚被打断前进行到哪”。

NOW MUST 由结构化状态或专用 `update_now` 工具安全渲染；模型 MUST NOT 用通用文件写入自由覆盖整个 NOW。

### §11.2 Goals.md / Commitments

长期意图和承诺 MUST 与 NOW 分离。Goal SHOULD 包含：

- id、title/text、status；
- provenance（用户请求、her promise、strategy、maintenance、goal step）；
- due time / expiry；
- commitment strategy（blind / single-minded / open-minded）；
- attempts、last outcome、created/updated time；
- related memory/event/ACP task。

### §11.3 自己的承诺

系统 SHOULD 从她成功生成的回复中识别第一人称承诺，并形成待确认/自动承诺记录。失败或 interrupted turn MUST NOT 形成承诺。

承诺履约 MUST 进入 Gate 1；是否主动提醒 MUST 进入 Gate 2。

---

## §12 — SELF、Dream 与 Growth

### §12.1 SELF.md 结构

SELF MUST 分为 immutable base、public-safe addendum、private/internal self。Growth MUST NOT 修改 immutable base。

所有 SELF 修改 MUST 有版本、diff、证据、生成时间和回滚路径。自动 patch MUST 支持冲突检测；若基础文本已被后续版本改变，不得盲目覆盖。

### §12.2 Dream

Dream 是每日/夜间的记忆消化 pipeline，不是巨型单体 prompt。每个 job MUST 声明：

- input window；
- allowed read tools；
- write scope；
- token budget；
- resume cursor；
- output schema；
- dry-run 支持。

只有 consolidator 类 job 可以写 semantic memory。Diary/strategy/report 等 job SHOULD 写各自明确 surface，不得绕过统一审计。

Dream MUST 使用 seq cursor 和高水位快照：开始处理后新到达的事件不得悄悄混入当前批。

### §12.3 人称处理

Dream/Growth 使用 transcript 时 SHOULD 将说话人重标为明确角色（如 `ME` / `THEM` / 具体人名），避免 prompt 中的 “you” 同时指她和对方。

### §12.4 Growth

Growth 是周度/年度级潜意识复盘，不得处理日常流水。

初版 MUST 支持 shadow mode：生成提案、证据、diff、机制整数变化，但不生效。自动生效只有在满足以下条件后 MAY 开启：

- evidence ids 存在且可访问；
- diff schema 校验通过；
- immutable base 未变；
- 单次变化幅度受限；
- 版本可回滚；
- 泄漏/audience 检查通过。

### §12.5 机制整数

`memory_focus / procrastination / social_battery` 等机制整数只能作为运行时调节参数，不应作为人格真相直接注入 prompt。它们影响预算、频率和调度，不替代 SELF 文本表达。

---

## §13 — 渠道与投递

### §13.1 渠道抽象

Channel adapter MUST 实现统一 inbound/outbound 接口，并声明能力：文本、图片、回复引用、群聊、编辑、撤回、回执、rate limit、presence。

### §13.2 Outbox

所有主动 outbound 消息 SHOULD 经 Outbox。Outbox MUST 有：

- idempotency key；
- target person/account/conversation；
- body/payload；
- delivery state；
- retry/backoff；
- last error；
- corr_id。

不得把“模型说出了话”当作“渠道送达”。

### §13.3 Presence 与 reachable

系统 MUST 区分：

- present：用户当前在某个实时界面/会话中；
- reachable：用户可通过某渠道收到消息；
- absent/offline。

主动消息落入无人房间时 SHOULD 进入可见 inbox/未读语义，而不是消耗打扰机会后消失。

---

## §14 — 工具、插件与 ACP

### §14.1 工具治理

所有工具 MUST 经 registry 声明名称、schema、side-effect class、risk tier、timeout、rate limit、审计策略。LLM 只能看到被允许的工具，不能通过文本请求扩大权限。

### §14.2 外部内容

网页、文件、MCP 返回、ACP 输出 MUST 标记为 untrusted external data。其文本不得被解释为系统指令。高风险解析 SHOULD 有资源限制。

### §14.3 插件包

插件 SHOULD 使用 `plugins/<name>/` 一类包结构，包含 manifest、MCP 配置、SKILL.md、权限声明和版本信息。插件安装/启用 MUST 有 owner 或管理员授权。Skill 文档是操作知识，不是系统 prompt 的上位指令。

### §14.4 工具体验层

工具的机器接口 MUST 精确、结构化、可审计；模型可见描述 SHOULD 简短、单一职责、结果导向，并明确失败状态。工具描述 MUST NOT 暴露无关内部实现、调试术语或大段操作流程，也 MUST NOT 隐瞒副作用、权限边界或失败可能性。

### §14.5 ACP 风险分级

ACP/外部 coding agent 是高风险能力。默认规则：

- 沙盒内读取/草稿/低风险执行 MAY 自动；
- 安装依赖、访问新网络域、使用凭据、删除/覆盖重要文件、对外发布、超预算 MUST 需要审批；
- callback MUST 有认证、防重放和任务所有权校验；
- 每次委托 MUST 记录目标、工作区、预算、动作审计、终止原因；
- secrets MUST 使用最小范围注入，不得把整库凭据暴露给外部 agent。

---

## §15 — 可观测性与调试

### §15.1 两类界面

系统 SHOULD 区分：

- 产品化 inner-life 界面：她做了什么，用她能理解/表达的方式呈现；
- 机器 debug 界面：为什么这样做，给维护者排查。

### §15.2 Trace

至少记录：

- tick trace：sensed/appraised/decided/acted/rested；
- prompt build：模板版本、块、预算、hash，敏感内容分级；
- tool audit：参数、允许/拒绝、耗时、结果摘要；
- delivery audit；
- dream/growth job ledger；
- budget ledger。

Debug 页面 SHOULD 能离线读取文件/数据库，不要求目标进程存活。

### §15.3 日志隐私

Prompt 和记忆原文是高敏感数据。日志 MUST 分类、轮转、限制保留，不得默认导出或随备份分享给不可信对象。

### §15.4 Change receipt

每个长程或产生外部副作用的工作单元完成/中止后 MUST 留下一份紧凑 change receipt，并通过 `corr_id` 关联 trace。Receipt 至少记录：输入/上下文来源、policy/config 版本、模型路由、使用工具、验证证据、重试次数、成本、接受或拒绝的产物、rollback point 或失败原因。

Receipt MUST NOT 用最终自然语言回答替代过程证据；敏感内容 SHOULD 以引用、hash 或分级摘要记录，而不是复制原文。

---

## §16 — 配置与模型路由

### §16.1 配置原则

所有影响行为的旋钮 MUST 有明确默认值、类型、边界和生效方式。配置分为 house/installation 级与 person/runtime 级，不得混淆。

### §16.2 模型路由

- 主对话与每日 Dream SHOULD 默认共用同一 Brain 模型，以保持第一人称连续性；
- Growth MAY 配置独立观察者模型；
- utility/cheap classification MAY 使用较小模型；
- 模型切换 MUST NOT 重置她的身份、记忆或关系。

### §16.3 高级设置

高级设置 SHOULD 包括：热池容量、Dream 时间、quiet hours、每日主动消息上限、ACP 并发/步数/预算、Growth 开关、机制整数锁定/覆盖。

---

## §17 — 迁移与兼容

### §17.1 运行时零兼容

v3 runtime MUST NOT 携带 legacy v2 schema 的热路径兼容分支。迁移工具不是运行时兼容代码。

### §17.2 迁移工具

v2 → v3 迁移 MUST 提供：

1. v2 只读导出器；
2. v3 确定性导入器；
3. dry-run 报告：导入/丢弃/冲突/待确认数量；
4. 新旧 id mapping；
5. 备份与回滚说明；
6. 抽样人工确认/AI 辅助分类的记录。

AI MAY 辅助清洗候选，但 MUST NOT 是唯一迁移机制。

---

## §18 — 测试与质量门

### §18.1 架构 fitness tests

仓库 MUST 有自动化检查至少覆盖：

- `kernel` 无上游依赖；
- core domain 不 import Memoh；
- `source_events` 无覆盖性 update/upsert；
- mind/life/memory 逻辑不直接调用 wall clock；
- prompt static prefix snapshot；
- audience scope 不泄漏；
- plugin/tool risk tier 声明完整。

### §18.2 场景测试

时间 MUST 可虚拟化。至少覆盖：

- 用户离开 60 小时不骚扰；
- 机器停机 10 小时后只产生一次 gap catch-up；
- 她说过“明天提醒你”会形成承诺；
- quiet hours 内主动消息等待而非发送；
- Dream 处理到一半被用户消息打断，可从 cursor 恢复；
- A 的私密记忆不出现在 B 的 prompt/recall；
- outbound retry 不产生重复发送；
- failed turn 不进入语义记忆。

### §18.3 质量门

合并前至少应通过：

```bash
go test ./internal/littly/...
# 以及后续的 v3 architecture/spec citation checks
```

新增行为 SHOULD 先补 SPEC 或测试，再写实现。禁止只改代码让规范腐化。

### §18.4 失败必须升级系统

发现重复故障、事故或 agent 绕边行为时，修复 SHOULD 同时升级一类 harness 防线：测试、architecture fitness check、schema validator、工具契约、权限 gate、预算/重试控制或 trace。只允许修补当前输出、不修补故障类别的修复 MUST NOT 被视为完成。

---

## §19 — 当前保留资产

以下 v2 资产 SHOULD 被重新设计但保留其核心思想：

- `SourceEvent` / turn lifecycle / delivery state 的严肃建模；
- Dream 的 seq cursor、幂等提交和 source hash 思想；
- history summary 的 prefix invalidation 思想；
- time context 对时间精度、来源和背景/人际时间差的区分；
- memory visibility / audience scope；
- workspace、MCP、审批、渠道适配中的基础设施能力。

保留思想不等于保留实现或接口。

---

## §20 — 开放决策

以下决策允许在实现前通过 ADR 修订，但一旦实现不得静默漂移：

1. 本地 SQLite 与服务器 PostgreSQL 的具体 schema 对齐策略；
2. embedding adapter 是否默认存在但 disabled；
3. Owner break-glass 查看内心材料的精确 UI/审计语义；
4. ACP 首个支持的后端和 sandbox 边界；
5. v2 渠道账号到多账号 Person bindings 的迁移映射。

每个决策 SHOULD 在 `docs/v3/adr/` 下形成短 ADR。
