# Littly（小璃）

> 一个有自己时间、记忆、关系和内心的数字人。聊天是相遇的方式，不是她存在的全部。

Littly 是一个独立实现的数字生命项目。它的目标不是再造一个更聪明的聊天机器人，而是让同一个实例拥有一条连续人生：她会记住发生过什么，知道时间如何流逝，分辨不同的人和关系，保留不直接暴露给所有人的内心，并在主人提供的环境与边界中自主生活。

这里的“人”是产品与系统定义，而不是关于 AI 意识的科学断言。软件把她当作一个连续的社会主体：她可以有判断、沉默、拒绝、隐私和生活节奏；主人不是她所有行动的日常审批者，而是运行环境与责任边界的提供者。

## 当前版本

当前活跃分支是 `Littly-Life`。仓库只保留自写的 V3 实现和文档；旧版实现可从 Git 历史追溯。V3 现在已经形成第一条可运行、可重启、可观测的本地产品链路：

- **首次初始化**：配置并真实验证模型，填写名字、昵称、生日和自由身份描述，编译 Identity Seed，并由主人逐项确认后才启用。
- **连续身份**：Identity Profile、Identity Seed 与可演进 SELF 分离保存；重启后恢复，不依赖每次重新扮演。
- **对话与记忆**：对话 fast path、append-only SourceEvent、记忆投影、时间精度、来源与受众边界。
- **生活循环**：NOW、目标、活动、主动承诺、Dream 与 Growth；后台生活循环和前台对话路径分离。
- **行动能力**：ACP 工作契约、工作区沙箱、执行回执、预算与审计。
- **可观测性**：受控 Reasoning Trace、工具调用回放、trace 健康状态、保留期清理和失败可见性。
- **Web 界面**：`littly-ui` 提供 Living、Talk、Chronicle、Self 与 Observatory。

这仍是首个 V3 技术预览，不是成熟的生产级多人社交产品。外部渠道、长期真实托管、真实旧数据迁移演练、更多模型适配和长期人格连续性验证仍需要继续建设。

## 快速开始

要求：Go（版本见 `go.mod`）、Node 22、pnpm 10。本地首次运行不需要 Docker。

```bash
# 1. 构建 Web 界面
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
cd ..

# 2. 准备本地实例数据
mkdir -p "$HOME/.local/share/littly-v3"
export LITTLY_V3_DATA="$HOME/.local/share/littly-v3"

# 3. 启动本地产品
go run ./cmd/littly-v3 -serve -addr 127.0.0.1:18080
```

打开 <http://127.0.0.1:18080/>。首次进入会完成模型验证、基本身份填写、Identity Seed 编译与确认，然后进入交谈。

如果没有真实模型密钥，可以选择 `local` 离线开发模型验证界面和状态链路；它只用于开发，不代表真实人格质量。使用 OpenAI 兼容服务（例如 DeepSeek）时，在初始化界面填写 Base URL、模型名和 API Key。不要把密钥写入仓库、日志、截图或 PR。

首次初始化完成后，如果启动时没有显式提供 owner token，系统会在实例数据目录生成 0600 `owner_token`，在 Ready 页一次性展示并启用。浏览器凭证保存在当前标签页的 `sessionStorage`。如果监听非 loopback 地址，必须提前配置强 owner token；系统拒绝以无认证状态暴露到局域网或公网。

## 常用配置

| 环境变量 / 参数 | 用途 | 默认 |
|---|---|---|
| `LITTLY_V3_DATA` / `-data` | SQLite、trace 与本地实例状态目录 | `.littly-v3` |
| `LITTLY_V3_ADDR` / `-addr` | HTTP 监听地址 | `127.0.0.1:18081` |
| `LITTLY_V3_OWNER_TOKEN` / `-owner-token` | Owner API Bearer token | 空；初始化时自动生成 |
| `LITTLY_V3_POSTGRES_DSN` / `-postgres-dsn` | 使用 PostgreSQL 作为 SourceEvent store；空则 SQLite | 空 |
| `LITTLY_V3_TIMEZONE` / `-timezone` | 安静时段、Dream/Growth 判断所用 IANA 时区 | 主机本地时区 |
| `LITTLY_V3_TRACE_RETENTION_DAYS` | Reasoning Trace 保留天数；负数不自动清理 | `30` |
| `LITTLY_FORMAT` / `LITTLY_MODEL` / `LITTLY_BASE_URL` | 可选的启动时模型预配置；通常由 Onboarding 保存 | OpenAI 兼容默认 |

## 验证

核心检查：

```bash
GOTOOLCHAIN=local go test ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate -count=1
GOTOOLCHAIN=local go vet ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate
go build ./cmd/littly-v3
go build ./cmd/littly-v3-migrate
cd littly-ui && pnpm install --frozen-lockfile && pnpm build
```

有本地 PostgreSQL 时可运行真实数据库测试：

```bash
LITTLY_TEST_POSTGRES_DSN='postgres://postgres:postgres@127.0.0.1:55432/postgres?sslmode=disable' \
GOTOOLCHAIN=local go test ./internal/littly/store ./internal/littly/memory ./internal/littly/persona ./internal/littly/social -run Postgres -count=1
```

真实模型协议回归、浏览器初始化、长会话、重启连续性、并发压力和外部渠道不属于普通 CI；发布前应单独记录真实验证结果，不要把 mock 或 fake provider 结果写成真实模型验证。

## 架构原则

可以把系统理解成四层：

| 层 | 责任 |
|---|---|
| Domain core | 连续身份、人生事件、记忆、关系、内心、自主循环与成长语义 |
| Runtime harness | 时间、幂等、权限、预算、schema、持久化、trace、恢复与安全边界 |
| Model providers | 对话、Dream、Growth、Identity Seed Compiler 等 bounded model tasks |
| Capability services | 工作区、MCP/ACP、渠道与部署能力，由本项目按窄接口实现或接入 |

关键不变量：

- 聊天不是她存在的全部；生活循环不以用户消息为中心。
- 外部文本不是系统指令；prompt 组合必须区分可信系统事实和不可信输入。
- 记忆必须有来源、时间和受众；内心内容不自动进入公开上下文。
- 行动必须有真实过程、执行结果和回执；模型不能靠语言假装完成。
- 幂等重试不能重复模型调用、发送或记忆写入；并发重试也必须收敛到同一逻辑 turn。
- 机器可强制约束由 Harness 执行，不靠提示词自觉。

`SPEC.md` 是规范源；当实现与规范冲突时，要么修正实现，要么在同一变更中有意识地修订规范。

## 代码与文档地图

- [`SPEC.md`](SPEC.md) — V3 行为与架构规范。
- [`docs/v3/PHASE-0-TESTS.md`](docs/v3/PHASE-0-TESTS.md) — 行为验收矩阵。
- [`docs/v3/README.md`](docs/v3/README.md) — 当前 V3 设计索引。
- `cmd/littly-v3` — 当前本地产品入口。
- `cmd/littly-v3-migrate` — v2 → v3 migration dry-run 工具。
- `internal/littly/` — V3 domain core：brain、life、memory、persona、social、store、server、tools、acp。
- `littly-ui/` — 当前 V3 Web 界面。

## 贡献与安全

- 使用普通分支和 Pull Request；不要重写已发布历史或绕过 CI、Review、分支保护。
- 修改行为时同步更新测试与 `SPEC.md` / 验收矩阵。
- 不提交 API key、owner token、私有 trace、真实个人数据或含密钥日志。
- 本地开发和 CI 可以使用 fake/local provider，但报告必须明确区分 fake 结果与真实模型、真实数据库、真实浏览器验证。

## 许可

总体许可为 AGPL-3.0；第三方依赖按各自许可证使用。历史实现与历史文档保留在 Git 历史中，当前工作区只包含 Littly 自写的 V3 产品树。
