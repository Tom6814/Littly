# ADR 0002: embedding adapter 默认关闭

状态：accepted

## 决策

v3 默认使用 lexical-first、可解释、可追溯的 recall；不默认依赖 embedding。可以保留可选 adapter seam，但 adapter 不得成为正确性的前提，也不得把向量塞回人格状态或 SourceEvent 元数据杂物袋。

## 理由

单人记忆规模内，关键词与时间/受众/热冷信号足够可靠，且更容易解释“为什么想起这件事”。向量召回应该由 benchmark 证明收益后才启用，而不是因为行业惯性默认启用。

## 后果

- 记忆检索必须先通过 audience 与 provenance 质量门。
- 若未来加入 embedding，它只是候选排序信号之一，不能绕过 audience。
- recall benchmark 需要同时报告空结果、错召回和跨受众泄漏。
