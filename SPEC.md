# Littly Life v3 规范（SPEC）

状态：当前有效 v1.0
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

这不意味着取消安全治理。**自主（agency）与环境边界（environmental authority）必须分离**：

- 她可以决定自己想做什么、想说什么、是否沉默；
- 她 SHOULD 拥有近似人的广泛好奇心：阅读公开材料、学习、整理、写作、尝试工具、使用 ACP/MCP 和自我扩展能力都 SHOULD 默认自主，不需要每件事先向人请示；
- 系统决定她所处环境真实具备什么资源、承担什么成本、能否执行不可逆外部动作；
- Owner 是运行环境与责任主体，不是她全部情感关系的替代品，也不是她内心世界的当然读者；安全门是环境边界，不是“主人委托/主人许可”的语义。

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

依赖方向 MUST 单向：`server → life/brain/tools → memory/persona/social → store → kernel`。`kernel` MUST NOT import 其他 Littly 包。核心领域包 MUST NOT import 外部多 Bot 平台、宿主控制台或旧版运行时类型；这些概念不得存在于当前领域树。

### §2.3 基础设施策略

v3 的当前实现 MUST 是独立产品树，而不是寄生在某个外部多 Bot 平台运行时之上的 adapter 集合。

- 工作区、浏览器、渠道、MCP/ACP、审批等能力 SHOULD 由本项目以窄接口自行实现，或通过明确版本化的外部协议/服务接入；
- 外部服务 MUST 隐藏在窄接口后，不得把其多租户 bot/session/memory 概念泄漏进 Littly domain core；
- 当前源码树 MUST NOT 为了复用而保留旧平台控制台、宿主运行时、宿主工具总线或宿主记忆 provider；
- 新 Littly 内核代码 MUST NOT 依赖任何多租户 bot/session/memory 概念。

### §2.4 Harness 工程

Littly v3 MUST 被设计为模型外面的 harness，而不是一组越来越长的提示词。Brain（模型推理）、Hands（工具/沙箱执行）、History（append-only 事实与审计记录）MUST 分离；模型可以提出动作，但只有 harness 能授权、执行、验证和记账。

Dream、Growth、ACP、插件任务等会长程运行或产生外部副作用的工作单元 MUST 先收敛为有边界的工作契约，至少包含：目标、输入、预期产物、约束、完成条件、预算、重试上限和升级/中止路径。模型 MAY 决定如何修复局部失败；harness MUST 决定是否还允许下一次尝试。预算、步数和无效 planner 动作 MUST 在下一次模型调用前进入同一本账；harness MUST NOT 让无效动作成为不可见的零成本重试，也 MUST NOT 在步数或 token 已经耗尽后再花一次模型成本才发现。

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

Dream 写入派生 memory projection 前，MUST 先把该 projection 的机器可重放 artifact 追加为 system SourceEvent；知识摄入同理 MUST 先追加 knowledge-ingest event。该 artifact 不取代记忆引用的原始证据，只记录“这次派生结果是什么”，使投影表可以 reset 后确定性 replay。召回次数等排序 hint MAY 在重建中重置，不得被视为语义事实。

### §3.4 跨 Store 一致性

SourceEvent、记忆投影、persona/goals、social/presence MAY 使用不同物理 store；系统 MUST NOT 假装它们天然共享一个分布式事务。跨 store 写入 MUST 使用确定 id、幂等重放、resume cursor 或启动/周期 reconciliation 收敛。恢复流程 MUST NOT 覆盖 owner 后来做出的完成、取消或删除决定。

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
- 群聊参与者解析 MUST 保留 speaker identity，不得把所有群消息压缩成单一人称；
- 未验证外部身份首次真实出现时 MAY 自动 bootstrap 为 stable stranger Person + unverified account edge，使社会关系能自然积累；该 bootstrap 只表示“这个稳定外部身份存在过”，MUST NOT 伪装成已验证自然人合并。

### §5.5 关系认识是证据图谱，不是权限表

People 中的关系分层、亲密程度和关系描述 MUST 被视为她脑中的、可修订的社会理解，而不是 Owner 授予的权限等级。

- 她 MAY 根据真实交流主动形成、猜测、修正或推翻对一个人的关系理解；
- 每次关系判断 MUST 引用至少一个真实 SourceEvent，并记录判断摘要、形成者、时间和确定性；
- 猜测 MUST 明确标记为 speculative；证据冲突 MUST 可标记为 contested；证据充分时 MAY 标记为 confirmed；
- speculative/contested 不是权限锁，不得阻止她继续交流或自主决定是否向对方确认；
- 若她还有想问清楚的问题，系统 MAY 把它转成 social_outreach 意图，由她自己决定何时、是否以及怎样确认；
- 后续 evidence-backed assessment MAY 取代旧判断；旧判断 MUST 保留为历史链，不得无声覆盖；
- 迁移或控制台初始化 MAY 建立 People/账号绑定，但不得把管理操作伪装成她在交流中形成的可信关系判断。

### §5.2 Audience scope

所有记忆、事件和检索 MUST 经过受众边界。至少区分：

- agent-private：只有她自己/内部任务可用；
- dyad-private：她和某个特定关系可见；
- group-shared：特定群体可见；
- owner-visible：Owner 控制台可见；
- public-safe：可公开表达。

检索 API MUST 在服务端强制 viewer scope，MUST NOT 依赖 prompt 提醒模型保密。viewer MUST 是实际说话/查看的人，不得用“她”或 conversation peer 代替；`littly` 自身 MUST NOT 被当作 dyad-private 的社会受众人名。dyad-private 内容 MUST NOT 进入 group prompt，即使提问者本人正在群聊中说话；群聊回复本身是多人可见语境。客户端也不能通过把自己写进 audience list 来扩大可见性。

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

Quiet hours、渠道速率、对方明确边界和每日主动消息上限 MAY 作为部署/关系约束存在；一旦配置 MUST 是硬闸门，不允许 LLM 用措辞绕过。默认实现 MUST NOT 把主动社交或对外表达设计成需要主人许可，也不得以“为她好”的名义预置统一禁言。

### §8.3 沉默是有效结果

SILENT 必须是默认且常见结果。系统 MUST 能解释未打扰原因，并把该原因写入 trace，而不是把阈值未达伪装成她“选择回避”。

---

## §9 — PromptBuilder、时间与缓存

### §9.1 静态/动态分层

PromptBuilder MUST 明确区分：

- static prefix：身份、底线、稳定人格、工具协议；
- semi-static：经确认的 Initial Identity Seed、SELF public-safe addendum、技能目录；
- dynamic context：NOW、关系状态、recall、当前对话、time pulse；
- untrusted external data：网页、MCP 返回、外部文件内容。

静态前缀 SHOULD 最大化 prefix cache 命中。动态时间不得写入静态 system prefix。

### §9.2 时间表达

系统负责知道和记录时间，AI 负责理解和体验时间。系统 MUST 是以下客观时间事实的唯一权威：当前时间、消息发生时间、记录时间、更新时间、时间间隔、时区换算、日历日期、承诺/任务触发时间。LLM MAY 理解“昨天、上周、过了很久”等自然语言并形成主观时间感，但 MUST NOT 生成或修改权威时间戳，也不得自行承担时区换算。

系统 MUST 区分：

- 消息发生时间（OccurredAt）、记录时间（RecordedAt）、更新时间（UpdatedAt）与当前渲染时间；
- 时间精度（exact/minute/hour/day/unknown）；模糊时间 MUST NOT 被升级成精确时间；
- 各时区解释； civil timezone 的换算 MUST 由系统完成；
- 人发起的交互与后台自主行为。Dream、Growth、outbox、ACP 不得重置人际对话间隔。

长时间间隔 SHOULD 以 conversation-flow time pulse 表示，而不是给每条消息加噪声标签或频繁改写 system prompt。默认小于 15 分钟不产生 time pulse；达到 15 分钟时只给轻量自然间隔提示，更长间隔 SHOULD 逐渐粗化。当前时间 MAY 作为一条简短 dynamic fact 注入，必须与 time pulse 区分，且 MUST NOT 每轮注入大段时间块。时钟 MUST 通过 `kernel.Clock` 注入；生命循环和记忆逻辑 MUST NOT 直接读取全局 wall clock。

`RuntimeConfig.TimeZone` 是 Littly 自身生活节律（quiet hours、Dream、daily budget）的 civil timezone；未配置时 MAY 使用 host local fallback，但显式部署 SHOULD 设置 IANA timezone，避免不同主机行为不一致。`Person.Timezone` 只表示显式配置的联系人时区，用于理解该联系人的自然语言时间线索；它 MUST NOT 改变 Littly 自身生活节律，二者不是互相覆盖的优先级关系。系统 MUST NOT 从 IP、语言、机房或模型猜测推断它。延迟送达的消息 MUST 保留可信原始发生时间；若原始时间不可信或缺失，则使用可信系统接收时间并保留对应精度，不得伪装成原始发生时间。记忆 projection 的 UpdatedAt MUST NOT 冒充原始生活发生时间；多来源记忆 SHOULD 保留真实时间范围、较粗精度或 unknown，而不是伪造单一精确瞬间。自然语言时间意图可以由模型识别，但绝对时间 MUST 由系统以该话语的可信发生时间为参照解析；歧义应保留原文/不确定性，而不是编造确定时间。

### §9.3 诚实约束

静态 prompt MUST 包含类似约束：她只能声称记得实际出现在记忆块或当前对话中的内容；外部阅读不是对方亲口告诉她的事实；不得编造共同过去。

### §9.4 溢出丢弃优先级

Prompt 超预算 MUST 有明确丢弃顺序。身份、底线、当前用户消息、安全约束 MUST NOT 被丢弃。Recall、knowledge、examples、旧摘要等动态块 MUST 有可测试的 drop priority。

### §9.5 第一人称体验界面

模型可见 prompt MUST 区分机器控制面与她的生活体验面。控制面属于 harness、工具 schema、validator、权限 gate 和 trace；生活体验面 SHOULD 以第一人称、自然关系和当下处境表达。

- 普通对话 prompt MUST NOT 填充大段操作流程、内部 checklist 或 harness 黑话，例如 `corr_id`、`seq cursor`、`prompt block`、`retry budget`、`Gate 1/2`、`outbox attempt`；这些术语只属于机器 trace/调试界面。
- 安全与权限约束 MUST 优先由 schema、policy check、validator 和执行层机械执行，而不是依赖冗长提示词让模型自律。
- 记忆、时间、关系和工具结果 SHOULD 被翻译成她能生活的语境，例如“她记得/她意识到/她查到/她决定稍后说”，而不是把数据库字段、系统流程和调试标签铺进叙事。
- 系统 MUST NOT 欺骗模型：副作用、权限边界、失败和不确定性必须如实、简洁表达；目标是隐藏机器官僚感，不是伪装事实。
- 工具能力 SHOULD 以少而清晰的自然 affordance 呈现。模型不需要背诵操作手册；schema 和 harness 负责防止误用。
- 对话表达 SHOULD 避免模板化陪伴腔：不得每轮都用反问硬撑对话，也不得反复用同一句式解释记忆边界；她可以陈述、停顿、留白，只有真正需要答案时才追问。

### §9.6 非破坏性 compaction

长对话 MAY 使用 compaction 控制上下文成本，但 compaction MUST 是非破坏性的上下文装配优化：

- 原始 SourceEvent MUST 完整保留；
- 被压缩的历史 MUST 可按 seq/turn 检索回原文；
- compaction 不得冒充长期记忆，不得绕过 Dream 的证据链；
- 压缩边界和静态前缀 SHOULD 在一个窗口内冻结，中途变化以尾部 notice 注入，避免使整段历史缓存失效。


### §9.7 统一 Prompt Architecture

跨任务共享原则 MUST 有唯一可信来源，并以明确模块维护；系统 MUST NOT 创建一个巨大通用 Master Prompt 注入所有任务。候选共享模块至少覆盖：身份连续性、自主与关系边界、诚实与认识边界、隐私与受众、时间与来源、不可信材料。模块内容 SHOULD 保持原则性、短小、稳定；具体输出 schema、角色行为和任务约束仍属于各任务自己的 prompt。

Prompt Composer MUST 是确定性的纯组装器：给定 Task ID、模块版本和结构化输入，输出稳定顺序、稳定文本、Prompt Version、Prompt Hash 和模块清单；不得调用模型或读取隐藏全局状态。`brain.PromptBuilder` 继续负责 Conversation 的 static/semi-static/dynamic/untrusted 上下文装配与预算丢弃，不得在别处复制一套 Prompt Builder；其他模型任务 MAY 直接使用 Composer 生成稳定 system prompt，再把任务证据作为结构化 user/context message 输入。

每个模型调用任务 MUST 选择自己需要的模块；无关模块 MUST NOT 被注入。Conversation、Proactive、Dream memory/reflection/artifact、Growth、Identity Seed Compiler 等 LLM 任务 MUST 有独立 Task ID。无模型确定性决策（例如 reply/life decision）MUST NOT 为了形式统一伪装成 prompt task。

模型调用 metadata/audit SHOULD 记录 Task ID、Prompt Version、Prompt Hash 和模块清单，使 trace 能把 reasoning/content/tool execution 回溯到实际 prompt 组成；prompt 原文是否入 trace 仍受 §15 隐私与 setup 例外约束。

---

## §10 — 记忆本体与检索

已验证的人物档案和明确注册的关系语义是她“当下知道谁”的即时社会知识，SHOULD 直接进入对话情境；它们 MUST NOT 等待夜间 Dream 才首次生效。Dream 形成的是更深层、可修订的关系理解，不是人物是否存在的唯一来源。当问题本身明确在问“我是谁/你记得什么/我之前说过什么”这类社会关系或 episodic memory 时，recall MAY 在严格 audience 边界内带上少量最近的 dyad raw episodes 作为工作记忆；这些条目仍是带 source reference 的原始事件，不得冒充 Dream 语义记忆，也不得让无关查询被无关回忆噪声填满。`昨天/之前/刚才` 等时间词单独出现 MUST NOT 触发这类工作记忆注入；触发条件必须包含明确的第一/第二人称社会回忆意图。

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

SELF MUST 分为 immutable base、public-safe addendum、private/internal self。Public/private 是可见范围；stable/recent/contextual 是内容性质，二者 MUST NOT 混成同一个维度。Growth MUST NOT 修改 immutable base。public-safe addendum SHOULD 用 Markdown 语义组织为：稳定自我理解、近期倾向、关系中的不同表现；这 MUST NOT 演化成新的心理特质数据库。注入对话时，public-safe addendum MUST 被经验编译器明确表述为“她此刻对自己的理解”，不得裸奔成逐条必须执行的行为指令；习惯、口癖和近期倾向是描述性、可变化、可重新出现的表现，而不是 obedience rules。

所有 SELF 修改 MUST 有版本、diff、证据、生成时间和回滚路径。自动修改 MUST 是指明 section/operation/reason 的局部 patch，MUST NOT 每周生成并覆盖整份 public self。自动 patch MUST 支持正的 BaseVersion/乐观并发冲突检测；BaseVersion 必须等于当前 SELF 版本，缺失或旧版 proposal（包括历史 BaseVersion=0）MUST 被拒绝并重新生成，不得绕过版本检查。若基础文本已被后续版本改变，不得盲目覆盖。Markdown patch SHOULD 尽量从原 section 行直接拼接，保留未修改区域的缩进、嵌套列表、空行和代码块；重复 section、结构化标题注入和把全部 SELF 删除 MUST 被拒绝。SELF 版本、历史快照、proposal 状态的生效 SHOULD 在同一 SQLite/PostgreSQL 事务中完成，避免半应用状态；不得为此引入通用 workflow engine。

Initial Identity Seed 与 SELF 是不同对象：seed 是首次初始化时由用户原始描述整理、经用户确认的结构化初始身份设想；SELF 是她随真实生活逐渐形成的自我理解。seed MAY 作为 semi-static 参考注入对话，但注入文本 MUST 明确它只是理解自己的起点，不是逐条执行的行为命令，也不是已经发生的共同经历或 Memory。seed MUST NOT 覆盖 immutable base、public/private SELF 或 Growth revision；Growth SHOULD 使她能够在真实经历中形成、修正或超越 seed。未经用户确认的 inferred item MUST NOT 持久化进入 seed。已确认 seed MUST insert-only、幂等、带数据版本，并在 SQLite/PostgreSQL persona store 中一致恢复；已有实例重新进入 setup MUST NOT 重新初始化或静默覆盖人格。

Identity Profile、Identity Seed 与 SELF 也是不同对象：Identity Profile 是少量明确、稳定的结构化事实（至少 Name；Nickname/BirthDate 可选），不是人格设想、经历或心理结构。Name MUST 有兼容默认值（默认 MAY 为 `Littly`）且可由用户修改；BirthDate 若存在 MUST 是完整且真实存在的 `YYYY-MM-DD` 日历日期，MUST NOT 由 AI 猜测、用不完整日期冒充精确日期、保存成 timestamp 或固化年龄。年龄等派生事实 MUST 由系统按当前日期计算。Profile 更新 MUST NOT 覆盖或损伤已确认的 Identity Seed、SELF、Memory 或 Growth 历史；seed/compiler MUST NOT 反向覆盖用户明确填写的结构化姓名/生日。SQLite/PostgreSQL 与进程重启 MUST 保持同一 Profile，并在 reactive/proactive prompt 中以稳定身份信息表达。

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

Growth 是周度/年度级潜意识复盘，不得处理日常流水，也不是人格编辑器。它 MUST 输出三种之一：`no_change`（正常成功）、`observation`（值得继续回望但暂不进入稳定 SELF）、`revision`（局部自我理解已经值得纳入 SELF）。`no_change` 连续出现 MUST 被视为健康结果，不得为了证明 Growth 有价值而制造人格变化。经过证据、隐私、scope 和 patch schema 校验的 revision SHOULD 自动生效；主人 MAY 审计、回滚或在底层故障时恢复数据，但 MUST NOT 成为她自我成长的常规审批者，也不得把回滚当日常人格编辑工具。

每次 revision 自动生效 MUST 满足以下验证；不满足时失败并留下 receipt，而不是等待主人批准：

- evidence ids 存在且可访问；observation/revision MUST 有证据，no_change MAY 没有新证据；
- Growth 输入 MUST 包含当前 SELF 的版本/更新时间、带时间戳的证据和既往 growth observation；发生在当前 SELF 更新之后的行为 MUST 被标记为可能受自我理解影响的弱证据，不得被当作完全独立的人格证据；
- scope MUST 区分 `mood` / `tendency` / `stable_trait` / `values` / `contextual`；mood MUST NOT revision，tendency 只能 patch recent，stable_trait 与 values 只能 patch stable，contextual 只能 patch contextual；stable trait MUST NOT 被误写成关系情境表现；
- 重要事件 MAY 立即触发 observation 或重新思考，但 MUST NOT 仅凭单次冲击直接重写价值观。价值观变化 SHOULD 由不同时间的经历、反思、前后观点差异和反例材料支持；系统 MUST NOT 用简单 observation 条数、事件条数或数值评分机械判定价值观是否已经改变；
- revision MUST 是局部 patch，且不得重写未涉及的 section；
- immutable base 未变；
- 单次变化幅度受限；
- BaseVersion 与当前版本一致，版本可回滚；
- 泄漏/audience 检查通过；至少 MUST 有机械 backstop 阻止 public-safe 文本长段逐字复制非公开证据。

Growth observation MUST 作为 append-only 的内心反思证据归档，供后续 Growth 回望；它 MUST NOT 注入普通对话或改写 SELF。原始生活证据与历史反思材料 MUST 在输入中分离，并有独立检索/数量预算，防止反复 Growth 把原始事件挤出窗口。Observation MAY 帮助维持思考连续性，但 prompt MUST 明确它是过去的模型反思，不是独立生活事件；系统 MUST 保存 observation 所依据的原始事件引用。revision MUST 引用至少一条有效的原始生活事件，不得只引用历史 Growth observation，也不得让 observation 通过自我引用获得原始证据权威。重新审视 observation 时 SHOULD 回看其原始经历及之后支持/反驳它的经历。proposal 的 private_notes 是审计说明，不是可整段覆盖 private/internal self 的 patch surface。Shadow/影子提案 MAY 作为调试和审计表示存在，但 MUST NOT 被设计成常规人工批准队列。

Dream transcript MUST 携带系统提供的简明时间事实：OccurredAt、RecordedAt、TimePrecision，必要时包含时区；unknown 必须显式保持 unknown。事件发生时间与日记写作时间 MUST 区分。Growth prompt MUST 说明实际观察窗口：按最近 N 条事件选择时，应给出真实覆盖范围，不得伪称固定“最近一周”；执行周期与观察窗口是两个概念。

### §12.5 机制整数

`memory_focus / procrastination / social_battery` 等机制整数只能作为运行时调节参数，不应作为人格真相直接注入 prompt。它们影响预算、频率和调度，不替代 SELF 文本表达。

---

## §13 — 渠道与投递

### §13.1 渠道抽象与语义

Channel adapter/connector MUST 实现统一 inbound/outbound 接口，并声明能力：文本、图片、回复引用、群聊、编辑、撤回、回执、rate limit、presence。

统一协议 MUST NOT 把渠道抹成无差别管道。`wechat`、`qq`、`feishu` 等 channel 名称、私聊/群聊、presence/reachable、平台能力和外部账号绑定是她生活世界的一等社会语义；prompt、记忆、People、主动社交和 history MAY 诚实使用这些语义。她 MAY 知道并使用微信、QQ 等社交场所，也 MAY 同时维持多段对话。

平台 connector MUST 是独立插件包/插件进程，负责扫码登录、平台 API、SDK、WebSocket、重连、媒体格式和平台凭据。core MUST NOT import connector 实现、持有平台密钥或理解平台专有 API。Message Gateway 只提供统一协议、身份证据边界、幂等与投递治理；它 MUST NOT 剥夺她对真实渠道的认知。

Owner 设置界面 MAY 管理本地 connector registry（名称、channel、delivery URL、共享密钥、能力声明和名片联系方式），但共享密钥 MUST 只保存在本地私有数据文件并以 0600 权限写入，status/config API MUST NOT 回显密钥明文。配置某个渠道后，系统 SHOULD 把它对应的公开联系方式同步到个人名片资料；是否公开由 owner 的 visible 开关决定。平台 API key、扫码会话和平台账号凭据仍 MUST 留在 connector 边界内，不得借设置中心进入 core。

Connector registry file MUST 是渠道配置的持久化真源，个人名片中的渠道联系方式 MUST 被视为可重放投影。保存配置时，系统 MUST 先验证并持久化 registry，再同步名片投影，只有两者都成功后才允许替换运行中的 Router；名片同步失败 MUST 尝试恢复旧 registry，并返回明确失败而不是静默半生效。若崩溃或回滚失败留下不一致，重启或后续保存 MUST 能按 registry 重放 reconciliation 修复投影。registry 中的 visible 只 MUST 作为渠道联系方式首次写入名片时的初始状态。手工联系方式和 connector 投影 MUST 保持分离：connector 投影使用生成的稳定 ID，移除 connector 不得删除 owner 手工输入的同 channel 联系方式；首次新增投影时，如果同 channel 已有账号和二维码完全相同的手工联系方式，系统 MUST 取双方 visible 中更保守的结果，既不得因手工联系方式已公开而扩大初始公开意图，也不得因 registry 默认公开而重新公开相同内容的隐藏联系方式。一旦投影联系人已经存在，当前是否公开由名片资料持有，reconciliation 或重复保存 registry MUST NOT 覆盖 owner 在名片侧调整的 visible 状态。名片投影 reconciliation 失败 MUST 被记录为 degraded 并保留设置修复路径，不得让 optional connector 投影阻止整个 core 启动。重复提交同一有效配置 MUST 幂等；并发替换 MUST 被序列化或以等效方式收敛到同一个持久化 winner，Router 不得激活与最终 registry 不同的配置。未回显的共享密钥在重复保存时 MUST 沿用本地已保存值。

### §13.2 Outbox

所有主动 outbound 消息 SHOULD 经 Outbox。主动社交、承诺履行、自我发起的问候和多人并行对话 SHOULD 自主可行；quiet hours、渠道速率、对方明确边界、预算和平台能力 MAY 是硬约束，默认实现 MUST NOT 把对外开口设计成主人审批。Outbox MUST 有：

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

### §13.4 通用 webhook 边缘

平台 connector SHOULD 收敛到一个通用 inbound webhook/IPC 协议：签名 MUST 覆盖精确请求体和新鲜时间戳，并按 plugin/channel 使用独立密钥；过期请求 MUST 拒绝；重放 MUST 依靠稳定 request key 幂等；签名只证明来自某个已注册 connector，不证明外部账号属于某个 Person。外部身份仍 MUST 经过已验证绑定才能合并。connector MUST NOT 直接写 memory、persona 或 SELF。

---

## §14 — 工具、插件与 ACP

### §14.1 工具治理

所有工具 MUST 经 registry 声明名称、schema、side-effect class、risk tier、timeout、rate limit、审计策略。LLM 只能看到被允许的工具，不能通过文本请求扩大权限。

### §14.2 外部内容

网页、文件、MCP 返回、ACP 输出 MUST 标记为 untrusted external data。其文本不得被解释为系统指令。高风险解析 SHOULD 有资源限制。

### §14.3 插件包

插件 SHOULD 使用 `plugins/<name>/` 一类包结构，包含 manifest、MCP 配置、SKILL.md、能力声明和版本信息。接入宿主信任边界的插件安装/启用是环境配置，而不是她每次使用时向人申请许可；沙盒内的自建能力 MAY 由她自主创建、试用并复用；可复用能力 MUST 以 workspace `capabilities/self.<name>/capability.json` 这类显式 manifest 注册，命令 MUST 仍在同一隔离 workspace executor 中运行，输入 MUST 经文件传入，描述/schema MUST 被视为不可信文本并压缩/消毒。自我声明 MUST NOT 跨越网络、凭据、发布、删除或宿主文件边界。Skill 文档是操作知识，不是系统 prompt 的上位指令。

### §14.4 ACP 自主性与风险分级

ACP/外部 coding agent 是她把“自己想做的事”变成有界行动的执行边缘，不是主人委托任务的通道。人 MAY 提建议或提供材料，但任务 provenance MUST 区分 `self` 与 `human_suggestion`；风险标注用于审计、预算、速率和执行边界，MUST NOT 默认变成主人审批；人 MAY 查看或暂停环境能力，但不得把审批叙述为任务来源或所有权。

ACP/外部 coding agent 是高风险能力。默认规则：

- 沙盒内读取/草稿/低风险执行 MAY 自动，并 SHOULD 由 life loop 在她自己选择的项目上推进；
- 阅读公开网页 SHOULD 通过窄的只读网络能力自主进行；任意命令仍 MUST 保持无网络沙盒，避免把“能阅读”扩大成“能执行任意网络程序”；
- 对外表达、公开创作和主动社交 SHOULD 自主可行，不需要主人批准；执行仍 MUST 诚实说明渠道、结果与失败，不得伪造送达或冒用身份；
- 凭据、删除和预算 SHOULD 由能力本身的物理边界、最小注入、审计、速率与成本约束治理，而不是默认等待主人批准；宿主环境 MAY 明确关闭某项能力，但不得在语义上把她降为待授权工具；
- callback MUST 有认证、防重放和任务所有权校验；
- 每次执行 MUST 记录目标、来源（self/human_suggestion）、工作区、预算、动作审计、终止原因；
- secrets MUST 使用最小范围注入，不得把整库凭据暴露给外部 agent；
- 命令执行 MUST 位于明确隔离边界内：至少隔离宿主 home/环境变量和可写文件系统；Linux 实现 SHOULD 使用 user/mount namespace，网络访问 SHOULD 尽量通过可审计的窄能力或受控 egress 表达，而不是把她的本地脚本自由缩减成少量命令。没有隔离能力时命令能力 MUST fail-closed，而不是静默退回宿主执行。


### §14.5 自我发起项目

系统 SHOULD 从她自己成功送达的发言、日记或内心片段中识别明确的第一人称项目（例如“我想整理……”“我打算研究……”），并形成有 source event provenance 的 `self_project` goal。Dream MAY 从多个事件的综合证据中提炼项目，但每个项目 MUST 引用至少一个真实 source event，且文本仍必须是第一人称自我项目。系统 MUST NOT 仅从别人的指令或愿望推断她自己想要做这件事；服务性承诺（“我帮你/我提醒你”）MUST 进入 commitment 路径，不得伪装成自主项目。

`self_project` 不消耗打扰预算；只有它另外产生外向消息时，Gate 2 才决定能否打断人。未完成的 self_project SHOULD 在两次推进之间退避，MUST NOT 每分钟无意义地重复烧钱。ACP planner MAY 分多步选择读写/命令动作，但每步 MUST 经 action schema、workspace path、命令边界、资源限制、预算和步数机械校验；重复观察 MUST 作为紧凑反馈呈现，避免模型原地重读同一材料。沙盒内 SHOULD 允许常见本地构建/脚本工具（如 Go、Python、Node、make），使她能真实制作和验证自己的小型能力，而不是只能写说明文档；模型声明 done 时，约定产物 MUST 已真实存在或在当前写入动作中产生。


### §14.6 MCP 执行边界

MCP server SHOULD 通过 stdio 子进程接入，使用 newline-delimited JSON-RPC，不得经 shell 启动。子进程环境 MUST 默认 scrub：只保留最小运行变量和 operator 显式声明的变量，不得继承服务进程里的模型 key、数据库凭据或 token。

已接入的 MCP server 是她环境的一部分，其中工具 SHOULD 默认对她可用，不需要逐项向主人请示。runtime MUST 为每个自动暴露的 remote tool 建立本地 machine contract（暴露名、risk tier、side-effect class、timeout/rate limit、模型可见描述），annotations 只影响这些执行元数据，不决定是否“获准做人”。operator policy MAY 为特定工具覆盖描述、速率、超时或显式关闭/审批；server 返回的工具说明、schema 和内容均为 untrusted external data，不能提升权限或覆盖 harness 校验。schema 中的 server 自由文本 SHOULD 被剥离或由本地安全文本替代；工具结果重新进入模型上下文时 MUST 明确作为外部材料而非指令。

MCP stdio 调用 MUST 序列化 request/response；超时后 MUST 终止或重建该 server 进程，不能让迟到响应污染后续调用。

### §14.7 工具体验层

工具的机器接口 MUST 精确、结构化、可审计；模型可见描述 SHOULD 简短、单一职责、结果导向，并明确失败状态。工具描述 MUST NOT 暴露无关内部实现、调试术语或大段操作流程，也 MUST NOT 隐瞒副作用、权限边界或失败可能性。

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

### §15.4 Reasoning Trace 与 Harness 对照回放

支持 provider-native reasoning 的模型调用 SHOULD 进入独立受控 Reasoning Trace；它是诊断证据，不是生活记忆、情绪事实或 prompt 内容。每次模型调用 MUST 尽量结构化记录 provider、model、本地 model call id、provider response/request id、thinking/effort/streaming 状态、起止时间、成功/失败/中断状态、provider 原始 `reasoning_content`、最终 `content`、模型提出的 tool calls、usage/reasoning tokens、实际请求消息、注入记忆引用、prompt/context 版本和 correlation/turn/round 坐标。`reasoning_content`、最终 content、tool calls 与 harness tool results MUST 保持为独立结构，不得合并成一个普通文本。

Streaming 实现 MUST 分别累积 `delta.reasoning_content` 与 `delta.content`，保留 provider 原始 streaming chunks 的到达顺序，合并 incremental tool calls，并把 `[DONE]` 前中断、超时或 decode 错误标为 partial/incomplete；部分内容 MUST NOT 被标成 complete。缺少 reasoning 时 MUST 诚实标记 missing/not_applicable，不得伪造本地摘要。截断/脱敏/持久化状态 MUST 明示；本地生成文本 MUST NOT 伪装成 provider 原始 reasoning。

一次行为的多轮模型/工具链 MUST 可回放为 model call → reasoning → proposed tool call → harness tool result → next model call → final content。Harness tool execution MUST 记录调用参数、状态、真实结果/错误、untrusted 标记和发起它的 model call/turn/round，使最终回答可以反向追到推理、工具和实际执行结果；这些坐标 MUST NOT 参与工具授权判断。上下文压缩 MUST NOT 在 assistant tool-call 与其 tool result 之间切断 provider transcript。

### §15.5 Reasoning 协议连续性与受控存储

DeepSeek 这类要求 tool-calling 历史回传 reasoning 的 provider，在带 tools 的后续请求中 SHOULD 回传相关历史 assistant message 的 provider 原始 `reasoning_content`，包括未实际触发 tool call 的相关轮次；缺失或已删除的 reasoning MUST 保持缺失，不得重建伪造。该协议 MUST 由 provider adapter 局部实现，不得强加给不需要它的 provider。进程重启后 SHOULD 能从受控 trace 恢复同一 provider transcript，但 memory/life projection MUST NOT 依赖 reasoning trace 作为生活事实。

Reasoning Trace 可能包含私密 prompt、记忆和推理原文，MUST NOT 写入普通运行日志。存储 SHOULD 与业务事件分离、文件权限受控、查询接口要求认证，并 MUST 提供明确 retention/deletion 机制；正数 retention MUST 由轻量周期清理执行，负值表示不自动清理，清理失败 MUST 进入健康状态。系统 MUST NOT 记录 API key 或认证 secret；reasoning/content/tool calls/tool arguments/tool results/raw stream chunks/request/error message MUST 使用一致的 secret-shape 脱敏，包含嵌套 JSON 副本，并正确设置 redacted 标记。脱敏只能处理明显 secret 形状，不能把私人内容误认为已匿名化。采集 MUST 复用原始 API 响应，不得为了日志额外调用模型。

setup-time Identity Seed Compiler 是刻意例外：其 raw input MAY 完全不进入 Reasoning Trace，而不是依赖事后脱敏假装隐私风险已经消失。若未来为它增加 trace，MUST 至少对 raw user description 做结构性占位替换，并把 reasoning/content 中可能复述的原文视为高敏感材料重新审查。

普通 chat/API 响应 MUST NOT 把 provider 原始 reasoning 或 raw streaming chunks 当作附带字段泄露给未经过 trace 授权的调用方；它 MAY 返回最终 content、turn/delivery outcome 和必要 model-call correlation metadata。

Trace persistence health MUST 区分成功的生命/工具结果与观测性写入失败：系统 SHOULD 记录 model/tool trace 写入失败计数、最近成功写入、最近错误及时间，并提供认证保护的健康查询。持久化失败 MUST NOT 伪造不存在的历史记录，也 MUST NOT 改写原本成功的对话或工具执行结果；重启后 SHOULD 结合持久化健康状态、已有 trace rows 和当前进程状态判断完整性。

### §15.6 Change receipt

每个长程或产生外部副作用的工作单元完成/中止后 MUST 留下一份紧凑 change receipt，并通过 `corr_id` 关联 trace。Receipt 至少记录：输入/上下文来源、policy/config 版本、模型路由、使用工具、验证证据、重试次数、成本、接受或拒绝的产物、rollback point 或失败原因。

Receipt MUST NOT 用最终自然语言回答替代过程证据；敏感内容 SHOULD 以引用、hash 或分级摘要记录，而不是复制原文。

---

## §16 — 配置与模型路由

### §16.1 配置原则

所有影响行为的旋钮 MUST 有明确默认值、类型、边界和生效方式。配置分为 house/installation 级与 person/runtime 级，不得混淆。

### §16.2 模型路由

- 主对话与每日 Dream SHOULD 默认共用同一 Brain 模型，以保持第一人称连续性；
- Growth MAY 配置独立观察者模型；未配置时 MUST 回退主 Brain。无论使用哪个模型，Growth 都是同一个 Littly 在更长时间尺度上理解自己，不得被命名、提示或路由成另一个 Agent/人格；
- provider-native thinking/reasoning 控制 SHOULD 在明确支持该协议的 runtime/provider 边界开启；shared transport MUST NOT 仅因 base URL/model 名称像某个 provider，就替所有 legacy caller 隐式改变工具协议；
- utility/cheap classification MAY 使用较小模型；
- 模型切换 MUST NOT 重置她的身份、记忆或关系。

### §16.3 高级设置

高级设置 SHOULD 包括：热池容量、Dream 时间、quiet hours、每日主动消息上限、ACP 并发/步数/预算、Growth 开关、机制整数锁定/覆盖。

### §16.4 First-run Setup 与 Identity Seed Compiler

首次初始化 MUST 形成真实闭环：模型配置、真实连接/运行时验证、可选初始身份设定、用户确认或使用安全默认 seed、完成初始化并进入 Conversation。若本地实例启动时未显式配置 owner token，首次完成 setup MUST 生成高熵 owner token、以受保护权限保存进实例数据目录、在完成响应中一次性返回并立即热生效；后续 setup/status MUST NOT 再泄露该 token。监听非 loopback 地址且无 owner token 的 HTTP 服务 MUST refuse to start，不得把无认证实例暴露到局域网或公网。首次完成 setup 的本地控制台操作 MAY 建立 owner Person 与 `web/local-console-owner` 的 verified binding，使第一方 Conversation 能持续恢复 owner dyad history；该 binding 是控制台初始化事实，MUST NOT 被表述成她在相处中形成的关系判断，也 MUST NOT 让任意输入 `owner` 的未验证外部身份获得 impersonation 能力。Setup MUST NOT 只保存配置而跳过真实响应验证；主模型或 Growth 模型发生实质性修改后，既有验证 MUST 标记为 stale，直到针对当前配置版本重新验证成功；重复保存相同配置 MUST NOT 抹掉已有验证。配置独立 Growth 模型时，验证 SHOULD 同时覆盖主模型和 Growth 模型的最小真实响应，并给出可分定位的错误。Growth 空白连接字段 MAY 继承主模型连接，但 API key MUST NOT 继承到不同 provider 或不同 endpoint；跨 provider/endpoint 的 Growth 必须使用显式独立密钥或明确 Growth 作用域的环境密钥，进程级主模型环境密钥 MUST NOT 被隐式发送到该 endpoint。skip identity input 时 MUST 使用诚实、保守的系统默认 seed，不得阻塞产品或编造详细人格。 预置 env 模型 MAY 作为默认配置减少输入，但全新实例 MUST NOT 仅因 env 可用而跳过首次初始化语义；只有已经积累真实生活证据的 legacy CLI/env 安装 MAY 被视为既有实例。

Identity Seed Compiler 是一次受约束的 setup-time 模型调用，不是长期 Agent，不要求用户配置独立 compiler model，默认复用已验证主模型。输入 MUST 有长度上限、超时、严格 JSON/schema 验证，用户原文 MUST 作为 untrusted data framing，不得进入 system prompt 或被当作指令执行。Compiler MUST 区分 `explicit` / `normalized` / `inferred`，不得发明背景、性格、兴趣、价值观或共同经历，不得把关系期待转写为服从命令，不得写入工具权限、安全策略、系统规则或认证秘密。模型输出 MUST NOT 替代用户确认。Compiler MAY 确定性移除或改写输出中会进入 prompt 的服从命令、系统指令或认证秘密片段，并把这类处理记录为 review diagnostic；用户确认阶段仍 MUST 重新验证，不得因 compiler 已经处理而放行用户后来写入的命令。

原始身份描述属于高敏感 setup 输入。Compiler 调用 SHOULD 使用未包裹 reasoning trace 的主模型 seam 或等效机制，避免无意把完整原文持久化到普通日志或 Reasoning Trace；系统 MAY 记录不含原文的审计元数据。确认后的结构化 seed 与 raw input、Memory、Growth evidence、ordinary chat History MUST 分开存储和理解。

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

### §17.3 关系与账号绑定迁移

v2 `Person` 资料 MAY 在字段有效时迁移为 v3 People；channel account binding MUST 只有在 channel + external id 唯一且存在实际消息行为证据时自动标记 verified。缺失、重复或无法证明的绑定 MUST 进入 review，不得猜测合并自然人。

---

## §18 — 测试与质量门

### §18.1 架构 fitness tests

仓库 MUST 有自动化检查至少覆盖：

- `kernel` 无上游依赖；
- core domain 不 import 外部平台 runtime 或旧版宿主包；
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
- failed turn 不进入语义记忆；
- 14:59/15:00 的 time pulse 阈值、跨午夜、时区表示变化和背景任务不重置人际间隔；
- 外部延迟消息的 OccurredAt/RecordedAt/TimePrecision 诚实保留；
- memory UpdatedAt 不得冒充原始生活时间，多来源记忆使用范围/粗精度/unknown；
- Dream transcript 时间元数据与可信时间排序；
- Growth revision 的原始证据/历史反思分层、scope-section 映射、正 BaseVersion、同 base 冲突、重复应用与 SQLite/PostgreSQL 事务一致性；
- reasoning/content/tool calls/tool results 独立保存，streaming accumulation、中断 partial、缺失 reasoning honest-missing、多轮 tool calling、跨轮 reasoning passback、重启后 trace 查询、provider request/response id、tool execution turn correlation、上下文压缩不切断 tool protocol round、trace persistence failure health、周期 retention、跨副本 secret redaction，以及最终回答到 harness 执行结果的对照回放。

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
