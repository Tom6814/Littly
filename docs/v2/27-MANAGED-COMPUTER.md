# 27 · Littly 的托管电脑接线

本次完成执行主链的宿主接线：服务器形态中的 Littly 不再用服务进程自己的 shell 执行工作台命令，而是复用 Memoh 的 `workspace.Manager` 和 workspace bridge。

## 一条主链

```text
Littly 对话 / 自主活动 / 工作台 API / 已批准命令
              ↓
        workbench.Backend
              ↓
   managedwork.Backend（服务器宿主注入）
              ↓
 Memoh workspace.Manager：建立、启动、等待就绪
              ↓
    原生 gRPC bridge → Linux 工作区 /data/littly
```

统一入口目前覆盖：

- `file_list`、`file_read`、`file_write`；
- 终端、经批准后执行的命令；
- 自主活动写入的笔记与登记产物；
- 工作台页面的文件 API；
- 产物原文件下载，包括二进制内容。

记忆库、人物状态和配置仍属于 Littly 服务的数据目录，并没有搬进工作区或改变披露权限。

## 自动选择专属工作区

服务器第一次使用电脑时才进行绑定和建立，不要求先打开 Memoh 管理页面手动建 bot：

1. 若设置 `LITTLY_WORKSPACE_BOT_ID`，使用该指定工作区所属 bot；
2. 否则复用 Littly 状态中的 `host.workspace_bot_id`；
3. 尚无绑定时，选择 `LITTLY_WORKSPACE_OWNER_USER_ID` 指定的所有者；未指定则要求存在唯一启用的管理员；
4. 使用 Memoh bot service 的幂等创建请求 `littly-home-v1`，创建或找到这个管理员名下的 Littly 电脑；
5. 持久化绑定，调用宿主的工作区建立/启动/就绪方法。

没有管理员或有多个管理员且没有明确指定时，电脑返回配置错误，不擅自挑选他人工作区。

## 模式与失败语义

- `cmd/agent`：注入托管电脑，模式为 `memoh-container`。
- `cmd/littly`：明确的本地开发模式，模式为 `local-development`。
- `/littly/api/health` 返回 `workspace_mode`，它表示执行位置，不代表容器已经就绪。
- 托管后端建立、连接或执行失败会返回错误；不会回退到服务器 shell。
- 需要宿主路径的旧业务在托管模式下拒绝访问宿主工作区路径，不能静默写入另一个本地目录。

## 已验证与未验证

已验证：

- 服务器与本地入口均编译通过；`cmd/agent` 测试通过。
- managedwork 测试使用真实 `bridgesvc.Server`、真实 gRPC 连接与 bridge client，在隔离目录执行文件写入 → 命令修改 → 读回，并验证二进制产物、列表、非零退出码、大小限制与相对路径边界。
- Littly app 测试验证自主活动的文件只写入注入的电脑、产物下载读取同一电脑、命令发送至同一电脑、后端故障不会运行本地 shell。

明确未验证：

- 上述 bridge 测试的控制平面使用夹具，命令进程位于测试主机的隔离目录，**不是 Linux 容器运行证明**。
- 当前开发机 Docker CLI 存在，但 colima 守护进程 socket 不存在；未启动 VM，未宣称已在真实 Linux runtime 完成验收。
- 专属 bot 自动创建与 PostgreSQL 持久化仍需真实部署集成测试。
- 旧阅读清单扩展、账号工具、浏览器截图、工作区快照等仍有直接文件访问，尚未全部接入托管电脑；这些路径不得被当作托管可用能力。
- 浏览器、目录 App 安装及技能加载已接入原生宿主提供者，但仍需真实容器与账号验收；其他 Agent 调用、资源配额和备份恢复仍需继续贯通。

## MCP 复用决定

服务器形态已通过 managedwork.Tools 复用 Memoh 原有 CapabilityProvider 的 `mcp_manage` 和 FederationProvider。Littly 工具循环提供 `mcp_manage` 与 `host_mcp_tools`（发现/调用），使用电脑绑定的 bot、该 bot 的所有者，以及持久化的宿主能力会话。

变更仍进入 Memoh 原生审批状态机和数据库。工作台通过鉴权后的 `/host/approvals` 显示请求并批准/拒绝，原调用在审批后继续，重新执行原生权限校验；后台非交互运行不得自行批准。面板显示创建目标和进程参数，并通过 `/host/mcp` 读取原生连接摘要。批准只代表授权执行，成功与否由工具回执说明。

服务器模式不再广告或执行 Littly 旧 `mcp_call`/`mcp_list_tools`，旧本地 MCP 配置接口返回明确冲突提示；旧数据保留供本地开发模式使用，不会成为第二个服务器执行源。当前 OAuth 的原生 settings_url 仍指向宿主管理页面，尚未完成 Littly 内部的完整授权设置体验。

已用真实 CapabilityProvider、FederationProvider 和 RunFlow 测试批准前不创建、拒绝不创建、批准后创建、同 bot 发现/调用，以及后台自动拒绝和跨工作区审批拒绝。连接存储、OAuth 和审批数据库使用测试替身，尚不能作为真实 PostgreSQL、stdio 进程或外部 MCP 服务端的验收证明。真实部署验收仍在途。


## Persistent browser and skill installation (Round 58)

The host capability adapter now also uses the existing BrowserProvider,
SkillProvider and app_search/app_manage implementations. It does not implement
an additional package installer or skill registry.

- host_runtime_tools(group=browser, action=list) resolves the bound computer,
  ensures the native workspace is ready, enables its display setting and
  returns the native browser/desktop tool schemas. action=call dispatches the
  exact native tool. Browser actions retain the same workspace Chrome profile.
- All native Chrome startup paths now default to
  /data/.memoh/browser-profile instead of /tmp/memoh-display-browser. Only
  stale singleton files are cleared by existing startup cleanup; profile data
  is retained. Old temporary profiles are not automatically imported.
- The workbench Browse API also uses the native browser in server mode. Legacy
  standalone Chrome connections are refused. Native screenshots remain at the
  returned workspace path; they are not yet normalized to Littly artifact
  downloads or inline image previews.
- app_search inspects the existing catalog. app_manage installs/removes the
  approved release through the existing native App service. Its approvals are
  displayed and resolved on the same workbench panel as MCP changes.
- host_runtime_tools(group=skills) re-runs the native skill loader each call,
  so a newly installed skill can be discovered and loaded without restarting
  Littly. Skill scripts can run through the same managed terminal.

Verification: native provider tests and the adapter tests exercise a pinned
release, approval-before-publication, rejection without installation, immediate
skill loading after approval, and owner-only tool access. The installation
service and registry in the adapter test are fixtures; the actual App service
regression suite is run separately. This does not prove external registry or
Linux package installation in a deployed container.

The script scripts/verify-littly-browser-profile.mjs starts two real owned
Chrome processes using the same temporary fixture profile, sets a persistent
cookie and localStorage on a loopback fixture, shuts down, restarts and checks
both survived. It passed on the development host. This verifies the persistent
profile mechanism, not real-account login, Linux container restart, or profile
restoration from backup. It never uses an existing personal browser profile.
