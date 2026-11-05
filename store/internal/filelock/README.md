## 生态位

`store/internal/filelock` 为 Store 内的小型 JSON 索引提供唯一的跨进程字节范围锁。
主要调用方是 lease epoch 分配和 workspace 索引的 read-modify-write。

## 职责与非职责

职责：打开锁文件、获取 byte 0 的排他锁、进程退出时由内核自动释放。

非职责：不解析业务数据、不判断 PID、不替代领域内 mutex、不清理数据。

## 文件结构

- `filelock.go`：稳定的 `Handle` / `WithPath` API。
- `lock_windows.go`：Windows `LockFileEx`。
- `lock_unix.go`：Unix `flock`。

## 核心实现

锁按打开句柄记账，进程崩溃或被终止时由内核释放，因此不存在需要 PID 判活的陈旧锁文件。

## 数据流与生命周期

调用方打开锁文件 → `Handle` → 重读并修改索引 → 原子写 → `UnlockHandle` → close。

## 依赖方向

只依赖标准库与 `golang.org/x/sys/windows`；禁止依赖 Store 领域包。

## 并发、存储与安全语义

同一路径锁字节 0；不同路径互不阻塞。锁文件本身不是状态文件，内容无意义。

## 扩展方式

新调用方必须用 `WithPath`，不得复制平台锁实现。

## Review 指南

- 是否在锁内重读并重写同一索引；
- 是否在进程内 mutex 之外仍持有文件锁；
- 是否复制了平台锁实现。

## 测试与验证

```text
go test ./store/... -run 'Lock|Lease|Workspace' -count=1
```
