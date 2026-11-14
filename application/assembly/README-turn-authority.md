# assembly/turn-authority（根包分卷）

## 生态位

会话回合写入屏障、host turn 事务与 versioned settings materialized view

覆盖：`host_turn*.go`、`settings_*.go`；未归属文件由覆盖自检拦下。

已归位 `application/execution` 的 `draft_cursor.go`，本分卷只消费它的端口。

## 职责与非职责

职责：

- 通过既有 turn transaction 执行 host-delivered turn；
- 保存 sessiond 本地 settings version 与 scoped merge-patch。

非职责：不定义 provider、不直接写 Store、不拥有 hub settings owner，也不发布第二套
session event。

## 目录结构

- `host_turn.go`：host turn 到 Application runner 的入口；
- `settings_snapshot.go`：snapshot/delta apply 与版本连续性。

## 核心实现

工具边界先检查 live lane 是否已降级，再同步持久化 transcript suffix；成功写回的
`persisted_seq` 推进 Board durable watermark。settings delta 必须与本地版本连续，
scope patch 使用共享 JSON merge；完整 snapshot 可替换 materialized view。

## 数据流

```text
host turn -> Application turn transaction -> tool boundary -> draft write fact
hub settings snapshot/delta -> sessiond materialized settings view
```

## 依赖方向

只依赖 Application 内部组件、`contract/dto`、`contract/protocol` 与
`internal/jsonpatch`；禁止 import hub server、store 实现或前端。

## 并发与错误语义

`application/execution.DraftCursorRuntime` 对同一会话串行；不同会话可并行。
边界写入或 live publish 失败会成为
turn barrier，阻止下一个串行工具继续；settings 版本断档显式报错并由 hub 补 snapshot。

## 扩展方式

新增设置字段先定义 scope 与 patch 语义，再扩 UI/owner；新增回合写入点必须复用现有
message/draft writer 与 persisted-fact 返回值。

## Review 指南

检查是否绕开共享 cursor、是否把 live publish 失败当成功、是否在 settings 中持久化
API key/password，以及 host turn 是否重复实现 Application 事务。

## 测试与验证

```text
go test ./application/execution -run 'DraftCursor' -count=1
go test ./application/assembly -run 'Settings' -count=1
go test ./application/assembly/integration -run 'RunHostTurn' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### host_turn.go

- `func (service *Service) RunHostTurn( ctx context.Context, sessionID, turnID, input string, images []dto.ComposerImage, clientMsgIDs []string, stream func(context.Context, string, string, func(string)) (string, error), ) error` — RunHostTurn executes a host-delivered turn through the existing Application transaction.

### settings_delta_test.go

- `func TestApplySettingsDeltaRequiresContiguousVersion(t *testing.T)`

### settings_snapshot.go

- `func (service *Service) ApplySettingsSnapshot(version uint64, values json.RawMessage) bool` — ApplySettingsSnapshot replaces the sessiond-local materialized settings
- `func (service *Service) SettingsSnapshot() (uint64, json.RawMessage)` — SettingsSnapshot returns the local materialized settings version and values.
- `func (service *Service) ApplySettingsDelta(delta dto.SettingsDelta) error` — ApplySettingsDelta applies one monotonic scoped delta. Exact or older

### settings_snapshot_test.go

- `func TestApplySettingsSnapshotRejectsOlderVersion(t *testing.T)`
