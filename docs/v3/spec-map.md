# Littly v3 SPEC Map

本文件是规范章节到当前实现入口的反向索引。它不是第二真源；行为冲突时以 `SPEC.md` 为准。

| SPEC | 当前实现入口 |
|---|---|
| §2 架构第一性原理 | `internal/littly/kernel`, `internal/littly/archtest` |
| §3 真源与存储 | `internal/littly/store/eventstore.go`, `internal/littly/store/sqlite_eventstore.go`, `internal/littly/server/runtime.go` |
| §4 SourceEvent 与 Turn | `internal/littly/store/eventstore.go`, `internal/littly/brain/conversation.go`, `internal/littly/brain/outbox.go` |
| §5 人、关系、隐私与受众 | `internal/littly/memory/recall.go`, `internal/littly/memory/projection.go`, `internal/littly/social` |
| §7 活动调度、意图与成本 | `internal/littly/life/activity.go`, `internal/littly/life/decision.go`, `internal/littly/life/budget.go`, `internal/littly/life/loop.go` |
| §8 主动性的两道闸门 | `internal/littly/life/gates.go` |
| §9 PromptBuilder、时间与缓存 | `internal/littly/brain/prompt.go`, `internal/littly/brain/prompt_composer.go`, `internal/littly/brain/promptassets/`, `internal/littly/brain/time_pulse.go` |
| §10 记忆本体与检索 | `internal/littly/memory/projection.go`, `internal/littly/memory/hybrid.go` |
| §11 Goals、承诺与 NOW | `internal/littly/persona/state.go`, `internal/littly/persona/commitments.go`, `internal/littly/life/goals.go`, `internal/littly/server/runtime.go` |
| §12 SELF、Dream 与 Growth | `internal/littly/life/dream.go`, `internal/littly/life/growth.go`, `internal/littly/persona/store.go`, `internal/littly/persona/identity_seed.go`, `internal/littly/persona/identity_profile.go`, `internal/littly/server/identity_profile.go`, `internal/littly/persona/identity_profile.go`, `internal/littly/server/identity_profile.go` |
| §13 渠道与投递 | `internal/littly/gateway`, `internal/littly/brain/outbox.go`, `plugins/channelfake`, `plugins/channelwechat`, `plugins/channelqq`, `docs/v3/CHANNELS.md` |
| §14 工具、插件与 ACP | `internal/littly/tools/registry.go`, `internal/littly/acp/acp.go`, `internal/littly/server/acp_runner.go` |
| §15 可观测性与调试 | `internal/littly/observability`, `internal/littly/server/api.go`, `internal/littly/llm/llm.go`, `internal/littly/brain/compaction.go` |
| §16 配置、本地操作与首次初始化 | `internal/littly/server/setup.go`, `internal/littly/server/identity_seed.go`, `littly-ui/src/pages/OnboardingPage.vue` |
| §17 迁移与兼容 | `internal/littly/store/v2migration.go`, `cmd/littly-v3-migrate` |
| §18 测试与质量门 | `internal/littly/archtest`, `internal/littly/server/golden_test.go` |

维护规则：新增或移动 `SPEC §n` 引用时，同步检查本表；测试只保证核心章节不失联，不替代人工保持映射准确。
