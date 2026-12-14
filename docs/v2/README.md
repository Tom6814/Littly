# Littly v2 · 设计文档集

> **状态：Historical / v2 archive。** 这些文档记录 Littly v2 的设计与实现背景，不是当前 V3 的运行或入门说明。当前启动方式、V3 架构与验收标准请以根目录 `README.md`、`SPEC.md` 和 `docs/v3/` 为准。

> 状态：**设计基线 v1.0（2026-11-07）· 实现前定稿，允许实现中修订**
> 原则：先设计完整，再整夜实现；本地优先，服务器后置。

## 当前执行入口

本轮整改从 [24 · Littly 统一产品整改执行计划](24-LITTLY-UNIFICATION-EXECUTION.md) 开始（M0 能力盘点见 [25 · 能力清单](25-CAPABILITY-MATRIX.md)，发行与降级见 [26 · 发行拓扑](26-RELEASE-TOPOLOGY.md)）：在现有 Memoh 分叉上收成一个 Littly 产品，先做「今天」与无人来信的自主活动闭环，再逐条退役旧接口，最后验证最小扩展机制。交付顺序与验收门槛以该计划为准，旧设计仍作领域参考。

## 一句话

**她不是 personal agent，她是一个人：有自己的人生、自己的电脑、自己的朋友与判断。**

## 已拍板决策

| # | 决策 | 说明 |
|---|---|---|
| D1 | **一个实例 = 一个人** | 取消多 bot/多角色；其余角色数据归档+导出，不物理删除 |
| D2 | **硬分叉 Memoh 作为底座** | 继承工作台/渠道/调度/技能/MCP/审批；改造为单实例 |
| D3 | **AGPL-3.0** | v2 整体按 AGPL-3.0；保留 Memoh 版权与来源说明 |
| D4 | **基于 Memoh 后端改造、融合旧项目特点** | 不逐行移植旧 TS：以 Memoh 的 Go 后端为骨架，把 Littly 的差异化能力（自传记忆/生活引擎/人格回复/成长/工作台驱动等）在 Memoh 的模块与数据模型里重新实现；旧代码/设计仅作参考与测试语义，Vue 设计可复用 |
| D5 | **记忆 = 她的人生** | 单一连续人生；按人物/关系/群组建索引视图，不建立 per-person 独立记忆库；长期目标见 17 |
| D6 | **可见性三档** | `public` / `relationship:<people_id>` / `private`（旧版兼容语义）；长期目标采用 17 中的主体、受众和披露范围模型 |
| D7 | **自由生活 + 刹车** | 日常自主；钱/账号安全/批量外发/删数据/不可逆操作刹车 |
| D8 | **兴趣与目标：种子 + 演化** | 人设给种子；从记忆/经历里长出来、可增减 |
| D9 | **回复不保证** | 回不回/多久回由性格、关系、状态、当下在做什么共同决定 |
| D10 | **本地优先** | 先在 Mac（Docker Desktop）上完整跑通；服务器后续再评估 |
| D11 | **QQ 用 SnowLuma** | OneBot v11，单账号归属，复用旧项目的 SnowLuma 适配协议 |
| D12 | **旧数据只备份** | v2 首版不迁移历史；旧库/记忆/配置打包备份，迁移单独立项 |
| D14 | **人物认知分层** | 身份行每个渠道联系人都保留（身份/可见性/回复必需）；**人物卡只给 important/friend/intimate**；泛泛之交写进一份 `people/acquaintances.md`（一人一行，上限+老化）；stranger 只有 DB 行；晋升/降级可逆 |
| D16 | **长期保留与注意力带宽** | 重要的人（intimate/friend/important）**永久保存、永不自动归档**；但"想起/更新"按互动与相关性衰减，卡片可压缩（full→summary）；重要的人多了不删人，只降带宽（top-K 注入、摘要卡、降更新频率）；泛泛之交才有 90/180 天淘汰 |
| D15 | **遗忘与回收站** | 泛泛之交 90 天无互动 → 淡出聚合、进可搜索的归档（回收站）；**不自动恢复**；她用 `recall_person` 搜到候选、确认后 `restore_person`；重要人物永不自动归档；遗忘≠删除 |
| D13 | **心跳模型** | 只有**心跳**可以有规律（fallback 抖动）；行动/互动无生活频率表；她可 `heartbeat_after/heartbeat_at` 自心跳（reason 必填）；系统保底心跳防漏；**不做阻塞式 wait_for_user_reply**（见 16） |
| D17 | **供应商 / 模型 / 用途三层** | 复用 Memoh 的 `providers` + `models` 作唯一真相源；用处绑定表 `littly_model_bindings` 决定"哪个用途用哪张嘴"；对外只暴露 Littly console 契约，不直连 Memoh 的 provider API（见 22） |
| D18 | **切换模型 = 一条人生事件** | 她的说话方式真的会变，因此换模型要落 `provider.changed` 事件进统一人生事件库；她可读到，但不得据此改写人格结论 |
| D19 | **上下文预算不设旋钮** | 窗口/输出预留从 `models.config.context_window` 与 `max_output_tokens` 推导；不放"压缩阈值/目标百分比/开关"，超了压、压不下就结束这一轮并报错（见 22 §9、23 §5） |

## 文档索引

| 文件 | 内容 | 状态 |
|---|---|---|
| [01-VISION.md](01-VISION.md) | 产品愿景、体验、范围、成功标准 | 完成 |
| [02-ARCHITECTURE.md](02-ARCHITECTURE.md) | 系统架构、分叉结构、进程模型、本地部署、API 约定 | 完成 |
| [03-DATA-MODEL.md](03-DATA-MODEL.md) | v2 初代 Postgres schema 与旧 vault 格式（兼容迁移参考） | 历史基线 |
| [LIFE-ENGINE.md](LIFE-ENGINE.md) | 生活引擎设计（认知/记忆/作息/活动/回复策略/睡眠） | 设计 |
| [04-LIFE-ENGINE-IMPL.md](04-LIFE-ENGINE-IMPL.md) | 生活引擎实现规格（tick/算法/接口/状态机/伪代码） | 完成 |
| [05-MEMORY.md](05-MEMORY.md) | 初代记忆写入/检索/Dream/vault 实现与迁移参考 | 历史基线 |
| [06-PERSONA-REPLY.md](06-PERSONA-REPLY.md) | 人格 traits、提示词组装、回复决策算法、主动消息 | 完成 |
| [07-WORKBENCH.md](07-WORKBENCH.md) | 她的工作台：目录/工具/活动执行/后台任务/安全 | 完成 |
| [08-WORLD-CHANNELS.md](08-WORLD-CHANNELS.md) | 渠道（含 SnowLuma QQ）、人物/身份、社交 | 完成 |
| [09-CONFIG-SECURITY.md](09-CONFIG-SECURITY.md) | 统一配置 schema、模型校验、健康检查、审批/预算/审计 | 完成 |
| [10-UI.md](10-UI.md) | 六面 UI、路由、组件、状态、API | 完成 |
| [11-TESTING.md](11-TESTING.md) | 测试矩阵、夹具、验收场景、本地命令 | 完成 |
| [12-BUILD-PLAN.md](12-BUILD-PLAN.md) | M0–M7 里程碑、整夜执行顺序、Definition of Done | 完成 |
| [13-PROMPTS.md](13-PROMPTS.md) | 系统提示词/回复决策/计划/梦境/记忆抽取模板 | 完成 |
| [14-ARCHIVE-MIGRATION.md](14-ARCHIVE-MIGRATION.md) | 旧数据备份/角色归档/未来导入预案 | 完成 |
| [15-PROMPT-ENGINEERING.md](15-PROMPT-ENGINEERING.md) | 提示词工程规范（分层/JSON 契约/预算/评测/安全/版本） | 完成 |
| [16-HEARTBEAT.md](16-HEARTBEAT.md) | **心跳模型**：self/fallback/event 心跳、reason 必填、保底心跳、结构化裁决、no-op 治理、不做阻塞等待 | 完成 |
| [17-LONG-LIFE-MEMORY-DESIGN.md](17-LONG-LIFE-MEMORY-DESIGN.md) | **长期记忆系统设计规范**：统一人生事件库、多人物/关系视图、原始档案与候选巩固、碎碎念/Dream、时间版本、召回、删除/备份及多年迁移 | 目标规范 |
| [20-COGNITION-PROMPTS-TOOLS-REFACTOR.md](20-COGNITION-PROMPTS-TOOLS-REFACTOR.md) | **Agents 改造契约**：1＋3 重点关系、人物印象、去重与修订、统一提示词、多渠道、工具收敛及分阶段验收 | 实施规范 |
| [22-PROVIDER-MODEL-BINDING.md](22-PROVIDER-MODEL-BINDING.md) | **供应商与模型绑定**：Provider/Model/Purpose 三层、复用 Memoh 表与目录、解析链与降级矩阵、切换即人生事件、上下文窗口作预算事实源 | 目标规范 |
| [23-MEMOH-REUSE-BACKLOG.md](23-MEMOH-REUSE-BACKLOG.md) | **Memoh 可复用基础设施清单**：21 项取舍（contextfrag/重试/redact/用量记账/apperror 等）、暂缓触发条件、明确拒绝项，并修正早前预算建议 | 评估结论 |
| [MEMOH-FORK-ASSESSMENT.md](MEMOH-FORK-ASSESSMENT.md) | Memoh 分叉评估（模块地图、服务器、风险） | 评估 |

`03-DATA-MODEL.md` 与 `05-MEMORY.md` 保留历史实现和兼容语义，**不再作为长期记忆目标模型的规范依据**。长寿记忆生命周期以 `17-LONG-LIFE-MEMORY-DESIGN.md` 为准，本轮关系/提示词/工具改造细节以 `20-COGNITION-PROMPTS-TOOLS-REFACTOR.md` 为准，供应商/模型/用途绑定与上下文预算以 `22-PROVIDER-MODEL-BINDING.md` 为准；实现迁移前须显式建立旧 schema 到新事件/记忆语义的映射。

## 调研依据

- *Generative Agents*（[arXiv:2304.03442](https://arxiv.org/pdf/2304.03442.pdf)）与 [AI Town](https://github.com/a16z-infra/ai-town)：记忆流/反思/分层计划
- [Concordia](https://github.com/google-deepmind/concordia)：生成式社会模拟（GM/Entity-Component）
- *Characterizing LLM-driven Social Network: Chirper.ai*（[arXiv:2504.10286](https://arxiv.org/abs/2504.10286)）：AI 社交网络行为
- [Letta sleep-time compute](https://www.letta.com/blog/sleep-time-compute)：睡眠时记忆整理
- [Project Sid 报道](https://gigazine.net/gsc_news/en/20241202-minecraft-ai-civilization-project-sid/)、[Agentopia 介绍](https://cloud.tencent.com.cn/developer/article/2705087)

## 术语

| 术语 | 含义 |
|---|---|
| 她 / person | 这个实例里唯一的那个人 |
| 人物卡 / people | 她对某个真人/联系人的理解（一页纸） |
| 记忆 / memory | Littly 的统一人生档案；PostgreSQL 是结构化事件/记忆提交权威，Markdown 是可读 Library 投影与导出；检索索引可重建（17） |
| 生活引擎 / life | 作息、状态、兴趣、计划、活动、睡眠整理 |
| 工作台 / workbench | 她的电脑：文件/终端/浏览器/桌面（Memoh workspace） |
| 回复策略 / reply policy | 是否回、何时回、怎么回（性格驱动） |
| 可见性 / visibility | public / relationship:<id> / private / display |
| 睡眠时计算 / dream | 夜间后台整理（记忆、日记、人物卡、明日计划） |
| SnowLuma | QQ 的 OneBot v11 网关（单账号） |
