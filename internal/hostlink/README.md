# internal/hostlink

## 生态位

`internal/hostlink` 是宿主/编排侧的**板连接层**（JSONL over 命名管道）：hello 握手、
请求/回执关联、板推命令的收件箱。调用方：`boot/sessiondapp`（会话宿主）与
`boot/supervisorapp`（编排面：可用性探测、board.state 读面、board.shutdown）。

## 职责与非职责

职责：建立连接、完成 hello 握手（协议版本校验）、Frame 收发与 id 关联、
命令帧收件箱、可取消关闭。

非职责：不懂任何业务语义（回合、租约、会话、方法路由都在各自 owner）；
不做管道传输本身（那在 `internal/hubwire`）；不做驱动侧的端口折面
（那在 `driver/hubclient`）。

## 核心实现

- `Dial(ConnOptions)`：拨号 → 拆双工 → 先发 hello 再发任何命令（板对没有 hello
  的连接按 HUB_MISMATCH 拒绝并断链）→ 协议版本逐字校验。
- `Conn.Call/Notify/Respond/RespondError/Inbound/Done/Close/Hello`：一条连接的
  全部操作面；`ConnOptions.LogPrefix` 控制诊断日志前缀（sessiond 用 "[sessiond]"）。
- `ErrHubUnreachable` / `ErrHubClosed` / `ProtocolErrorOf` 是错误判据面。

## 数据流与生命周期

1. 装配层解析 endpoint → `Dial` 拿到已握手连接。
2. 命令走 `Call`（带超时），板推命令经 `Inbound` 交给宿主循环，回执用 `Respond`。
3. 连接结束（任一端关闭）后 `Done` 关闭，`Call` 返回 `ErrHubClosed` 系错误。

## 依赖方向

允许：Go 标准库、`contract/hub`（Frame/方法名/协议版本）、`internal/hubwire`
（管道传输）。禁止：application/backend/store、boot/*、driver/*。

## 并发与错误语义

- 写帧由 `Conn.mu` 串行（两条 goroutine 同时写会把帧字节交错）。
- 关闭幂等（`closeOnce`）；Windows 上经 `hubwire.CloseConnection` 取消挂起读，
  不无限等待对端。
- 读循环退出后所有 `Call` 立即返回 `ErrHubClosed` 系错误。

## Review 指南

- 是否把业务方法/租约语义混进本包（业务判定属于各 owner）。
- hello 是否仍先于任何业务命令。
- 关闭路径是否可能永久挂住。

## 测试与验证

```text
go test ./internal/hostlink ./internal/hubwire -count=1
go test ./boot ./test -run "TestSplit|TestSessiond|TestHost" -count=1
```

## 文件与函数索引

### conn.go

- `func Dial(opts ConnOptions) (*Conn, error)` — Dial 连上板并完成 hello 握手。
- `func (c *Conn) Call(method string, params any, out any) error` — Call 发一条命令并等它的回执。
- `func (c *Conn) Notify(method string, params any) error` — Notify 发一条不需要回执关联的帧。
- `func (c *Conn) Respond(id string, result any) error` — Respond 回答一条板发来的请求。
- `func (c *Conn) RespondError(id, code, message, remedy string) error` — RespondError 用错误帧回答一条板发来的请求。
- `func (c *Conn) Inbound() <-chan contracthub.Frame` — Inbound 返回板推来的命令帧。
- `func (c *Conn) Done() <-chan struct{}` — Done 在连接结束时关闭。
- `func (c *Conn) Hello() HelloInfo` — Hello 返回握手回执里捕获的兼容矩阵事实。
- `func (c *Conn) Close() error` — Close 关闭连接（幂等）。
- `func ProtocolErrorOf(err error) (code, message string, ok bool)` — ProtocolErrorOf 把错误拆成协议码与文案。
