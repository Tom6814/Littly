# 22 · 供应商与模型绑定（Provider / Model / Purpose）

> 状态：**目标规范 v1.0（2026-11-14）** · 本文档是给实现 Agent 的契约，不是讨论稿
> 前置：`09-CONFIG-SECURITY.md`（模型校验、密钥）、`17-LONG-LIFE-MEMORY-DESIGN.md`（上下文预算）、`20-COGNITION-PROMPTS-TOOLS-REFACTOR.md`（提示词分层）
> 一句话：**她只有一个大脑，但不该只有一条线。供应商是"线"，模型是"嘴"，用途决定谁在用哪张嘴。**

---

## 0. 为什么现在必须做

现在的 Littly 只有一条 LLM 连接，写死在 `config.Brain` 里：

```go
// internal/littly/config/config.go:29
type Brain struct {
    Format, BaseURL, Model, APIKeyEnv, APIKey string
    Temperature float64; MaxTokens, TimeoutSeconds, MaxToolRounds int
}
```

后果不是"切换麻烦"，而是四条更硬的问题：

| # | 问题 | 代码证据 |
|---|---|---|
| A | **换 API = 改全局**。换供应商要改 `base_url`+`model`+`key` 三个字段，而 `model` 名还在 `settings/ai` 里另存一份 `growth.model`，两边会漂移 | `console_settings.go:164-236`、`console_growth_model.go:5-23` |
| B | **视觉是第二份连接**。图片理解有自己完整的 `config.Brain` 副本，存在 `state.json` 的 `vision.runtime` | `console_vision.go:30-120` |
| C | **嵌入是第三份连接**，key 只能走环境变量，无法在 UI 配置 | `config.Memory.EmbeddingProvider/BaseURL/Model/EmbeddingAPIKeyEnv` |
| D | **一次失败就是一轮丢**。所有 `client.Chat` 调用点都没有重试；`resp.Usage` 被解析后全项目无人读取，跑 24/7 却零成本可见度 | `grep '\.Usage' internal/littly/app` → 空 |

**所以本文档要做的事不是"加一个设置页"，是把"连接/模型/用途"三层拆开，并让上下文预算从模型元数据里拿到事实源。**

---

## 1. 拍板决策

已定，实现 Agent 不要再问。

| # | 决策 | 理由 / 影响 |
|---|---|---|
| **P1** | **复用 Memoh 的 `providers` + `models` 两张表**，作为唯一真相源；Littly 不自建 `littly_providers` | 同库同进程；26 种 `client_type`、目录导入、连接测试、OAuth、`context_window` 元数据全都已存在。自建等于把目录/导入/测试/OAuth 全部重写一遍，并制造第二份真相 |
| **P2** | **用途绑定（purpose binding）落在 Littly 自己的表** `littly_model_bindings`，不复用 Memoh 的 `bot_settings` | Memoh 的绑定挂在 bot 上，Littly 是"一个人"，没有 bot 概念；绑定还要带 `updated_by/updated_at` 与审计 |
| **P3** | **对外只有一个 API 面**：`/littly/api/console/*`。Littly 客户端不直连 Memoh 的 `/providers`、`/models` | Littly 的鉴权是单管理员（`console_routes.go:14` 全局中间件），Memoh 的是 team/bot ACL，两套鉴权拼在一个 UI 上必然出事。**服务层复用，路由层不暴露** |
| **P4** | **切换模型是一条人生事件**，不是纯设置 | 她的说话方式真的变了。写 `provider.changed` 事件（actor=admin，新旧 provider/model/purpose），她日后读自己的人生时能看到"那几天我不一样"。这是 Littly 独有、Memoh 不需要的语义 |
| **P5** | **失败语义分级**：`chat` 无兜底（显式报错），其余用途按 §6 的降级矩阵 | 静默把人格对话换到另一个模型上，比报错严重得多 |
| **P6** | **密钥只写不读**，回显一律 `MaskAPIKey` 形态，写回时打码值不覆盖真值 | Memoh 已有 `SecretConfigKeys` 单点注册表 + 写回守卫（`providers/service.go:652-673`），直接照抄该模式，不要再各页面自己打码 |
| **P7** | **`context_window` 是上下文预算的唯一事实源**，撤回"手调水位/压缩百分比"这类设置 | Memoh 已经把 `compaction_enabled/threshold/target_percent/model_id/context_token_budget` 全部删掉（迁移 `0167`/`0169`/`0067`），理由写在迁移注释里："a run compacts only when its request does not fit"。我们不要把它加回来 |
| **P8** | **阶段一不动 wire 层**：`models` 行 → 投影成 `config.Brain` → 现有 `llm.New` 照旧工作 | 零客户端改动就能完成"供应商可切换"，风险最低。twilight 替换是阶段二的可选收益，不是前置条件 |
| **P9** | **Littly 只暴露 4 种 client_type**（`openai-completions`/`openai-responses`/`anthropic-messages`/`google-generative-ai`），其余 3 种 LLM 类型（codex/copilot/opencode-go）在 UI 置灰并给出原因 | 现有 `internal/littly/llm` 只实现这 4 种协议（`factory.go:18-28`）。说支持却不支持 = 假开关。阶段二换 twilight 后自动解锁 |
| **P10** | **`config.toml` 的 `[brain]` 降级为"首启动种子 + 无库兜底"** | 一旦 DB 里有可用 provider，配置文件的 brain 不再参与解析；容器里仍可用 `LITTLY_API_KEY` 做最后兜底 |
| **P11** | **每个用途有自己的生成参数**（temperature / max_tokens / timeout），不再全局共用 | 现在每个调用点硬编码温度（`dream.go:651` = 0.3、`history_summary.go:562` = 0.2、`life.go:127` = 0.8），但它们共用一个模型。参数应当跟用途走，模型应当跟绑定走 |
| **P12** | **删除 `settings/ai` 里的 `growthModel`、删除 `vision.runtime` 独立连接** | 迁移到 purpose binding；保留旧键只作为一次性迁移输入（§12）。两个 truth 必须死一个 |

---

## 2. 领域模型

三层，职责互不重叠：

```
Provider（线）            一条可用的账号/端点：base_url + 凭证 + client_type
   │  1:N
Model（嘴）               一个具体模型 id + 能力/窗口元数据
   │  1:N
PurposeBinding（谁在用）   chat / memory / judge / life / voice / vision / embedding / tts / transcription
```

### 2.1 Provider

| 字段 | 语义 | 落点 |
|---|---|---|
| `name` | 人类可读名（`"DeepSeek 官方"`、`"中转 A"`） | `providers.name`（唯一） |
| `client_type` | 线上协议的驱动名 | `providers.client_type`（CHECK 约束已存在） |
| `config.base_url` | 端点根 | `providers.config` JSONB |
| `config.api_key` | 凭证；OAuth 类走 `provider_oauth_tokens` | 同上 |
| `enable` | 关闭后其下所有模型不可解析 | `providers.enable` |
| `icon` / `metadata` | UI 展示、来源标记（`registry` / `catalog` / `manual`） | `providers.icon` / `providers.metadata` |

**不允许**在 provider 上放 temperature / max_tokens / 人格参数。端点不是行为。

### 2.2 Model

| 字段 | 语义 |
|---|---|
| `model_id` | 上游模型名（`deepseek-chat`、`claude-sonnet-4-5`） |
| `type` | `chat` / `embedding` / `speech` / `transcription` / `video` |
| `config.context_window` | **上下文窗口（token）**——预算唯一事实源 |
| `config.max_output_tokens` | 单次输出上限——预算里的输出预留 |
| `config.modalities.input/output` | 能力门（`vision` 绑定必须 `input ⊇ [text,image]`） |
| `config.tool_call` | `chat` 用途必须具备，否则工具循环废掉 |
| `config.reasoning` | 推理档位（阶段二使用） |
| `enable` | 单模型开关 |

`model_id` 只在 provider 内唯一（`UNIQUE(provider_id, model_id)`）。跨 provider 同名是正常情况，**不允许**用裸 `model_id` 做全局查找（Memoh 已因此引入 `ErrModelIDAmbiguous`）。

### 2.3 PurposeBinding

新表，Littly 持有：

```sql
CREATE TABLE littly_model_bindings (
  purpose        TEXT PRIMARY KEY,
  model_id       UUID REFERENCES models(id) ON DELETE SET NULL,  -- NULL = 未绑定，走默认链
  temperature    DOUBLE PRECISION,
  max_tokens     INTEGER,
  timeout_seconds INTEGER,
  enable         BOOLEAN NOT NULL DEFAULT true,
  updated_by     TEXT NOT NULL DEFAULT 'admin',
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

约束：

- `purpose` 取值受 CHECK 约束（见 §3 的九个值），未知值拒绝而不是忽略。
- `model_id` 为 NULL ≠ 关闭。关闭用 `enable=false`。二者语义必须分开，否则"我不想单独配置这个用途"和"我不想要这个功能"会被混成同一个状态。
- 生成参数留 NULL 表示继承 `chat` 的参数，避免九行配置必须写满。

---

## 3. 用途清单（来自真实调用点，不是发明出来的）

| purpose | 用途 | 现有调用点 | 温度 / max_tokens | 必需能力 | 未绑定/失败时 |
|---|---|---|---|---|---|
| `chat` | 主对话 + 工具循环 | `agentloop.go:52` | 全局默认 | `chat` + `tool_call` | **报错，不降级** |
| `judge` | 回复决策、同认识判断、成长评审 | `persona.go:66`(0.2/120)、`memory_commands.go:608`(0/60)、`console_growth.go:295`(0.2/1600) | 低温短输出 | `chat` | 降级到 `chat` |
| `memory` | Dream 整理、历史摘要、电话回响整理 | `dream.go:651`(0.3/1600)、`history_summary.go:562`(0.2/1600)、`voice.go:361`(0.2/700) | 0.2–0.3 / 1600 | `chat` | 降级到 `chat` |
| `life` | 独处自言自语、活动计划 | `life.go:127` | 0.8 / 500 | `chat` | 降级到 `chat` |
| `voice` | 电话实时对话 | `voice.go:210` | 0.7 / 400 | `chat` + `tool_call` | 降级到 `chat` |
| `vision` | 相册图片理解 | `console_vision.go:276` | 0.1 / 700 | `input ⊇ image` | **跳过描述**，照片仍入库 |
| `embedding` | 语义检索 | `memory_semantic.go:80,194` | — | `type=embedding` | **退回关键词检索**，不做假语义 |
| `tts` | 语音合成 | `config.Voice` / `voice.go` | — | `type=speech` | 不发语音，退回文字 |
| `transcription` | 语音转文字 | 语音消息入站 | — | `type=transcription` | 请对方发文字 |

**默认策略**：除 `chat` 外全部默认 NULL（继承 chat）。UI 上只有一个"默认模型"是必填项，其余在"高级"折叠区。不要一上来让人配九个。

`vision`/`embedding`/`tts`/`transcription` 的"未绑定"是**正常状态**，不是错误——降级路径必须静默且可解释（她不会因为没配视觉模型就崩溃）。

---

## 4. 数据落点

### 4.1 为什么复用 `providers` / `models`

| 复用理由 | 具体已有的东西 |
|---|---|
| 表结构现成 | `0001_init.up.sql:117-200`，含 26 种 client_type 的 CHECK 约束 |
| 目录导入现成 | `modelcatalog` 拉 models.dev（ETag/30min TTL/singleflight），`convert.go:222` 转出 `ContextWindow`/`MaxOutputTokens`/模态/推理 |
| 连接测试现成 | `providers.Service.Test` 四态：`ok`/`auth_error`/`error`/`unverified`，`unverified` 特意不算失败（`types.go:70-76`） |
| 模型发现现成 | `POST /providers/:id/import-models`（拉 `/v1/models`）、`/import-catalog-models` |
| 模板同步现成 | `conf/providers/*.yaml` → `registry.Load` → `providertemplates.Sync`（内容哈希增量、保配置、加锁） |
| OAuth 现成 | claude-code / copilot / codex 三条授权链 + 加密落盘 |
| 窗口元数据现成 | `ModelConfig.ContextWindow`，`ResolveCompactionModel` 已把它当硬前提 |

### 4.2 明确拒绝的替代方案

| 方案 | 拒绝理由 |
|---|---|
| 自建 `littly_providers` 表 | 目录导入/测试/OAuth/模板四处重写，且 `models` 表已存在，等于两份真相 |
| 只用 `config.Brain` 加"多套配置数组" | 无法带窗口元数据；无法测试；密钥全在明文 JSON 文件；无法做用途绑定 |
| 直接让 littly-ui 调 Memoh 的 `/providers` | 两套鉴权、两套错误契约、两套分页；P3 已否 |
| 引入 LiteLLM 之类外部网关 | 多一个进程、多一个故障点、多一份凭证，收益只是"统一协议"，而 twilight 已经在进程内提供了 |

### 4.3 字段对应（Memoh → Littly 语义）

| Memoh | Littly 用法 |
|---|---|
| `providers.config.base_url` | `Brain.BaseURL` |
| `providers.config.api_key` | `Brain.APIKey` |
| `providers.client_type` | `Brain.Format`（4 种映射，P9） |
| `models.model_id` | `Brain.Model` |
| `models.config.context_window` | 上下文预算 `Window` |
| `models.config.max_output_tokens` | 预算 `OutputReserve` 上限 |
| `models.config.modalities` / `tool_call` | 绑定时能力门 |
| `settings.*_model_id`（Memoh） | **不用**，Littly 用自己的 `littly_model_bindings` |

---

## 5. 运行期解析

### 5.1 解析链

```
resolve(purpose):
  1. littly_model_bindings[purpose].model_id   （enable=true 才生效）
  2. purpose != chat ? 回到 chat 的 binding     （若该用途允许降级）
  3. 全局默认：models 中 enable 的最早一条 chat 模型
  4. config.toml [brain] 投影出来的隐式 provider（仅当 DB 完全没有可用模型）
  5. 失败：ErrNoModelConfigured（chat 直接抛给 UI；其他用途按矩阵降级）
```

每一步都要校验：model.enable → provider.enable → client_type ∈ 支持的 4 种 → 能力门 → `context_window` 是否存在。**任一不满足即视为该步失效并继续，不许"勉强用"**。

### 5.2 不允许的静默降级

- 不许在 `chat` 上跨 provider 自动切换。上游 500 就报错、按 §9.4 重试，不换模型。
- 不许把 `vision` 的请求发给不支持图像的模型"试试看"。
- 不许把 `embedding` 的不同维度结果混进同一个索引（`dimensions` 不同必须拒绝，不是截断）。

### 5.3 解析结果必须可解释

每次解析返回 `ResolvedModel{Purpose, ModelUUID, ProviderID, ModelName, ProviderName, Source("binding"|"inherited"|"fallback"|"config")}`。这个结构要进日志、进 `/console/settings/ai` 的读回、进 §5.4 的事件。**说不清"现在到底在用哪个模型"的部署是不合格部署。**

### 5.4 切换 = 事件（P4）

```json
{"type":"provider.changed","at":"2026-11-14T13:02:11Z","actor":"admin",
 "purpose":"chat","from":{"provider":"A","model":"deepseek-chat"},
 "to":{"provider":"B","model":"glm-4.6"}}
```

- 落 `store` 的 life event 流（与 `17` 的"统一人生事件库"同一张表，不另开）。
- 她可以在后续对话/回顾里读到，但**不允许**因此写人格结论；它只是事实。
- 一次 PUT 只写一条聚合事件（改三个绑定也是一条），避免事件流被设置页刷屏。

---

## 6. 凭证

| 来源 | 优先级 | 场景 |
|---|---|---|
| `providers.config.api_key`（DB） | 1 | 常规 |
| `provider_oauth_tokens`（加密） | 1 | OAuth 类，走 `ResolveModelCredentials` |
| `LITTLY_API_KEY` 环境变量 | 2 | 容器部署，DB 无 key 时 |
| `config.toml [brain].api_key` | 3 | 首次启动种子 |

规则：

- **只写不读**：任何 GET 返回打码值（`MaskAPIKey`），PUT 收到打码值不覆盖真值。单点注册表 `SecretConfigKeys` 统一，禁止各 handler 自己判断。
- 日志/错误消息里出现 key 即视为 bug：接入 `internal/redact`，在 provider 加载时 `redact.SetSecrets("provider:"+id, apiKey)`（Memoh `FetchProviderByID` 就是这么做的）。
- 明文存储是现状（Memoh 的 `providers.config` 也是明文 JSONB，OAuth token 才加密）。本文档**不引入新债也不假装已加密**；如果要加密，作为独立议题（`09` 的安全章），不要混进本改造。

---

## 7. 连接测试与模型发现

### 7.1 测试连接

复刻 Memoh 的四态，别退化成 bool：

| 状态 | 含义 | UI |
|---|---|---|
| `ok` | 端点可达且模型列表可用 | 绿 |
| `auth_error` | 401/403 | 红，提示 key |
| `error` | 网络/5xx/格式错 | 红，给 cause 摘要 |
| `unverified` | 端点答了但没实现 `/v1/models` | 黄，"未验证，需实际生成一次" |

`unverified` 是刻意不是失败：大量中转不实现模型列表。UI 上必须能一键"发一次真实最小请求"把它变成 ok/fail（`console_settings.go:305` 已有雏形，挪进 provider 页）。

### 7.2 模型发现顺序

1. 手工填 `model_id`（永远保留，最可靠）。
2. 从端点 `GET /v1/models` 导入（`import-models`）。
3. 从 models.dev 目录导入（`import-catalog-models`）——这一条是**窗口元数据的来源**，优先推荐。

导入时必须把 `context_window` / `max_output_tokens` / `modalities` 一起写入；目录里没有的字段留 NULL（不猜），并在 UI 标记"窗口未知"。**窗口未知的模型不能当 `chat` 默认模型**（否则预算无从下手），但可以当 `judge`/`life` 这类小调用用途。

### 7.3 模板与 YAML registry

`conf/providers/*.yaml` 的机制保留：适合预置"官方端点 + 推荐模型"。但 Littly 的**主路径是 UI 手工/目录导入**，模板只是便利。同步规则照抄 Memoh：内容哈希不变则跳过、用户改过的 config 不被覆盖、单例锁。

---

## 8. 运行时接入

### 8.1 阶段一：投影（P8）

```go
// 新增：把 resolve 结果投影成现有类型，调用点零改动
func (s *Service) brainFor(purpose Purpose) (config.Brain, ResolvedModel, error)
```

- `llm.New(brain)` 不变，`Client` 接口不变。
- `Service.LLM()` 保留为 `brainFor(PurposeChat)` 的快捷方式；`console_growth_client`、`console_vision` 之类改为各自 purpose 的投影。
- 现有的热切换逻辑（`service.go:299-304` `brainChanged`）改为按 purpose 失效对应 client 缓存。

这样"换供应商"立刻可用，而 wire 层一行不动。

### 8.2 阶段二：twilight（可选）

替换 `internal/littly/llm` 的 4 个 hand-rolled codec 为 `models.NewSDKChatModel(SDKModelConfig{...})`：

收益：7 种 client_type、reasoning 档位、prompt cache（`models.ApplyPromptCache`）、统一 usage、统一重试（`modelretry`）。
代价：`llm.Client` 接口语义要对齐（tool_call/tool_result 配对、图像输入、`MaxTokens` 语义）；`protocols_test.go` 378 行需要重写。

**决定**：当且仅当需要（a）OAuth 类供应商，（b）推理档位，（c）prompt cache 省钱，三者之一成为硬需求时才做。不要为了"架构更统一"提前做。

### 8.3 生成参数（P11）

`brainFor(purpose)` 把 `temperature/max_tokens/timeout` 一起投影进 `config.Brain`，调用点里的硬编码温度**逐处删除**，改为从 binding 读。删掉后 `dream.go` 不该再写 `Temperature: 0.3`。

### 8.4 在途请求

切换绑定不打断在途请求：client 缓存按 key（provider_id+model_id+params hash）失效，旧 client 自然被 GC。不要加锁去等请求结束。

---

## 9. 上下文预算联动（修订早前建议）

早前我建议过"加设置：模型窗口 / 工作上限 / 输出预留 / 自动压缩开关 + 75%/90% 水位"。**收回这一条**，理由见 P7：Memoh 已经把同类开关全部删掉，改由模型元数据推导。正确的做法是：

| 项 | 规则 |
|---|---|
| `Window` | `models.config.context_window`；为空则该模型不能当 `chat` 默认 |
| `OutputReserve` | `min(config.max_output_tokens, Window × 20%)`；为空取 `Window × 20%` |
| 输入允许量 | `Window - OutputReserve`（Memoh `providerInputAllowance` 同式） |
| 触发压缩 | 仅当"这一轮的完整请求估算"超过输入允许量 |
| 压缩后目标 | 不设百分比；压到能放下为止，压不下去就**结束这一轮并报错**，不许无限裁剪 |
| 计数 | 先按字符估算，用 provider 返回的真实 usage **校准**（Memoh `calibrated()` 同思路） |
| 压缩用哪个模型 | 使用 `chat` 所在模型（同 provider，省一次跨端点），除非显式绑 `memory` 用途 |

**默认不暴露任何预算旋钮。** 唯一例外：per-model 的 `context_window` 允许人工覆盖（上游目录写错/私有部署窗口不同），并在 UI 标注"覆盖了目录值"。

压缩与 Dream 必须分离（Dream 是记忆巩固，压缩是请求适配），二者共用 `memory` 用途的模型只是巧合同端点，不是同一种作业。

---

## 10. UI

### 10.1 页面结构

`设置 → 模型` 重写为三块：

```
┌ 默认模型 ─────────────────────────────┐
│ 供应商 [DeepSeek 官方 ▾]  模型 [deepseek-chat ▾] │
│ 窗口 128k · 输出上限 8k · 工具 支持              │
│ [测试连接] [保存]                                │
└──────────────────────────────────────┘
┌ 供应商 ───────────────────────────────┐
│ DeepSeek 官方   openai-completions   启用 │
│ 中转 A          anthropic-messages   启用 │
│ [+ 添加供应商]  [从模板]  [从目录导入]      │
└──────────────────────────────────────┘
┌ 高级：按用途分配（默认折叠） ─────────────┐
│ 记忆整理  继承默认 ▾                      │
│ 判断/评审  继承默认 ▾                     │
│ 独处      继承默认 ▾                      │
│ 电话      继承默认 ▾                      │
│ 视觉      未配置 ▾   （照片将不做描述）     │
│ 语义检索  未配置 ▾   （仅关键词检索）       │
└──────────────────────────────────────┘
```

### 10.2 交互规则

- 供应商页支持：新建（手工/模板）、测试、启用停用、编辑端点与密钥、删除（有绑定时**禁止删除**，提示先改绑，而不是级联把绑定清空）。
- 改默认模型前必须点过"测试连接"或"发一次真实请求"，未测就保存要在确认框里明说"未验证"。
- 能力不匹配的模型在选择框里置灰并给原因（"不支持图像输入"），不要让人选完才报错。
- 保存成功后 toast 要带**事件已记录**的提示，让"切换是人生事件"这件事对操作者可见。

### 10.3 错误呈现

解析失败不能只丢 500。UI 要能显示：

```
当前 chat 模型不可用：供应商「中转 A」已停用
→ 去供应商页启用，或改绑到其他模型
```

即：错误要带**下一步动作**。`consoleError(501)` 这种裸状态码在本页禁止出现。

---

## 11. 迁移

### 11.1 首启动：`config.toml [brain]` → provider

在 Littly 启动、且 `providers` 表为空时执行一次：

1. 建 provider `name="默认"`、`client_type` 由 `brain.format` 映射、`config={base_url, api_key}`、`metadata={source:"config-import"}`。
2. 建 model `model_id=brain.model`、`type=chat`、`config={context_window: null}`（不猜）。
3. 建 binding `chat → 该 model`，`temperature/max_tokens` 从 `brain` 继承。
4. 写迁移事件，日志一行。

重复启动必须幂等（按 `metadata.source=config-import` 查重）。

### 11.2 `vision.runtime` / `growth.model`

- `vision.runtime` 若存在且 model 非空 → 建 provider（若 base_url/key 与默认相同则复用）+ model（`type=chat`，`modalities.input` 加 `image`）+ `vision` binding；然后**删除** `state.json` 里的 `vision.runtime`。
- `growth.model` → `judge` binding（复用 chat 的 provider，只换 model），键删除。

### 11.3 embedding

`cfg.Memory.Embedding*` 若已配置 → 建 provider + `type=embedding` model + `embedding` binding，key 从 `EmbeddingAPIKeyEnv` 解析后写入 provider config。原字段保留只读到迁移完成。

### 11.4 回滚

迁移只写新表、不删 `config.toml`。回滚 = 关掉"用 DB 解析"的开关，回到纯 `brain`。不要求数据库回滚。

---

## 12. 安全与审计

| 项 | 规则 |
|---|---|
| 谁能改 | 仅 `admin`（现有 `settings/ai` 的权限不变） |
| 审计 | 每次写入 `littly_model_bindings` / `providers` / `models` 都记 actor + 前后值（不含密钥） |
| 密钥 | 见 §6；日志接入 `redact` |
| SSRF | `base_url` 只允许 `http(s)://`，且禁止指向 link-local/loopback 之外的私网段时给出警告（本地 Ollama 场景必须允许 loopback，所以是警告不是拒绝） |
| 提示注入 | 模型名与供应商名会进一部分展示文案，渲染时不进系统提示词 |

---

## 13. 阶段计划与验收

| 阶段 | 内容 | 完成判据 |
|---|---|---|
| **A** | 表与解析：`littly_model_bindings`、`brainFor(purpose)`、`ResolvedModel`、config 导入迁移 | 不连 UI 也能通过配置文件切换供应商；`go test ./internal/littly/...` 通过 |
| **B** | console 契约：`GET/PUT /console/settings/ai`（新形状）、`/console/providers*`、`/console/models*` | 用 curl 能建供应商→导入模型→改默认→测试连接全链路 |
| **C** | 用途接入：九个调用点全部走 `brainFor`，硬编码温度删除，vision/growth 旧键迁移 | `grep -rn "Temperature: 0\." internal/littly/app` 为空 |
| **D** | UI：三个区块、置灰、错误带动作 | 手点一遍：从零配到能聊天 ≤ 6 次点击 |
| **E** | 预算联动：`context_window` → 输入允许量，超限压缩 | 用小窗口模型（8k）跑长对话不 400 |
| **F**（可选） | twilight 替换 | 只在 §8.2 条件满足时启动 |

### 验收矩阵

| 场景 | 期望 |
|---|---|
| DB 无 provider，config 有 brain | 正常启动，隐式 provider 生效，UI 显示"来自配置文件" |
| 两个 provider 同名模型 | 允许；解析必须带 provider 名，UI 显示 `中转 A / gpt-4o` |
| 删除仍被绑定的 provider | 拒绝并提示先改绑 |
| 改 chat 绑定的模型 | 下一次 `Chat` 用新模型；写一条 `provider.changed`；在途请求不受影响 |
| 视觉未绑定 | 照片入库但 `caption` 为空，UI 标注"未配置视觉模型"，不报错 |
| embedding 未绑定 | 检索退回关键词，日志一行说明 |
| 模型窗口未知却设为 chat 默认 | 拒绝，提示"该模型未声明上下文窗口，无法作为默认对话模型" |
| 上游 500 | 按重试策略重试；用尽后这一轮报错，不换模型、不静默成功 |
| 密钥回显 | 只有打码值；把打码值 PUT 回来不覆盖真值 |

---

## 14. 与其它文档的关系

- **`09-CONFIG-SECURITY.md`**：本文档取代其中"模型校验"一节的具体做法；配置 schema 章节保留。
- **`17-LONG-LIFE-MEMORY-DESIGN.md`**：上下文预算的事实源从"估算"变为 `models.config.context_window`。
- **`20-COGNITION-PROMPTS-TOOLS-REFACTOR.md`**：提示词分层与工具收敛不受影响；但 `memory`/`judge` 用途的模型选择由本文档接管。
- **`23-MEMOH-REUSE-BACKLOG.md`**：本文档是那份清单里第 1、2 项的落地细节。
