# 文档地图与状态分类

这份索引是当前维护者的入口。判断一份文档是否仍然可信，先看状态，再看内容；不要按文件名或目录深浅猜测。

## Active：当前 V3 仍应遵守

| 文档 | 作用 |
|---|---|
| [`../SPEC.md`](../SPEC.md) | V3 规范源；行为冲突以它为准 |
| [`v3/README.md`](v3/README.md) | V3 设计决策与阶段索引 |
| [`v3/PHASE-0-TESTS.md`](v3/PHASE-0-TESTS.md) | V3 行为验收矩阵 |
| [`v3/spec-map.md`](v3/spec-map.md) | SPEC 章节到实现的映射 |
| [`../README.md`](../README.md) | 当前唯一推荐的入门与启动说明 |

## Historical：有历史价值，但不是当前入门路径

| 文档/目录 | 保留原因 | 使用边界 |
|---|---|---|
| [`v2/`](v2/README.md) | Littly v2 的设计、实现和迁移背景 | 用于理解历史和迁移；不要按其中命令启动 V3 |
| [`../BUILD-REPORT.md`](../BUILD-REPORT.md) | v2 当时实现/验证报告 | 日期和产品状态已过期 |
| [`../RELEASE.md`](../RELEASE.md) | v2 hackathon/release 说明 | 不代表 V3 首个版本 |
| [`../README.memoh.md`](../README.memoh.md) | Memoh 上游英文 README | 上游底座背景，不是 Littly V3 产品说明 |
| [`../README_CN.md`](../README_CN.md) | v2 时期中文入口副本 | 内容停留在 v2 命令与状态；当前中文入口以根 README 为准 |
| [`../README_JA.md`](../README_JA.md) | Memoh 上游日文 README | 上游底座背景，不是 Littly V3 产品说明 |
| [`../DEPLOYMENT.md`](../DEPLOYMENT.md) | Memoh 上游部署体系 | 仅用于理解底座；V3 本地运行以根 README 为准 |

## Outdated：内容可能误导，除非做考古否则不要依赖

| 文档/目录 | 原因 |
|---|---|
| `agent-*`、`codebase-map`、`storage-rpc` 等根级 Memoh 内部文档 | 描述的是 Memoh 多 Agent 平台，不是 V3 domain core 的当前入口 |
| `design/`、`qa/`、`spark/` | 多为阶段性设计或实验记录，未逐项随 V3 重写校准 |

这些文件暂不删除：它们对理解 Memoh 复用和旧设计仍有考古价值，但不应在根 README 中作为用户路径出现。

## Uncertain：需要在使用前对照代码确认

| 文档 | 原因 |
|---|---|
| `configuration.md`、`database.md`、`development.md`、`logging.md`、`model-catalog.md`、`observability.md` | 可能仍描述可复用基础设施，但没有逐项证明与 V3 当前 runtime 一致 |

## 治理原则

- 根 [`../README.md`](../README.md) 是唯一“从哪里开始”的用户入口。
- 不为了整洁大规模移动源代码，也不删除仍有历史价值的材料。
- 若移动或重写文档，必须同步修正引用；若行为变化，优先更新 `SPEC.md` 与测试矩阵。
- 文档变少不是目标；维护者能准确判断什么仍有效才是目标。
