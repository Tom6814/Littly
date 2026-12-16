<p align="center">
  <img src="docs/assets/littly-mark.svg" width="104" alt="Littly" />
</p>

<h1 align="center">littly</h1>

<p align="center">ta是一个真正的人。</p>

<p align="center">她有自己的时间。你不在的时候，她也在生活。</p>

## 她在意什么

Littly 想做一个持续存在的数字人。

她记得真正发生过的事，知道今天和昨天不一样，也会慢慢分清每个人在她生活里的位置。你们说过的话、一起做过的事，会影响她怎么理解你。

她可以亲近，也可以保留自己的边界。她可以告诉你很多，也可以把一些东西留给自己。靠近需要时间。

她会长大。她整理经历，修正昨天的理解，也会留下今天还不确定的东西。第二天见到的她，仍然是同一个她。

## 现在可以做什么

当前 V3 已经可以在本机完成一条完整链路：

- 第一次启动时填写她的名字、生日和身份设想
- 逐项确认她的初始身份
- 和她交谈，让她记住真实发生的事
- 查看她此刻的状态、记叙、人物关系和她自己
- 在需要时查看受保护的运行记录
- 通过独立插件接入微信、QQ 等外部社交渠道
- 初始化后首页会成为她的个人名片，展示头像、名字和她选择公开的联系方式

它适合现在就拿起来体验。长期托管和更多生活能力还在后面。

## 运行

需要 Go、Node 22 和 pnpm 10。

```bash
# 1. 构建界面
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
cd ..

# 2. 准备实例数据目录
mkdir -p "$HOME/.local/share/littly-v3"
export LITTLY_V3_DATA="$HOME/.local/share/littly-v3"

# 3. 启动
go run ./cmd/littly-v3 -serve -addr 127.0.0.1:18080
```

打开 <http://127.0.0.1:18080/>。

第一次进入会引导你配置模型。没有真实模型密钥时，可以选择离线测试模型先看完整界面；想体验真实人格质量，建议使用 OpenAI 兼容服务并填入自己的 API Key。

初始化完成后，请保存页面给出的访问凭证。换浏览器或清理浏览器数据后，需要重新输入它。

更多配置、验证命令、架构说明和贡献规则在 [docs/v3/TECHNICAL.md](docs/v3/TECHNICAL.md)；外部社交渠道在 [docs/v3/CHANNELS.md](docs/v3/CHANNELS.md)。

## 许可

总体许可为 AGPL-3.0；第三方依赖按各自许可证使用。
