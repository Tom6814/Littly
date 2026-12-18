# Littly 文档索引

当前仓库只维护 Littly v3 文档。根目录 [`../README.md`](../README.md) 是唯一入门入口；行为冲突以 [`../SPEC.md`](../SPEC.md) 为准。

## Active

| 文档 | 作用 |
|---|---|
| [`../README.md`](../README.md) | 当前唯一推荐的入门、启动与验证说明 |
| [`../SPEC.md`](../SPEC.md) | v3 规范源 |
| [`v3/README.md`](v3/README.md) | v3 当前实现状态、默认决策和 ADR 索引 |
| [`v3/PHASE-0-TESTS.md`](v3/PHASE-0-TESTS.md) | v3 行为验收矩阵 |
| [`v3/spec-map.md`](v3/spec-map.md) | SPEC 章节到当前实现入口的映射 |
| [`v3/TECHNICAL.md`](v3/TECHNICAL.md) | 部署、配置、接口和工程质量说明 |
| [`v3/CHANNELS.md`](v3/CHANNELS.md) | 外部社交渠道与 connector 使用说明 |
| [`v3/adr/`](v3/adr/) | 已沉淀的架构决策记录 |

## 治理原则

- 文档必须描述当前树中的实现；历史实现以 Git 历史为准，不在当前工作区保留旧平台说明。
- 行为变化优先更新 `SPEC.md` 与验收矩阵，再更新普通说明文档。
- 不创建无必要的多层文档体系；维护者应能从根 README 一层进入当前有效资料。
