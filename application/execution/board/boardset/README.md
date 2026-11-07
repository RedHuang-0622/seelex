# board/boardset

## 生态位

每会话四个领域 Board 的组合根，由 `application/execution/table` 装配。

## 职责与边界

负责按会话创建四 Board、计算来源指纹、分发事实和收集快照；不复制领域行判据，
不形成后端统一 WorkTable。Registry 关闭后显式返回 `ErrBoardClosed`，不会重建 actor。

## 文件结构

- `set.go`：Registry、Set、ApplyTasks/ApplySubagents/ApplyTeamwork、Close。
- `set_test.go`：领域分流与幂等判据。

## 核心实现

每个来源用内容指纹作为幂等键；只有 actor 返回 `applied=true` 才发布变化。
内容相同但 `active_seq`/`persisted_seq` 前进时，发布只带 watermarks 的更新。

## 数据流

runtime sources → Registry → 对应 Board actor → `[]BoardChanged` → Application event。

## 依赖方向

依赖四个 Board、dto、protocol、kernel/worktable；禁止依赖 GUI/TUI 或 store。

## 并发与错误语义

Registry 锁只创建/查找 Set；各 Board 独立串行，关闭时逐个排空。领域 actor 错误
通过 `Apply*` 的第二返回值上抛，调用方不得静默丢弃。

## 扩展方式

新增 Board 先建立独立 owner 包，再在此装配；禁止把业务判据写进 Registry。

## Review 指南

检查来源是否只触发相关 Board、关闭是否排空、是否又引入全量 WorkTable owner。

## 测试与验证

`go test ./application/execution/board/... -count=1`
