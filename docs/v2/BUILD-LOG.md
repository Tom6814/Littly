# BUILD-LOG（整夜构建过程记录）

> 由实现者（Lead/子代理）在 M0 起持续追加；用于复盘、回退与向用户汇报。
> 与 [12-BUILD-PLAN.md](12-BUILD-PLAN.md) 对应，每个 checkpoint 记录一条。

## 模板

```md
### <时间> · <里程碑> · <commit>
- 做了什么：
- 测试/命令与结果：
- 阻塞/风险：
- 回退点：
```

## 记录

### 2026-12-02 · 目标完成与可恢复进度边界（Holon 机制借鉴）

- 延续现有 Goal/Activity/Artifact，不复制另一套 WorkItem 模型。solo planner 只接收已存在的 open goal id；未知/过期 goal_id 不会被静默重绑为新目标，即使模型同时返回 goal_title 也不会新建误关联目标。
- Goal 进度不再因为一次活动机械 +10%。新目标从 0 开始；活动本身可以完成，但这不意味着父目标已完成。状态仍 active 并保留下一步。
- goal_done=true 需要引用 goal 已登记且 state 中仍存在的 evidence artifact id；新活动里刚写出的随手笔记不能当作该目标已完成的独立证据。缺少/伪造证据时拒绝完成、保留目标并写入 goal_completion_unverified 事件及可恢复下一步。
- 更新托管工作区文件写入路径：生成 Artifact 现在填 ActivityID，并与 Activity.ArtifactIDs 双向关联，避免服务器/容器形态产物虽存在却脱离执行来源。
- 回归覆盖证据完成、缺证据/伪证据、未知引用、进度不伪造，以及托管 activity -> artifact 归属。定向 app race 与 go vet 均通过。

### 2026-11-29 · 持久浏览器与原生技能安装主链（Round 58，未提交）

- managedwork.Tools 扩展复用原生 BrowserProvider、SkillProvider、app_search/app_manage。host_runtime_tools 先发现 schema，再调用 browser/skills 组；调用前准备同一个托管电脑，首次浏览器使用启用该 bot 的 display 设置。安装审批仍是原生 RunFlow，工作台显示固定 revision/依赖/连接计划并可批准或拒绝。
- 所有原生 Chrome 启动入口（bridge、agent browser、display-prepare、desktop wrapper）默认资料目录统一从 /tmp 改到 /data/.memoh/browser-profile，保留原有 cookie/localStorage 文件；旧临时 profile 未自动导入。
- 工作台 Browse 在服务器模式走同一原生 browser_action/browser_observe，旧 standalone browser_open 不再广告，旧独立 Chrome 连接拒绝；截图返回原生工作区路径，尚未转成 Littly inline 预览或产物下载。
- 新回归验证固定版本安装在审批前不发布，拒绝不安装，批准后同一进程能通过真实 SkillProvider 发现并加载技能。安装器/注册表使用测试替身发布真实临时 SKILL 文件，不宣称真实外部下载。补充联系人拒绝 app/host runtime 能力，以及工作台浏览器不回退旧 Chrome 的测试。
- 新受控脚本 verify-littly-browser-profile.mjs 启动两个真实 Chrome 进程，共用新建测试 profile；持久 cookie 和 localStorage 在关闭/重启后都保留，输出 pass=true。只验证开发机进程与测试站点，不是 Linux 容器/真实账号登录验收。
- 完整 Littly/native/cmd-agent/cmd-bridge/apps 测试通过；原生 tool 全量中的图像下载测试受继承 localhost HTTP 代理干扰，失败原因已查明，清除仅本次测试进程代理环境后重跑全量通过；app/managedwork race、go vet 和三个入口构建通过。前端 typecheck/build、两个 shell 脚本语法与 diff 检查通过。
- 剩余总体任务：其他 Agent 调用、真实 Linux/PG/外部服务/账号验收、资源测量、发布与恢复；工作区内旧账号专用接口尚未迁至新浏览器。整体目标 active。

### 2026-11-29 · 复用 Memoh 原生 MCP 管理闭环（Round 57，未提交）

- 新 managedwork.Tools 适配已有 CapabilityProvider/FederationProvider，不复制 MCP 管理、连接存储或审批策略。Littly owner/内部工具循环获得原生 mcp_manage 与 host_mcp_tools（发现/调用），联系人无管理/调用权限。
- 使用电脑绑定的 bot、该 bot 所有者与持久化能力 thread；工作区目标固定为 native。原生审批请求由工作台显示目标 URL/命令/参数，批准/拒绝调用原生决策服务且校验 bot+session+tool 归属；原调用审批后继续并保留原生二次 ACL。后台没有交互时由原生 RunFlow 拒绝，不自行授予批准。
- 服务器模式停止广告/执行本地 MCP 工具，旧配置 API 明确返回冲突；旧数据保留但不参与服务器执行。工作台读取原生连接摘要，批准仅为授权，完成与否依工具回执。
- 测试使用真实原生 CapabilityProvider、FederationProvider、RunFlow，验证批准前/拒绝后零创建、批准后一次创建、同 workspace 发现和调用、后台拒绝、跨 workspace 审批拒绝；app 测试验证联系人拒绝、owner/内部模式区分、鉴权审批面板、旧执行入口拒绝。
- 首轮完整回归发现审批请求 Bind 与现有请求体解析不一致，修为 consoleBody 后完整 Littly/native/cmd-agent 回归通过，app/managedwork race、go vet、两个入口构建通过；最终连接摘要/前端修正后，app/managedwork race、go vet、两个入口构建与前端 typecheck/build 均通过。
- 真实 PG/外部 MCP/stdio 与 OAuth 集成未验收，测试数据库与服务端是替身；没有声称已完成真实容器或端到端浏览器审批验收。OAuth 设置地址仍为宿主管理页。下个总体阶段为持久浏览器与技能安装，详见 27-MANAGED-COMPUTER.md，目标保持 active。

### 2026-11-29 · 执行底座主链：Memoh 托管电脑（人类请求后切换优先级，未提交）

- 按“先完成总体大任务，不纠缠逐页细节”调整优先级，打通 Littly 到 Memoh workspace.Manager/bridge 的接线。
- 新 workbench.Backend 边界与 managedwork 适配：文件列表/读取/写入、命令、活动产物与原文件下载使用同一电脑。服务器 provider 注入托管电脑，本地 cmd/littly 保留明确开发模式；托管失败不回退服务进程 shell，依赖宿主工作区路径的旧操作明确拒绝。
- 服务器懒绑定专属 bot，复用已有绑定或指定 bot；未绑定时用唯一管理员/显式所有者 + Memoh 幂等 Create/FindCreated 建电脑，不需要先在管理页建 bot。接入 fx 停止钩子。
- 真实 gRPC bridge 集成测试证明文件→命令→产物读回、二进制原文、目录、非零退出码、限长与路径检查。Littly app 测试证明活动不落宿主工作区、下载取同一后端、后端故障不执行宿主命令。
- `go build ./cmd/agent ./cmd/littly`、完整 Littly/native/cmd-agent 测试、app/managedwork race、go vet 通过。
- 运行边界：本机 docker context=colima，守护 socket 不存在；没有启动 VM。测试中控制平面是夹具，bridge 和命令真实但在测试主机隔离目录，不冒充真实 Linux 容器或 PG 绑定验收。具体接线与剩余主链见 27-MANAGED-COMPUTER.md。
- 用户补充 AI 添加 MCP 应复用 Memoh。已确认原生工具 `mcp_manage` 与管理/审批实现存在，下一步复用它；本次尚未开放到 Littly，不声称 MCP 管理已完成。
- 总体剩余：真实容器与 PG 接线验收、浏览器/技能安装/其他 Agent 主链，旧扩展/截图/快照等直接文件路径迁移。工作树未提交，整体未完成。

### 2026-11-29 · 记忆联系人筛选与摘要预算（Round 55，未提交）

- 统一 memoryContactFilter：识别 contactId 与旧 sender、两者冲突返回 400、非 owner botId 返回 403。该筛选仅在 owner 可见范围内缩小，覆盖列表/检索/域统计/摘要/单条/历史版本，不能用查询参数扩大授权。
- 摘要按当前联系人可见条目即时生成，实际输出限制为 8000 Unicode 字符，超量标 truncated；不再只判断追加前长度。域统计排序稳定。
- 前端去除 PROFILE.md 文件、2000 字、固定 9 域与“重建写文件”等不符合当前实现的说明，改为即时可见记忆摘要和刷新动作。
- 新回归包含 Alice/Bob 公开条目区分、Alice 私密关系记忆仍不可由 owner 筛选读出、跨联系人 ID/历史 404、冲突筛选/外来角色拒绝、域计数仅当前范围、9000 字单条摘要截断到 8000 字。
- 定向测试、前端最终 typecheck/build、完整 Littly/native、app race、go vet 与单入口冒烟均通过。本轮未做新的有数据浏览器/视觉验收；剩余检查器语义和兼容入口清理仍在途，总目标 active。

### 2026-11-29 · Dream 面板正式接口与真实请求回执（Round 54，未提交）

- 记忆档案、暂存区、Dream 状态和立即整理接正式路径，新旧入口复用同一处理器；暂存区明确 available=false、archive 模式，不再以固定空列表冒充“没有待处理”。
- 下次 Dream 使用服务时钟和人格时区，DreamPaused/环境停用时不再伪造下次时间；页面去掉固定 03:00、25 条阈值的错误说明。
- 手动整理在入队前检查模型、服务运行和重复认领，接受返回 202 queued，拒绝 409；worker 纳入 service wg/stop 生命周期，不再脱管后台任务。状态/报告才表示实际执行结果，前端不把排队回执解析成全零完成报告。
- 回归验证时区/停用、无独立暂存区、无模型拒绝、重复整理拒绝、worker 退出释放认领。完整 Littly/native、app race、go vet 通过；最后整理拒绝响应和 UI 文案调整后定向 race 与前端 typecheck/build 再跑。
- 浏览器 Chrome 157 + 隔离实例 18157：打开暂存 tab、点击无模型立即整理，正式路径 409。第一轮暴露 staging available=false 导致全局假故障、pickRecord fallback 制造空报告；修正并复验后不再显示后端未就绪或假报告，明确无独立暂存区。其后将拒绝改为客户端可识别的中文错误信封，并删除假零候选 badge；这最后两处未重新浏览器验收，不能宣称已视觉完成。
- 迁移旧记忆按钮移除（宿主一直 501，留按钮不能迁移数据）；旧接口仍明确拒绝，不删历史数据。档案摘要的真实文件含义、contactId 筛选、旧检查器字段、头像/预设、渠道/聊天等仍需继续核对。总体目标 active。

### 2026-11-29 · 记忆条目正式路径与历史披露检查（Round 53，未提交）

- 记忆管理列表/创建用 `/littly/api/memory/records`，单条编辑、软删、恢复与详情复用 memoryMutationHTTP；检索/域统计/分页条目接 `/littly/api/memory/{search,domains,entries}`。联系人记忆速览同步改 records。旧原生 `/memories` 保留其原契约，不混改已有响应格式。
- 新旧入口共用列表/修改实现，删除 consoleData 中原本被路由遮蔽的重复修改代码；offset 改严格非负整数校验，拒绝溢出/负数，不再从字符串中抽数字。
- 历史版本接口发现原先无 HTTP 层披露检查：现在先确认当前或墓碑记录对 owner 可见，再逐份检查历史文件里的原始 scope，私密历史版本不会因当前版本后来公开而泄露。正式 entries/:id/history 和兼容 history 共用检查。
- 回归验证 owner/Alice 披露与联系人筛选不扩权、编辑/软删/墓碑/恢复在新旧读端一致、私密旧版本不暴露、错误 offset 拒绝、未知 action 不执行删除。前端 typecheck/build、定向 race、冒烟、完整 Littly/native、app race 与 go vet 均通过。
- 限制：本轮未重写历史文件读取规模/版本编号，也未解决旧 consolidate/explain 的完整 UI 契约；memory profile/staging/dream 面板仍有兼容依赖，剩余按钮和私密来源修订策略需继续核验。没有新增浏览器交互/视觉验收，总目标 active。

### 2026-11-29 · 关系/画像/重点位置/心迹正式路径（Round 52，未提交）

- 联系人详情中的关系、结构化画像、重点位置与心迹接口改走 `/littly/api/relations` 及 `/profile`、`/focus`、`/heart-trace`。原 console 入口只包装同一处理器，未复制来源/历史/身份数据。
- 关系建立继续校验两端人物存在、拒绝自关系，新增拒绝非 owner 的 botId；画像与心迹读取明确区分“人物不存在 404”与“存在但无条目”。
- 新回归验证画像纠正值/版本/置信度、否认保留 rejected 历史并退出 ActiveProfileItems、Alice/Bob 读取隔离、无鉴权 401；关系同端 upsert 不重复及外来身份拒绝；重点位置的正式与兼容读一致。
- 前端 typecheck/build 与定向 race 测试通过。记忆速览仍调用原 memories 契约；代码核对当前先 memoryVisible(owner) 再按 sender 归属筛选，本轮未修改可见性函数，未据此新增“联系人平台披露安全”验收声明。
- 完整 Littly/native 回归、app race、go vet 与单入口冒烟均通过。本轮没有新增关系/画像的有数据浏览器交互或视觉验收。画像错误码细化、其余兼容 API 和真实部署/平台验收仍在途，总目标 active。

### 2026-11-29 · 联系人正式接口与组合修改（Round 51，未提交）

- 联系人列表/详情/PATCH 接 `/littly/api/contacts`，旧入口共享 contactsHTTP；保留原人物行和管理者会话边界，没有复制联系人、身份或记忆状态。
- 修复组合修改：姓名/简介/备注/时区/屏蔽在当前行同一次 mutation 中校验和应用，不再调用独立时区写入后用旧快照覆盖其他修改。主人禁止屏蔽、禁止身份提权在任何变更前校验；时区非法时不写入。
- 成功后同步人物卡和熟人投影（投影错误返回给调用方，状态已提交的情形仍可能存在，不宣称跨文件事务）。删除不是该接口已有能力，本轮仍明确不支持。
- 新回归验证组合修改各字段保留、Alice 修改不改变 Bob、新旧详情一致、拒绝联系人晋升 owner、拒绝无效时区、拒绝屏蔽主人不部分改变其姓名/时区、未登录列表 401。前端 typecheck/build 与定向回归通过。
- 完整 Littly/native、app race、go vet、单入口冒烟均通过。本轮没有进行联系人有数据的浏览器视觉验收；页面的关系/画像/记忆速览仍保留旧业务契约，总目标 active。

### 2026-11-29 · 概览统计与真实健康状态（Round 50，未提交）

- 概览接 `/littly/api/stats/activity`，新旧统计入口共用 activitySummary。
- 修复“14 天页面只返 7 天”、硬编码 UTC+8 日期、消息总量仅为窗口内总量、contacts 字段缺失、工具零次显示未知和无条件绿色运行中。
- 统计按服务时钟与人格时区生成 14 个自然日、按发生时间归入趋势；消息总量从归档按序分页（1000/页）累计，排除已删除消息，读取失败向上报错。联系人不含 owner，工具按真实计数排序，并返回独立总次数。内存受页大小限制，但每次累计扫描耗时随历史增长，尚未做数据库聚合/性能验收。
- 回归包含 1000+ 历史跨页、时区午夜、趋势边界、删除消息、导入记录时间与发生时间不同、累计/窗口计数区分、工具排序、取消上下文读取失败不冒充零。
- 前端 typecheck/build 与完整 Littly/native 回归通过。浏览器 Chrome 157 + 隔离实例 18153 真实登录打开概览，未配置模型显示“部分能力未就绪”，四项总量均显示 0，趋势有 14 天，统计请求走正式路径 200，无 page-error。当前模型无法做图像视觉检查，本轮不宣称视觉验收。
- app race 与 go vet 均通过。剩余：归档大数据统计性能、真实 PG/平台/目标机测量、聊天/记忆/渠道等兼容接口迁移，总目标继续 active。

### 2026-11-29 · 主动通知与内部心跳分离（Round 49，未提交）

- 主动设置页改走 `GET/PATCH /littly/api/settings/proactive`；兼容 bots/owner 的 proactive 投影和更新复用同一类型化校验/配置写入，不再两个 UI 开关互相覆盖 Heartbeat.Enabled。
- 新 NotifyEnabled 区分主动通知许可与内部心跳；旧配置 nil 保留原组合开关语义，首次改设置前先固定旧通知值。关闭通知不停止内部心跳/日常活动/Dream，也不抑制正常回复或明确预约。
- 心跳裁决 notify=true 时额外检查通知许可，持久记录被抑制；outbox 发送前再次检查，未发送主动项变 cancelled 且 attempts=0。已经开始发送的调用不能撤回，不宣称取消在途外发。
- 类型校验拒绝非布尔、小数整数值、越界小时、零间隔和未知字段；旧兼容写入同样适用。回归验证独立开关、新旧共享、重启保留、通知关闭时心跳继续但无 outbox、已排队主动被抑制而正常回复不受影响。
- 完整 Littly/native、app race、go vet 通过；前端 typecheck/build 通过。Chrome 157 + 隔离实例 18152 实际关闭允许主动后重新加载，允许主动未选中、心声回响保持选中；网络使用正式设置路径，无旧 bots/owner 请求、无 page-error。随后补正文说明并重新构建；文案未重新视觉检查。
- 剩余：所有工具内直接外发（如模型调用邮件/账号工具）尚未统一遵守此通知开关；它控制心跳结果通知和 proactive outbox，不是全局对外权限。第三方平台、容器工作区和目标机验收仍未完成，总目标 active。

### 2026-11-29 · 预约中断恢复与归档回执（Round 48，未提交）

- 预约认领为 running 时先持久化唯一 messageId，生成后的网页回复使用同一个归档事件 ID；取消上下文在认领前拒绝。
- 启动时、生活循环开始前恢复 running：有符合角色/会话/渠道条件的非空 assistant 归档回执，恢复 fired 和归档时间；没有回执（包括旧版无 messageId），转 unknown，原因 process_interrupted_outcome_unknown。均不重新排队或调用模型，避免重放可能已执行的工具。
- 回归覆盖归档前/归档后中断的同目录重启、不新增模型调用或重复消息、实际生成写入稳定回执、旧 running 状态、错误人类消息不能冒充投递回执、已取消上下文不认领。
- 定向测试、单入口冒烟、完整 Littly/native 回归、app race 与 go vet 均通过；新增旧记录/错回执测试另跑 race 也通过。
- 本轮没有 UI 变化或视觉验收；已运行预约依然不允许用户取消（返回冲突），不是本次启动恢复的实现范围。多进程共享实例部署尚未验证，不把启动恢复当作跨进程租约。剩余兼容接口与真实部署验收继续进行。

### 2026-11-29 · 预约正式 API 与取消验证（Round 47，未提交）

- 预约列表/创建/编辑/取消接 `/littly/api/scheduled-messages`，旧控制台与正式接口共享 scheduleHTTP，业务工具仍调用同一实现；数据位置未复制。
- 创建及到期判断改用服务时钟；PATCH 拒绝负 tolerance，待触发状态必须在未来，防止把过期取消项直接复活。页面补齐 running/missed/unknown 文案。
- 回归证明取消保留历史、到期后模型调用为零；新旧接口同见取消状态，非法容差/外来 bot 身份/未登录访问被拒绝。完整 Littly/native、app race、go vet、前端 typecheck/build 通过。
- Chrome 157 + 隔离实例 18150：原生接口创建一小时后的合成预约，浏览器点击取消及确认，DELETE 正式路径 200、页面显示已取消、原生 GET 核对持久取消状态，无 page-error。没有真实模型请求或平台发送，未宣称在途运行取消成功。
- 剩余：心跳/主动设置仍走 bots/owner 兼容路径；已运行预约当前不能取消、进程中断的 running 记录恢复仍需补，平台/目标机验收未完成，总目标继续 active。

### 2026-11-29 · 角色开场白配置权威（Round 46，未提交）

- 开场白从 console.v1.FirstMessage 收敛到 Person.FirstMessage（可空指针区分旧数据与明确清空），启动时首次迁入旧值，后续不再被旧状态覆盖。
- 普通角色编辑与 PNG 导入调用同一 saveCharacter，姓名/描述/人格/场景/开场白一起 UpdateConfig；删除第二次 console-state 提交，避免普通持久化失败留下部分卡片更新。
- 新回归覆盖旧值迁移、明确清空后重启不复活、完整角色字段重启一致、最终配置重命名失败后的当前配置与 SELF 回滚。原生/兼容与 PNG 正常往返继续通过。
- 完整 Littly/native 回归、app race、go vet 及单入口冒烟均通过。本轮未改 UI，没有新增视觉验收声明。
- 限制：SELF 与配置仍是多个物理文件，本轮证明返回错误时的补偿与开场白单配置提交，不宣称断电中断的跨文件原子事务。预设、头像、其他页面兼容依赖和真实部署验收仍在途，总目标保持 active。

### 2026-11-29 · 角色卡 PNG 完整性检查（Round 45，未提交）

- 导入不再在发现 chara 元数据时提前接受：先遍历完整 PNG，验证每个块的 CRC、IEND 完整结束且无尾随数据、仅一个 chara 块；再验证图片配置与完整解码。
- 载体上限 8 MB、单块上限 4 MB、图片上限 4,194,304 像素，避免元数据可读但压缩图片异常或解码分配失控。已消费字段仅允许字符串，错误 data 包装拒绝。
- 回归覆盖缺 IEND、错误 CRC、重算正确 CRC 但压缩像素流损坏、巨大尺寸、重复元数据、尾随数据、错误字段类型；坏文件通过原生 multipart 导入返回 400，现有人格配置与 SELF 均保持原值。现有正常导入导出往返继续通过。
- 定向测试与完整 Littly/native 回归通过；单入口冒烟通过（本机空载约 34 MB，不是目标机测量）。本轮未改前端、未新增浏览器视觉声明。app race 与 go vet 均通过。
- 跨配置/开场白事务、PNG 更广格式兼容、头像、预设和其余页面迁移仍未完成，总目标保持 active。

### 2026-11-29 · 单实例角色卡与 PNG 正式路径（Round 44，未提交）

- 角色卡列表/读取/编辑接 `/littly/api/characters`，原控制台与正式入口共用 characterHTTP；PNG 导入/导出共用 characterPNGHTTP，正式导出 href 不再依赖 fetch shim。
- 删除编辑与导入之后多余的 WriteSelf 调用，SELF 持久化由 UpdateConfig 唯一负责。
- 单实例页面移除后端一直返回 501 的“新建角色/删除角色”入口，保留已有 owner 的编辑与 PNG 导入导出；页面明确导入会更新同一个实例的她，不删除历史数据。
- 新回归验证角色编辑写入 SELF、PNG 可解码、姓名/人格/开场白往返恢复、兼容读同步、未登录导出 401、无效名字不改变角色。
- Chrome 157 + 隔离实例 18147 实际点击导出链接，捕获到 `/littly/api/characters/owner/export-png` 的 character.png 下载事件；REA 随后按受控场景策略取消下载，因此只证明真实下载被触发，不声称文件已保存到用户下载目录。PNG 内容由接口往返测试验证。页面无新建/删除按钮，无 page-error。
- 前端最终 typecheck/build、完整 Littly/native、app race、go vet 均通过。头像上传仍未实现，预设仍 501，PNG 解析完整性及跨配置/开场白保存事务仍需审查；不宣称这些缺口已完成。

### 2026-11-29 · 模型设置正式 API（Round 43，未提交）

- 模型设置读取/保存改为 `/littly/api/settings/ai`；原控制台 settings/ai 与正式路径共用 modelSettingsHTTP，保留协议选择、嵌入连接配置、密钥脱敏与空/掩码密钥保留行为。引导模型保存也随同切换正式路径。
- 修复验证次序：无效协议和明显误填地址的 API Key 在任何写入前拒绝；此前错误 key 仍可能留下新模型名/地址，或先改 growth.model 再失败。
- 回归验证新旧读值一致、密钥不回显、掩码不覆盖原密钥、无效 key/协议不部分写入普通配置或 growth.model。注意：growth.model 与普通配置仍属不同写入事务；运行时持久化故障下的跨存储一致性不是本轮修复范围，不能宣称完全原子。
- 浏览器 Chrome 157 + 隔离实例 18146：实际完成引导第一步、填入不可达本地测试地址与虚构凭证，模型 PUT 正式路径返回 200 后才前进到人格页；随后正式 GET 确认模型名保存且密钥字段为空、apiKeySet=true，无 page-error。测试未发起外部模型调用，不声称连接可用。
- 前端 typecheck/build、定向回归、完整 Littly/native 回归、app race 和 go vet 均通过。其他业务兼容路径及预设列表 501 仍待处理，总目标不标完成。

### 2026-11-29 · 引导正式接口与失败不前进（Round 42，未提交）

- 引导状态/模型连接测试/完成/重置统一到共享处理器，正式路径 `/littly/api/onboarding` 与 `/test-model`、`/complete`、`/reset`；旧控制台仅转译响应。完成和重置持久化同一 Onboarded 标记，不清除模型或人格配置。
- 删除前端 localStorage 假完成降级：读取失败显示 unavailable；完成失败向上传递，留在当前流程，不把浏览器缓存当作服务端成功。
- 每步等待真实保存成功后才前进；模型保存失败不再标记成功。最后完成后进入今天，设置中的重新引导也等待后端重置成功。
- 真实浏览器首次失败验证暴露旧“创建角色”调用 501；改为更新单实例已有 owner 后重测通过。原来未等待请求掩盖了这个缺口。
- 新回归覆盖未配置模型完成返回 409 且不写完成状态、新旧状态一致、重置生效；连接测试真实调用本地协议夹具，成功不落盘测试凭证，失败不泄露提供方回显。完整 Littly/native、app race、go vet 通过；最终前端 typecheck/build 通过。
- Chrome 157 + 临时实例 18143，受控代理 18144 只将模型保存写入返回 503：预置旧本地 completed=true，登录进入引导，第一步 owner 保存 200；第二步保存报错后仍在模型页、明确显示 round42-model-save-rejected、没有 complete 请求，服务端 completed=false。另一受控代理 18145 令引导状态读取 503，旧本地完成标记仍未被采信，页面停在引导并显示错误，无 page-error。
- 截图 `/tmp/littly-round42-onboarding-save-failure.png` 位于 checkout 外；当前模型不能读取图像，视觉验收仍未完成。没有宣称真实外部模型、全程成功向导或发布拓扑验收通过。
- 剩余依赖：角色卡/模型设置保存及可选渠道状态仍走兼容业务 API；预设列表当前 501。下一步继续收敛这些页面和全局 shim。总体目标保持进行中。

### 2026-11-29 · 原生认证与单实例身份（Round 41，未提交）

- 前端会话探测、登录、退出直接请求 `/littly/api/auth/{session,login,logout}`，不经过全局 fetch 重写。
- 新增受鉴权保护的 `GET /littly/api/instance`，仅返回 single-person 模式、owner 身份和显示名/昵称/时区/创建时间，不返回 SELF、铁律、模型凭证或机器人设置。
- useBots 兼容旧页面参数，但身份从 instance 读取并固定为 owner；不读取旧 localStorage 选择，聊天响应中非 owner 的 id 不会变成当前角色。侧栏换成只读实例身份，不再展示单选项下拉。登录无 next 时默认今天。
- 新回归校验单实例身份投影与私密配置排除、未登录 401；完整 Littly/native、app race、go vet 与前端 typecheck/build 通过。
- Chrome 157，隔离实例 `http://127.0.0.1:18142/littly/`：预置旧 `littly.currentBotId=legacy-other-bot`，实际登录→今天→退出→再次登录→今天；网络捕获确认 session/login/logout/instance 均直接原生路径，未请求旧 console/bots；最终可访问性树没有角色 combobox，旧 ID 未出现，无 page-error。
- 截图 `/tmp/littly-round41-native-shell.png` 位于 checkout 外；当前模型无法读取图像，视觉检查仍未完成。
- 尚有兼容依赖：引导状态/测试/完成、配置页的 bots/get/patch、聊天及其他业务 API；register 旧入口本轮未迁移。全局 shim 尚未删除，整体验收继续。

### 2026-11-29 · 世界书正式 API 与共享处理器（Round 40，未提交）

- 世界书页面的列表/新增/编辑/删除/命中测试改为 `/littly/api/world-entries`。原 console_content 的世界书逻辑抽到 worldbookHTTP；正式与兼容入口仅响应信封不同，不复制业务处理。
- 保持既有持久数据位置及同一个 matchWorldEntries：没有迁移/复制历史条目，也没有第二个提示词匹配器。
- 新回归验证新建条目进入真实回合提示词、命中预览、停用不注入、兼容入口启用即时生效、非法修改不覆盖、删除后不注入、未授权列表 401。
- 完整 Littly/native、app race、go vet 通过；前端 typecheck/build 通过。
- Chrome 157 + 隔离最终实例 `http://127.0.0.1:18141/littly/#/her/worldbook`：原生接口建立测试条目，浏览器编辑正文并保存，打开命中测试输入 coffee；可访问性结果显示“关键词命中 1 条 / 本次实际注入 1 条”，原生接口再次读取确认保存内容，无 page-error。
- 截图 `/tmp/littly-round40-worldbook-preview.png` 在 checkout 外；当前模型无法读取图像，视觉验收仍未完成。其他页面、外层角色选择器/认证仍有兼容依赖；整体目标保持进行中。

### 2026-11-29 · 铁律原生接口与提示词一致性（Round 39，未提交）

- 铁律页直接请求 `GET/PUT /littly/api/persona-rules`，旧控制台入口只调用同一服务方法。正文与 RulesEnabled 一起原子保存于配置文件。
- 旧 rules.enabled 在首次打开旧数据时迁移，保留停用状态；配置已存在开关后不再被旧状态覆盖。Memoh 原生人格读取也遵守开关并支持 LITTLY_CONFIG，修复“页面停用但原生仍注入”的分歧。
- 回归覆盖原生/兼容接口双向一致、两条提示词路径启停、旧关闭状态迁移、保存失败不改变生效内容、原生自定义配置路径。
- 全量回归首先发现配置经 JSON 深拷贝丢失空 Channels.Connections map（omitempty）的初始化约束；已在 Config/UpdateConfig 恢复该约束并新增测试。修正后完整 Littly/native、app/agentctx race、go vet 通过；前端 typecheck/build 通过。
- Chrome 157 + 隔离最终构建 `http://127.0.0.1:18140/littly/#/her/rules`：实际改正文、停用并保存；原生接口核对保存值；新浏览器登录后文本与停用状态保留、保存/撤销按钮均为未修改状态，无 page-error。首次重新导航遇到根路由异步重定向，改为登录 next=/her/rules 并等待 textarea 可见后完成复验。
- 截图 `/tmp/littly-round39-rules.png` 在 checkout 外；当前模型不支持图像输入，视觉检查仍未完成，整体任务不标完成。
- 尚未做真实 PostgreSQL/平台验收、目标服务器测量；其他兼容页面仍需迁移。旧规则键保留供历史数据兼容，未做旧二进制回滚写入验证。

### 2026-11-29 · RSS 持久化配置（Round 38，未提交）

- RSS 新增类型化配置 max_items（1..20），通过 `PUT /littly/api/extensions/rss/config` 保存。严格 JSON 解码拒绝未知字段、尾随文档和越界/小数值，配置不能修改权限或启停。
- 保存时默认保持关闭；重启和启停保留配置；读取源时将工具参数限制在配置上限以内。
- 扩展页新增 RSS 设置行及保存动作，直接走原生 API；保存后从服务端重读。
- 回归：配置持久化且不自动启用、调用参数不能突破上限、非法/未授权修改被拒绝；完整 Littly/native、app race、go vet 通过，前端 typecheck/build 通过。
- 真实浏览器：Chrome 157，隔离实例 `http://127.0.0.1:18138/littly/#/system/plugins`；登录、设置为 3、保存、重新加载并打开扩展页，可访问性树仍显示 spinbutton 值 3，RSS 和阅读清单均保持停用，无 page-error。后台抓取与配置上限的连接由本地 feed 集成测试验证；未用真实模型或公网源跑整条链路。
- 截图 `/tmp/littly-round38-rss-config.png` 在 checkout 外。当前模型不能读取图像，视觉检查仍未完成；未宣称整体 UI/发行验收完成。
- 剩余：兼容页面迁移、生命周期/卸载语义整理、临时 PG 与真实平台、目标机资源测量。

### 2026-11-29 · 阅读清单原子保存与硬限制（Round 37，未提交）

- 阅读清单保存与扩展启停共用准入锁；同一实例并发去重/读改写串行，停用成功后不能再开始写入。
- 先构造完整 JSONL、检查写入后的字节数，再在工作区根内写独占临时文件、同步并原子重命名；错误不覆盖原文件。不再只检查追加前的大小。
- 读取在分配前限制为 1 MB（或更小的 workbench.max_file_bytes），拒绝损坏记录及超量清单，避免下次保存静默丢失数据。长 URL 明确拒绝，不截短成另一个链接。
- 使用 os.Root 限制读写/重命名在当前工作区，拒绝指向工作区外的符号链接。
- 回归：16 并发同链接只保存一次；超出结果大小限制保留原文件；损坏/超大文件拒绝且内容保留；外部符号链接未改变；无效/超长/含凭证 URL 拒绝；更小的工作区文件限制也生效。
- 完整 Littly/native 回归与 app race 通过；最后补充 workbench 文件限制后，再跑阅读清单定向测试与竞态检查、go vet。未进行本轮真实浏览器/视觉验收，扩展配置与整体部署验收仍在途。

### 2026-11-29 · 审批结果与刷新恢复（Round 36，未提交）

- today 增加 `approval_history`：最近 10 条执行中或已处理的审批，待批项继续单独显示；返回命令、输出及真实状态。
- 前端使用 SettingsSection/SettingsRow 显示审批记录和可展开的命令/结果，区分 executing、approved、denied、failed、unknown。请求失败也刷新服务端记录，避免把已执行的命令再次当作待批。
- 新增 `TestTodayKeepsResolvedApprovalResults`：验证状态覆盖、输出保留、数量上限与待批项分离。
- 前端 typecheck/build、完整 Littly/native 测试、app race、go vet 通过。
- Chrome 157 + 当前 dist + 隔离临时实例 `http://127.0.0.1:18136/littly/#/today`：实际点击允许执行，再展开“查看命令与结果”；可访问性树确认出现“执行成功”和测试输出 `round36-approved`。新浏览器重新登录后仍能展开同一持久化结果，无 page-error。测试命令仅 printf，危险模式位于 shell 注释中以触发现有审批刹车，没有执行删除。
- 截图 `/tmp/littly-round36-approval-result.png` 保存于 checkout 外；当前模型不能读取图像，视觉检查仍未完成，不据此宣称完整 UI 验收通过。
- 剩余：其他页面迁移/全局 shim 退役、扩展配置与阅读清单并发/文件限制、真实 PG/平台与目标机测量。总体目标继续进行。

### 2026-11-29 · RSS 公网边界与停用取消（Round 35，未提交）

- RSS 生产路径使用独立 HTTP transport，不继承代理；连接时解析 DNS，拒绝非公网、回环、内网、链路本地、共享地址与保留范围。解析结果全部通过后，直接连接已验证的 IP，避免验证后再次解析造成 DNS 重绑定。
- 初始 URL 与重定向目标只允许无凭证的 HTTP(S) URL；最多 5 次重定向，保持既有 10 秒、512 KB、20 条限制。XML 根元素限制为 rss/feed。
- RSS 请求准入与启停使用同一锁；停用成功后取消已注册的在途请求，后续请求被拒绝；请求退出时释放登记。不删除已保存的阅读清单。
- 新增回归覆盖：本机目的地拒绝且本地服务没有收到请求、混合公网/内网 DNS 拒绝且不拨号、拨号固定 IP、重定向拒绝、停用立即取消及登记释放。
- 实际验证：完整 Littly/native 测试、app race、go vet 通过。RSS/Atom 解析继续用显式注入客户端的本地夹具测试；生产入口始终使用公网 transport。
- 本轮未做真实公网 RSS 抓取、目标服务器测量或完整 UI 验收；审批前端结果展示仍待完成。普通 web_fetch 的网络策略不包含在本次 RSS 修复范围内。

### 2026-11-29 · 恢复验证与审批认领（Round 34，未提交）

- 恢复了被中断的碎碎念迁移验证：`TestWhisperNativeContract` 通过，原生与兼容入口共用分页实现；前端 typecheck/build 通过。
- 修复审批重复执行：批准/拒绝通过同一次持久化 mutation 消费 pending 状态；批准先记 executing 再运行命令。保存结果错误向上传递，不再静默忽略。
- 重启时 executing 审批转为 unknown，保留执行结果不确定的事实，不能再次批准或自动重跑。
- 新增 `TestConcurrentApprovalExecutesExactlyOnce`（8 并发请求只落一次真实文件写入）、`TestApprovalRestartPreservesUnknownOutcome`。
- 完整 Littly/native 回归、app race、go vet 均通过。随后补回拒绝操作的审批事件，相关测试再次验证。
- 真实 UI：临时文件实例 `http://127.0.0.1:18134/littly/` + 当前 dist + Chrome 157；实际登录、打开日记和碎碎念、输入搜索词并点击搜索。网络证据显示 `/littly/api/diaries` 和 `/littly/api/whispers?limit=30` 返回 200，页面呈现真实空状态，无 page-error。
- 截图保存在 `/tmp/littly-round34-whispers.png`（checkout 外）；当前模型不支持图像输入，`read_image` 明确拒绝读取，因此视觉检查仍未完成。未据此宣称完整 UI 验收通过。
- 仍需跟进：审批执行结果在前端的展示、完整有数据的页面交互、其他页面兼容层退役、RSS 网络边界/停用取消语义。总体目标保持进行中。

### 2026-11-28 · M0+首屏纵切 · 工作树（未提交）

- 做了什么：
  - 移除原生 agent 提示词中的无受众记忆注入（该路径没有 viewer/audience，只能靠忽略披露规则构造），人格注入保留；原生提示测试改为断言「有人格、无记忆」。
  - 「今天」页成为默认首屏：新增 `TodayPage.vue`，导航收成今天/关于她/连接/设置四组；`/api/today` 与 `/api/console/today` 共用 `todayPayload()`。
  - 活动记账修正：写文件失败记 `failed` 并释放运行占用，不再记完成；产物登记失败不再返回假 `artifact_id`。
  - Dream 同批多个候选各自使用独立幂等键，避免第二条候选被当成重放而丢失。
  - 生活推进与 Dream 拆成独立开关（`dream_paused` / `LITTLY_AUTO_DREAM`），关闭「白天自己做事」不再顺带停掉记忆整理。
  - Dream 改为按归档序列分页扫描：`ArchiveQuery.AfterSeq` + 每轮有界页读，游标只推进到本次真正消费完的来源之前；来源修订会回拨游标重扫。归档超过 20,000 条后新消息不再被永久挡住。
  - 延迟回复与原回合结算：outbox 记录 `RefType=turn`/`RefID`，投递后 `CompleteTurn` 一并写入回答与投递状态；渠道失败保留回答并记 failed；超过 10 分钟仍为 `sending` 的认领记为 `unknown`，不盲目重发。
  - 控制台 SSE 改用归档序列作为持久游标（`Last-Event-ID` / `?after=`），去掉「每秒只看 200 条 + 内存去重」的漏补窗口。
  - 记忆创建与请求回执同一次状态提交：新增 `addMemoryHooked`，请求键在 mutation 内校验，并发重放只产生一条记忆。
  - 修订/强化/退役的回执同样写入各自 mutation；版本冲突改为返回 `skipped + revision_conflict` 回执，而不是把冲突变成传输错误。
  - 「日记」页改走原生接口：新增 `/littly/api/diaries` 的列表/单条/写/删，序列化收敛到 `diary.go` 一处，控制台契约改为调用同一实现；页面不再依赖全局 shim。没有模型时写作明确 503，今天已写过则报告 `alreadyWritten` 而不硬造内容。
  - 她的活动与产物时间改用服务注入时钟（`s.Now()`）：回放/测试看到的是调度用的同一时刻，文件名与记录不再混用宿主墙钟。
  - 主动消息的安全重试：只有「渠道已配置但当前未连接」这一临时原因才重试，2/4 分钟退避、最多 3 次；收件人/凭证缺失不重试，延迟回复不重试，发送后报错（可能已到达）仍记 `unknown` 不重放。
  - 「今天」页展示可打开的产物：载荷只返回可见活动/目标实际引用的产物，页面用 `/littly/api/files/raw` 打开原文件；不再只显示「N 个产物」。
  - 审批闭环：`今天`页新增「需要你决定」区块，显示危险命令与原因，可允许/拒绝；允许会在她的工作台执行并回显输出。审批执行前重新检查 `allow_shell`，关掉 shell 后批准也不会执行。
  - 最小扩展机制（宿主内置）：`Extensions` 状态 + 声明式能力清单，`GET/POST /littly/api/extensions` 启停，内置只读 RSS/Atom 工具（默认关闭、512 KB/20 条上限、失败记录）与「阅读清单」扩展（写自己的 JSONL 清单、重复链接不重复记、停用后清单保留）。插件页改为「扩展」，读正式接口。
  - 「今天」页改为直接请求 `GET /littly/api/today`，不再依赖全局 shim 的 `/api/*` 重写；`/console/today` 仅作兼容保留。
  - 构建来源：`scripts/build-littly.sh` 用 ldflags 写入版本/提交，`/littly/api/ready` 报告 `core.build` 与 `state_schema`；首次用某构建打开数据时写入 `littly.built_by`。
  - 新增可复现冒烟脚本 `scripts/smoke-littly.sh`：临时数据目录、逐项断言单入口，并打印 RSS/空闲 CPU（本机 33MB / 0.0%，不是 2c4G 目标测量）。
  - `console/plugins` 不再返回固定空列表，改为 501 `plugins.unavailable`：能力不存在时明确拒绝，而不是看起来「没装东西」。
  - 控制台由处理器统一提供：`LITTLY_UI_DIST` 存在时同一进程服务页面、资源与深链接回落，`cmd/littly` 不再重复挂静态；新增无需登录的 `GET /littly/api/ready`（核心就绪 + 可选能力降级清单）。
  - 自主活动接续同一目标：计划可引用已有目标 id 或新建 `goal_title`，写回 `next_step` 与产物证据；只有计划明确 `goal_done` 才关闭目标；目标跨重启保留并继续。「今天」接口与页面新增「她在推进的事」。
  - 新增 48 小时零来信模拟（可控时钟、空 Dream 提取、临时数据目录）：无任何入站消息时她仍产生活动与真实文件产物；不伪造人类消息、不产生未请求的外发；重启后记录仍在，下一天继续产生新活动。
  - 投递失败分类：缺渠道/收件人/凭证属于「确定没发出」，记 `failed`；真正发起发送后报错属于「结果未知」，记 `unknown`，回合投递状态同步，不盲目重试。
  - 「新建版本并取代旧版本」改为双文件 + 单次状态提交（`persistMemoryPair`）：提交失败时两个文件都回滚，不会留下指向空处的新版本或没有替代者的旧版本。
  - 移除 `/console/memory/migrate` 的假成功：明确返回 501 `memory.migration_unavailable`，不再声称旧数据已迁移。
  - 新增能力清单 `25-CAPABILITY-MATRIX.md`（区分可用/需配置/未接通/淘汰）。
- 测试/命令与结果：
  - `go test ./internal/littly/... ./internal/agent/runtime/native`：全部通过。
  - 新增回归：`TestSoloActivityWriteFailureIsNotDone`、`TestDreamAndActivityAreSeparatelyControlled`、`TestDreamStoresEveryCandidateInOneBatch`、`TestAPIEndToEnd` 中两个 today 入口断言。
  - 本轮追加：`TestMemoryReceiptIsCommittedWithTheMemory`、`TestConcurrentSameRequestCreatesOneMemory`（8 并发同键只写一条）、`TestConcurrentSameRevisionAppliesOnce`（6 并发同键只升一版）、`TestConcurrentVersionReplacementKeepsOnePair`、`TestDeliveryFailureClassification`、`TestFortyEightHoursWithoutInbound`、`TestSoloActivityContinuesTheSameGoal`、`TestGoalSurvivesRestartAndContinues`、`TestHandlerServesTheConsoleFromDist`、`TestRSSExtensionIsOffUntilEnabled`、`TestRSSReadParsesBoundedFeed`、`TestRSSReadParsesAtom`、`TestRSSReadRejectsOversizeAndGarbage`、`TestExtensionAPITogglesKnownOnly`、`TestSoloActivityUsesInjectedClock`、`TestDiaryNativeContract`、`TestProactiveOutboxRetriesUnavailableThenFails`、`TestDelayedReplyIsNotRetried`、`TestApprovalIsVisibleInTodayAndApprovable`、`TestTodayPayloadCarriesReferencedArtifacts`、`TestApprovalDenyDoesNotExecute`、`TestApprovalRespectsShellSwitch`、`TestReadingListExtension`、`TestReadingListSurvivesDisable`、`TestReadyReportsDegradedCapabilities`、`TestVersionReplacementRollsBackBothFiles`、`TestDreamScansEveryPageAndAdvancesCursor`、`TestDreamReadsOnlyAfterCursor`、`TestDreamCursorPinsBeforeDeferredWork`、`TestDelayedReplyCompletesItsTurn`、`TestFailedChannelDeliveryKeepsAnswerAndMarksFailure`、`TestStuckSendingBecomesUnknown`、`TestConsoleEventsAfterPagesByArchiveSequence`。
  - `go test -race ./internal/littly/app`：通过。
  - 单入口烟雾（带真实前端产物、127.0.0.1:18101）：`/littly/api/ready` 200 且报告 model/wechat 降级；`/littly/`、`/littly/today`、资源文件均 200；未登录 API 401；登录后 `/api/today` 200 且含 goals。
  - 独立入口烟雾验收：`cmd/littly` 绑定 127.0.0.1:18099，临时数据目录；登录 200，`/littly/api/today` 200，`/littly/api/console/today` 200（`{data:{activities,...}}`）。未配置 LLM 时按预期降级并告警。
  - `littly-ui`: `pnpm build` 与 `pnpm typecheck` 通过。
- 阻塞/风险：
  - 未跑真实 PG、发行镜像、真实 IM/社交账号；48 小时零来信验收未做。
  - 延迟回复仍未与原回合关联；SSE 仍无持久游标；旧控制台 shim 尚未退役。
- 回退点：`9b2897a` 加本工作树既有改动；本次改动集中在上述文件。
