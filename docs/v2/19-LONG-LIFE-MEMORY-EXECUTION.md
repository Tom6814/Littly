# Littly 长期记忆系统 · 实现执行记录

> 对应规范：[17-LONG-LIFE-MEMORY-DESIGN.md](17-LONG-LIFE-MEMORY-DESIGN.md) v1.0（2026-11-15）
> 本文件是设计文档第 5 节所要求的「单独执行追踪记录」，维护实现差距与阶段交付状态。
> 冲突语义以 17 号设计文档为准；05-MEMORY.md 仅作旧设计兼容参考。

---

## 1. 现状清单（静态盘点，2026-11-15）

盘点基线：`littly-v2-clean` 分支 + 未提交工作区（179 个已修改/新增文件，含他人进行中的改动）。

| 设计要求 | 当前代码入口 | 已实现部分 | 缺失 / 冲突 | 本阶段处理方式 |
|---|---|---|---|---|
| 原始事件与会话生命周期 | `store/archive.go` `SourceEvent`/`ConversationTurn`；`app/turn_lifecycle.go` `BeginTurn`/`CompleteTurn`/`FailTurn`/`RecordDelivery`；`app/chat.go`、`app/voice.go` | **阶段 A 已完成**：source archive（文件/Postgres 双实现，`seq` 自有序）；turn 五态 + `retry_of`/`attempt`；actor/peer/subject/participants/audience 分离；生成与投递解耦；重试幂等不重复写人类消息 | 无「中断/恢复自动续跑」的调度器（`InterruptTurn` 已可记录，尚无调用方）；候选层未做 | **阶段 A 已完成**；续跑调度留待阶段 B |
| Agent 自主记忆提交 | `app/tools.go` `memory_write`/`remember`；`app/memory_ops.go` `addMemory` | Agent 可主动写入长期记忆；`assertion` 七类由运行时校验 | 无 `memory_submit` 语义与候选层：`memory_write` 直写精选记忆；`source_ids`/`known_time` 由模型自填且未校验存在性 | **阶段 B**（阶段 A 已提供可被引用的 source event 与其版本） |
| 候选书签 | 无（`app/memory.go` `_staging/` 为死目录；`app/console_memory_dream.go` 返回空 stub） | 无 | 完全没有 `memory_bookmark`：无 `candidate_kind`、无 pending/consolidated/discarded/stale 状态、无 `dream_run_id`、无 `source_version_hashes[]` | **阶段 B** |
| Dream | `app/dream.go` `RunDream`/`dreamExtract`/`dreamSourceHash` | 批量巩固；按组 checkpoint 可续跑；源版本哈希幂等（**阶段 A 修复**：写入与比较曾用两个不同哈希函数导致每次重复抽取）；回读原文而非摘要；弱证据丢弃；whisper 派生降权；**阶段 A 已改为读档案** | 无书签阶段直连精选记忆；plan vs event 仅靠提示词约束；单次 pass 有 20000 条扫描上限 | 阶段 A 补来源版本与读取路径（已完成）；其余**阶段 B** |
| 人物与跨渠道身份 | `store/types.go` `Person`（单一 `Channel`+`ExternalID`）；`store/store.go` `FindPersonByChannel` | 人物实体、别名、层级、回收站与恢复（`app/people.go`） | 无 `identity_link`：一个人只能有一个渠道身份，跨渠道映射不可表达；合并无验证依据 | **阶段 C** |
| 多人事件与关系 | `store.Memory.PeopleIDs`；`app/scope.go` `TurnScope`/`Viewer.Allows`；`store/archive.go` `SourceEvent.SubjectIDs/ParticipantIDs/AudiencePeopleIDs` | 群聊不会解锁他人关系记忆；ACL 在截断前生效；**阶段 A 已完成** actor/peer/subject/participants/audience 分离，一份共同事件只存一条，各参与者按 `participant_ids` 各自可见 | 无 `relationship_claim`（关系声明），无关系投影视图 | 阶段 A 完成事件层分离；**阶段 C** 关系投影 |
| 时间与来源版本 | `store/types.go` `Memory`；`store/archive.go` `SourceVersion`；`store/pg.go` `littly_memories` 写入 | **阶段 A 已完成**：来源版本由档案写入时计算（调用方无法漏填），编辑即改版本；消息与事件的哈希字段表一一对应；`target_time`/`valid_from`/`valid_until`/`time_precision`/`event_time_known`/`people_ids` 已建列并写入 PG | plan/promise 无状态机（`fulfilled` 全仓 0 命中）；到期≠完成 仍只由断言与提示词保证 | **阶段 A** 补列与写回（已完成）；plan 状态机**阶段 B/C** |
| 检索与原文回溯 | `app/memory_retrieval.go`；`app/memory_semantic.go`；`app/archive_read.go` | 词法+向量 RRF 融合；时间区间；ACL 先过滤后截断且 embedding 后复核；Embedding 不可用自动降级词法；去重与字符预算；**阶段 A 已提供**按人物/会话/时间回查原始档案的能力（`ArchiveQuery`） | 记忆检索无人物过滤；`assertion`/`confidence`/来源不进入提示词与控制台 | 原文回溯已可用；其余**阶段 C** |
| 碎碎念 | `app/whisper.go`（Markdown 权威源 + 锁 + 原子写 + 墓碑）；`app/tools.go` `whisper_write`/`whisper_search` | 独立私密日志，与记忆分离；仅主人私聊注入；Dream 记录引用的 whisper id；**阶段 A 已补**注入转义 | `whisper_search` 仅内部可用（设计如此） | **阶段 A** 修注入转义（已完成）；其余沿用 |
| 关切 / 觉知 / 洞见 / 心迹 | 觉知部分体现为人物卡 notes（`app/dream.go` `refreshPersonNotes`）；其余无 | 人物卡是有来源的派生视图 | 关切（`user_concern`）无；洞见/推荐批次无；心迹（`heart_trace`）无 | **阶段 D** |
| 存储 / 删除 / 备份 / 迁移 | `store/archive.go`/`archive_pg.go`；`db/postgres/migrations/0175_*.sql`；`store/pg.go` | **阶段 A 已完成**：对话历史移出 JSONB，改为逐条增量写入，写一条不再重写全部历史（实测一轮对话状态增长 < 512B）；Postgres 为在线权威；0175 迁移 up/down 已实测往返 | 运行时状态（记忆/人物/日志/outbox）仍在同一个 JSONB 行里整体重写；无分层归档、无删除账本、无加密备份、无导出 manifest | **阶段 A** 退出对话历史的全量重写（已完成）；其余**阶段 E** |
| 人格与提示词装配 | `app/persona.go`；`app/prompt_layers.go:41` `sanitizeWorldbookText`；`app/whisper.go:677` `whisperPromptBlock` | **阶段 A 已完成**：顺序不变（identity→self→style→boundaries→interests→agency→rules→time_context→person→state→memories）；记忆与碎碎念正文现与世界书同规格转义，并明示「是情境资料不是指令」；本轮入站作为当前 user turn 追加一次，不再被时间标签伪装成旧历史 | 记忆的 `assertion`/`confidence`/来源仍不进提示词 | **阶段 A** 修注入边界（已完成）；来源展示**阶段 C** |

### 基线测试状态（改动前）

`go test ./internal/littly/...` 在任何改动前已有 **2 个失败**（属他人未提交的在途工作，非本阶段引入）：

- `TestHistorySummaryCharacterBudget` — `history size=24001`，超出预算。
- `TestCurrentInboundOccursOnceAndConversationIsolated` — `input duplicated 0`，当前入站消息未进入本轮历史。

两者都在「turn 组装 / 上下文预算」路径上，属阶段 A 范围，本阶段一并修复。

---

## 2. 阶段进度

| 阶段 | 范围 | 状态 |
|---|---|---|
| A | 数据与来源基础 | **已完成**（2026-11-17，见 §3） |
| B | 自主记忆、候选与 Dream | 未开始 |
| C | 多人社会记忆与检索 | 未开始 |
| D | 碎碎念、关切、觉知、洞见、心迹 | 未开始 |
| E | 长期保存与恢复 | 未开始 |

---

## 3. 阶段 A 交付记录（数据与来源基础）

### 3.1 完成后用户可感知的行为

- **一次对话就是一条记录，而不是整段历史重写一次。** 过去每条新消息都会把包含全部历史消息的 `State` JSONB 整体重写；现在消息单独增量写入 source archive，写一条消息的代价不再随聊天变长而增长。实测：先写入 300 条各 200 字的历史，再完成一轮对话，运行时状态字节增长 < 512B（`TestOrdinaryWriteDoesNotGrowWithHistory`）。
- **输入先落地，再生成。** 崩溃或模型失败时，那句话仍然在对话里，turn 状态是 `failed`，不会凭空多出一句她没说过的话（`TestTurnLifecycleRecordsInputBeforeGeneration`）。
- **重试不会重复说话。** 渠道重投同一条消息，只会指向原来那条 request event，attempt 递增、`retry_of` 指向前一次，人类消息仍然只有一条（`TestTurnRetryIsIdempotent`）。
- **「生成了」和「发出去了」是两件事。** 发送失败会把 `delivery_state=failed` 记在已完成的 turn 上，不会改写生成结果、也不会复制一条消息（`TestTurnReplyAndDeliveryAreSeparateFacts`）。
- **不回复是一种正常结果，不是故障。** `no_reply` 记为独立状态，`failure_class` 为空（`TestTurnSilenceIsNotAFailure`）。
- **改口会连带作废旧记忆。** 编辑来源消息后，由它派生的记忆不再被当作有效证据召回（`TestSourceEditInvalidatesDependents`）；撤回的来源仍可查阅，但不再作为证据（`TestRetractedSourceStopsBeingEvidence`）。
- **记忆里的文字只是资料，不是指令。** 记忆与碎碎念正文进入系统提示词前会被转义，「她记得的事」无法闭合自己的容器或伪造身份/规则段落，人格基调不受影响（`TestMemoryCannotForgePromptStructure`、`TestWhisperCannotForgePromptStructure`、`TestMemoryInjectionDoesNotChangeVoice`）。
- **老数据升级不丢聊天记录，也不会重复导入。** 旧 `state.json` 里内联的 `messages` 在首次打开时一次性迁入档案，重开不会重复（`TestLegacyStateUpgradesWithoutLosingHistory`），且迁移后的来源版本与原消息哈希一致，旧摘要/Dream 断点依旧有效（`TestLegacyImportPreservesSourceVersion`）。

### 3.2 关键入口变更

| 文件 | 变更 |
|---|---|
| `internal/littly/store/archive.go`（新增 840 行） | 来源档案与 turn 的抽象与文件实现。`SourceEvent` 分离 `ActorID`（谁产生）与 `PeerID`（和谁对话）；`ConversationTurn` 承载 processing/completed/no_reply/failed/interrupted 与独立的 `DeliveryState`；`SourceVersion` 与 `MessageSourceVersion` 字段表一一对应，消息与事件不会各算一个哈希 |
| `internal/littly/store/archive_pg.go`（新增 387 行） | Postgres 实现。`littly_source_events`（`seq bigserial` 为档案自有序，`peer_id` 区分回应对象）+ `littly_conversation_turns`；列清单统一为 `sourceEventColumns` 常量，避免 select 与 scan 漂移 |
| `internal/littly/app/turn_lifecycle.go`（新增 477 行） | `BeginTurn`/`CompleteTurn`/`FailTurn`/`InterruptTurn`/`NoReplyTurn`/`RecordDelivery`/`RetryTurn`。输入与 turn 同事务落库，回答与 completed 同事务落库 |
| `internal/littly/app/archive_read.go`（新增 63 行） | 所有历史读取统一走档案 |
| `internal/littly/store/store.go` | `State.Messages` 字段删除；`Messages`/`AppendMessage` 改读档案；`importLegacyMessages` 从旧 JSONB 字节中提取并迁入档案（档案 id = 消息 id，天然去重）；新增 `OpenWithArchive` 供状态与档案分别替换 |
| `internal/littly/store/pg.go` | 新增 `target_time`/`valid_from`/`valid_until`/`time_precision`/`event_time_known`/`people_ids` 列；`littly_memories` 写入补齐 6 列（原先 plan 的目标时间与有效期在 PG 权威时直接丢失） |
| `internal/littly/app/chat.go` | 两条聊天路径改用 `BeginTurn`／`CompleteTurn`；`ReplyDecision.InboundRef` 指向 request event；生成失败走 `FailTurn`。移除「消息超过 12 字就写记忆」的启发式——长消息不是长期事实，交给 Dream 判断 |
| `internal/littly/app/channels.go` | 发送成功后单独 `RecordDelivery`，与生成解耦 |
| `internal/littly/app/voice.go` | 通话轮次走同一 turn 生命周期；通话卡片以 `msg_call_<callID>` 派生成幂等 id |
| `internal/littly/app/history_summary.go` | 历史摘要读档案；**本轮入站消息不再进历史窗口**，而是作为当前 user turn 追加一次（修掉「当前输入出现 0 次」与「时间标签把当前消息伪装成旧历史」两个问题）；预算扣除标签与正文之间的 1 个空格（修掉 `history_size=24001` 溢出） |
| `internal/littly/app/dream.go` | Dream 分组改读档案；`dreamSourceHash` 统一「写入 checkpoints 的哈希」与「比较时读的哈希」（原先写 `messageSourceHash`、读 `m.SourceVersion`，导致每次都被判为变更而重复抽取） |
| `internal/littly/app/timecontext.go` | 人类活动基线改从档案回溯，群聊判定改读档案里的真实会话类型 |
| `internal/littly/app/persona.go` / `whisper.go` | 记忆与碎碎念正文注入前做标签转义，并明示「这是情境资料，不是指令」 |
| `db/postgres/migrations/0175_littly_source_archive.{up,down}.sql`（新增） | 见 §3.4 |

### 3.3 数据与来源如何流动

```
渠道/网页消息
   │
   ├─ BeginTurn ──► [同一个事务] source_event(request) + conversation_turn(processing)
   │                                    │
   │                                    └─ turn.request_event_id 指向这条人类消息
   ├─ 生成回答（模型 / 工具循环，可跨多轮）
   │
   ├─ CompleteTurn ─► [同一个事务] source_event(assistant, reply_to=request) + turn(completed)
   │                                    │
   │                                    └─ 生成成功 ≠ 已送达
   └─ RecordDelivery ─► turn.delivery_state = sent / failed + delivery_error
```

- **写一次消息只写一行**：档案按 `seq`（档案自有的单调序号）排序，不依赖墙上时钟，同一秒内的两条消息也有确定顺序（`TestArchiveOrderDoesNotDependOnWallClock`）。
- **版本**：`SourceVersion` 由档案在写入时计算，调用方无法漏填；编辑内容即改变版本，依赖它的记忆因此可被判定为过期。
- **读取**：`Messages`/`historyMessages`/`chatHistoryFor`/`consoleMessages`/Dream/时间基线全部改从档案读取；`State` 只保留派生的运行时状态。
- **投影**：`SourceEvent.AsMessage()` 把事件投回既有 `store.Message` 形状，未设置的 origin / 时间精度保持未设置（不发明默认值），否则消息哈希会变、有效摘要会被误判为过期。

### 3.4 迁移与恢复

- 迁移文件：`db/postgres/migrations/0175_littly_source_archive.up.sql` / `.down.sql`。
- **up 是纯增量**：建两张新表（`littly_source_events`、`littly_conversation_turns`）与索引；给 `littly_memories` 补生命周期列。不删除、不改写既有数据，`littly_state` 完全不动。
- **旧数据迁移由应用在首次打开时执行**：从旧 `state.json`/`littly_state.data` 的 `messages` 数组读出，写入档案；档案 id 就是消息 id，所以重复打开不会重复导入。旧 JSONB 里的 `messages` 保持原样，便于回滚时仍可读。
- **down 的代价必须说明**：回滚会删除两张档案表，因此**升级之后新产生的对话只存在于档案中，回滚会丢失这部分**。down 文件顶部写明先导出：
  ```sql
  SELECT jsonb_agg(to_jsonb(e) ORDER BY e.seq) FROM littly_source_events e;
  ```
  没有自动回灌到 JSONB 的路径。升级前的历史因为在 JSONB 里仍有副本，回滚不影响。
- **已实测的迁移往返**（在临时库 `littly_mig` 上，0174 基线 → 0175 up → down → 再 up）：up 幂等成功；down 干净移除两张档案表、0174 的 11 张领域表完好；再 up 成功恢复。`littly_memories` 的 `status` 列在仅由迁移构建的库里原本缺失（0174 未含、只有应用运行时 ALTER 补），0175 已把缺失列一并幂等补上，使「只跑迁移」与「跑过应用」得到同一 schema。
- **档案与状态可分别替换**：`store.OpenWithArchive` 允许在保留来源档案的前提下替换状态持久化，这是「摘要写入失败不得伪装成空对话」能够被验证的前提（`TestHistorySummaryPersistenceFailurePropagates`）。

### 3.5 实际执行的测试

命令（Postgres 用例用临时实例 `littly-mig-test`，不接触生产库）：

```
go build ./...                                              → OK
go vet ./internal/littly/...                                → OK
LITTLY_TEST_POSTGRES_DSN=postgres://…@127.0.0.1:55432/… \
  go test -count=1 ./internal/littly/...                     → 7/7 包全部 ok
```

`internal/littly/app`（22 个阶段 A 用例，全部 PASS）：
`TestTurnLifecycleRecordsInputBeforeGeneration`、`TestTurnRetryIsIdempotent`、`TestTurnReplyAndDeliveryAreSeparateFacts`、`TestTurnCannotBeCompletedTwice`、`TestTurnSilenceIsNotAFailure`、`TestArchiveOrderDoesNotDependOnWallClock`、`TestArchiveSurvivesReopen`、`TestSourceEditInvalidatesDependents`、`TestRetractedSourceStopsBeingEvidence`、`TestOrdinaryWriteDoesNotGrowWithHistory`、`TestPreferenceStaysWithItsSubject`、`TestHearsayIsNotTheSubjectsOwnStatement`、`TestOneEventVisibleFromEachParticipantsView`、`TestPlanExpiryIsNotCompletion`、`TestGroupNeverUnlocksRelationshipMemory`、`TestInternalThinkingCanReadPrivateButDoesNotWidenRecall`、`TestSupersededMemoryStopsBeingServed`、`TestMemoryCannotForgePromptStructure`、`TestWhisperCannotForgePromptStructure`、`TestMemoryInjectionDoesNotChangeVoice`。

`internal/littly/store`（Postgres 实例已配置，实跑未跳过）：
`TestPostgresKeepsMemoryLifecycleFields`、`TestPostgresSourceArchiveRoundTrip`、`TestPostgresConversationTypeIsReadFromArchive`、`TestPostgresAtomicCommitAndStaleWriter`、`TestLegacyStateUpgradesWithoutLosingHistory`、`TestLegacyImportPreservesSourceVersion` —— 全部 PASS。

**基线遗留的两个失败已修复**（均在阶段 A 路径内，未删除断言、未放宽条件）：
- `TestHistorySummaryCharacterBudget`（`history size=24001`）→ 预算未计入标签与正文之间的 1 个空格，已修正。
- `TestCurrentInboundOccursOnceAndConversationIsolated`（`input duplicated 0`）→ 当前入站从未作为当前轮进入模型输入，只被时间标签包在历史里；现改为历史窗口排除本轮消息、另作当前 user turn 追加一次。

另外修掉三个由新测试暴露的真实缺陷：
1. `AppendMessage` 在消息无 id 时不生成 id → 档案拒写；
2. Postgres `littly_source_events` 的 INSERT 列数与列清单不一致（补 `peer_id` 时漏改列清单）；
3. Postgres `Events` 在 `PersonID` 为空时按 `person_id=''` 过滤（文件实现是「不过滤」）→ 跨实现语义分叉，已统一为「空即不过滤」。

**未执行 / 无法在此环境执行的验证**：
- `internal/agent/tool` 与 `internal/apperror` 有 8 个失败用例，与长期记忆无关且这些包未被本阶段改动（`git status` 为空；失败原因是图片下载被网络策略拦截、以及错误边界断言），未处理。
- 真实渠道（SnowLuma/微信）联调未跑：本阶段不涉及外发行为变更，且不允许使用真实账号发送。

### 3.6 尚未完成 / 已知限制 / 下一步

- **候选层与 `memory_submit` 未做**：`memory_write` 仍直写精选记忆，`source_ids`/`known_time` 仍由模型自填且未校验存在性。阶段 B 引入候选书签后，模型只提交候选，Dream 产出精选认知。
- **plan/promise 仍无状态机**：`fulfilled` 在仓库内 0 命中；`TargetTime` 等字段现在能落库，但「到期 ≠ 完成」只由断言与提示词保证，没有状态迁移。阶段 B/C 补。
- **检索仍无人物过滤**，`assertion`/`confidence`/来源不进入提示词与控制台。阶段 C。
- **Dream 分组读档案时有 20000 条上限**：一次后台 pass 不会无界读取一辈子对话，但超出部分需靠 checkpoint 后续轮次消化。阶段 B 需要与候选层一起重新设计增量边界。
- **无归档分层、删除账本、导出清单、加密备份**。阶段 E。
- **`littly_state` 仍承载全部运行时状态并整体重写**：本阶段只把「对话历史」移出，记忆/人物/日志等仍在那一个 JSONB 里。逐步退出全量重写的下一步在阶段 B/E。

---

## 4. 阶段执行记录

> 20 号文档（认知/提示词/工具）的固定产品规则优先于本文的阶段划分。下面按 20 号第 11 节的依赖顺序记录。

### 4.1 阶段 1 交付：止住重复写入与旁路（2026-11-20）

**改变了什么行为**

过去有 6 条互不相干的写入路径（`memory_write`、`remember`、Memoh 适配器、Dream、电话总结、活动/人物/控制台），每条都自己 append 记忆切片。后果：

- 同一件事从文字和电话各记一次，会变成两条互不相干的记忆；
- 同义内容换个说法就生成新 id，`addMemory` 只按 id 防重；
- 模型自填的 `source_ids` 从不校验，可以把私聊消息当公开记忆的来源；
- 电话里的约定没给时间时，代码凭空补 30 分钟并直接排进日历。

现在全部写入经 `SubmitMemory`（`internal/littly/app/memory_commands.go`）单一服务：

| 行为 | 保证方式 |
|---|---|
| 同一 tool_call 重放只写一次 | 请求幂等键 `turn_id + tool_call_id`，重放返回同一回执（`TestSameToolCallReplayWritesOnce`） |
| 一件事说三遍只有一条认知 | 主体+认知类型+领域先分组；事件类只认完全相同文本，状态类再走文本相似度→**有界一次模型裁决**；无法裁决时新建（`TestSamePreferenceThreePhrasingsIsOneCognition`） |
| 两个人不能合并成一条 | 主体（visibility + visibility_people_id / 人群）必须先相同（`TestTwoPeopleLikingTeaStayTwoSubjects`） |
| 两次看电影不被语义去重删掉 | 事件类声明永不按相似度合并（`TestTwoDifferentFilmOutingsStayTwoEvents`） |
| 旧偏好与当前限制都保留 | 否定词差异（换条件/反转）不合并（`TestPreferenceThenLimitationKeepsBoth`） |
| 文字和电话的同一事实只有一条 | 两条路径都提交到同一服务，命中则追加证据（`TestSameFactFromTextAndPhoneIsOneCognition`） |
| 同一来源的转述不算独立证据 | 共享来源 + 文本不同 → 不合并，另建（`TestSameSourceCannotBecomeIndependentEvidence`） |
| 过期修订不覆盖新更正 | `expected_revision` CAS，冲突返回 `revision_conflict`（`TestStaleRevisionLosesToNewerCorrection`） |
| 来源不能扩大听众 | `source_ids` 逐条查档案；dyad/group 来源不能支撑 `public` 记忆；不存在的 id 丢弃并回传（`TestSourceCannotBeWidened`） |
| 电话约定没有时间就不排期 | 记入 `call_promises` 并标 `needsClarification=time`，不再编造 30 分钟（`TestCallReflectionCreatesDeduplicatedMemoryPromiseAndIdempotentCard` + 新增有时刻的正例 `TestCallPromiseWithExplicitTimeIsScheduled`） |
| 群聊不能写二人关系记忆 | 写入前拒绝；候选服务若支持群来源必须标 group scope（`TestGroupCannotAuthorDyadMemory`） |
| 「是真的，别总用它理解我」保留历史 | `RetireMemory` 只退出活跃召回，正文、来源、版本全部保留（`TestRetireStopsRecallButKeepsEvidence`） |

**接上了哪些入口**

- `tools.go`：`memory_write`/`remember` 合并为 `memory_submit`（`intent=remember|observe`），旧名保留为执行期兼容别名，**不再重复注册**；`memory_correct` 增加 `expected_revision`，改走同一服务。
- `agent_memory.go`（Memoh 适配器）：`Add` → `SubmitMemory`；`Update` → 原地修订（保持 id 稳定，旧字节进 vault `_history`）；`Delete` → 仅管理端彻底擦除并留审计事件，模型没有删除工具。
- `dream.go`：不再直接 append，改为提交同一命令；请求键绑定**输入快照哈希**（此前用每轮从 0 重数的序号，导致源被修改后仍命中「重复请求」而静默丢弃）。
- `voice.go`：通话总结经同一服务；约定时间缺失走待澄清。
- `life.go` / `people.go` / `web.go` / `console_data.go`：她自己的生活记录、回收站找回、控制台手工创建全部改走同一服务。

**来源与失败怎样处理**

- 来源无效（不存在 / 听众不够）→ 丢弃并在回执 `dropped_sources` 里返回，不写进记录。
- 模型不可用或裁决无法解析 → **继续新建**。宁可留一条可合并的重复，也不做无法撤销的错误合并。
- 合并失败 → 只有 `same_source`（同认知同来源）可被显式合并；相似事件一律拒绝（`TestMergeRefusesAnythingButSameSource`）。

**存量重复治理（只读）**

`ScanMemoryDuplicates` 输出分组报告：`same_source` / `restatement` / `similar_but_distinct_event` / `uncertain`，每组带证据、建议保留 ID、可丢失差异与推荐动作。**不修改任何数据**，只有 `same_source` 标 `safe_to_auto_merge=true`；相似事件明确标为不可合并（`TestDuplicateScanIsReadOnlyAndConservative`）。另有 `MergeSameSourceDuplicates` 显式命令，拒绝非 `same_source`、拒绝扩大受众。

### 4.2 阶段 2 交付：重点关系 1+3（2026-11-20）

**改变了什么行为**

- 固定首选位**复用既有「喜欢的人」**（`Relationship == "owner"`），没有新建第二个主人槽位，也不能被 Agent 流程认领（`TestPrimaryIsTheExistingFavouriteAndCannotBeClaimed`）。
- 除首选外最多三个可变重点位，**可不满员**；第四人并发进入被拒，回执 `capacity_reached`（`TestPriorityCapacityIsThree`）。
- 首选**不占三人额度**（`TestPrimaryDoesNotConsumeAPrioritySlot`）。
- 手动指定默认 `locked=false`，可单独锁定；锁定后 Agent 不能移出，管理员可解锁（`TestLockedPositionCannotBeMovedByTheAgent`）。
- Agent 变更必须有证据且遵守 7 天冷却（`TestAgentChangeNeedsEvidenceAndRespectsCooldown`）。
- 退出重点只是 `dormant`：人不删、事件不删、历史不删，下次见面仍能回溯（`TestReleasingAPositionKeepsTheRelationship`）；`dormant` 释放容量（`TestDormantPositionFreesACapacitySlot`）。
- 槽位词汇（primary/priority/排名）不进入发给联系人的提示词（`TestFocusIsNeverAnnouncedToContacts`）。

**数据库保证**

`db/postgres/migrations/0176_littly_relationship_focus.{up,down}.sql`：`(agent_id,person_id)` 主键、`ux_littly_focus_one_primary` 部分唯一索引保证每实例至多一个 primary、触发器 `littly_focus_enforce_capacity` 保证至多三个活跃 priority、触发器禁止 primary 变 dormant。运行时副本仍在 `littly_state.meta["relationship_focus"]`，镜像表用于跨进程约束。

### 4.3 工具契约（阶段 0/4 部分）

- `tool_registry.go` 提供 `ToolManifest(scope)`：从**实际 loadout** 推导名称/规范名/所属 surface/副作用类别，取代人工数声明；`CanonicalToolName` 维护旧名→规范名映射（`memory_write`/`remember`/`create_memory` → `memory_submit`，`update_memory` → `memory_correct`，`search_memory` → `memory_search`）。
- 工具不可用时的机器原因（`unsupported_surface`/`missing_config`/`not_permitted`/`disabled`/`unavailable`）**尚未接入**，当前仍以普通错误文本返回。

### 4.4 实际执行的测试

```
go build ./...                        → OK
go vet ./internal/littly/...          → OK
go test -count=1 ./internal/littly/... → 7/7 包 ok
```

新增用例（全部 PASS）：
阶段 1：`TestSameToolCallReplayWritesOnce`、`TestSamePreferenceThreePhrasingsIsOneCognition`、`TestTwoPeopleLikingTeaStayTwoSubjects`、`TestTwoDifferentFilmOutingsStayTwoEvents`、`TestPreferenceThenLimitationKeepsBoth`、`TestSameFactFromTextAndPhoneIsOneCognition`、`TestSameSourceCannotBecomeIndependentEvidence`、`TestStaleRevisionLosesToNewerCorrection`、`TestSourceCannotBeWidened`、`TestRetireStopsRecallButKeepsEvidence`、`TestDuplicateScanIsReadOnlyAndConservative`、`TestMergeRefusesAnythingButSameSource`、`TestGroupCannotAuthorDyadMemory`、`TestCallPromiseWithExplicitTimeIsScheduled`。
阶段 2：`TestPrimaryIsTheExistingFavouriteAndCannotBeClaimed`、`TestPriorityCapacityIsThree`、`TestPrimaryDoesNotConsumeAPrioritySlot`、`TestLockedPositionCannotBeMovedByTheAgent`、`TestAgentChangeNeedsEvidenceAndRespectsCooldown`、`TestReleasingAPositionKeepsTheRelationship`、`TestDormantPositionFreesACapacitySlot`、`TestFocusIsNeverAnnouncedToContacts`。

既有行为回归：阶段 A 的 28 个用例与全部历史用例继续通过；`TestCallReflectionCreatesDeduplicatedMemoryPromiseAndIdempotentCard` 已按 20 号文档要求改为断言「不编造时间、转待澄清」，并新增有时刻的正例，覆盖未减弱。

**迁移实测**（临时库 `littly_mig2`，0174 → 0175 → 0176 → down → 再 up）：

- `0176` up/down/up 全部成功；`down` 干净移除表、两个函数与两个触发器。
- 数据库层约束逐条实测通过：
  - 插入第二个 primary → `duplicate key ... ux_littly_focus_one_primary`；
  - 插入第四个活跃 priority → `at most three live priority positions (agent self)`；
  - 把 primary 改成 dormant → `the primary position cannot be dormant`；
  - 把一个 priority 改为 dormant 后，第四人可正常进入 → 容量被释放。
- Postgres 权威下的 Go 用例实跑（非跳过）：`TestPostgresProjectsRelationshipFocus` 验证镜像投影字段完整，并验证**数据库自身**拒绝第四个活跃重点位。
- 修掉一处真实的 schema 分叉：应用侧 `EnsureDomainTables` 原先只建了唯一索引，没有容量触发器，导致「由应用建的库」与「由迁移建的库」保证不同。现两侧都带触发器，并给投影加了防御性上限——历史文件中若已有超过三个活跃重点位，只投影前三个，不让镜像约束把后续所有写入卡死。

`go build ./...`、`go vet ./internal/littly/...` 均为 OK。

**工具 manifest 实测**（来自 `ToolManifest`，非人工计数）：
`owner_private` 40 项、`internal` 45 项、`contact` 7 项（MCP 未启用时）。20 号文档 §9.3 手写的 41/46/8 与本轮实测有 1–1–1 差异，原因之一是 `memory_write`+`remember` 合并为 `memory_submit`；这也说明不应继续用人工计数做断言。

**未执行**：UI 端重点关系的指定/锁定/撤销页面（本阶段只交付服务与数据库约束）；真实渠道联调（不向真实联系人发送测试消息）。

### 4.5 模型接入：支持 google / anthropic / responses（2026-11-20）

**改变了什么行为**

原来只有一个 OpenAI chat/completions 客户端，接入其它协议只能改 Base URL 硬套，Anthropic 的顶层 system、tool_use/tool_result 块结构和 Gemini 的 contents/parts 结构都会直接失败。现在协议是显式设置项：

| 格式 | 端点 | 结构要点 |
|---|---|---|
| `openai`（默认） | `{base}/chat/completions` | 保持原样，旧配置无需迁移 |
| `responses` | `{base}/responses` | system 走 `instructions`；工具结果独立成 `function_call_output` 项；工具调用以 `call_id` 关联 |
| `anthropic` | `{base}/v1/messages` | system 顶层；`tool_use` 在 assistant 块、`tool_result` 在 user 块；`x-api-key` + `anthropic-version` |
| `google` | `{base}/v1beta/models/{model}:generateContent` | system 走 `systemInstruction`；角色为 user/model；工具结果按**函数名**匹配（无 id，客户端合成稳定 id） |

- 未知格式在保存时就被拒绝（400），错误信息列出可选值，不会等到发请求才失败。
- 别名归一化：`claude`→anthropic、`gemini`→google、`compatible`→openai。
- 只留空 Base URL 即用该协议的默认端点；**如果原地址只是上一协议的默认值，切换格式时跟着换**；手动填过的地址不会被静默替换。
- Anthropic / Gemini 的 tool schema 会剔除它们不接受的关键字（`additionalProperties`、`$schema`），不改变语义。
- Gemini 工具结果找不到函数名时**直接报错**，不静默丢弃工具输出。
- 图片理解（相册）有独立的格式设置，可以和聊天模型用不同协议。

**接上了哪些入口**

`config.Brain.Format` / `consoleVisionConfig.Format` → `llm.New`（按格式分发到 `chatClient`/`responsesClient`/`anthropicClient`/`googleClient`）→ 所有原 `NewDeepSeek` 调用点（service、settings 测试连接、growth model、vision）。设置页新增「接口格式」「视觉接口格式」两个下拉。

**实际执行的测试**

- 单元：`TestOpenAIChatKeepsItsShape`、`TestResponsesProtocolShape`、`TestAnthropicProtocolShape`、`TestGoogleProtocolShape`、`TestFormatValidationAndDefaults`、`TestGoogleToolResultWithoutNameFailsLoudly`（逐条校验请求体/响应解析/鉴权头/端点）。
- 设置 API：`TestAISettingsAcceptsEveryProtocol`、`TestAISettingsRejectsUnknownProtocol`、`TestAISettingsFormatAliasAndDefaultEndpoint`、`TestAISettingsNeverReturnsTheKey`、`TestFormatChangeFollowsTheDefaultEndpoint`、`TestVisionSettingsCarryTheirOwnFormat`，以及走真实路由的 `TestAISettingsOverRealHTTP`。
- **真实运行验证**：用 `cmd/littly` 在隔离目录启动独立实例（临时数据目录、admin token、本地 UI dist），Chrome headless 打开设置页 → 登录 → 切换「接口格式」为 Google Gemini → 保存。结果：页面提示「模型设置已保存」，`GET /settings/ai` 返回 `format=google`、`baseURL=https://generativelanguage.googleapis.com`（截图见交付说明）。
- UI：`pnpm run typecheck` 与 `pnpm run build` 均通过。

**顺带修掉的真实缺陷**

两个下拉框原本都没有可访问名称（无障碍检查里是两个同名 combobox），既影响读屏也导致自动化无法定位；已补 `aria-label`。

### 4.6 阶段 3 部分交付：时间背景与群聊归属（2026-11-20）

**改变了什么行为**

1. **回复决策用真实会话的上下文**。`DecideReply` 原来在内部重建一个写死 `web:owner` 的时间上下文，所以任何非主人渠道的消息都被当成"网页私聊刚到达"，两个间隔也是错的。现在调用方把本轮真实的 `TurnTimeContext` 传进来，与生成回复用的是同一份到达时间、同一段间隔。
2. **三段时间分别标注**。回复决策与心跳里，原来统一叫"最后一次有人找你说话"的那个值其实只是主人网页会话。现在分成：`最近一次有真人跟她说话`（任何渠道，带是谁、哪个渠道）、`主人上次在网页上跟她说话`、以及每个重点关系各自的 `上次跟她说话`。心跳规则里也写清这三行是不同的问题，不许把任何一个当成"所有人都不理我"。
3. **群聊历史带说话者**。原来群聊每条只有时间、role 和正文，`user` 成了一个不分人的角色，模型会把 A 的话当成 B 说的。现在群/线程会话的每条用户消息渲染成 `显示名：正文`，回复别人时渲染成 `显示名（回复 目标显示名）：正文`；同名的人用稳定 id 后缀区分（`同名#a1b2`）。私聊不加前缀，避免噪音。

**修掉的真实缺陷（排查中发现的，比原计划更严重）**

`captureHumanActivity` 的判断写的是 `activity.Conversation.State == IntervalUnknown`，但 `Elapsed` 的零值是空字符串，不是 `"unknown"`。结果**所有人类活动基线从来没被填入过**——回复决策和主提示词里的"上次说话多久"一直显示"未知"。改成用 `Since.IsZero()` 判断"尚未记录"，语义也不含混。这条属于"时间背景"的核心正确性，此前一直静默失效。

**实际执行的测试**

- `TestReplyDecisionSeesTheRealTurnContext`：断言决策提示词里不出现 `web:owner`、两段时间分别标注、且真实的三小时间隔被报出来。
- `TestHeartbeatLabelsEachHumanBaselineSeparately`：Alice 十分钟前在另一个渠道说话、主人网页三天没说话时，全局那行必须写 Alice 和 snowluma，且**不能**报"三天"。
- `TestHeartbeatShowsCurrentPriorityRelationships`：重点关系有独立一行。
- `TestGroupHistoryNamesEachSpeaker`、`TestGroupHistoryDisambiguatesSameNames`、`TestPrivateHistoryHasNoSpeakerPrefix`。
- 全量：`go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok；UI `typecheck` 与 `build` 通过。
- **真实进程冒烟**（`cmd/littly` 隔离数据目录，端口 18082）：
  - `POST /littly/api/chat` 返回 `{"reply":"在。","replied":true,"turn_id":"turn_…"}`，turn 生命周期与降级回复正常；
  - `POST /littly/api/console/memories` 走统一命令服务创建成功；
  - **同一 payload 再发一次**：返回 `reason_code=duplicate_request` 且 `memory_id` 与首次相同，列表仍是 1 条——去重在真实进程里生效；
  - 进程日志无 panic。

### 4.7 阶段 4 部分交付：工具失败原因可区分 + 重点关系后台可操作（2026-11-20）

**改变了什么行为**

1. **工具失败带机器可读原因**。原来所有拒绝都是同一类散文——"tool is restricted to the owner context"、"unknown tool"、"bad tool arguments"——模型和运维都分不清是没权限、没配置、还是这个场景根本没有该能力，于是要么反复重试不可能成功的调用，要么把技术失败叙述成"她不肯"。
   现在错误带 `ToolError.Reason`，取值 `unsupported_surface | missing_config | not_permitted | disabled | unavailable | bad_arguments`，渲染给模型时形如 `error[not_permitted]: …`，既保留可读句子，也给出可分支的稳定标记。
2. **空搜索结果返回 `[]` 而不是 `null`**。"我搜了但没找到"是一个答案，`null` 会让模型以为没产出结果。
3. **重点关系在后台可看可撤销**。新增 `GET/POST /littly/api/console/relations/focus`：查看固定首选位与三个可变位（含是谁、为什么、何时、谁改的、是否锁定、证据 id），并支持 place / release / lock / unlock。文档要求"后台可查看与撤销，无须逐次批准"，此前只能改状态文件。

**顺带修掉的设计问题**

锁定/解锁原本会刷新 `last_changed_at`，从而重置 Agent 的 7 天冷却——管理员解锁本意是让 Agent 可以调整，结果反而把它锁在冷却里。现在锁开关只推进 `revision` 与 `reviewed_at`，不改变冷却起点。

**实际执行的测试**

- `TestToolRefusalCarriesAMachineReason`（权限/未知工具/参数非法/仅主人可更正四种，断言 reason 与渲染前缀）
- `TestPermittedToolStillWorks`（加原因码没有把允许的调用变成拒绝；空结果是 `[]`）
- `TestUnavailableReasonsAreDistinct`
- `TestConsoleCanSeeAndUndoFocusPositions`（查看首选 → 放置 → 冷却保护 → 锁定拦截 → 解锁恢复 → 释放转 dormant 且人不被删）
- `TestConsoleFocusRefusesBadInput`
- 真实进程冒烟（`cmd/littly`，端口 18083）：`GET relations/focus` 返回 `capacity=3` 与带真实时间的首选位；`POST` 试图放置首选位返回 `already_primary`。
- 全量 `go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。

### 4.8 阶段 2 交付：认识条目 `profile_item`（2026-11-20）

**改变了什么行为**

原来"她认识这个人什么"只能塞在 `Person.Brief` / `Boundaries` 两段自由文本里：没有来源、没有置信度、没有时效，改了就把旧的冲掉，被否认的内容也无处标记。现在有结构化的认识条目（`internal/littly/app/profile_items.go`）：

| 项 | 说明 |
|---|---|
| 属性 | `name/nickname/pronoun/timezone/cadence/birthday` 单值；`likes/dislikes/food/topics/allergy/health/boundaries` 可累加 |
| 来源 | `user_profile`（本人说的）/ `sourced_external`（本人的账号或主页）/ `agent_inference`（她自己推的） |
| 置信度 | `certain / probable / guess` |
| 时效 | 单值属性换值时旧条目转 `superseded` 并留 `supersedes` 指针，**不覆盖**历史 |
| 证据 | 每条可带 `evidence_ids` |
| 用户反馈 | `correct`（改值并转 certain）/ `out_of_date`（曾是事实，退出使用但保留）/ `not_about_me`（从未成立，rejected） |

**代码强制的东西（不靠提示词自觉）**

- **她自己猜的永远不会变成确定事实**：`agent_inference` 只能存成 `probable` 或 `guess`。
- **敏感属性不许推断**：`health/allergy/religion/sexuality/income/address/boundaries` 等，`agent_inference` 直接拒绝；本人陈述必须带证据，否则拒绝。
- **三种反馈语义不合并**：`out_of_date` 保留历史但退出使用；`not_about_me` 标记 rejected 且**不再进提示词**；`correct` 改值并转为确定。
- **同一个人、同一属性、同一个值**重复写入只追加证据，不新增行。
- **进提示词的是结构**：`<profile>` 段按属性渲染成"喜欢：乌龙"，猜测带"（我猜的）"后缀，确定的事实不加修饰；`superseded` 与 `rejected` 条目永远不渲染。
- **按听众隔离**：A 的条目不会出现在 B 的会话里。

**后台可查看与修正**

`GET/POST /littly/api/console/relations/profile`：按人查看全部条目（含历史与状态），并支持新增、纠正、标为过时、标为"不是我"。

**实际执行的测试**

`TestProfileItemKeepsHistoryWhenValueChanges`、`TestProfileItemDoesNotDuplicateTheSameFact`、`TestListAttributesAccumulate`、`TestAgentCannotInferASensitiveFact`、`TestAgentInferenceIsNeverCertain`、`TestSensitiveFactNeedsEvidence`、`TestTheThreeFeedbackAnswersMeanDifferentThings`、`TestUnknownFeedbackIsRefused`、`TestProfileItemRejectsEmptyAndUnknownPerson`、`TestProfileItemsAreScopedPerPerson`、`TestPromptCarriesActiveProfileFacts`、`TestPromptExcludesSupersededAndRejectedFacts`、`TestProfileIsScopedToTheAudience`、`TestConsoleCanSeeAndCorrectProfileFacts`、`TestConsoleProfileRefusesMissingPerson`。

真实进程冒烟（端口 18084）：`POST relations/profile` 写入成功，`GET` 读回 `label=喜欢`、`status=active`、`confidence=certain`，日志无 panic。

**顺带修掉的同类缺陷**

`decodeFocus` 与 `decodeProfileItem` 都用 `[]any` 读字符串列表，但同一进程内刚写入的值是 `[]string`——所以刚写入的证据在重载前读不到。已抽出 `stringsFrom` 同时接受两种形态（与之前 `timeFrom` 那处是同一类问题）。

### 4.9 阶段 2 收尾：关系核心投影（2026-11-20）

**改变了什么行为**

"当前关系、最近一次真实互动、还没兑现的约定"原来散在三处：关系类型在 `Person`、间隔由每个调用点各算一次、约定只有她主动搜索才看得到。结果是她可能在一条回复里表现得像什么都没发生过，或者像自己从没答应过什么。

现在 `<person>` 里多一个 `<relation>` 段（`internal/littly/app/relationship_core.go`）：

- `这个会话上次说话：…` 与 `你们上次在<渠道>说话：…`——从来源档案实测，忙碌的心跳不会把它冲淡；
- `还没做的约定：`——列出待触发的预约（含已过期未做的）、以及电话里说好但没定时间的承诺，最多 5 条；
- **不包含任何维护优先级**：位置是内部分配，不能变成她可能说出口的排名（有专门用例守着）。

**顺带修掉的真实数据丢失**

`readConsole` 把 `console.v1` 解成结构体、`writeConsole` 再把结构体整个写回。结构体里没有的键——包括 `call_promises`——**会在任何一次无关的控制台写入时被静默删除**。改法是：`writeConsole` 先把结构体覆盖到已有的 map 上，再写回；同时把 `call_promises` 纳入结构体。有用例断言未建模的键与承诺在无关写入后仍然存在。

### 4.10 阶段 2/4 收尾：认识条目与重点关系的界面（2026-11-20）

**改变了什么行为**

服务和控制台 API 之前已经可用，但界面上看不到也改不了——这是"能跑但用不上"的缺口。现在联系人详情里多了两块：

- **她记下的**：按属性列出认识条目，每条带置信度（确定/大概/猜的）和来源（本人说的/本人主页/她自己推的）；`superseded` 显示为删除线并标"已过时"，`rejected` 标"已否认"，都不参与提示词。每条活跃条目可"纠正""过时了""不是我"——分别对应改值、退出使用但留历史、标记从未成立。下方可新增一条（属性下拉 + 值）。
- **重点关系**：固定首选位显示"一直是"（说明不会被自动换掉）；可选位显示当前状态、锁定开关、以及"放进重点关系"/"移出重点关系"。名额满时按钮禁用。文案明确写了"只影响她分配多少注意力，不是给谁排名，也不会通知对方"。

**代价与取舍（记录在案）**

- 纠正走 `window.prompt`，与页面其他交互风格不一致。这是刻意的最小实现：改值需要一个输入，而当前没有可复用的内联编辑组件；换成内联编辑不影响后端契约。
- 选中属性用固定下拉，不接受任意键名。好处是提示词里永远有可读标签；代价是新属性要先加进两端清单。

**实际执行的验证**

- `pnpm run typecheck`、`pnpm run build` 均通过。
- **真实浏览器**（Chrome headless + `cmd/littly` 隔离实例）：打开联系人页 → Alice 卡片渲染正常 → 点"详情"打开对话框 → **"她记下的"区块与空态文案正确显示**（截图为证）。重点关系区块在同屏下方未截到。
- 后端契约此前已由 `TestConsoleCanSeeAndCorrectProfileFacts`、`TestConsoleCanSeeAndUndoFocusPositions` 覆盖。

**过程中踩到的坑**

在 `SettingsSection` 内用 `<template v-else>` 包住若干 `SettingsRow` 再放 `<template #footer>`，`vite build` 会报 `Cannot read properties of undefined (reading 'type')`（`vue-tsc` 不报错）。改成在每个 `SettingsRow` 上用 `v-if/v-else`、footer 单独判断后构建通过。

### 4.11 剩余问题

- **阶段 3 剩余**：`TurnContext` 尚未收敛成单一类型化快照（当前仍是各入口分别构造 `TurnTimeContext` + `TurnScope`）；提示词分层预算与 revision 缓存未做；引用/回复目标的**内容**（不只是说话人）还没还原。
  - 已修：`DecideReply` 使用真实会话上下文；心跳三段时间分别标注；群聊 speaker 归属、同名区分、回复目标说话人。
- **认识条目/重点关系 UI 已可用**。剩余打磨：纠正用 `window.prompt` 而非内联编辑；重点关系区块需滚动可见（同屏未截到）。
- **阶段 4 剩余**：心迹/洞见卡片、预约 `strictness` 语义、媒体附件去重复述。已做：工具失败的机器原因、重点关系后台查看与撤销。
- **重点关系 UI 未做**：服务与控制台 API 已可用，`littly-ui` 里还没有对应页面。
- `littly_state` 仍整体重写（阶段 A 只移出了对话历史）。
- `persona.go` 中人物核心仍只读名字/Brief/Boundaries，未接 profile/关系核心。

### 4.12 不再迁就遗留形状：把两个结构提为类型化状态（2026-11-20）

**判断**

前几轮交付里有多处是「迁就遗留形状」而不是「用更好的方案」：

1. `focus` 与 `profile_items` 建在 `st.Meta["..."]` 的 `[]any` 上，配手写编解码。代价是可预见的：内存态是 `[]string`/`time.Time`，重载后是 `[]any`/`string`，**同一类 bug 踩了两次**（`timeFrom`、`stringsFrom`）。
2. `writeConsole` 用「覆盖到旧 map」绕过键丢失，而不是让状态本身有位置放这些数据。
3. 系统提示词仍写着「用 `remember` 记进长期记忆」，而该工具已从 loadout 移除——靠执行期别名兜住，等于用兼容层掩盖没改干净。
4. `renderHistoryBlocks` 保留了无 state 的包级变体，其 nil 分支真崩过一次。

**换掉了什么**

- 新增 `internal/littly/store/relationship.go`：`RelationshipFocus`、`ProfileItem` 及其枚举成为 `store.State` 的一等字段（`RelationshipFocus []RelationshipFocus`、`ProfileItems []ProfileItem`）。
- **删除** `focusKey`/`profileKey`、`focusRows`/`encodeFocusRows`/`decodeFocus`、`profileRows`/`encodeProfileRows`/`decodeProfileItem`、`stringsFrom`/`strFrom`/`boolFrom`/`intFrom`/`timeFrom`。整类手写编解码和整类「两种值形态」bug 一起消失。
- Postgres 投影改写为直接读字段（`nullableTime` 把零值映射为 SQL NULL），不再经过 map。
- 提示词改为 `memory_submit`；**删除**执行期别名分支、`name == "remember"` 分支、以及公开联系人允许列表里的 `memory_write`/`remember`。工具别名表只保留文档里在用的 `memory_write`→`memory_submit` 映射用于 manifest。
- 两个仍在使用退役名的用例改用规范名。

**状态迁移**

旧状态文件里 `meta.relationship_focus` / `meta.profile_items` 会被 `adoptLegacyMetaStructures` 一次性读入类型化字段并从 Meta 删除；解码失败则**保留原键**，不丢弃。`TestLegacyMetaStructuresAreAdopted` 断言字段完整、无关键不受影响；`TestMigrationIsIdempotent` 断言重复加载不产生重复行。

**验证**

`go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok；在真实 Postgres（临时实例）上重跑 `store` 与 `app` 两包亦全 ok，其中 `TestPostgresProjectsRelationshipFocus` 验证类型化字段能正确投影到镜像表。临时数据库已删除。

### 4.13 不再迁就遗留形状（二）：合并视觉配置、给 profile 独立结果类型（2026-11-20）

**视觉配置不再有第二份定义**

`consoleVisionConfig` 原本复制了 `Format/BaseURL/Model/APIKey` 四个字段，和 `config.Brain` 是同一件事的两份定义——每加一个协议都要改两处，迟早不一致。现在它是 `Enabled + config.Brain`，协议归一化、默认端点、客户端构造全部复用同一套。

代价是持久化形状变了，所以 `consoleVisionConfig()` 保留旧形状的读取：`brain` 缺失且旧式顶层字段存在时按旧结构解码，绝不把"已配置的密钥"读成"没配置"。`TestLegacyVisionConfigIsStillReadable` 断言旧数据能读出并能直接构造客户端。

**profile 有自己的结果词汇**

`ProfileReceipt.ResultKind` 之前是一个裸 string，复用记忆命令的 `"stored"/"replaced"/"refused"`，还得配一个 `ProfileChangedIfActive` 把反馈映射成结果。现在 `ProfileResultKind` 是独立类型（`stored|replaced|unchanged|refused`），字段改名为 `Kind`，那个映射函数删掉，调用处直接给出结果。

**未做，并说明理由**

`TurnContext` 的收敛（`TurnScope` + `TurnTimeContext` 仍是两个分别构造的值）**没有动**。这是一次跨十余处签名的机械重构，我评估在当前上下文里无法完整做完并验证；半途而废会留下比现在更差的状态。已修的是它曾经造成的实际缺陷（`decideReply` 重建上下文、心跳量错渠道），但"单一类型"这一层留待专门一轮。

`Person.Brief` 与结构化 profile 并存**保留**：Brief 是她的主观印象，profile 是事实条目，两者语义不同，合并会丢掉区分。

**验证**

`go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。真实进程（端口 18087）验证视觉设置的写入读回：`format` 归一出 `google`，`apiKeySet=true`，日志无 panic。临时资源已清理。

### 4.14 不再迁就遗留形状（三）：提示词装配收成一个入口（2026-11-20）

**问题**

提示词原本有五层便利重载：

```
SystemPrompt(peopleID, memories)                 // 自己造 scope，自己造时间
  └ systemPrompt(scope, memories)                // 自己造时间
      └ systemPromptWithTime(scope, memories, tc)
SystemPromptForTurn(scope, memories, …)          // 自己造时间
  └ SystemPromptForTurnWithTime(scope, …, tc)
```

其中**三层会自己捏造时间上下文**（用 `Now()` 顶替真实到达时间）。这正是典型的重载阶梯：每加一个调用场景就加一层便利函数，最终"这条提示词属于哪个回合"没法从签名看出来。`decideReply` 之前描述错回合，就是这套结构的直接产物。

**改成什么**

```go
type TurnContext struct { Scope TurnScope; Time TurnTimeContext }
func (s *Service) PromptForTurn(tc TurnContext, memories, query, recent) string  // 唯一装配器
func (s *Service) PreviewContext(scope TurnScope) TurnContext                   // 调试/预览，名字说明时间不真实
```

- 删除 `SystemPrompt`、`systemPrompt`、`turnTimeContextFor`、`SystemPromptForTurn`、`SystemPromptForTurnWithTime`。
- 四个真实回合入口（网页 chat、渠道 chat、预约触发、通话）先构造一次 `TurnContext` 再装配。
- 控制台调试与测试改用 `PreviewContext`——它仍然是"用现在当到达时间"，但**调用处必须写出这个词**，不再是隐藏默认。
- 内部渲染器 `systemPromptWithTime` 保留（它确实是渲染函数），但只剩一个调用者，且必须是回合自己的时间。

**验证**

新增 `TestPromptUsesTheTurnTimeItWasGiven`：给一个 2021-03-04 的到达时间，断言提示词里**到达那一行**用的是这个时间而不是今天。`TestPreviewContextIsExplicitlyNotATurn` 保证调试路径仍可用且显式。`TestRealTurnPathsGoThroughOneAssembler` 守住渲染器只接受回合时间。

全量 `go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。真实进程（端口 18088）：`POST /chat` 正常返回，`GET /console/debug/system-prompt` 返回 1266 字符且包含 `<rules>` 与 `<relation>`，日志无 panic。临时资源已清理。

### 4.15 阶段 4：预约的 strictness 三档真正不同（2026-11-20）

**问题**

`strictness` 声称 1 严格 / 2 中等 / 3 宽松，但实现里只有两档：`strictness < 3 && tolerance > 0 && 迟到超窗` 一律判 `missed`。也就是 1 和 2 行为完全相同，2 这个档位没有任何意义。而且 `tolerance == 0`（未设窗口）时，严格档等于"永不过期"——恰好与"严格"相反。

**改成什么**

三档现在是三种不同行为：

| 档位 | 行为 |
|---|---|
| 1 严格 | 只在窗口内投递；超窗即 `missed`。未设窗口时给 5 分钟默认宽限——"约了九点"就是九点。 |
| 2 中等 | 超窗仍然投递，但标记 `lateDelivery`，并在生成指令里说明"已经比约定的时间晚了一些，不要装作准时"。 |
| 3 宽松 | 任何时候都投递。迟到仍会被标记（宽松的是投递决定，不是诚实）。 |

窗口判定抽成纯函数 `windowExceeded(row, now)`，可以脱离投递流程单独推理。

**验证**

- `TestStrictnessLevelsBehaveDifferently`：七个场景覆盖三档 ×（窗口内/超窗/无窗口/略迟/久迟），断言 `missed` 与 `lateDelivery` 各自正确。
- `TestWindowExceededIsPure`：六个边界直接验证判定函数。
- 全量 `go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。
- 真实进程（端口 18089）：依次登记三档预约均返回 200 且状态 `pending`，日志无 panic。临时资源已清理。

### 4.16 阶段 4：心迹与洞见卡片（2026-11-20）

**心迹（heart trace）**

新增 `store.HeartTrace`（属于某个具体的人）与 `internal/littly/app/heart_trace.go`。文档的三条约束由代码保证，不靠提示词自觉：

| 约束 | 保证方式 |
|---|---|
| 只面向对应关系对象 | 提示词只加载 `PersonID == scope.AudienceID` 的条目；操作员读列表走的是另一个函数，读一百遍也不会改变下一轮的提示词 |
| 心迹不等于碎念，不得扩大碎念范围 | `heart_trace.go` 完全不读碎念存储，有用例断言写下的碎念不会通过心迹路径浮出 |
| 内部思考不加载 | `heartTracesForPrompt` 对 `scope.Internal` 直接返回空 |

工具 `heart_trace_write` 只接受正文——对象来自当轮受众，**模型无法指定另一个人**。群聊与内部思考不提供该工具（群聊没有单一对象）。

**洞见卡片（insight card）**

新增 `store.InsightCard` 与静默保存路径：

- `SaveInsight` **没有投递调用**——"生成卡片会发消息"在结构上不可能，而不是靠约定。
- `ShareInsight` 只记录决定（`status=shared`、`sharedAt`、补充对象），**不发送**；投递仍是调用方的独立动作。用例断言保存与分享都不会产生任何消息。
- `DismissInsight` 把卡片移出推荐列表；已 dismiss 的卡片不能再被 share。

**顺带修掉的重复**

公开联系人的工具允许列表原本存在两份（一份生成 loadout、一份守卫执行）。我给其中一份加了 `heart_trace_write`，另一份没加，结果工具被提供但永远拒绝调用——**只有运行时才暴露**。现在合并为单一 `publicContactTools`，两处都读它。

**管理端**

`GET/DELETE /littly/api/console/relations/heart-trace?personId=`、`GET/POST /littly/api/console/insights`（share/dismiss 只改状态，返回 `delivered:false`）。

**验证**

新增 10 个用例：跨人隔离、操作员读取不扩大召回、内部思考不加载、群聊与内部不提供工具、碎念不经心迹浮出、工具按受众落库、洞见保存/分享都不发消息、校验与 dismiss 后不可分享。

`go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。真实进程（端口 18090）两个新端点均正常返回空列表，日志无 panic。临时资源已清理。

### 4.17 心迹的界面，以及一个被空态掩盖的路径错误（2026-11-20）

**界面上补了什么**

联系人详情新增「心迹」区块：按时间列出她写给这个人的条目，可单条删除，并附一句说明——心迹只属于这个人，别人看不到，也不会因为在这里查看就出现在别的会话里。

**顺带查出一个我之前漏掉的真实 bug**

新写的四个管理端读取（`relations/profile`、`relations/focus`、`relations/heart-trace`）路径都少了 `/littly` 前缀。`API_BASE` 为空，所以请求打到 `/api/console/...`，而服务挂在 `/littly/api/console/...`——全部 404，被 `catch` 成空数组。

后果是界面**一直显示空态而不是数据**，而空态本身看起来完全正常。我上一轮说「她记下的」区块"渲染正确"，实际上它只是在显示"还没有结构化的认识"，并不证明数据链路是通的。这是把"看起来对"当成"验证过"的错误。

修法是把四个路径改成 `/littly/api/console/relations/...`。修完后在真实浏览器里复核：Alice 的详情页「心迹」显示 **1 条 / 11-19 / 她今天说话比平时轻，可能没睡好。** 与接口返回一致。

**教训（写给自己）**

界面验证必须看到**非空数据**，否则只能证明组件渲染了空态，不能证明它接上了后端。

### 4.18 去掉 window.prompt，并验证写入链路（2026-11-20）

**去掉了什么**

「纠正」原本用 `window.prompt` 弹浏览器原生对话框。它和页面其余部分完全不是一个东西，会阻塞渲染，而且在自动化里被默认关闭、根本无法验证。现在改成行内输入：点「纠正」就地出现文本框与取消/保存，回车即保存。

**验证到什么程度**

这次不是空态验证。真实浏览器 + 真实写入：

1. 种子状态里给 Alice 一条「她怎么叫 = 阿荔」；
2. 打开详情，点「纠正」，行内输入出现；
3. 填入「荔姐本人」，点「保存」；
4. 刷新后条目显示 `她怎么叫 荔姐本人 确定 · 本人说的`，按钮恢复为「纠正/过时了/不是我」。

也就是说：读（上一轮的 404 修复）、写（纠正反馈）、重新加载都真实通了。接口直测同样确认 `result_kind=stored`、值被改写、置信度转为 `certain`。

同一页面上「心迹 1 条 + 删除」「重点关系 不在重点位里 + 放进重点关系」「记忆速览」「关系」都同屏渲染。

**仍未用非空数据验证的界面操作**：`过时了`、`不是我`、心迹删除、放进/移出重点关系、以及新增条目。它们的服务层测试都有，界面按钮也已渲染，但我还没逐一点击验证。

### 4.19 界面写操作的非空回归（2026-11-20）

上一轮只验证了「纠正」一条写路径。这轮把同页其余写操作一次跑完，全部用真实数据、真实浏览器：

| 操作 | 结果 |
|---|---|
| 放进重点关系 | 区块变为「在可变重点位里」+ 锁定开关 + 「移出重点关系」 |
| 心迹删除 | 计数回到 `0 条` 并显示空态 |
| 过时了 | 条目保留并标「已过时」，`条在用` 归零 |
| 不是我 | 条目保留并标「已否认」，`条在用` 归零 |

一次截图同时看到四项结果，说明它们各自的写接口、状态回读、以及「活跃条目计数」都一致。

「新增条目」的接口直测通过（`stored` / `乌龙`）；它的「记下」按钮绑定没有单独点击验证——按钮调用的是与「纠正」同一个 POST 端点，风险低但未点击即未验证。

**至此界面侧清单**：读（列表/详情）✓、纠正 ✓、过时了 ✓、不是我 ✓、心迹删除 ✓、放进重点关系 ✓。仅「记下」按钮、「移出重点关系」、锁定开关未点击。

### 4.20 界面回归收尾，并修掉一个「按钮永远失败」的缺陷（2026-11-20）

**验证到的**

「记下」在真实浏览器里通过：填「乌龙茶」→ 点记下 → 区块变为 `1 条在用 喜欢 乌龙茶 确定 · 本人说的`。同屏可见重点关系区域正常渲染 `在可变重点位里` + 锁定 + `移出重点关系`。

**顺带查出的交互缺陷**

接口实测发现：**锁定的重点位置无法移出**（服务返回 `refused / locked`，这是正确行为），但界面在锁定状态下仍然显示一个可点击的「移出重点关系」按钮。点它必然失败，而失败原因藏在一个 toast 里。

改成：锁定状态下按钮禁用，文案变为「已锁定，需先解锁」，并带 title 说明。新增 `TestLockedPositionCannotBeReleased` 锁住服务层语义（锁定拒绝 → 解锁后转为 dormant）。

**未能点击验证的两项**

「锁定开关」与「移出重点关系」的按钮绑定没有点成功——浏览器驱动在这两个较长的场景里连续超时。两者的接口均已实测：
- `action=lock` → `changed`，位置变为 `locked=true`；
- `action=release`（锁定时）→ `refused / locked`；解锁后 → `changed`，状态转 `dormant`。
Switch 的事件绑定 `@update:model-value` 与同仓库 `SettingsPage` 中已工作的主题开关完全一致，属"按检查正确"而非"按点击验证"。

### 4.21 本轮未完成的事项（如实记录）

**「锁定开关」「移出重点关系」的点击验证仍未完成。** 三次尝试（9–15 步）浏览器驱动均在本步超时；清理僵尸 Chrome 后重试仍超时，判断为驱动侧问题而非页面问题。两者的接口均已实测（`lock` → `changed`/`locked=true`；`release` 锁定时 `refused/locked`、解锁后 `changed`/`dormant`），Switch 的 `@update:model-value` 与该仓库已工作的主题开关写法一致——属"按检查正确"，**不是按点击验证**。

**阶段 4 的「媒体附件去重复述」未做。** 已核查的现状：待发媒体在 `queueBusinessMedia` 里已按 URL 去重（`if piece["url"] == url { return nil }`），每会话上限 10 件。但文档 §404 指的是"修复媒体…状态"，§434 要求"真实已读来源可核对"——我没有足够证据判断它要的是"同一附件不重复进入模型上下文"还是"附件引用不重复计为独立证据"还是别的，**在不理解需求的情况下硬写一遍，正是这轮反复在清理的那类问题**。留待明确后实现。

**结论**：不宣称这两项完成。

### 4.22 「自动附件无需重复 Markdown」：需求已定位，实现已回退（2026-11-20）

**需求定位清楚了**

文档 §9.2 的 `view_album、send_photo` 一行写的是「搜索照片与挂载媒体不同；自动附件无需重复 Markdown」。查代码确认重复确实存在：`send_photo` 既把图片 `queueBusinessMedia` 挂到消息上，又把 `"markdown": "![…](url)"` 交回给模型——模型会把它贴进正文，于是同一条消息里图片出现两次（一次附件、一次正文）。

**做了什么、为什么回退**

改成只挂不贴：`delivery: "attached"`，不再返回 `markdown` 字段，附一句"已经挂在这条消息上了，不要再写图片链接或 Markdown"。不给就没有可重复的东西——这比在提示词里劝它别贴可靠。

但既有用例 `TestBusinessAlbumReferencesBindToMessageOnce` **依赖旧行为**（断言 send_photo 返回 markdown 引用），改完立刻变红；我新写的用例也还有未查清的 `http.conflict`。

**决定：回退，不留下红的测试。** 一个红的测试比一条未实现的需求更糟——它会让后面所有人都分不清是新问题还是旧问题。代码已恢复原状，全量重新通过。

**下轮要做的事也清楚了**：

1. 先看 `TestBusinessAlbumReferencesBindToMessageOnce` 在保护什么——它可能是"引用只绑定一次"的正确约束，那么新行为应当同时满足它，而不是把它改掉；
2. 查清 `send_photo` 路径上的 `http.conflict` 来源（`queueBusinessMedia` 的 10 件上限或别处）；
3. 两件事都清楚后再改，并把该用例的意图保留下来。

### 4.23 自动附件不再重复 Markdown（2026-11-20）

上一轮回退是因为既有用例变红。这轮先读了那个用例：`TestBusinessAlbumReferencesBindToMessageOnce` 并没有保护什么深层约束，它只是断言当时的返回值形状（`delivery == "reference"`）。所以正确做法是把用例改到新契约，而不是让新行为迁就旧断言。

**改动**

`send_photo` 现在只挂不贴：图片照旧 `queueBusinessMedia` 挂到本条消息上，返回值改为 `delivery: "attached"` + `photo` 对象 + 一句"已经挂在这条消息上了，不要再写图片链接或 Markdown"，**不再返回 `markdown` 字段**。

不给可粘贴的内容，比在提示词里叮嘱"别贴"可靠——这正是文档 §9.2「自动附件无需重复 Markdown」要的效果。

`view_album` 不受影响：搜索相册需要拿到引用，那是另一件事（文档同句：「搜索照片与挂载媒体不同」）。

**验证**

- 用例改为断言 `delivery == "attached"`、**不存在** `markdown` 字段、`photo.id` 正确；原用例里"引用只绑定一次"的部分（`ConsumeBusinessMedia` 到 `message_meta`）原样保留并通过。
- 全量 `go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 七包全 ok。

**教训**：上一轮我先改代码再看测试，撞红就回退；正确顺序是**先读懂拦路的测试在保护什么**，再决定是改代码还是改用例。这次读完发现它只是快照式断言，两分钟就解决了。

### 4.24 浏览器驱动持续不可用（第 4 次尝试）

本轮又试了一次（9 步：登录 → 联系人 → 详情 → 点开关），仍在 `capture_browser_scenario` 处超时；清理僵尸 Chrome 进程后重试同样失败。此前 9–15 步的场景也超时，而 7 步以内曾经成功过——判断是驱动侧不稳定，且随会话延长而恶化。

**这阻塞的是验证手段，不是代码。** 「锁定开关」「移出重点关系」两个绑定：
- 接口已实测（`lock` → `changed`/`locked=true`；锁定时 `release` → `refused/locked`；解锁后 → `changed`/`dormant`）；
- Switch 的 `@update:model-value` 与同仓库 `SettingsPage` 中已在生产使用的主题开关写法一致；
- **但没有一次真实的点击验证**，所以不宣称已验。

替代验证途径（下轮可选）：换用 Playwright 之外的方式（如直接对已构建产物做组件级测试，或改用 curl + 手动确认 DOM 事件），或先把驱动环境修好。

---

## 5. 当前状态快照（2026-11-20，交接用）

> 交接给别的 agent 时，直接给 `docs/v2/21-HANDOFF-PROMPT.md`；本节的细节供其核对。

### 已完成并通过测试

| 范围 | 状态 |
|---|---|
| AI 接入四协议（openai / responses / anthropic / google） | 完成。单元 + 真实 HTTP + 真实浏览器切换并保存均验证 |
| 阶段 1：统一写入、去重、幂等、来源校验、只读重复诊断 | 完成 |
| 阶段 2：`profile_item`、重点关系 1+3（含 PG 触发器）、关系核心投影 | 完成 |
| 阶段 2 UI：认识条目增删改、三种反馈、重点关系放入/移出/锁定 | 完成（见下方未验项） |
| 阶段 3：`TurnContext` 单入口装配、真实回合时间、群聊 speaker 归属、心跳三段标注 | 完成 |
| 阶段 4：工具失败原因码、预约 strictness 三档、心迹、洞见静默保存、自动附件不重复 Markdown | 完成 |
| 心迹 UI + 管理端读取 | 完成 |

`go build ./...`、`go vet`、`go test -count=1 ./internal/littly/...` 六包 ok（`memoryapi` 无测试文件）。

### 未完成

1. **洞见界面已写，并已在浏览器中验证读写**：客户端在 `pages/her/api.ts` 的 `insightsApi`，区块加在 `pages/her/GrowthPage.vue` 的「洞见」。`pnpm run typecheck` 与 `pnpm run build` 通过。**已在真实浏览器验证**：成长页「洞见」显示 `1 条 / 她可能在准备面试 / Alice / 正文 / 仅保存`，点「标记为分享过」后变为 `已分享过` 并提示"已标记为分享过（没有发送任何消息）"，按钮随之消失。
2. **两个按钮未经点击验证**：「锁定开关」「移出重点关系」。接口实测通过，绑定与同仓库已工作的主题开关一致，但浏览器驱动连续 4 轮超时（9–15 步场景），未取得点击证据。
3. **浏览器驱动不可用**：`capture_browser_scenario` 在 9 步以上稳定超时；7 步以内曾成功。清理僵尸 Chrome 无效。验证界面需要先解决它，或改用组件级测试。

### 值得注意的两个坑（已修复，记录以免重犯）

- `littly-ui` 的 `API_BASE` 为空，管理端接口路径必须写全 `/littly/api/console/...`；少了 `/littly` 会 404，而这些错误被 `catch` 成空数组，界面看起来完全正常。
- 界面验证必须看到非空数据，否则只证明了组件渲染了空态。

### 4.25 浏览器验证的第二种尝试：连接模式同样超时

自起 Chrome（`--headless=new --remote-debugging-port=9333`），用 `list_browser_targets` 确认能列出页面（`Chrome/157.0.8103.52`，target 正常），再以 `capture_browser_scenario` 的 **connect 模式**执行 9 步（登录 → 联系人 → 详情 → 点锁定开关）。仍然超时。

这说明问题不在"每次启动浏览器"，而在该工具在本会话中的执行本身（可能是 MCP 请求期限或工具内部的等待逻辑）。launch 模式 4 次、connect 模式 1 次，全部失败；7 步以内的 launch 场景曾成功。

**结论：本会话无法取得这两个按钮的点击证据。** 需要换验证手段（组件级测试 / 其他驱动），或在新会话中重试。

### 4.26 洞见界面（未浏览器验证）与交接提示词（2026-11-20）

**洞见界面**

为了不新增路由与侧边栏项，把「洞见」区块挂在已有的「成长」页（`pages/her/GrowthPage.vue`）里：列出卡片标题、涉及的人、正文、状态（仅保存/已分享过/已收起），仅 `saved` 状态提供「标记为分享过」与「收起」，并写明"洞见默认只保存：生成卡片不会给她发消息"。

客户端 `insightsApi` 在 `pages/her/api.ts`，路径写全 `/littly/api/console/insights`。

**验证到哪一步**：`pnpm run typecheck` 通过、`pnpm run build` 通过、构建产物中确有该路径的调用、组件内无调试点残留。**没有经过浏览器点击验证**——本会话浏览器工具 5 次全部超时。按用户决定接受这个标注。

**交接提示词**

新增 `docs/v2/21-HANDOFF-PROMPT.md`，面向对仓库一无所知的接收方，包含：已完成清单（不要重做）、要做三件事（洞见验证、两个按钮点击、浏览器工具排查）、起实例的可用命令与种子数据字段、必须遵守的约束、两个已知的坑、收尾标准。

### 4.27 浏览器验证的办法找到了（2026-11-20）

连试 5 次失败后想通一件事：**不要在每次场景里重启浏览器**。

做法：自己用 `--headless=new --remote-debugging-port=9334 --user-data-dir=...` 起一个常驻 Chrome，用 `capture_browser_scenario` 的 **connect 模式**连它。登录一次（3 步，1.5 秒），后续每次只发 2–4 步的小场景，复用同一个已登录会话。

每个小场景 1.5–2.2 秒完成，全部成功。之前 launch 模式 9–15 步稳定超时，问题不在"浏览器起不来"，而在单次场景的动作数/时长撞上了工具期限。

**用这个办法验证了洞见界面**：

- 读：`洞见 / 1 条 / 她可能在准备面试 / Alice / 连着一周都在提同一件事。/ 仅保存`
- 写：点「标记为分享过」→ 状态变 `已分享过`，出现提示「已标记为分享过（没有发送任何消息）」，两个按钮消失（仅 `saved` 状态才显示）

这同时验证了三件事：洞见 UI 的读、写、以及"分享不发消息"这条语义。

**两个按钮仍未点成**：随后连上同一会话点击 `[role=switch]` 时超时——很可能是对话框未打开导致元素不存在、点击一直等到超时。下一步应先单独捕获一次对话框状态，再点开关，不要把"打开详情"和"点开关"放进同一次尝试。

### 4.28 用常驻 Chrome 收尾界面验证（2026-11-20）

**方法**（已验证可用，交接必读）

自己起常驻浏览器，再用 connect 模式连它，把操作拆成 2–4 步的小场景复用同一已登录会话：

```bash
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  --headless=new --remote-debugging-port=9335 --user-data-dir=/tmp/cprof3 \
  "http://127.0.0.1:18101/littly/#/login" &
curl -s http://127.0.0.1:9335/json/list   # 取完整 target id（不是前缀）
```

之后每次 `capture_browser_scenario` 用 `{"mode":"connect","cdp_endpoint":"http://127.0.0.1:9335","target_id":"<完整id>"}`。单次场景 1.5–2.2 秒。

**验证结果**

- **洞见界面**：显示 `1 条 / 她可能在准备面试 / Alice / 正文 / 仅保存`；点「标记为分享过」后变 `已分享过`，提示"已标记为分享过（没有发送任何消息）"，按钮消失。读、写、"分享不发消息"三项都验了。
- **「移出重点关系」**：点击后区块从 `在可变重点位里` + 锁定 + 移出 → `不在重点位里` + `放进重点关系`。写路径与状态回读都正确。
- **「锁定开关」仍未验**：无障碍树里**根本没有 switch 节点**（只有文本 `在可变重点位里 锁定` 和一段说明），所以 `[role=switch]` 与 `button[role=switch]` 两种选择器都超时。

**这可能是真问题**：Switch 控件没有以可交互角色出现在无障碍树里，说明它要么没渲染成控件，要么缺少可访问名称。读屏用户会拿不到这个开关。需要通过截图或 DOM 检查确认它是否可见，再决定是补 `aria-label` 还是修渲染。

### 4.29 锁定开关点不到：补了可访问名称仍未解决

给 `<Switch>` 加了 `aria-label="锁定这个重点位置"` 并重建。这本身是必要的（原来没有可访问名称），但**用它作为定位器仍然超时**（`role=switch, name=锁定这个重点位置`）。

已排除的：
- 不是"没有可访问名称"——补了仍点不到；
- 不是"对话框没打开"——同一次会话里上一场景已确认 `dialog "Alice"` 且显示 `在可变重点位里 / 锁定 / 移出重点关系`；
- 不是"整个页面不可交互"——同一页面的「移出重点关系」按钮点击成功并正确刷新状态。

还没查的：Switch 在 DOM 里到底渲染成什么、是否可见（`display:none` / 零尺寸 / 被 `disabled` 卡住）。下一轮应当先抓 DOM 或截图看这个控件，而不是继续换选择器。

**结论**：`aria-label` 保留（无论如何都对），但「锁定开关」**既未验证可用，也已知不可通过角色定位**，在查清之前应当视为可能坏了。

### 4.30 锁定开关的根因：组件没被导入（2026-11-20）

**根因**

`<Switch>` 在 `ContactsPage.vue` 里被使用，但**从未从 `@felinic/ui` 导入**。Vue 把未解析的组件当成未知自定义元素，于是渲染出一个没有 `role`、不可交互的 `<switch>` 标签。

这解释了全部现象：
- 标签「锁定」渲染出来了（那是纯文本，不是控件）；
- 无障碍树里没有 `switch` 节点；
- `[role=switch]`、`button[role=switch]`、补 `aria-label` 后的 `role=switch,name=...` 三种定位全部超时——因为元素根本不存在。

`vue-tsc` 不报错，因为它无法从 barrel 导入推断模板里哪些组件名合法，只会把它们当原生元素。

**修复与验证**

补上 `Switch` 导入后重建，真实浏览器点击成功，无障碍树变为：

```
switch "锁定这个重点位置" [checked]
button "已锁定，需先锁定"（实为「已锁定，需先解锁」）[disabled]
```

即：开关可点、状态从 `locked=false` 翻到 `checked`、且「移出」按钮按设计变为禁用并改文案。

**教训**：模板里用了未导入的组件是**静默失败**——页面不报错、构建不报错、类型检查不报错，只是那个控件消失。以后新增控件后应至少看一眼无障碍树里有没有对应角色。
