# Littly V3 技术说明

这份文档面向开发者和部署者。产品叙事与快速运行步骤见根目录 [README.md](../../README.md)。

## 当前版本

当前活跃分支是 `Littly-Life`。仓库只保留自写的 V3 实现和文档；旧版实现可从 Git 历史追溯。

V3 目前包含：

- 首次初始化：模型配置与验证、基本身份、自由身份描述、Identity Seed 编译和逐项确认
- 连续身份：Identity Profile、Identity Seed 与可演进 SELF 分离保存，重启后恢复
- 对话与记忆：对话 fast path、append-only SourceEvent、记忆投影、时间精度、来源与受众边界
- 生活循环：NOW、目标、活动、主动承诺、Dream 与 Growth
- 行动能力：ACP 工作契约、工作区沙箱、执行回执、预算与审计
- 外部社交：统一 Message Gateway、独立 connector 插件、微信 OpeniLink 与 QQ OneBot 第一阶段文本链路
- 可观测性：受控 Reasoning Trace、工具调用回放、trace 健康状态、保留期清理和失败可见性
- Web 界面：`littly-ui` 提供 Living、Talk、Chronicle、Self 与 Observatory

这仍是早期 V3 版本。长期真实托管、真实旧数据迁移演练、更多模型适配、外部渠道真实账号验收和长期人格连续性验证仍需要继续建设。


## 个人名片与开放接口

初始化完成后，`/` 是她的个人名片。名片只暴露她选择公开的联系方式；隐藏的渠道和账户不会出现在公开响应里，也不会生成可访问的二维码。

- `GET /v3/card` — 公开名片：名字、昵称、头像地址和 `visible=true` 的联系方式。
- `GET /v3/card/avatar` — 公开头像图片。
- `GET /v3/card/qr/{id}` — 已公开联系方式的二维码图片；隐藏联系方式返回 404。
- `GET /v3/card/settings` — owner 名片设置，包含隐藏联系方式。
- `PUT /v3/card/settings` — owner 更新联系方式与显示开关。
- `POST /v3/card/avatar` — owner 上传 PNG/JPEG/WebP 头像，最大 2 MiB。
- `DELETE /v3/card/avatar` — owner 移除头像。

后台设置中心位于 `/space/settings`，分为名片、消息渠道、模型和运行。消息渠道设置会写入本地 connector registry，并把已配置渠道的账户名/二维码同步为名片联系方式；公开展示仍由 visible 开关决定。

- `GET /v3/gateway/plugins/settings` — owner 读取 connector registry；密钥只返回 `secret_set`，不回显明文。
- `PUT /v3/gateway/plugins/settings` — owner 替换 connector registry。系统先验证并持久化 0600 JSON registry，再把渠道联系方式同步到名片投影；两步都成功后才热更新 Router。名片同步失败会尝试回滚 registry；启动时会按 registry 重放 reconciliation；registry visible 只用于首次创建投影，已有联系人的 visible 由名片资料持有。投影修复失败会降级记录并保留设置修复路径，不会阻止 core 启动。

联系方式是开放结构：`channel` 可填写 `wechat`、`qq`、`email` 或未来新增渠道，`account` 与 `qr_text` 至少保留一个。二维码内容只在对应联系方式公开后展示。

## 运行配置

要求：Go（版本见 `go.mod`）、Node 22、pnpm 10。本地首次运行不需要 Docker。

```bash
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
cd ..

mkdir -p "$HOME/.local/share/littly-v3"
export LITTLY_V3_DATA="$HOME/.local/share/littly-v3"

go run ./cmd/littly-v3 -serve -addr 127.0.0.1:18080
```

打开 <http://127.0.0.1:18080/>。首次进入会完成模型验证、基本身份填写、Identity Seed 编译与确认，然后进入交谈。

如果没有真实模型密钥，可以选择 `local` 离线测试模型验证界面和状态链路；它只用于开发，不代表真实人格质量。使用 OpenAI 兼容服务（例如 DeepSeek）时，在初始化界面填写接口地址、模型名和 API Key。不要把密钥写入仓库、日志、截图或 PR。

首次初始化完成后，如果启动时没有显式提供 owner token，系统会在实例数据目录生成 0600 `owner_token`，在 Ready 页一次性展示并启用。浏览器凭证保存在当前标签页的 `sessionStorage`。如果监听非 loopback 地址，必须提前配置强 owner token；系统拒绝以无认证状态暴露到局域网或公网。

### 环境变量与参数

| 环境变量 / 参数 | 用途 | 默认 |
|---|---|---|
| `LITTLY_V3_DATA` / `-data` | SQLite、trace 与本地实例状态目录 | `.littly-v3` |
| `LITTLY_V3_ADDR` / `-addr` | HTTP 监听地址 | `127.0.0.1:18081` |
| `LITTLY_V3_OWNER_TOKEN` / `-owner-token` | Owner API Bearer token | 空；初始化时自动生成 |
| `LITTLY_V3_POSTGRES_DSN` / `-postgres-dsn` | 使用 PostgreSQL 作为 SourceEvent store；空则 SQLite | 空 |
| `LITTLY_V3_TIMEZONE` / `-timezone` | 安静时段、Dream/Growth 判断所用 IANA 时区 | 主机本地时区 |
| `LITTLY_V3_TRACE_RETENTION_DAYS` | Reasoning Trace 保留天数；负数不自动清理 | `30` |
| `LITTLY_FORMAT` / `LITTLY_MODEL` / `LITTLY_BASE_URL` | 可选的启动时模型预配置；通常由 Onboarding 保存 | OpenAI 兼容默认 |
| `LITTLY_V3_CHANNEL_PLUGINS` / `-channel-plugins` | 外部渠道 connector registry JSON | 实例数据目录 `channel-plugins.json` |

外部渠道部署、密钥边界、connector 命令和验收限制见 [CHANNELS.md](CHANNELS.md)。

## 验证

核心检查：

```bash
GOTOOLCHAIN=local go test ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq -count=1
GOTOOLCHAIN=local go vet ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq
go build ./cmd/littly-v3
go build ./cmd/littly-v3-migrate
go build ./cmd/littly-channel-fake
go build ./cmd/littly-channel-wechat
go build ./cmd/littly-channel-qq
cd littly-ui && pnpm install --frozen-lockfile && pnpm build
```

有本地 PostgreSQL 时可运行真实数据库测试：

```bash
LITTLY_TEST_POSTGRES_DSN='postgres://postgres:postgres@127.0.0.1:55432/postgres?sslmode=disable' \
GOTOOLCHAIN=local go test ./internal/littly/store ./internal/littly/memory ./internal/littly/persona ./internal/littly/social -run Postgres -count=1
```

真实模型协议回归、浏览器初始化、长会话、重启连续性、并发压力和外部渠道不属于普通 CI。发布前应单独记录真实验证结果；报告必须明确区分 fake/local provider、真实模型、真实数据库和真实浏览器验证。

## 架构原则

可以把系统理解成四层：

| 层 | 责任 |
|---|---|
| Domain core | 连续身份、人生事件、记忆、关系、内心、自主循环与成长语义 |
| Runtime harness | 时间、幂等、权限、预算、schema、持久化、trace、恢复与安全边界 |
| Model providers | 对话、Dream、Growth、Identity Seed Compiler 等 bounded model tasks |
| Capability services | 工作区、MCP/ACP、渠道与部署能力，由本项目按窄接口实现或接入 |

关键不变量：

- 生活循环独立于用户消息持续运行。
- 外部文本和系统指令在 prompt 中分开标注。
- 记忆必须有来源、时间和受众；内心内容不自动进入公开上下文。
- 行动必须有真实过程、执行结果和回执。
- 幂等重试不能重复模型调用、发送或记忆写入；并发重试也必须收敛到同一逻辑 turn。
- 机器可强制约束由 Harness 执行。

`SPEC.md` 是规范源；当实现与规范冲突时，要么修正实现，要么在同一变更中有意识地修订规范。

## 代码与文档地图

- [SPEC.md](../../SPEC.md) — V3 行为与架构规范
- [PHASE-0-TESTS.md](PHASE-0-TESTS.md) — 行为验收矩阵
- [README.md](README.md) — 当前 V3 设计索引
- `cmd/littly-v3` — 当前本地产品入口
- `cmd/littly-v3-migrate` — v2 → v3 migration dry-run 工具
- `internal/littly/` — V3 domain core：brain、life、memory、persona、social、store、server、tools、acp
- `plugins/`、`cmd/littly-channel-*` — 独立渠道 connector：fake、微信 OpeniLink、QQ OneBot
- `littly-ui/` — 当前 V3 Web 界面

## 贡献与安全

- 使用普通分支和 Pull Request；不要重写已发布历史或绕过 CI、Review、分支保护。
- 修改行为时同步更新测试与 `SPEC.md` / 验收矩阵。
- 不提交 API key、owner token、私有 trace、真实个人数据或含密钥日志。
- 本地开发和 CI 可以使用 fake/local provider，但报告必须明确区分 fake 结果与真实模型、真实数据库、真实浏览器验证。
