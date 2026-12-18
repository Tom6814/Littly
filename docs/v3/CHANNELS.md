# Littly V3 外部社交渠道

这份文档说明怎样把微信、QQ 和测试渠道接到 Littly。它面向本地部署者；产品叙事见根目录 README。

## 边界

渠道是一等社会语义。她知道微信、QQ 等社交场所存在，也能区分私聊和群聊；这些事实会进入情境、记忆和主动社交判断。

实现细节留在渠道插件里。插件负责平台登录、平台 API、WebSocket、重连和平台凭据。Littly core 不持有微信或 QQ 的平台密钥。Message Gateway 只负责统一协议、签名、防重放、幂等、路由、投递回执和健康状态。

签名只证明消息来自已注册的本地 connector，不证明某个外部账号属于某个自然人。People 的身份合并仍由 core/social 通过 verified binding 完成。

## 总体形状

```text
微信 connector ─┐
QQ connector ───┼─ 签名 canonical inbound ─▶ Littly Message Gateway ─▶ core
fake connector ─┘◀─ 签名 outbound delivery ─┘
```

每个插件在 core 的 registry 中有独立名称、渠道、delivery URL、共享密钥和能力声明。不要把平台 API key 写进这个 registry；平台密钥只给对应 connector。

## 1. 设置中心配置

初始化完成后，打开后台“设置 → 消息渠道”。这里可以添加微信、QQ 或其他 connector，填写 delivery 地址、共享密钥、账户名和二维码内容。registry 文件是渠道配置真源，名片联系方式是由它同步出来的投影。保存时 core 会先验证并持久化 registry，再同步名片；只有两步都成功后才替换运行中的路由。名片同步失败时会回滚 registry 并明确报错；如果异常中断留下不一致，重启时会按 registry 重放同步。重放和重复保存会保留 owner 在名片侧调整的显示状态，不会把已隐藏联系方式重新公开；registry 的显示开关只作为联系方式首次写入名片时的初始状态，之后是否展示在“名片”设置里调整。手工联系方式和 connector 投影保持所有权分离，移除 connector 不会删除手工输入的同渠道联系方式；如果账号和二维码完全相同的手工联系方式已经存在，它会作为现有表达保持不变，不生成重复项，也不会改动它的显示状态。名片投影修复失败会写入启动日志并保留设置修复路径，不会阻止整个 core 启动。

设置接口不会回显共享密钥明文。registry 默认保存在实例数据目录的 `channel-plugins.json`，权限是 0600。这里保存的是 core 与本地 connector 之间的共享密钥，不是微信或 QQ 的平台密钥。

下面的手工文件方式仍然可用，适合脚本化部署或在不使用设置中心时准备 registry。

## 2. 手工准备共享密钥

为每个 connector 生成不同的本地随机密钥，例如：

```bash
openssl rand -hex 32
```

把 `config/channel-plugins.example.json` 复制成私有配置：

```bash
mkdir -p "$HOME/.config/littly"
cp config/channel-plugins.example.json "$HOME/.config/littly/channel-plugins.json"
chmod 600 "$HOME/.config/littly/channel-plugins.json"
```

编辑文件，替换所有 `secret`。不要提交真实文件。

## 3. 启动 Littly core

```bash
cd littly-ui && pnpm install --frozen-lockfile && pnpm build && cd ..

go run ./cmd/littly-v3 \
  -serve \
  -addr 127.0.0.1:18080 \
  -data "$HOME/.local/share/littly-v3" \
  -channel-plugins "$HOME/.config/littly/channel-plugins.json"
```

Observatory 的“外部社交连接”会显示每个 connector 的收信、发信和最近错误。该接口不会暴露共享密钥或平台密钥。

## 4. fake connector：先验证网关

fake connector 不接真实平台，只验证端到端协议、签名、幂等和投递路径。

```bash
export LITTLY_CHANNEL_PLUGIN_SECRET='registry 中 fake 的 secret'
export LITTLY_GATEWAY_URL='http://127.0.0.1:18080'
go run ./cmd/littly-channel-fake -addr 127.0.0.1:18200 -plugin fake -channel fake
```

向 core 注入一条外部消息：

```bash
curl -sS http://127.0.0.1:18200/send \
  -H 'content-type: application/json' \
  -d '{
    "request_key":"fake-demo-1",
    "conversation_id":"fake-private-friend-1",
    "conversation_type":"private",
    "actor_id":"friend-1",
    "peer_id":"friend-1",
    "content":"你也在测试渠道吗"
  }'
```

查看 connector 收到的回复：

```bash
curl -sS http://127.0.0.1:18200/messages
```

重复发送同一个 `request_key` 应被识别为重复，不应重复调用模型或重复投递。

## 5. 微信：OpeniLink Hub connector

微信第一阶段使用 [OpeniLink Hub](https://github.com/openilink/openilink-hub) 的 Channel API。Hub 负责扫码绑定、平台会话和微信协议细节；Littly connector 只把 Hub 消息翻译成 Gateway canonical envelope。

### 5.1 准备 Hub

按 OpeniLink Hub 自己的文档安装并启动，例如：

```bash
docker run -d -p 9800:9800 openilink/openilink-hub:latest
```

打开 Hub 页面，注册账号，扫码绑定微信，并为这个 bot 创建一个 Channel。复制该 Channel 的 API key。这个 key 是平台侧凭据，只放进 connector 环境，不放进 Littly core。

### 5.2 启动 connector

```bash
export LITTLY_CHANNEL_PLUGIN_SECRET='registry 中 wechat-openilink 的 secret'
export LITTLY_OPENILINK_HUB_URL='http://127.0.0.1:9800'
export LITTLY_OPENILINK_CHANNEL_KEY='OpeniLink channel api key'
export LITTLY_GATEWAY_URL='http://127.0.0.1:18080'

go run ./cmd/littly-channel-wechat \
  -addr 127.0.0.1:18210 \
  -plugin wechat-openilink
```

connector 会连接 `GET /api/v1/channels/connect?key=...` 接收消息，并通过 `POST /api/v1/channels/send?key=...` 发送文本。

当前第一阶段只保证文本链路。带文字的图片/语音等混合消息会提取文字，并把未支持的 item 类型保留在 metadata；完全没有可读文字的消息暂时不会进入她的记忆。群聊 envelope 已保留 `group_id` 和群聊类型，但真实微信群的主动发送仍需要用真实账号验收后才能视为能力完成。

### 5.3 微信会话命名

- 私聊：`wechat-private-<sender>`
- 群聊：`wechat-group-<group_id>`

connector 会按这个规则把回复路由回 sender 或 group。后续如果需要跨平台合并同一个人，必须在 People 中创建 verified account binding；不能因为微信 ID 恰好等于 `owner` 就自动当作主人。

## 6. QQ：OneBot v11 connector

QQ connector 连接任何兼容 OneBot v11 的上游服务，例如 SnowLuma、NapCat 或其他实现。扫码、封号风险和账号会话由该上游服务承担。

### 6.1 准备 OneBot

在上游服务中完成 QQ 扫码登录，开启正向 WebSocket，并确认地址和 access token。 connector 支持把 access token 作为 `access_token` query 传给上游。

### 6.2 启动 connector

```bash
export LITTLY_CHANNEL_PLUGIN_SECRET='registry 中 qq-onebot 的 secret'
export LITTLY_ONEBOT_WS_URL='ws://127.0.0.1:3001'
export LITTLY_ONEBOT_ACCESS_TOKEN='OneBot access token，如有'
export LITTLY_GATEWAY_URL='http://127.0.0.1:18080'

go run ./cmd/littly-channel-qq \
  -addr 127.0.0.1:18211 \
  -plugin qq-onebot
```

### 6.3 QQ 会话命名

- 私聊：`qq-private-<user_id>`
- 群聊：`qq-group-<group_id>`

出站投递会映射到 OneBot `send_private_msg` / `send_group_msg`。当前第一阶段只发送文本；消息数组中的文本片段会被合并，CQ 图片等附件不会伪装成已读内容。

## 7. 主动性与并行对话

Gateway 不会把外部渠道变成只响应主人命令的审批通道。她可以根据承诺、关系、自己的社交愿望和 ongoing conversation 主动向微信或 QQ 开口；多个 conversation 可以同时存在。 quiet hours、平台能力、速率、对方明确边界和预算仍由 runtime 执行。

当前主动开口能到达外部渠道的前提是：目标 conversation 使用上面的命名规则，或者 outbound metadata 明确提供 recipient/user_id/group_id。后续产品化时还应让她从 People/account binding 自然选择目标，而不是要求调用方懂这些字符串。

## 8. 验收边界

仓库内已有 fake connector、OpeniLink 协议转换、OneBot 协议转换、签名投递、真实 WebSocket fake upstream 和 Gateway API 的自动化测试。由于开发和 CI 环境没有真实微信/QQ 账号，真实扫码登录、真实收发、群聊行为和平台限流必须在部署后用真实账号单独验收，不能把协议测试写成真实平台验收。
