# Littly Life v3 文档索引

v3 的目标不是给聊天机器人增加功能，而是把 Littly 重写为一个连续存在的数字生命内核：可溯源记忆、真实时间、多人关系、内心隐私、自主生活、风险受控行动。

## 核心文档

- [`../../SPEC.md`](../../SPEC.md) — v3 规范源。行为冲突以它为准，后续实现和测试不得静默漂移。
- [`PHASE-0-TESTS.md`](PHASE-0-TESTS.md) — 行为基线、架构检查和验收矩阵。
- [`spec-map.md`](spec-map.md) — SPEC 章节到当前实现入口的反向索引。
- [`adr/`](adr/) — 已沉淀的架构决策记录。

## 当前实现状态

第一阶段 v3 可运行产品已经形成：

- `cmd/littly-v3` 是当前本地产品入口。
- `littly-ui` 是当前 Web 界面；首次初始化覆盖模型验证、Identity Profile、Identity Seed 编译/确认和进入对话。
- Store 以 append-only SourceEvent 为真源，SQLite 默认、PostgreSQL contract 可测。
- Conversation fast path 与 Life slow loop 分离；Dream/Growth 不是另一个长期 Agent。
- Prompt Architecture 使用共享原则模块、任务专属 prompt 与确定性 Composer；Conversation 的动态上下文仍由现有 `brain.PromptBuilder` 装配。
- ACP 工作区执行有契约、回执、预算与 Linux namespace sandbox；观测 trace 与普通生命记忆分离。

这仍不是完整终点：微信 OpeniLink 与 QQ OneBot 的第一阶段文本 connector 已实现，fake connector 可端到端验证网关；但真实账号扫码、真实收发、群聊行为和平台限流尚未验收。多模型 provider 已具备基础适配，长期真实托管、完整 v2 数据迁移演练和多日无人值守验收仍需继续推进。

## 已确认的默认决策

1. **领域内核与基础设施都由当前项目独立拥有**。工作区、渠道、MCP/ACP 等能力通过本项目窄接口实现或接入，不保留旧平台宿主运行时。
2. **本地默认 SQLite，服务器 PostgreSQL，同一 Store contract**。JSONL 只做导出/审计，不做主查询存储。
3. **SourceEvent 真正 append-only**。编辑/删除以 revision/tombstone 追加，不原地覆盖。
4. **对话 fast path 与生命 slow loop 分离**。后台循环不得抢全局聊天锁。
5. **APPRAISE 不调用模型，ACT 才允许模型**。always-on 必须先成本可控。
6. **主动行为分两道闸门**：是否值得做、是否值得打扰。
7. **NOW / goals / situation / workspace 分离**。NOW 不承载全部人生状态。
8. **memory / knowledge / workspace / skill 边界明确**。读过的资料不能伪装成共同经历。
9. **Growth 自动生效但证据约束**。自我成长不需要主人审批；证据、隐私、schema、版本回滚是机器校验。
10. **ACP 自主行动与环境边界**。风险用于审计/速率/预算/隔离，不把主人变成日常审批者。
11. **Identity Profile / Identity Seed / SELF 分离**。结构化事实、初始身份设想和后续自我理解不可互相覆盖。
12. **主人可以审计与故障恢复，但不能把 rollback 当成日常人格编辑器**。

## 当前运行入口

```bash
cd littly-ui && pnpm install --frozen-lockfile && pnpm build && cd ..
go run ./cmd/littly-v3 -serve -addr 127.0.0.1:18080 -data "$HOME/.local/share/littly-v3"
```

完整配置、owner token 与验证命令以根目录 [`../../README.md`](../../README.md) 为准。

## ADR 索引

- [`0001-storage-schema-alignment.md`](adr/0001-storage-schema-alignment.md) — SQLite/PG schema 与投影边界。
- [`0002-embedding-adapter-default.md`](adr/0002-embedding-adapter-default.md) — lexical-first 与 embedding adapter。
- [`0003-owner-break-glass.md`](adr/0003-owner-break-glass.md) — inner life、break-glass、审计语义。
- [`0004-acp-first-backend.md`](adr/0004-acp-first-backend.md) — ACP 首个执行后端与边界。
- [`0005-v2-account-binding-migration.md`](adr/0005-v2-account-binding-migration.md) — v2 联系人到多账号 Person bindings 的迁移。
- [`0006-autonomy-without-owner-approval.md`](adr/0006-autonomy-without-owner-approval.md) — 自主、主动社交、MCP/ACP 与无主人审批边界。
- [`0007-channel-gateway-plugin-boundary.md`](adr/0007-channel-gateway-plugin-boundary.md) — 渠道语义、Message Gateway 与插件边界。
