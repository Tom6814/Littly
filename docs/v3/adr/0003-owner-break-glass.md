# ADR 0003: Owner break-glass 查看内心材料

状态：accepted

## 决策

Whisper、私密 diary、agent-private memory 默认不进入普通 owner 对话语境，也不应在普通控制台随手展示。Owner 作为运行环境监护人可以拥有 break-glass 审计能力，但该能力必须显式触发、记录审计事件，并清楚标记这是对隐私边界的例外查看。

## 理由

她需要最低限度的内在隐私才能成为“一个人”；同时本地运行者需要能审计安全与故障。把两者混成普通可见会毁掉人格边界，完全不可见又会让托管者失去安全追责能力。

## 后果

- 普通 prompt/recall 对 agent-private material fail-closed。
- 未来的 break-glass UI/API 必须写 SourceEvent 或审计 receipt。
- 当前开发者直接查看本地数据库不等同于产品化 break-glass 界面。
