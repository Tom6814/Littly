# Littly Life v3 文档索引

v3 的目标不是给聊天机器人增加功能，而是把 Littly 重写为一个连续存在的数字生命内核：可溯源记忆、真实时间、多人关系、内心隐私、自主生活、风险受控行动。

## 核心文档

- [`SPEC.md`](../../SPEC.md) — v3 规范源。行为冲突以它为准，后续实现和测试不得静默漂移。
- [`PHASE-0-TESTS.md`](PHASE-0-TESTS.md) — 开工第一阶段的行为基线、架构检查和验收清单。

## 当前默认决策

这些决策来自 v2 代码审查、v3 设计文档和 YuriOS 参照分析：

1. **领域内核脱离 Memoh，基础设施先经窄接口保留**。不一上来物理重写工作区/渠道/MCP/审批。
2. **本地默认 SQLite，服务器 PostgreSQL，同一 Store contract**。JSONL 只做导出/审计，不做主查询存储。
3. **SourceEvent 真正 append-only**。编辑/删除以 revision/tombstone 追加，不原地覆盖。
4. **对话 fast path 与生命 slow loop 分离**。后台循环不得抢全局聊天锁。
5. **APPRAISE 不调用模型，ACT 才允许模型**。always-on 必须先成本可控。
6. **主动行为分两道闸门**：是否值得做、是否值得打扰。
7. **NOW / goals / situation / workspace 分离**。NOW 不承载全部人生状态。
8. **memory / knowledge / workspace / skill 边界明确**。读过的资料不能伪装成共同经历。
9. **Growth 自动生效但证据约束**。自我成长不需要主人审批；证据、隐私、schema、版本回滚是机器校验。
10. **ACP 自主行动与环境边界**。风险用于审计/速率/预算/隔离，不把主人变成审批者。

## 建议开工顺序

| 阶段 | 目标 | 出口标准 |
|---|---|---|
| Phase 0 | 行为基线与测试设施 | P0 tests/架构检查可运行，VirtualClock 场景可写 |
| Phase 1 | SourceEvent + Store 重建 | append-only、SQLite/PG contract、turn/outbox 幂等通过 |
| Phase 2 | Brain/Prompt/Memory | fast path、PromptBuilder、time pulse、memory/knowledge 边界可用 |
| Phase 3 | Life loop + NOW/goals | one-intention tick、双闸门、budget、承诺提取、让位恢复 |
| Phase 4 | Dream/Growth | pipeline、dry-run、cursor、write isolation、自动成长校验 |
| Phase 5 | Channels/Tools/ACP | 统一 Outbox、多账号 People、插件权限、ACP 风险分级 |
| Phase 6 | UI/Onboarding/Migration | 新引导、inner-life/debug 分离、v2 dry-run 迁移 |

每个阶段都必须保持 `go run ./cmd/littly` 可运行；不允许出现长时间不可启动的大爆炸分支。

## 需要补的 ADR

在实现前建议补 `docs/v3/adr/`：

- `0001-storage-layout.md` — SQLite/PG schema 与 Markdown 投影边界；
- `0002-memory-retrieval.md` — lexical-first、可选 embedding adapter、benchmark；
- `0003-owner-privacy.md` — inner life、break-glass、审计语义；
- `0006-autonomy-without-owner-approval.md` — 自主、主动社交、MCP/ACP 与无主人审批边界；
- `0005-channel-identity-migration.md` — v2 联系人到多账号 Person bindings 的迁移。
