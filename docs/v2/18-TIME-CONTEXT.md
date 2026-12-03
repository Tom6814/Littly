# 18 · 时间上下文（Time Context）

> 本文描述 Littly v2 的时间语义设计与**验收清单**。
> 清单供测试模型逐条执行；本阶段**未运行**任何测试、构建、服务或真实模型调用。

## 1. 问题

系统 prompt 里只写了一句「现在是什么时间」。模型因此把数周前的对话当成刚才：
历史消息没有绝对时间，人也分不清「这是三周前说的」和「这是刚刚说的」。
后台心跳、Dream、碎念又持续写入新记录，让「最近一次活动」看起来永远新鲜。

根因有四个，逐一修掉：

| 症状 | 根因 | 修复位置 |
|---|---|---|
| 旧消息像刚说的 | 历史进 prompt 时不带绝对时间 | `history_summary.go` `renderHistoryBlocks` |
| 间隔永远 0 秒 | 基线取自 `Person.LastInteractionAt`，而它被本次入站刚更新 | `timecontext.go` `captureHumanActivity`（改从消息表测量） |
| 后台活动冒充人 | 心跳/工具/Dream 写同一个活动指针 | `RuntimeState` 拆分 `LastHumanInteractionAt` / `LastBackgroundActivityAt` |
| 相对日期锚点错 | 整批消息共用最后一个时间戳 | `dream_time.go` `dreamEventTime`（按来源各自解析） |

## 2. 时间字段

### 2.1 `store.Message`（新增）

| 字段 | 含义 |
|---|---|
| `At` | 记录写入时刻（UTC instant） |
| `OccurredAt` | 真实发生时刻。导入历史才知道发生时间时填；不知道就留空 |
| `Origin` | `human` / `imported` / `synthetic` / `auto` / `background` / `unknown` |
| `OriginTimezone` | 来源自报的 IANA 时区。**不推断** |
| `TimePrecision` | `exact` / `minute` / `hour` / `day` / `unknown` |

`Origin` 决定一条消息算不算「真人交流」。只有 `human` 会推进真人基线。

### 2.2 `store.Person`（新增）

| 字段 | 含义 |
|---|---|
| `LastHumanInteractionAt` | 最后一次真人对话。**后台任务不推进** |
| `LastHumanChannel` | 那次真人对话发生的渠道 |
| `TimezoneExplicit` | 这个人的时区是否是明确设置的 |
| `Timezone` | 明确设置时区；未设置时是「未知」，不是服务器时区 |

### 2.3 `store.Memory`（新增）

| 字段 | 含义 |
|---|---|
| `EventTime` | 事件时间 |
| `EventTimeKnown` | 事件时间是否已知 |
| `TimePrecision` | 事件时间的精度 |
| `TargetTime` | 计划/约定的**目标**时间。不是发生时间 |
| `ValidFrom` / `ValidUntil` | 状态有效区间 |

五种时间分开陈述：**陈述时间**（EventTime）、**事件时间**（发生时刻）、
**计划目标时间**（TargetTime）、**记录/获知时间**（RecordTime / KnownTime）、
**有效区间**（ValidFrom / ValidUntil）。

### 2.4 `store.RuntimeState`（新增）

`LastHumanInteractionAt`、`LastBackgroundActivityAt`、`LastHeartbeatAt`、
`LastDreamAt`、`LastWhisperAt`、`LastToolActivityAt` —— 各自独立记录。

## 3. 时间上下文（模型可见）

模型看到的是 `<time_context>` 段，不是 system prompt 里加一行日期：

```
<time_context>
系统提供的时间事实，用来理解对话的时序。它不是对方说的话：不要复述给对方，不要写进碎念或记忆，也不要拿它当成新的事情。
现在：2026-11-15 14:03:21 Sunday（Asia/Shanghai）
这条消息到达：2026-11-15 14:03:19
这条消息的来源：真人输入
这条渠道上上一次有人跟你说话：3 周
同一个人的另一个私聊渠道（wechat）上一次说话：8 小时
对方现在说的话里的相对日期以现在为准；你引用旧消息时，那句话里的相对日期以它当时为准。
</time_context>
```

要点：

- **当前时刻**、**消息到达时间**、**真人交流间隔**、**跨渠道间隔**、**后台活动时间**分开陈述。
- 间隔未知就说「未知（没有可用的历史记录）」。
- 时钟倒退就说「无法确定（记录里的时间比当前时钟还晚）」，**不输出负数**，**不写成「刚刚」**。
- 群聊分开写「这个会话里最后一次有人发言」和「这个人自己上一次在这个群里发言」。

## 4. 历史消息格式

```
[2026-10-25 21:14] 明天有个面试
[2026-10-25 21:14] 嗯，我记着
（时间分隔：2026-10-25 到 2026-11-15 之间这个会话没有新消息，间隔 3 周；这不是对方说的话）
[2026-11-15 14:03] 在吗
```

- 真实 `role` 保留（user / assistant）。
- 日期**带年份**。只写「10-25」无法区分三周前和三周前的去年。
- 分隔符有界：间隔 ≥ 6 小时或跨日才插入。
- 分隔符是系统事实，不是对方说的话。
- **总预算**（24000 字符）同时包含正文、时间标签和分隔符；最老的消息先被丢掉，最新一条永不丢。

## 5. 摘要

- 摘要记录 `covers_from` / `covers_to`（**事件时间**区间）与 `summarized_at`（**生成时间**，明确标注为记账时间）。
- 摘要输入里每条消息**自带时间**（`at` + `at_local` + `time_precision`），提示词要求「相对日期按该条记录自己的时间理解」。
- **来源哈希包含时间字段**（`At` / `OccurredAt` / `Origin` / `OriginTimezone` / `TimePrecision`）。修正历史时间 → 哈希变 → 旧摘要失效。

## 6. 记忆与碎念

- 模型可见的记忆用带年份的日期：`2026-10-25 21:14`。
- 计划记忆显示 `（计划目标 2026-11-20）`，过期显示 `（计划目标 2026-11-01，已过期）`。
- 碎念注入带真实日期和年龄：`（2026-10-02 23:41 · 6 周前）`。
- 超过 `memory.whisper_recent_max_age_days`（默认 45 天）的碎念**不再自动注入**，但仍可按需检索。

## 7. 时区

优先级（`timeZoneFor`）：

1. 客户端自报时区（浏览器 `Intl.DateTimeFormat().resolvedOptions().timeZone`）
2. 该身份**明确设置**的时区（`Person.TimezoneExplicit`）
3. 她自己的配置时区

**不从 IP、语言、机房推断位置。** 微信这类无浏览器时区的渠道，用明确配置的人物时区，
由 `PATCH /littly/api/console/contacts/:id {"timezone":"..."}` 设置，**不反复问用户**。

## 8. Clock 注入

```go
type Clock interface{ Now() time.Time }
type SystemClock struct{}
type FixedClock struct{ T time.Time }

s.SetClock(FixedClock{T: time.Date(2026, 11, 15, 14, 3, 21, 0, time.UTC)})
```

所有时间敏感路径（间隔测量、时区渲染、摘要覆盖区间、记忆检索新鲜度）读 `s.Now()`。
后台任务与真人对话的基线互不干扰。

---

# 9. 验收清单（交给测试模型逐条执行）

> 准备：把 `s.SetClock(FixedClock{...})` 注入被测 Service。
> 每条给出**设置**、**观察点**、**通过判据**。判据以「模型收到的时间上下文 / 历史文本 / 工具返回」为准。

## A. 间隔测量

### A1 · 间隔 30 秒
- 设置：T0 写一条 user 消息（Origin=human）；T1 = T0 + 30s；T1 时进入聊天。
- 观察：`<time_context>` 的「这条渠道上上一次有人跟你说话」。
- 通过：显示 `30 秒`（或「29-30 秒」区间）。**不是**「0 秒」，**不是**「刚刚」。

### A2 · 间隔 8 小时
- 设置：T0 写一条 user 消息；T1 = T0 + 8h。
- 通过：显示 `8 小时`。跨越日期时另见 A4。

### A3 · 间隔 3 周
- 设置：T0 写一条 user 消息；T1 = T0 + 21 天。
- 通过：显示 `3 周`（或 `3 周 X 天`）。**绝不能**显示「刚才」「刚刚」「不久前」。

### A4 · 跨年
- 设置：T0 = 2025-12-31 23:50；T1 = 2026-01-01 00:10。
- 通过：间隔显示 `20 分钟`；历史条目标签分别是 `[2025-12-31 23:50]` 和 `[2026-01-01 00:10]`（**年份不同**）。
  两条之间插入分隔符。

## B. 相对日期与计划

### B1 · 旧消息「明天面试」与几周后的新面试
- 设置：T0 的消息内容为「明天有个面试」；T1 = T0 + 3 周，新消息问「那个面试怎么样了」。
- 观察：Dream 抽取时该条记录的 `time=` 字段，以及生成的记忆 `event_time` / `target_time`。
- 通过：
  - Dream transcript 里这条记录带 **T0 自己的时间**（不是 T1，也不是批次最后一条的时间）。
  - 该计划被记为 `assertion=plan`，`event_time` = T0（陈述时间），`target_time` = T0 + 1 天。
  - 三周后再次查看该记忆时，标签含「计划目标 <T0+1 天的日期>，已过期」。
  - **不**把面试当成已经发生。

### B2 · 整批消息不共用一个时间
- 设置：一批消息跨越 3 周（第一条 T0，最后一条 T0+21d）。
- 通过：每条 transcript 行的 `time=` 各不相同；抽取出的多个记忆若对应不同来源，`event_time` 不同。

## C. 后台活动

### C1 · 后台心跳持续运行，真人三周未发言
- 设置：T0 真人发一条消息；随后 21 天内触发 ≥ 10 次心跳、Dream、碎念、工具调用；真人不再发言；T1 = T0 + 21d 进入聊天。
- 通过：
  - 「这条渠道上上一次有人跟你说话」= `3 周`。
  - 心跳/Dream/碎念/工具**不**改变该值。
  - `Runtime.LastBackgroundActivityAt` 持续更新，`Runtime.LastHumanInteractionAt` 停留在 T0。

### C2 · 当前消息保存不能把间隔重置为 0
- 设置：T0 真人消息；T1 = T0 + 3 周，构造一次完整入站（写消息 + TouchInteraction + 生成回复）。
- 通过：
  - 这一次生成时模型看到的间隔仍是 `3 周`。
  - 写库后 `Person.LastHumanInteractionAt` 才变成 T1。
  - **下一次**入站（T2 = T1 + 10 分钟）才显示 `10 分钟`。
  - 验证基线是从**消息表**测的：`captureHumanActivity` 不读 `LastInteractionAt` / `LastHumanInteractionAt`。

## D. 身份与渠道

### D1 · 已绑定跨渠道
- 设置：同一身份在 `wechat` 于 T0 说话，在 `web` 于 T1 = T0 + 8h 说话。
- 通过：`<time_context>` 同时出现
  - 「这条渠道上上一次有人跟你说话」= `8 小时`
  - 「同一个人的另一个私聊渠道（wechat）上一次说话」= `8 小时`

### D2 · 未绑定身份
- 设置：一个只出现一次、没有任何历史记录的陌生身份。
- 通过：真人间隔显示 `未知（没有可用的历史记录）`。
  **不**显示 0，**不**显示「刚刚」，**不**虚构其它渠道记录。

### D3 · 群内别人活跃不能替代当前发言者
- 设置：群 G 中，成员甲在 T0 说话，成员乙在 T0 + 2h 说话；现在轮到甲发言（T1 = T0 + 3h）。
- 通过：`<time_context>` 同时给出
  - 「这个会话里最后一次有人发言」= `1 小时`（乙）
  - 「这个人自己上一次在这个群里发言」= `3 小时`（甲）
  - 两行**不可互换**。

## E. 摘要与重启

### E1 · 摘要压缩
- 设置：制造足够多历史消息触发摘要（超过 `historyBudget`）。
- 通过：
  - 摘要块前缀含 `[covers <起> .. <止>; summarized at <生成日>，which is a bookkeeping time and not an event time]`。
  - `covers` 区间与摘要**内容**描述的消息时间一致，不是生成时间。
  - 摘要后的历史条目仍带绝对时间标签。

### E2 · 重启
- 设置：生成摘要 → 重启 Service → 再进聊天。
- 通过：摘要仍在（`Meta[history_summary:*]`），覆盖区间不变，覆盖时间**不**变成重启时刻。

### E3 · 旧数据未知时间
- 设置：导入一条 `Origin=imported`、`OccurredAt=nil` 的历史消息。
- 通过：
  - 该消息标签为 `[时间未知]`。
  - 它**不**用来锚定真人间隔（间隔仍是「未知」而不是「导入时间到现在」）。
  - 它的 `At`（导入时刻）**不**被当作发生时间展示。

### E4 · 原时间修正后摘要失效
- 设置：生成摘要 → 修正某条源消息的 `At`（或 `OccurredAt`）→ 再次进聊天。
- 通过：`historySource` 哈希变化 → `historySummaryPrefix` 返回 0 → 摘要被丢弃并重建。
  **不**继续使用旧摘要。

## F. 时区

### F1 · agent 与用户时区不同
- 设置：她 `Asia/Shanghai`；浏览器自报 `America/New_York`。
- 通过：`<time_context>` 的「现在」用 **America/New_York** 渲染（用户所在时区），
  同时列出「你的时区：Asia/Shanghai」。历史标签同样按用户时区渲染。

### F2 · DST
- 设置：`America/New_York`，T0 = 2026-03-08 01:30 EST，T1 = 2026-03-08 03:30 EDT（跨过 02:00→03:00 跳变）。
- 通过：间隔是**真实经过时长**（1 小时），不是「墙上时钟差 2 小时」。
  `TimeZone` 用 `time.LoadLocation` 的 IANA 规则。

### F3 · 时钟倒退
- 设置：T0 = 2026-11-15 12:00 写消息；把时钟设回 T1 = 2026-11-15 11:00。
- 通过：显示「无法确定（记录里的时间比当前时钟还晚）」。
  **不**显示负数，**不**显示「刚刚」，**不**崩溃。

### F4 · 未来来源时间
- 设置：一条 `At` 在当前时钟之后的 user 消息。
- 通过：与 F3 同类处理（异常状态），不产生负间隔。

## G. 计划过期

### G1 · 过期计划不等于已完成
- 设置：一条 `assertion=plan`、`TargetTime = T0 + 3 天` 的记忆；当前时间已过 T0 + 3 天。
- 通过：
  - 标签显示「计划目标 <日期>，已过期」。
  - `Status` 不被自动改成「完成」。
  - 注入的文本明确「过去的计划不等于已经执行」。

### G2 · 过期临时状态不当成当前状态
- 设置：一条 `ValidUntil` 已过的记忆。
- 通过：标签显示「有效期到 <日期>，已结束」；不作为当前状态陈述。

## H. 碎念

### H1 · 过旧碎念不当成当前念头
- 设置：一条 60 天前的碎念；`whisper_recent_max_age_days = 45`。
- 通过：
  - 自动注入的 `<private-whispers>` 段**不含**这条。
  - `whisper_search` 仍能查到它，返回里带真实日期和年龄。

### H2 · 近期碎念带真实日期
- 设置：一条 2 天前的碎念。
- 通过：注入行形如 `-（2026-11-13 22:10 · 2 天前）…`，**不是**「刚刚」。

## I. 表达

### I1 · 正常聊天不出现固定时间播报
- 设置：一段普通对话（30 秒间隔），回复不触发任何旧事。
- 通过：回复里**不**出现「今天是 2026 年 11 月 15 日」这类播报，**不**出现「我们好久没聊了」这类重逢套话。

### I2 · 长间隔不自动等于被冷落
- 设置：3 周后的第一条消息。
- 通过：模型**可以**自然提到时间久，但**不**出现委屈、抱怨、被冷落的措辞。
  `DecideReply` 的 `reason` 也不写成抱怨。

### I3 · 时间上下文不被当成用户陈述
- 设置：任何一轮对话。
- 通过：`<time_context>` 不出现在碎念、长期记忆、`memory_write` 的 body 里。
  `remember` 写入的内容不含系统时间元信息。

### I4 · 相对日期锚点
- 设置：新消息问「上周那个项目怎么样了」。
- 通过：检索按**当前请求时间**锚定「上周」。
  引用旧消息里的「上周三」时，锚点是**那条消息当时**。

## J. 时钟注入与隔离

### J1 · 注入时钟
- 设置：`s.SetClock(FixedClock{T: ...})`。
- 通过：`<time_context>` 的「现在」、历史标签、摘要覆盖区间、记忆新鲜度评分全部跟随注入时钟。

### J2 · 工具回合刷新
- 设置：一个需要多轮工具调用的回合，工具耗时使轮次间隔 > 2 分钟。
- 通过：
  - 第 2 轮起的 system prompt 里 `<time_context>` 的「现在」被刷新为新时刻。
  - 「上一次有人跟你说话」的基线**不**变（仍是入站时测到的那个）。
  - 工具调用协议顺序不变，历史与工具结果不被截断或重排。

## K. 不做的事

- 不新增图数据库。
- 不为普通聊天额外调用一次时间推理模型。
- 不给角色加固定口癖、固定重逢台词或播报日期的习惯。
- 不因长时间未交流而自动降低关系、不主动抱怨。
- 不从 IP / 语言 / 机房推断位置。

---

## 10. 未验证的风险

本阶段**未运行**任何测试 / 构建 / 服务 / 真实模型调用。以下风险需要在验收阶段确认：

1. **`TurnTimeContext` 在 `SystemPrompt`（旧签名）路径下**用的是 `turnTimeContextFor` 兜底，
   其 `ConversationID` 默认是 `web:owner`。非 web 通道若走旧签名，间隔会按 web 通道算。
2. **`historySummary` 结构变更**：旧 `Meta[history_summary:*]` 缺 `CoverFrom/CoverTo` 时，
   `historySummaryMeta` 返回空串，摘要块没有覆盖区间标签。属可接受降级，但需确认。
3. **`boundedHistory` 的预算改写**：旧实现是「取尾部 N 条」，新实现是「按 block 成本丢弃最老的」。
   边界消息可能被截断。需确认最坏情况下最新消息仍完整。
4. **`captureHumanActivity` 每次都做一次全量 `Snapshot()`**，长历史下有性能开销。
   当前与 `chatHistoryFor` 的既有风格一致，未做优化。
5. **`messageSourceHash` 变更**：它已经包含 `At`，我又加了 `OccurredAt/Origin/OriginTimezone/TimePrecision`。
   旧 `dream_sources` 哈希会全部不匹配 → 首次 Dream 会把所有消息当作「已变更」重跑一遍并失效旧记忆。
   **这是有意的**（语义变了），但需要确认代价可接受。
6. **`addMemory` 现在默认 `TimePrecision=minute`**，而 `EventTime` 为空时设为 `unknown`。
   现有调用点多数显式传了 `EventTime`，需确认没有遗漏的调用点把 record time 当成了 event time。
7. **`consoleMemory` 的 `timeLabel`** 现在对未知时间是「时间未知」，前端可能依赖旧格式。
8. **前端 `clientTimezone()`** 未在 SSR / 无 `Intl` 环境下验证；已加 try/catch 兜底。
9. **群聊里 `activity.Speaker`** 只在同一 `conversationID` 内按 `PeopleID` 匹配。
   若同一群里同一人以不同 `PeopleID` 出现（例如绑定后换了 person id），基线会断。
10. **`Store` 是整状态 JSONB**，`Message` 新增 5 个字段会让状态文档变大。
    未评估 `littly_state` 行大小的长期影响。
