# internal/proclive

## 生态位

`internal/proclive` 是仓内唯一的**进程判活**实现（"这个 pid 终结了没"）。
调用方：`store/root`（数据根锁陈旧判定）、`boot/hubapp` 的 endpoint 探针、
`boot/supervisorapp`（编排台账的 pid 句柄）。

## 职责与非职责

职责：按平台口径回答"pid 是否仍属于某个存活进程"（Windows：OpenProcess +
WaitForSingleObject；unix：signal 0，EPERM 视为存活）。

非职责：不管理进程、不强杀、不读取进程业务状态、不做 PID 复用判定
（那是 endpoint 的 started_at 探针的事）。

## 核心实现

- `Alive(pid)` 是唯一入口；两个平台文件按 build tag 隔离。
- 判活口径的完整理由（PID 复用误判事故、访问拒绝按存活保守处理）见
  `alive_windows.go` 的 doc 注释。

## 依赖方向

只依赖 Go 标准库。禁止 import 任何 Seelex 包。

## Review 指南

- 是否有人另写第二套判活（signal 0 之外的口径必须先合并到这里）。
- 访问拒绝（Windows ERROR_ACCESS_DENIED / unix EPERM）是否仍按"存活"保守处理。

## 测试与验证

```text
go test ./internal/proclive ./store/root -count=1
```

## 文件与函数索引

### alive_windows.go / alive_unix.go

- `func Alive(pid int) bool` — Alive 判断 pid 是否仍属于某个存活进程。
