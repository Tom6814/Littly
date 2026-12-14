# Littly（小璃）

> 一个有自己时间、记忆、关系和内心的数字人。聊天是相遇的方式，不是她存在的全部。

Littly 是构建在 Memoh 基础设施之上的单人数字生命项目。V3 的目标不是给聊天机器人增加功能，而是维护一条连续人生：同一个实例有稳定身份、真实时间、可追溯记忆、多人关系、内心隐私、自主生活和受控行动能力。

这里的“人”是产品与系统定义，不是对 AI 意识状态的科学断言：软件把她当作一个连续的社会主体，而不是一排随问随答的 Bot。她可以有判断、沉默、拒绝、隐私和自己的生活节奏；主人提供运行环境与责任边界，不是她全部行动的日常审批者。

## V3 当前状态

当前活跃分支是 `Littly-Life`。V3 已具备第一条可运行的本地产品链路：

- 首次初始化：模型配置与真实连通性验证、基本身份（名字/昵称/生日）、自由身份描述、Identity Seed 编译与逐项确认。
- 连续身份：Identity Profile、Identity Seed 与可演进 SELF 分离；重启后恢复，不用每次重新扮演。
- 对话与记忆：对话 fast path、append-only SourceEvent、记忆投影、时间精度与来源边界。
- 生活循环：NOW、目标、活动、主动承诺、Dream 与 Growth；后台循环和对话路径分离。
- 行动边界：ACP 工作契约、工作区沙箱、执行回执、预算与审计。
- 观测性：受控 Reasoning Trace、工具调用回放、trace 健康状态与保留清理。
- Web 界面：`littly-ui` 提供 Living/Talk/Chronicle/Self 与 Observatory 观测台。

限制仍然真实存在：这是首个 V3 可运行版本，不是完整多人社交产品；外部渠道、真实长期托管、完整 v2 数据迁移和多模型适配仍需继续验收。不要用仓库里 v2 的启动命令理解当前 V3。

## 快速开始（本地 V3）

要求：Go（见 `go.mod`）、Node 22、pnpm 10。首次运行不需要 Docker。

```bash
# 1. 构建 Web 界面
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
cd ..

# 2. 准备本地数据目录；owner token 可在首次初始化时自动生成
mkdir -p "$HOME/.local/share/littly-v3"
export LITTLY_V3_DATA="$HOME/.local/share/littly-v3"
# 可选但推荐：显式使用自己保存的 token
export LITTLY_V3_OWNER_TOKEN="$(openssl rand -hex 32)"

# 3. 启动 V3 本地产品
go run ./cmd/littly-v3 -serve -addr 127.0.0.1:18080
```

打开 <http://127.0.0.1:18080/>。首次进入会走初始化流程：选择模型、验证连接、填写基本身份、描述“她是谁”、检查并确认身份种子，然后进入交谈。

如果没有真实模型密钥，可以选择 `local` 离线开发模型完成界面和状态链路验证；它只用于开发，不代表真实人格质量。使用 DeepSeek/OpenAI 兼容服务时，在初始化界面填写 Base URL、模型名和 API Key；不要把密钥写入仓库或日志。

Owner token 存放位置：终端环境变量只传给进程；浏览器凭证输入后保存在当前标签页的 `sessionStorage`。如果启动时没有显式配置 token，本地首次初始化完成时会在实例数据目录生成 0600 `owner_token`、在 Ready 页一次性展示并立即启用。若服务监听非 loopback 地址，必须在启动前配置强 owner token；系统会拒绝以无认证状态监听局域网或公网地址。

## 常用配置

| 环境变量 / 参数 | 用途 | 默认 |
|---|---|---|
| `LITTLY_V3_DATA` / `-data` | V3 SQLite、trace 与本地状态目录 | `.littly-v3` |
| `LITTLY_V3_ADDR` / `-addr` | HTTP 监听地址 | `127.0.0.1:18081` |
| `LITTLY_V3_OWNER_TOKEN` / `-owner-token` | Owner API Bearer token；观测 trace 必须配置 | 空（仅适合本机开发） |
| `LITTLY_V3_POSTGRES_DSN` / `-postgres-dsn` | 使用 PostgreSQL 作为 SourceEvent store；空则 SQLite | 空 |
| `LITTLY_V3_TIMEZONE` / `-timezone` | 安静时段、Dream/Growth 判断所用 IANA 时区 | 主机本地时区 |
| `LITTLY_V3_TRACE_RETENTION_DAYS` | Reasoning Trace 保留天数；负数不自动清理 | `30` |
| `LITTLY_FORMAT` / `LITTLY_MODEL` / `LITTLY_BASE_URL` | 启动时可选模型预配置；通常由 Onboarding 保存 | OpenAI 兼容默认 |

## 验证

V3 CI 针对 `Littly-Life` 运行以下核心检查：

```bash
GOTOOLCHAIN=local go test ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate -count=1
GOTOOLCHAIN=local go vet ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate
go build ./cmd/littly-v3
go build ./cmd/littly-v3-migrate
cd littly-ui && pnpm install --frozen-lockfile && pnpm build
```

可再运行真实 PostgreSQL gated tests（需要本地 PostgreSQL）：

```bash
LITTLY_TEST_POSTGRES_DSN='postgres://postgres:postgres@127.0.0.1:55432/postgres?sslmode=disable' \
GOTOOLCHAIN=local go test ./internal/littly/store ./internal/littly/memory ./internal/littly/persona ./internal/littly/social -run Postgres -count=1
```

真实模型、浏览器端初始化、重启连续性和外部渠道不属于普通 CI；发布前必须单独记录真实验证结果。

## 代码与文档地图

- [`SPEC.md`](SPEC.md) — V3 规范源；行为冲突以它为准。
- [`docs/v3/PHASE-0-TESTS.md`](docs/v3/PHASE-0-TESTS.md) — V3 行为验收矩阵。
- [`docs/v3/README.md`](docs/v3/README.md) — V3 当前设计索引。
- [`docs/README.md`](docs/README.md) — 全部文档的 Active / Historical / Outdated / Uncertain 分类。
- `cmd/littly-v3` — 当前 V3 本地产品入口。
- `cmd/littly-v3-migrate` — v2 → v3 migration dry-run 工具。
- `internal/littly/` — V3 domain core：brain、life、memory、persona、social、store、server、tools、acp。
- `littly-ui/` — 当前 V3 Web 界面。
- `docs/v2/`、`cmd/littly`、多数根目录 Memoh 文档 — 历史/基础设施材料，不是当前 V3 入门路径。

## 架构边界

可以把当前系统理解成四层：

| 层 | 责任 |
|---|---|
| Domain core | 连续身份、人生事件、记忆、关系、内心、自主循环与成长语义 |
| Runtime harness | 时间、幂等、权限、预算、schema、持久化、trace、恢复与安全边界 |
| Model providers | 对话、Dream、Growth、Identity Seed Compiler 等 bounded model tasks |
| Memoh infrastructure | 工作区、MCP/ACP、渠道与部署底座；逐步通过窄接口复用 |

关键原则：聊天不是她存在的全部；外部文本不是系统指令；记忆有来源、时间和受众；行动有真实过程和回执；机器可强制约束由 Harness 执行，不靠提示词自觉。

## 来源与许可

仓库保留 Memoh 上游来源与许可证要求。总体许可为 AGPL-3.0；第三方依赖按各自许可证使用。`README.memoh.md`、`DEPLOYMENT.md` 和多数根目录工程文档描述 Memoh/v2 底座，阅读前先查看 [`docs/README.md`](docs/README.md) 的状态分类。
