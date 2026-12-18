# ADR 0004: ACP 首个后端与 sandbox 边界

状态：accepted（风险 tier 的“审批”语义已由 ADR 0006 部分取代；本文保留的是首个 executor 与 sandbox 边界决策）

## 决策

v3 首个 ACP 后端是受限本地 WorkspaceExecutor：只允许白名单命令、受限文件读写、明确 workspace 根目录，并禁止路径逃逸。它不是生产级通用 shell sandbox。网络、发布、凭据、删除等风险 tier 必须进入审计、预算、速率和环境边界；是否允许取决于部署能力与隔离强度，而不是默认等待主人审批。高风险能力在有更强 sandbox 前不得假装已经安全。

## 理由

长程行动需要先从“可审计的一步一收据”开始，而不是先给一个外壳。最小 executor 能验证 contract、预算、审批和 artifact 边界，同时避免把未完成的 sandbox 误称为安全产品能力。

## 后果

- `run_command` 不经过 shell，不接受任意命令。
- artifact/evidence/rollback 是完成条件的一部分。
- 未来接入 coding agent 或容器 executor 时，不得绕过 RiskTier 和审批。
