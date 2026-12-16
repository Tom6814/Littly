# ADR 0007: 渠道语义、Message Gateway 与插件边界

## 状态

Accepted（随 V3 channel gateway 第一阶段实施）

## 背景

旧版实现把微信、QQ、飞书、Telegram 等渠道直接嵌在宿主应用里，渠道代码、身份、记忆和回复路径耦合过深。旧平台移除后，这些旧适配器被移除，但“她是一个社会性动物”的产品方向没有改变：她应该知道微信、QQ 等社交场所存在，可以在其中主动找人，也可以同时维持多段对话。

因此不能走两个极端：

1. 把每个平台的 SDK/API 细节重新塞进 core；
2. 用统一协议把渠道抽象成无差别管道，让她失去对真实社交世界的理解。

## 决策

### 1. 渠道是一等社会语义

`wechat`、`qq`、`feishu` 等 channel 名称、私聊/群聊、presence/reachable、平台能力和外部账号绑定都是她生活世界的一部分。Prompt、记忆、People、主动社交和 history 可以诚实出现这些语义，例如“我在微信上看到……”或“我去 QQ 找他说……”。

### 2. Connector 是插件，不是 core adapter

每个平台 connector 是独立插件包/插件进程，负责扫码登录、平台 API、SDK、WebSocket、重连、媒体格式和平台凭据。core 不 import connector 实现，不持有平台密钥，也不理解平台专有 API。

微信第一阶段可以参考 OpeniLink Hub 的 Channel API/WebSocket 模式；QQ 可以接 OneBot v11 兼容服务。两者都只是可替换 connector 后端，不是领域核心依赖。

### 3. Message Gateway 是统一协议与信任边界

Gateway 位于 connector 与 core 之间，负责：

- plugin/channel 注册、能力声明和健康状态；
- inbound 签名、时间戳、防重放、幂等 request key；
- 标准化 conversation、actor、participants、occurred_at、external id 与 payload；
- outbound intent 路由、delivery receipt、retry/backoff、last error；
- 防止 connector 直接写 memory、persona 或 SELF。

Gateway 不抹去渠道语义；它只是让后续接入有统一协议。

### 4. 主动性属于她的生活，不属于渠道审批

她可以根据承诺、关系、自己的社交愿望或 ongoing conversation 主动向某个 channel/person/conversation 开口。Quiet hours、速率、对方边界、预算和平台能力是硬约束；默认不需要主人审批。多个 channel、多个 conversation 可以并行存在。

### 5. 身份合并只能在 social/core 中发生

connector 只能提供稳定外部身份证据。签名只证明消息来自已注册 connector，不证明外部账号属于某个自然人。verified account binding、stranger bootstrap、群聊参与者区分、Person 合并仍由 social/core 处理。

## 结果

- 第一批实现顺序：Gateway 协议与 per-channel connector registry → fake connector 端到端 → WeChat OpeniLink connector → QQ OneBot connector。
- X、邮箱等可以后续作为公开发布/通知插件接入，不作为第一阶聊天渠道。
- 对模型来说，渠道能力是“她能用哪些社交场所”的事实；对 runtime 来说，connector 仍是不可信输入来源和受控副作用边缘。
