# Littly V3 行为验收矩阵

状态：当前有效
对应规范：[`SPEC.md`](../../SPEC.md)

这份文档是首版验收矩阵，不再是早期 Phase 0 的历史任务清单。它回答两个问题：哪些行为已经有自动化质量门，哪些行为发布前必须人工或浏览器验收。矩阵不记录单次测试结果；每次发布前应在 PR 中记录真实执行结果，并明确区分 local/fake、真实模型、真实数据库、真实浏览器和真实平台账号。

---

## 1. 常规自动化质量门

每次后端变更必须运行：

```bash
GOTOOLCHAIN=local go test ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq -count=1
GOTOOLCHAIN=local go vet ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq
```

每次前端变更必须运行：

```bash
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
```

发布级变更还应按影响范围补充：race tests、PostgreSQL contract tests、API 失败恢复测试、隐私负向测试、浏览器/E2E 验收、文档链接检查和 `git diff --check`。

---

## 2. 已有自动化覆盖的核心行为

| 领域 | 当前质量门 |
|---|---|
| 架构边界 | `internal/littly/archtest` 阻止 kernel 反向依赖、core 引入旧平台/宿主运行时、禁止的生命包直接时间依赖等结构性回归 |
| SourceEvent | SQLite/PostgreSQL contract、append-only、revision/tombstone、seq/cursor、幂等 request key、并发首次写入收敛 |
| Turn 与投递 | inbound retry 不重复模型执行，assistant generated 与 channel delivery 分离，失败/unknown receipt 不伪装 sent |
| 隐私与受众 | dyad-private、group-shared、agent-private、public 的服务端过滤与负向测试；私密内容不进入错误 viewer 的 recall |
| 记忆召回 | lexical recall、空结果允许、显式社会关系问题的近期 dyad 工作记忆、普通时间词不触发额外注入 |
| Prompt Architecture | 共享模块唯一来源、任务 prompt、静态前缀稳定、动态时间不污染静态缓存、机器控制面术语不进入普通对话 |
| 时间 | occurred/recorded 区分、time precision 不升级、生日按日历日期、时区和跨日 golden tests |
| Identity | Identity Profile、Identity Seed、SELF 分离；Seed 编译 schema、冲突、未设定、inferred 确认；初始化后不可静默重写 |
| Dream/Growth | cursor、dry-run、projection artifact、证据链、audience 校验、SELF revision/rollback、no_change 非失败 |
| ACP/工作契约 | planner 步进、预算/步数账、路径穿越 fail-closed、namespace sandbox、artifact 完成条件、无效动作成本入账 |
| Gateway | per-channel plugin registry、签名/时间戳/防重放/幂等、fake upstream、delivery receipt、健康状态、密钥不回显 |
| 渠道配置一致性 | registry 持久化失败不激活、名片同步失败回滚、重复保存幂等、secret 保留、启动 reconciliation 可重放 |
| Setup/模型 | onboarding lifecycle、key 不明文回显、clear key、Growth model 配置继承/禁用、连接测试错误分类、owner token bootstrap |
| UI 类型 | `vue-tsc` 与 Vite production build |

---

## 3. 发布前必须执行的完整用户路径

使用全新数据目录和 local/fake provider，至少走一遍：

1. 冷启动全新数据目录；
2. 打开 Landing；
3. 配置模型；
4. 验证模型，包含一次失败重配；
5. 填写基本身份；
6. 输入并确认 Identity Seed，另测跳过路径；
7. 完成初始化并保存 Owner Token；
8. 进入生活空间并正常对话；
9. 检查 Living、Talk、Chronicle、Self；
10. 检查设置中心；
11. 修改个人资料和公开联系方式；
12. 配置 fake connector，验证坏签名拒绝、正确签名入站、幂等重试和出站投递回执；
13. 重启程序；
14. 检查身份、Seed、历史消息、设置、联系方式和 Owner Token 恢复。

重点观察：跨页面状态不一致、浏览器返回/刷新丢稿、移动端溢出、401/403 误伤、console 错误、按钮卡死、secret 回显。

---

## 4. 隐私与安全负向验收

每次触及 recall、prompt、People、channel 或 break-glass 时，必须至少验证：

- 陌生人不能套出 owner 或他人的 dyad-private 记忆；
- 即使用户本人在群聊中询问，dyad-private 记忆也不得进入 group prompt；
- group-shared 不跨群；
- agent-private whisper/inner note 不进入普通聊天；
- 外部 webhook/connector 不能凭文本自称 owner；
- trace 与 setup/config/channel API 不回显 API key、shared secret 或 owner token；
- 隐藏名片联系方式不生成可访问二维码。

---

## 5. 当前明确未完成或不得宣称的验收

以下事项不能由 local/fake 测试替代：

- 真实模型长期人格质量、多天连续生活与主动社交验收；
- 真实微信扫码、真实收发、群聊行为、平台限流和封号风险；
- 真实 QQ OneBot 上游登录、真实收发和群聊行为；
- 真实 v2 数据迁移导入后的完整重建与隐私审计；
- 长期无人值守托管、备份恢复、升级迁移和生产运维；
- embedding/语义召回收益 benchmark（当前默认 lexical-first）。

如果某项没有真实环境，报告必须写“未验证”，不得把协议转换、fake connector、local model 或单元测试描述成真实平台能力。

---

## 6. 文档维护规则

- 行为规范变化先改 [`SPEC.md`](../../SPEC.md)，再改实现与测试。
- 本矩阵只描述当前有效质量门；过时历史清单不冒充当前状态。
- 新增加固测试时，在本表补充对应领域，而不是复制整段测试代码。
- 发布 PR 记录本轮真实结果；本文件不替代 PR 验收记录。
