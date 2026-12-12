# ADR 0001: SQLite 与 PostgreSQL schema 对齐

状态：accepted

## 决策

SQLite 与 PostgreSQL 使用同一套逻辑 schema、同一批类型契约和同一组行为测试。差异只允许存在于 SQL 方言边缘：占位符、序列主键、JSON 查询语法和连接方式。领域语义不得分叉。

## 理由

本地默认不能要求用户运行 PostgreSQL；服务器部署又不能把多连接写入压进 SQLite。双实现若语义分叉，会让“她记得什么”依赖部署形态，破坏连续性。

## 后果

- 每个 Store contract 同时有 SQLite 与 PostgreSQL 实现。
- PG 测试通过 `LITTLY_TEST_POSTGRES_DSN` 显式启用；普通离线测试不要求 Docker。
- 新增 schema/行为时必须同时考虑两个实现或提供明确的不适用理由。
