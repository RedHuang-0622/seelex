## 生态位

`store/internal/filelock` 为 Store 内的小型 JSON 索引提供唯一的跨进程字节范围锁。
主要调用方是 lease epoch 分配和 workspace 索引的 read-modify-write。

## 职责与非职责

职责：打开锁文件、获取 byte 0 的排他锁、进程退出时由内核自动释放。

非职责：不解析业务数据、不判断 PID、不替代领域内 mutex、不清理数据。

## 文件结构

- `filelock.go`：稳定的 `Handle` / `WithPath` API，以及有界等待的
  `AcquireContext` / `WithPathContext` / `ErrBusy` / `DefaultAcquireBudget`。
- `lock_windows.go`：Windows `LockFileEx`（含 `LOCKFILE_FAIL_IMMEDIATELY` 非阻塞尝试）。
- `lock_unix.go`：Unix `flock`（含 `LOCK_NB` 非阻塞尝试）。

## 核心实现

锁按打开句柄记账，进程崩溃或被终止时由内核释放，因此不存在需要 PID 判活的陈旧锁文件。

`AcquireContext(ctx, file)` / `WithPathContext(ctx, path, fn)` 是**有界等待**的实现：
非阻塞尝试 + 5ms 轮询，ctx 到期返回 `ErrBusy`（"忙，可重试"）。
`DefaultAcquireBudget`（2s）是不传 ctx 的调用方的唯一缺省上限；`Handle` / `WithPath`
保持旧的无限阻塞语义，只留给必须等到的锁（如 lease epoch 分配）。

## 数据流与生命周期

调用方打开锁文件 → `Handle` → 重读并修改索引 → 原子写 → `UnlockHandle` → close。

## 依赖方向

只依赖标准库与 `golang.org/x/sys/windows`；禁止依赖 Store 领域包。

## 并发、存储与安全语义

同一路径锁字节 0；不同路径互不阻塞。锁文件本身不是状态文件，内容无意义。

## 扩展方式

新调用方优先用 `WithPathContext`（或 `AcquireContext`）并自带预算——缺省用
`DefaultAcquireBudget` 包一层，不得自己另写等待数字，也不得复制平台锁实现。
只有"必须等到"的锁才用无 ctx 的 `Handle` / `WithPath`。

## Review 指南

- 是否在锁内重读并重写同一索引；
- 是否在进程内 mutex 之外仍持有文件锁；
- 是否复制了平台锁实现；
- 新调用点是否把无界等待带进了收件循环/读面（应换成 `*Context` + 预算）。

## 测试与验证

```text
go test ./store/... -run 'Lock|Lease|Workspace' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### filelock.go

- `func Handle(file *os.File) error` — Handle takes an exclusive lock on byte zero of an already opened lock file.
- `func UnlockHandle(file *os.File) error` — UnlockHandle releases byte zero of an already opened lock file.
- `func AcquireContext(ctx context.Context, file *os.File) error` — AcquireContext 非阻塞地反复尝试同一把锁，直到拿到、ctx 结束或出错。
- `func WithPath(path string, fn func() error) error` — WithPath opens path as a lock file, takes the exclusive byte-range lock,
- `func WithPathContext(ctx context.Context, path string, fn func() error) error` — WithPathContext 是 WithPath 的有界等待版本：拿不到锁返回 ErrBusy。

### filelock_timeout_test.go

- `func TestLockAcquireContextBusyThenAcquiresAfterRelease(t *testing.T)` — TestAcquireContextBusyThenAcquiresAfterRelease 钉住跨进程锁的有界等待：
- `func TestLockWithPathContextReturnsBusy(t *testing.T)` — TestWithPathContextReturnsBusy 钉住路径级有界锁的同一份判据。

### lock_unix.go

- `func lockHandle(file *os.File) error`
- `func tryLockHandle(file *os.File) (bool, error)` — tryLockHandle 非阻塞尝试；返回 (false, nil) 表示锁在别人手里。
- `func unlockHandle(file *os.File) error`

### lock_windows.go

- `func lockHandle(file *os.File) error`
- `func tryLockHandle(file *os.File) (bool, error)` — tryLockHandle 非阻塞尝试；返回 (false, nil) 表示锁在别人手里。
- `func unlockHandle(file *os.File) error`
