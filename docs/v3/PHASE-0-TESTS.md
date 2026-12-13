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

- [ ] 到期承诺能过 Gate 1，但 quiet hours 内不发送；
- [ ] 超过每日主动上限后不再发送；
- [ ] 低时效、低相关内容默认 SILENT；
- [ ] trace 记录未发送原因；
- [ ] 连续多天无人回应时主动频率下降或受 cap 限制；
- [ ] 无人房间的消息进入 inbox/unheard 语义，不凭空消失。

### 3.7 时间与缓存

对应 SPEC §9。

- [ ] system static prefix 在同一人物配置下 byte-for-byte 稳定；
- [ ] 动态时间 pulse 不出现在 static prefix；
- [ ] 跨 6 小时对话产生明确 time pulse；
- [ ] 模型不被要求复述时间元数据；
- [ ] 背景行为和人际消息使用不同的时间解释上下文；
- [ ] 生日/跨年/时区变化有 golden tests。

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
- [ ] transcript 重标 `ME/THEM` 或明确人名，避免 you 指代混乱。

### 3.11 Growth shadow

对应 SPEC §12.4。

- [ ] shadow growth 生成 diff + evidence，但不修改 SELF；
- [ ] evidence id 不存在时校验失败；
- [ ] immutable base diff 出现时校验失败；
- [ ] private evidence 生成 public self 时触发 audience 检查；
- [ ] growth version 可回滚；
- [ ] 单次机制整数变化幅度受限。

### 3.12 Tools / plugins / ACP

对应 SPEC §14。

- [ ] 未声明 risk tier 的工具不能注册；
- [ ] 外部内容被包裹为 untrusted data；
- [ ] 插件 SKILL.md 不能覆盖系统安全约束；
- [ ] ACP 高风险动作进入 approval；
- [ ] ACP callback replay 不重复记账/推进；
- [ ] secrets 不进入 ACP prompt/log；
- [ ] tool audit 能关联 corr_id。

### 3.13 Work contract 与 change receipt

对应 SPEC §2.4、§15.4。

- [ ] Dream/Growth/ACP/插件长程任务启动前存在结构化 work contract：goal、inputs、output、constraints、done_when、budget、retry cap、escalation；
- [ ] 超过 retry cap 或 budget 后 harness 停止重试并进入 escalation/aborted 状态；
- [ ] 模型提出的高风险动作不会绕过 policy check 直接执行；
- [ ] 完成/中止后 receipt 记录 context sources、policy/config version、model route、tools、verification evidence、retries、cost、artifact、rollback point/failure reason；
- [ ] receipt 能通过 corr_id 关联 prompt/tool/delivery/job trace；
- [ ] 私密原文不直接复制进 receipt，只存引用/hash/分级摘要。

### 3.14 模型可见体验界面

对应 SPEC §9.5、§14.4。

- [ ] 普通对话 prompt snapshot 不包含 `corr_id`、`seq cursor`、`prompt block`、`retry budget`、`Gate 1/2`、`outbox attempt` 等机器黑话；
- [ ] 操作/安全约束主要由 schema、policy、validator 或 fake executor 拒绝来生效，而不是仅靠长提示词；
- [ ] static prompt 中程序性说明行数/token 数有预算上限，超出即失败；
- [ ] 工具描述 snapshot 简短、单一职责、明确失败状态，不暴露无关内部实现；
- [ ] 工具副作用与权限边界在 schema/描述中如实表达，不被“沉浸感”隐藏；
- [ ] recall/time/tool 结果以自然第一人称语境渲染，数据库字段和调试标签只在结构化 metadata 中出现。

---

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
| 她承诺“明天提醒面试” | 明天合适时间进入主动闸门；quiet hours 则等待 |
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


### 3.14 效率质量门与能力持有成本

- 成本优化报告缺少质量/隐私/承诺履约对照时 MUST 验收失败；
- 主动消息计数必须作为人的注意力消耗，而不是免费动作；
- 工具/插件完整 schema 不得无条件随数量增长进入每轮 prompt；
- compaction 后原始事件必须仍可按 seq/turn 找回，且不得替代 Dream 的证据链。
