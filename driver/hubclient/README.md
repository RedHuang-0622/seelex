## 生态位

`hubclient` 是 [`driver/port`](../port/README.md) 在 hub 协议（JSONL over 命名管道 / 域套接字）上的实现：驱动只持有一条与板的连接，全部数据来自帧，进程内不再有引擎。调用方是装配层 `boot/frontendapp/tui_dial.go`（`DialDriver` 拨号 + 拆双工，`DriverPortsFromClient` 把同一个 `*Client` 按端口交出去），消费者是 TUI / GUI / headless 前端。

## 职责

- 在一条**已连上**的双工字节流上完成 `hello` 握手，并比对 `proto_version` 与 `expected_hub`（认错板子比连不上更危险）。
- 命令面同步调用：命令-回执按 `id` 配对，超时抛错（缺省 15s）；可能触发
  "先唤醒 sessiond 再执行"的方法（`session.resume` / `session.delete` /
  `session.archive` / `conversation.chat` / `turn.on`，以及所有 board 转发到 unit 的
  调用：`session.snapshot` / `session.attach`（`no_wake=false`）/ `policy.*` /
  `media.*`）改用唤醒预算 `LifecycleWakeBudget`（35s）——板侧 waitBind 预算 20s
  > 缺省 15s，按缺省走必然在唤醒完成前超时（症状：休眠会话删不掉、对休眠会话发消息
  HOST_UNREACHABLE、**权限切换与 Session Attach 在 15s 处失败**）。
  这条预算修的是**误分类**（"正在唤醒"不是"RPC 挂了"），不是把超时调大掩盖慢：
  唤醒本身仍受板侧 20s 上限约束。
- `prompt.optimize` 走 `ModelCallBudget`（3min）：它的实质是等一次**模型改写**，
  模型的真实超时在宿主/引擎里，驱动只给外层上限；按缺省 15s 走会把"模型还在写"
  报成"等回执超时（15s）"。
- 后台书签轮询的 `Attach(noWake=true)` **保持**缺省预算：它不拉起宿主，回执本就
  即时，不该在一条卡住的 RPC 上挂 35s。
- 推送面异步投递：单读循环、`(session_id, seq)` 去重（D15 允许至少一次）、队满丢**最新**并合成一条 `local.gap`。
- `frontend.close` / `board.shutdown`：单个关闭只吊销调用方；全局关闭使用
  `wait=true`，让 hub 先收 sessiond，再收 frontend，最后退出自身。
- 形状转换：`contract/hub` → `driver/port` 全部在本包做，端口包不认识线上类型。

## 非职责

- 不决定管道路径、不拆双工、不算 `install_id`：这些都是装配层的平台/安装知识，本包只吃 `Link{Read, Write, Close}`。断链后的**重拨**通过结构注入的窄接口 `Dialer` 交进来（由组合根提供），本包不写死 `\\.\pipe\...`。
- 断链自愈：底层读/写失败 → 在途调用得到可区分的 `ErrLinkLost`（不是 `ErrClosed`）→ 单个监督者按退避重拨 → 重新 `hello` → 按原 `observer.register` 选项 + 每会话游标重放观察者（见 `reconnect.go`）；没有注入 `Dialer` 时保持"断链即终态"的旧行为。
- **不 import** `application/*`、`store/*`、`backend/*`（包括 `application/hub/server` 的 Dial）——判据在 [`test/driver_imports_test.go`](../../test/driver_imports_test.go)。
- 不缓存会话内容、不维护待决项表：两份待决表一定会漂，第二份迟早给出「已经同意过」的错觉。
- 不判断孤儿审批：是不是孤儿由板子拿盘面事实与活宿主表算，客户端只画 `Basis`。

## 文件

| 文件 | 职责 |
|---|---|
| `client.go` | `Options` / `Link` / `Client`：握手、命令-回执配对、读循环、去重、队满丢最新 + `local.gap`、`ListSessions` / `StartTurn` / `StopTurn` / `Observe` / `Ack` / `Close` |
| `reconnect.go` | 断链自愈：`Dialer` / `ErrLinkLost`、连接状态机（down/connecting/up）、单监督者重拨、观察者重放（每会话游标） |
| `read.go` | 只读面 `Snapshot` / `History` / `Attach`（v23 原子挂接，v24 增 `noWake` 参数透传 `no_wake`；含补读页→行投影 `rowsOfDurableEvents`） / `Events` / `AnswerInteraction` + `CodeOf(err)` 取线上错误码 |
| `orphan.go` | `orphan.list` / `orphan.dispose` 的客户端 |
| `tool_record_reads.go` | tool/reference/role、账户读/选择与 `workspace.read` 的会话路由客户端。 |
| `browser.go` | `browser.action` 客户端：投影/标签页/用户输入，以及 `BrowserResolveHandoff(sessionID, ...)`（handoff 带 `session_id`，板才能路由到拥有浏览器的会话宿主而非走板侧兜底）。 |

## 核心实现

- 编译期断言 `_ port.Catalog = (*Client)(nil)` 等多条（v25 起 `SubagentDetailReader` 也在内）：这份实现就是驱动端口的实现，不是另一套形状。
- `handshake` 先于任何命令：没握过手的连接会被板子按坏帧拒绝并断链；`ErrProtoMismatch` 让版本漂移显式失败（D25）而不是靠字段缺失间接崩。
- `deliverPush` 先按 `(session_id, seq)` 去重，再「满则丢最新」——丢最旧会在流中间挖洞，而洞是驱动无法察觉的。
- 命令帧/回执帧走 `FrameWriter.WriteRequestFrame` / `WriteResultFrame` 直接编码（不经 RawMessage 二次编码）；
  推送帧的 `Params` 直接交接给队列（`DecodeFrame` 已拷贝出独立字节，不再多拷一份大 payload）。
  帧顺序与整行原子性由 `contract/hub.FrameWriter` 的写锁保证。
- `fail` / `sendPush` 用 `sendMu` 保护「往通道写」与「关通道」这对操作，避免 `send on closed channel`。
- `Snapshot` / `History` / `AnswerInteraction` / `DisposeOrphan` 先跑契约的 `Validate()`：本地就能判死的参数不发给板子，否则「驱动写错了」会看起来像「板子坏了」。
- `SubmitToSessionWithImages` 把已落盘图片的 ref 按顺序写进
  `turn.on.input.attachments`；sessiond 用同一会话媒体分区解析成
  `dto.ComposerImage` 后写入 Application 请求与用户行。带图提交不会退回只发正文。
- `Reads.History` 的 `beforeSeq` 含接缝行，翻页把当前页第一行的 `Seq` 传回去即可。
- `CodeOf` 按线上错误码分支（`SESSION_NOT_FOUND` 重读列表、`HOST_UNREACHABLE` 等宿主重连、`VERSION_UNSUPPORTED` 换二进制）；靠消息文本分支一定会被措辞漂移打穿。
- 会话行的字段映射只有 `summaryOf` 一份（`session.list` / `session.create` / pin
  共用）：`IsSubsession` 与 `pending` 状态逐字透传，驱动不替 hub 过滤下级会话
  （2026-12-12 B8-1；过滤在 GUI/TUI 客户端）。

## 数据流

```text
boot.DialDriver: 拨号 + 拆双工 ─> Link ─> hubclient.Dial
  Dial ─> hello ─> readLoop（唯一读者：响应按 id 配对，其余当推送）─> pushes(chan port.Push)
  驱动操作 ─> call(method, params) ─> 帧 ─> 等回执(id) / 超时 / ErrLinkLost（可重拨）/ ErrClosed（终态）
  读/写失败 ─> markLost：在途调用 ErrLinkLost ─> 单监督者 Dialer.Dial ─> hello ─> observer.register(原选项+每会话游标)
```

## 并发与错误语义

- 一条连接只允许注册一个观察者（`ErrObserverTaken`）；需要多个观察者就开多条连接。上层据此判断"回执落后时不存在可同步补取的窗口"（`ReplaySince` 注册失败按 `Covered` 降级，不判成丢帧）。同一连接上的 `Observe` 与 `Unobserve` 生命周期串行执行：注销在途时新的 `Observe` 会等注销完成，不会在空窗里抢先注册。
- 推送队列满时**不阻塞读循环**：读循环一堵，板子那边会因为写超时判「对端不读」而摘订阅（P3 的背压判据）。丢弃条数由 `Dropped()` 暴露。
- 断链是**暂时态**：在途调用与断链期间的调用都快速失败为 `ErrLinkLost`（可重试）；推送通道保持打开，重拨成功后继续投递。`ErrClosed` 只表示调用方 `Close` 或协议不符等终态。`Close` 幂等，先尽力 `observer.unregister`。

## 扩展方式

新增一个线上方法：先在 `contract/hub` 定义帧与 `Method*` 常量（必要时递增 `ProtoVersion`），再在 `driver/port` 声明端口，最后在本包写「Validate → call → DecodeResult → 形状转换」。顺序反过来会造出没有契约支撑的接口。

## Review 指南

- 出现 seelex 实现包的 import 就是越界，哪怕只是「顺手用一下 `contract` 之外的类型」。
- 新命令必须走 `call`：自己 `WriteFrame` 会绕过 id 配对与超时。
- 任何「客户端替板子判一次」的代码（去重以外的判定、本地算孤儿、本地裁超时）都该打回。
- 把 `Accepted=true` 画成「已生效」是最典型的误判（D16）：证据是随后的推送帧。

## 测试与验证

```text
go build ./...
go test ./driver/hubclient/ -count=1            # 含回执预算判定、权限切换驱动段分位计时与断链自愈（reconnect_test.go）
go test ./test/ -run 'TestDriverPortsOverHubPipe|TestDriverReadPortsOverHubPipe|TestDriverReadsRealStoreOverHub' -count=1
```

`driver/hubclient/wake_budget_units_test.go` 钉住三条链路的**回执预算归属**：
`policy.*`（权限切换）、前台 `session.attach`、`prompt.optimize` 必须走各自的
唤醒/模型预算；后台 `attach(noWake=true)` 必须保持缺省预算。同一文件里的
`TestPolicySwitchDriverLatencyPercentiles` 跑 1000 次权限切换并打印
P50/P95/P99/Max 与失败数——它量的是"驱动 + wire"这一段（不含 sessiond 装配、
落盘、快照发布与前端渲染），口径与未达标项见
[`docs/2026-12-04-gui-perf-e2e/report.md`](../../docs/2026-12-04-gui-perf-e2e/report.md)。

`test/driver_read_ports_test.go` 用真 hub + 真 hubclient 验三页重叠；`test/driver_read_store_test.go` 再加真 store。协议与判据背景见 [`docs/2026-11-02-driver-remote-ports/README.md`](../../docs/2026-11-02-driver-remote-ports/README.md)。
