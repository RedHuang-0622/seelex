## 生态位

`port` 是**驱动层**的端口声明：一个驱动（TUI / GUI / headless / bot / debug）要「看板子上的会话」所需的最小面，形状只由线上的 `contract/hub` 帧决定。实现方是 [`driver/hubclient`](../hubclient/README.md)，装配方是 `boot/frontendapp/tui_dial.go`，消费方是各前端自己的端口适配层。

## 职责

- 声明端口接口：`Catalog`（会话列表）、`Turns`（`turn.on` / `turn.off`）、
  `Observations`（观察者注册 / ack）、`Reads`（快照 / 历史翻页）、`Answers`
  （裁决待决项）、`Residency`（单个 frontend 关闭与全局 shutdown）、
  `OrphanDisposals`（孤儿审批读与处置）、`Subagents`（`execution.subagent_list`
  子代理摘要读面；GUI 快照据此填 `runtime.subagent_lists`，TUI 面板共用同一读数）。
- 提供**只读投影 DTO**：`SessionSummary`、`Row`、`Window`、`Interaction`、`Push`、`HostEventView`、`OrphanApproval` 等。字段够驱动渲染与判定用，不承诺与 `application.Snapshot` 一一对应。
- 固化两条判定口径：回执的 `Accepted` 只表示「板受理了」；回合真实起止只认 `event` 推送里的 `turn.started` / `turn.completed|interrupted|failed`（D16）。

## 非职责

- **不 import 任何 seelex 实现包**，只允许标准库与零依赖契约 `contract/hub`。出现实现包就是分层塌了（判据在 [`test/driver_imports_test.go`](../../test/driver_imports_test.go)）。
- 不做传输、不拨号、不拆双工（Windows 命名管道的句柄复制是装配层的平台知识）。
- 不合并出「驱动宽接口」：端口按 owner 切分，一个端口一个用例组。
- 不为**契约里还没有线上方法**的能力先声明接口（补全 / 档位 / 队列 / 工具记录至今未有线上方法）——先声明等于给第二份真相留门。

## 文件

| 文件 | 职责 |
|---|---|
| `port.go` | 列表 / 回合 / 观察者三面 + 推送模型（`Push`、`HostEventView`、`PushLocalGap`） |
| `read.go` | 只读三面（`Reads` / `Answers`）+ 原子挂接（`Attacher`，`Attach` 的 `noWake` 参数声明"后台轮询不拉起宿主"）+ `Row` / `Window` / `Interaction` / `Attachment` |
| `orphan.go` | 孤儿审批面（`OrphanDisposals` + `OrphanBasis` / `OrphanDisposeReceipt`，契约 v4） |
| `browser.go` | 受控浏览器投影/人工接管窄端口：`BrowserProjection` / `BrowserTabs` / `BrowserFocusExternalWindow` / `BrowserUserInput` / `BrowserResolveHandoff`（接管决议必须携带所属 `sessionID`）。 |

## 核心实现

- `Push` 保留 `Params` 原始 JSON，由消费方按 `Method` 各自解——统一结构一旦与协议漂移就成了第三份真相。
- `Push.HostEvent()` 解不出 `event` 时返回 `false` 而不是静默丢弃，让调用方显式计入「无法解释的帧」。
- `Window` 里 `HasMore=false` 表示到头；`SeamFound=false` 表示上传的接缝行已不存在，必须按回执行重建锚点。
- `History` 的 `beforeSeq` **含接缝行**：相邻页必然重叠 ≥1 行，这是协议保证而非「通常能对上」。
- `OrphanApproval.Basis` 是板子算出的判定依据（盘上未结案 + 开卡宿主不在活宿主表），驱动必须显示它；`OrphanDisposeReceipt.LedgerID` 为空 = 没入账 = 没处置。

## 数据流

```text
board 推送帧 ─> hubclient.Observe ─> chan Push ─> 驱动（按 Method 解 Params）
驱动操作 ─> Turns/Reads/Answers/OrphanDisposals ─> 帧 ─> board（回执只表示受理）
```

## 并发与安全语义

- 端口方法都收 `ctx`，取消只取消等待，不代表板上回合被中止（中止只有 `turn.off`）。
- `PushLocalGap` 是**驱动本地**合成的标记，不是线上方法：收到它必须按 `FromCursor` / `LastSeq` 重注册补齐，不能把本地缺口当连续流。
- 写权只由租约决定：`SessionSummary.State` / `BusyReasons` 只用于展示与「能不能淘汰」的提示。
- `SessionSummary.Status/ApprovalCount/Unread/FailureKind` 是板侧读时投影的状态事实
  （2026-12-11 F4）：逐字透传，缺字段 = 板子没给（旧 hub / 未上报），驱动**不得**补
  `idle`/`false` 伪装事实。
- `SessionSummary.IsSubsession` 同样逐字透传（2026-12-12 B8-1）：hub 的
  `session.list` 保留下级会话行，**剔除是客户端的事**，驱动不得替板子过滤；
  `Status` 里的 `pending` 也原样过界（词表在 `contract/dto`）。

## Review 指南

- 最容易出错的是「把进程内视图状态搬上线」：选中项、输入框草稿、锁、取消函数都不属于端口。
- 新增端口前先确认 `contract/hub` 有对应线上方法；没有就先补契约（并递增 `ProtoVersion`），不要在这里造接口。
- 断言 `Accepted=true` 当「成功」是最典型的误用（D16）；审查时逐个回执问一句「证据在哪一帧」。

## 测试与验证

```text
go build ./...
go test ./test/ -run 'TestDriverPortsOverHubPipe|TestDriverReadPortsOverHubPipe|TestDriverPackagesStayOutOfImplementationLayers' -count=1
```

分层判据：`test/driver_imports_test.go`（只 import 标准库）、`test/driver_ports_test.go`、`test/driver_read_ports_test.go`（真 hub + 真 hubclient）、`test/driver_read_store_test.go`（真 store）。协议/形状背景见 [`docs/2026-11-02-driver-remote-ports/README.md`](../../docs/2026-11-02-driver-remote-ports/README.md)。
