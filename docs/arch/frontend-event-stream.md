# Frontend event stream

> 状态：当前实现约束。适用于 GUI、TUI、headless 以及后续新增前端。

## 结论

实时消息和工具过程走**事件流**；`session.snapshot` 只负责首次恢复、重连、
明确缺口后的 resync，以及回合结束时的权威对账。任何前端都不得在每个
`item.delta`、`tool.*` 或 `chat.changed` 上重新读取整份快照。

本地进程拓扑固定为：

```text
frontend renderer
  <- Wails event / TUI Tea message
GUI / TUI driver
  <- persistent full-duplex Windows named pipe (Unix: domain socket)
hub observer fanout
  <- host.append
sessiond Application
```

同一台机器上，GUI/TUI 到 hub 的连接本来就是一个长期保持的全双工字节流：
Windows 使用命名管道，Unix 使用域套接字，线上都是 one-JSON-frame-per-line。
它不是轮询，也不是一请求一连接。新增裸 TCP 不会改善这条链的实时性；若未来
支持远程前端，应给 hub server 增加 TCP transport，但仍保持
`frontend -> hub -> sessiond` 的路由、epoch 和 observer ack 语义，不能让前端
直连 sessiond。

## 事件产生与扇出

1. sessiond 的回合执行器发送低延迟时间线事件：
   `turn.started`、`item.delta`、`turn.completed|interrupted|failed`。
2. 工具、子代理、工作表格、运行态和交互状态由 sessiond Application 产生，
   包在 `application.event` 信封中沿同一条 `host.append` 路径上报。
3. hub 先把事件写入会话时间线，再给观察者分配 `delivery_seq` 并扇出。
4. `driver/boardview.EventOfPush` 是所有 Go 前端共享的唯一投影点；它负责拆开
   `application.event` 并保留 `revision/request_id`。
5. GUI 将事件投递为 Wails `seelex:event`；TUI把它投递为 Bubble Tea 消息。
6. 渲染层直接 patch 当前视图：正文追加、工具行 upsert、运行态/交互/工作表格
   替换对应字段。
7. 前端应用事件后回报 `observer.ack`。慢消费者用 replay 窗口补取；只有窗口
   覆盖不了时才 `resync.required` 并读快照。

## 快照边界

允许读取整份快照的情况只有：

- 启动、首次选择会话、切换会话后的首次装载；
- 明确收到 `resync.required`，或 `delivery_seq` 缺口且 replay 无法覆盖；
- `session.resume` 完成的初始化读取；
- 回合终局对账：用持久 `message_id` 替换流式临时行；
- 用户显式翻页或刷新。

不允许把“每收到一条消息/工具事件就 `session.snapshot`”作为实时通道。

## 帧形状约束

`application.event.payload` 已是 JSON；再次封装时必须以
`json.RawMessage` 写出。写成普通 `[]byte` 会被 `encoding/json` 编成 base64，
前端虽然能收到帧并推进 ack，却无法解释其中的 `tool.started` 等事件。

## 验收

- GUI：连续 `item.delta` 时正文累积更新；工具请求出现即时审批卡；批准后出现
  `tool.started/completed` 行，不依赖整快照轮询。
- TUI：同一条事件路径直接折叠到本地 `protocol.Snapshot`，运行中的 3s tick 只
  刷新计时显示，不重新读取会话正文。
- 所有前端都从 `driver/boardview.EventOfPush` 获取同一份语义事件。
