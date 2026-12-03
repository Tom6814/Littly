# 26 · 发行拓扑：一个产品入口

> 结论：**Littly 是一个产品，一个进程。** 用户不需要先运营一个 Memoh 再打开 Littly；Memoh 只作为底座提供数据库、工作区、渠道等基础设施。
> 本文只描述已经验证的部分；资源基线（2 核 4 GB）尚未实测，不作为承诺。

## 1. 两个运行形态，同一套处理器

| 形态 | 命令 | 存储 | 用途 |
|---|---|---|---|
| **产品形态（推荐）** | `cmd/agent` | PostgreSQL + 容器工作区 | 长期在服务器运行；带 Memoh 的工作区、渠道与模型供应商 |
| **本地/开发形态** | `cmd/littly` | JSON 文件（可选 `LITTLY_POSTGRES_DSN`） | 单机试用、离线开发、冒烟验收 |

两者调用同一个 `app.NewHandler(svc).Register(e)`：
- API 在 `/littly/api/*`；
- 控制台页面由同一进程提供（`LITTLY_UI_DIST` 指向构建产物），深链接回落到应用外壳；
- `cmd/littly` 不再自己挂静态资源，避免两个入口各写一份。

已验证（`cmd/littly` + 真实构建产物，127.0.0.1:18101）：

```
ready=200 {"ready":true,"core":{"storage_ok":true,"heartbeat_running":true},
           "degraded":["model","wechat_bridge"], ...}
ui_root=200      （含 <div id="app">）
ui_deeplink=200  （/littly/today）
asset=200
api_unauth=401
login=200
today=200        （含 goals）
```

## 2. 就绪与降级

`GET /littly/api/ready` 不需要登录，供编排/健康检查使用，不返回秘密。

| 字段 | 含义 |
|---|---|
| `ready` | 核心可用：存储可写。`storage_ok=false` 时为 `false` |
| `core.storage_ok` | 记忆库目录可写（真实写入探测） |
| `core.heartbeat_running` | 她自己的生活循环是否在跑 |
| `optional.model` | 是否已配置可用的模型 |
| `optional.voice` | 是否有语音通话密钥 |
| `optional.wechat_bridge` | 是否配置了微信桥令牌 |
| `optional.channels` | 已启用的渠道名 |
| `degraded` | 缺失的能力清单；**降级不等于整体不可用** |

原则：没有模型、没有语音、没有微信，只让对应能力不可用；页面照常打开，后台照常运行，不能因为一个可选能力缺失就拒绝启动或假装可用。

## 3. 构建来源与数据版本

- 构建：`scripts/build-littly.sh`，用 `-ldflags -X ...BuildVersion=<git describe> -X ...BuildCommit=<sha>` 写入二进制，`-trimpath` 去掉本机路径。
- 读取：`GET /littly/api/ready` 的 `core.build`（version/commit/stamp）与 `core.state_schema`。
- 落盘：首次用某构建打开数据时，把同一 stamp 写入状态 `littly.built_by` / `littly.built_at`；不同构建再次打开才更新。这样看到的 `state.json` 能追溯是哪个二进制写的。
- 未设 ldflags 的普通 `go build` 如实报告 `dev`，不伪造版本。

实测（带来源构建 + 已构建前端）：

```
ready: {"ready": true, "degraded": ["model","wechat_bridge"],
        "build": "v2.6.1-social-5-g9b2897a-dirty+9b2897ab", "state_schema": 2}
```

## 4. 可复现验收与资源观察

仓库内脚本：`scripts/smoke-littly.sh`（可 `PORT=18111 scripts/smoke-littly.sh`）。

它做四件事：构建 `cmd/littly`、用临时数据目录启动、逐项断言（就绪、页面外壳、深链接、静态资源、未登录 401、登录、`/api/today` 形状），最后打印进程 RSS 与空闲 CPU。

本机实测（2026-11-28，Darwin arm64，开发机）：

```
ready: {"ready": true, "degraded": ["model", "wechat_bridge"]}
today: activities=0 goals=0
process: rss=33MB cpu=0.0%  (host: Darwin arm64; not the 2c/4G target)
```

**这只说明单进程空载开销很小，不构成 2 核 4 GB 目标的容量证明**：没有模型请求、没有容器工作区、没有渠道连接、没有长时间运行。目标主机上的 CPU/内存/磁盘仍需单独测量。

## 5. 必须与可选

**必须有：** 可写的数据目录（或 PostgreSQL）、管理员令牌（首次登录）。
**可没有：** 模型、语音、任意 IM 渠道、浏览器登录态、MCP 服务。
**仍缺（不得声称已完成）：**
- 迁移的逐步记录：目前只有 `state_schema` 目标版本与最近写入构建，没有逐版本迁移日志；
- 2 核 4 GB 下的实测资源占用；
- 容器工作区在目标服务器上的隔离与配额验证；
- 关闭页面后「后台照常运行」的真实长期观测（目前有 48 小时模拟，不是真实进程）。

## 6. 退役规则

一条行为只能有一个权威实现。迁移顺序固定为：

1. 新路径上线并有测试；
2. 旧前端消费者清空；
3. 旧接口转成只读转接或返回明确「不可用」；
4. 删除全局 shim；
5. 删除旧入口（**不删历史数据**）。

当前 `/littly/api/console/*` 仍是多数页面的正式路径。「今天」页直接请求 `GET /littly/api/today`（开发代理与生产同源都支持），是第一条不经过全局 shim 的页面；`/console/today` 作为兼容入口保留，供旧契约与测试使用。退役 shim 的前提是逐页迁移完成，而不是先删兼容层。
