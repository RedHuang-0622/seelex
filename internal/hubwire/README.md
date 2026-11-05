# internal/hubwire

## 生态位

`internal/hubwire` 是 hub、sessiond 与驱动共用的**平台 IPC 线缆层**。它只负责
“到哪里连、如何建立一个可并发读写的双工连接、如何安全关闭挂起读”，主要调用方是
`application/hub/server`、`boot` 和 split 驱动装配。

## 职责与非职责

职责：

- 提供命名管道 / Unix 域套接字的 `Dial`。
- 提供默认管道路径。
- 在 Windows 上拆分读写句柄，避免同一个 `poll.FD` 的并发偏移竞争。
- 提供 Windows 挂起读的可取消关闭逻辑。

非职责：

- 不认识 Server、Sessiond、Driver、Frame 或任何 hub 业务命令。
- 不定义租约、观察者、重连、握手或方法路由。
- 不负责监听端创建；监听端仍由 `application/hub/server` 拥有。

## 文件结构

| 文件 | 职责 |
|---|---|
| `wire.go` | 跨平台公共 API 与双工拆分的统一入口。 |
| `wire_unix.go` | Unix 域套接字拨号及默认路径。 |
| `wire_windows.go` | 命名管道拨号、句柄拆分、句柄读取与可取消关闭。 |
| `identity.go` | 由 state-dir 派生稳定的安装标识。 |
| `roundtrip_test.go` | 真实监听端往返。 |
| `boundary_test.go` | 依赖边界。 |
| `wire_windows_test.go` | Windows 读写句柄确实分离。 |

## 核心实现

- `Dial` 只返回 `io.ReadWriteCloser`，不携带协议语义。
- `SplitDuplex` 在 Windows 复制同一文件句柄，读、写各自持有独立的
  `os.File`；非 Windows 原样返回。
- `PipeHandleOf` 用 `SyscallConn().Control` 读取真实句柄，不触发
  `File.Fd()` 的 poller 摘除副作用。
- `CloseConnection` 在 Windows 后台调用 `Close`，同时有界重试 `CancelIoEx`，
  防止关闭等待一个永不返回的挂起读。
- `InstallID` 先规范化绝对路径，再在 Windows 归一化大小写，确保相对与绝对
  写法派生同一个安装身份。

## 数据流与生命周期

1. 装配层解析 endpoint 并调用 `Dial`。
2. 调用方把连接交给 `SplitDuplex`，得到独立读侧、写侧和额外关闭句柄。
3. 连接结束时先关闭额外写句柄，再由 `CloseConnection` 关闭底层连接。

## 依赖方向

只允许依赖 Go 标准库。禁止 import `application/`、`boot/`、`driver/`、
`contract/` 或具体前端包。平台专用代码由 build tag 隔离。

## 并发、存储与错误语义

- 本包不持有全局业务状态。
- `SplitDuplex` 失败时调用方仍拥有原连接。
- `CloseConnection` 幂等性由调用方的底层 `Close`/`sync.Once` 协作保证。
- Windows 完成回调可能晚于取消请求，句柄不得在未确认完成时提前复用。

## 扩展方式

新增平台连接机制时，在对应 build-tag 文件实现 `dialPipe`、`splitDuplex`、
`defaultPipePath`、`pipeHandleOf` 和 `closeConnection`，公共 API 形状保持唯一。

## Review 指南

- 是否把 hub 方法、租约或重连语义混进本包。
- Windows 是否仍在同一 `poll.FD` 上并发读写。
- 关闭路径是否可能无限等待对端。
- 非 Windows 是否错误地复制或关闭同一句柄两次。

## 测试与验证

```text
go test ./internal/hubwire -count=1
go test ./boot -run "TestHost|TestSplit|TestConn" -count=1 -timeout=120s
```

## 文件与函数索引

### wire.go

- `func Dial(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error)` — Dial 连接板的本机 IPC 端点。
- `func SplitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error)` — SplitDuplex 把双工连接拆成独立读写侧。
- `func DefaultPipePath() string` — DefaultPipePath 返回当前平台的默认管道路径。
- `func PipeHandleOf(conn io.ReadWriteCloser) uintptr` — PipeHandleOf 读取底层可取消句柄。
- `func CloseConnection(conn io.Closer, handle uintptr, logf func(format string, args ...any))` — CloseConnection 关闭连接且不无限等待挂起读。

### identity.go

- `func InstallID(stateDir string) string` — InstallID 从 state-dir 派生稳定的安装标识。
