# ADR 0005: v2 渠道账号到 People bindings 的迁移映射

状态：accepted

## 决策

v2 迁移只自动绑定证据明确、身份已验证、channel + external id 唯一的账号。存在歧义、重复、未验证或无法确定同一自然人的绑定进入 review，不得猜。owner 身份尤其不得仅凭显示名或 actor 文本推断。

## 理由

People 是隐私与受众边界的根。错误合并两个人比暂不绑定更严重，因为它会造成跨人记忆泄漏。

## 后果

- dry-run 报告必须区分 auto-bind/review/drop。
- 迁移后的 recall 泄漏测试必须覆盖多渠道同一人与同名不同人。
- 运行时不得把未验证 external id 静默当作稳定 person id。
