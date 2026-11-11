# M4 交付：tui contract-only（kernel/event 出闭包）— 路线 A

日期: 2026-11-11 ｜ 执行器: opencode 单车道一波流 ｜ 工作包: [workpackages/M4-contract-only.md](../../workpackages/M4-contract-only.md)

## 1. 路线选择登记：**路线 A（port.Observations 观察面对齐 GUI）**

### 第一步实测：改造面 grep 证据

命令：`rg -c "event\.Subscription|event\.Event|kernel/event" tui/`（选路时刻实测，等价于工作包的
`event.Subscription|event.Event|\.Events\b|Subscribe(` 全量消费面）：

| 文件 | 消费点数 | 性质 |
|---|---|---|
| tui/driver_events.go | 16 | 生产：订阅/pump/eventOf 全部映射逻辑 |
| tui/live_events.go | 14 | 生产：applyLiveEvent 折叠 + MessageDelta 载荷 |
| tui/driver_client.go | 5 | 生产：subscription 字段 + driverClientPorts 接口 |
| tui/dependencies.go | 5 | 生产：EventReader 接口声明 |
| tui/tui.go | 3 | 生产：subscription 字段 + EventExitRequested 分支 |
| tui/stream.go | 3 | 生产：applicationEventMsg + waitApplicationEvent |
| tui/README.md | 5 | 文档：函数索引签名（随车道同步） |
| tui/live_events_test.go | 11 | 测试（车道规定"同步修改"，不计入判据） |
| tui/tui_test.go | 6 | 测试（同上） |
| tui/queue_edit_test.go | 4 | 测试（同上） |
| tui/subagents_test.go | 2 | 测试（同上） |

**生产消费文件 = 6 个**（README 为文档索引，随改不计数；测试文件按工作包车道条款单独同步）。

### 第二步判据核对

- 判据 1（改造面 ≤ 6 个文件）：**满足**——生产消费文件恰 6 个，测试同步属于车道义务而非改造面。
- 判据 2（订阅/重放/replay-watermark 逻辑可在 DriverClient 内部完成 Push→内部事件等价映射）：
  **满足**——
  - tui 对 `kernel/event` 活对象的 ReplaySince / DeliveryWatermark / Close **零消费**
    （`rg "Replay|Watermark|\.Close\(\)" tui/*_test.go tui/*.go` 无生产命中；旧 Subscription 的
    replay/watermark 闭包在 TUI 里从来没人调过）；
  - Push→事件映射本来就在 `DriverClient.pump` 内部完成（`boardview.EventOfPush` + gap→resync），
    本波只换事件元素类型的**身份**：`kernel/event.Event` 自 GUI 瘦身 M4 起就是
    `contract/protocol.Event` 的同身份别名（`kernel/event/hub.go:97`），映射逐字不变、wire 语义零变化；
  - GUI 侧先例成立：`gui/view_stream.go` 的 `viewStream.Events() <-chan protocol.Event` +
    `frameViewStream`（吃 `<-chan port.Push`）证明同一条板侧协议的同一消费形状（"对齐 GUI"字面成立）。
- **登记**：按决策 4 选路线 A，不走 allowlist 特例；路线 B 入档文案/死亡条件无（未触发）。
- 红线核对：
  1. 观察者注册次数语义逐字保留——`SubscribeSession` 仍一次 `Observe` 注册、`h.events != nil` 即复用
     同一份通道（tui/driver_events.go:58 一带，注释写明 hubclient 每连接只允许一个观察者）；M5 波
     不得新增 Observe 注册点。
  2. 取消/关闭语义显式入注释（见第 5 节）。
  3. wire 零变化：contract/、kernel/、driver/ 全程只读未碰；GUI 侧 golden 不动（未跑 node --test，GUI 面零改动）。
  4. 未新增任何包装 kernel/event 的适配层：TUI 直接消费 wire 威权 `contract/protocol`（与 GUI 同口径）。

## 2. 验证命令输出（全绿）

```text
# 闭包门禁转绿
$ go test ./test/ -run "TestTUIClosureIsContractOnly" -count=1
ok      github.com/RedHuang-0622/seelex/test    0.529s
（改造前复跑一次确认为红：tui 生产闭包含 1 个允许集之外的仓库内部包（分组：kernel ×1）……kernel/event —— §8.7 红灯证据）

# 最终闭包清单（= tuiClosureAllowlist 7 包逐字一致，kernel/ 计数 0）
$ go list -deps ./tui | grep "seelex/"
github.com/RedHuang-0622/seelex/contract/dto
github.com/RedHuang-0622/seelex/contract/protocol
github.com/RedHuang-0622/seelex/contract/hub
github.com/RedHuang-0622/seelex/driver/port
github.com/RedHuang-0622/seelex/driver/boardview
github.com/RedHuang-0622/seelex/tui/splash
github.com/RedHuang-0622/seelex/tui

# 行为面
$ go test ./tui/... -count=1                          → ok .../tui 3.596s
$ go test ./test/ -run "TestTUI" -count=1             → ok .../test 19.418s
$ go test -tags tui ./test/ -run "TestTUI" -count=1   → ok .../test 3.608s
  （含 TestTUIDriverPortsEndToEnd 端到端 wire 用例：真 hub + 真协议 + 生产拨号路径，事件流同源同序）
$ go test ./test/ -run "TestRuntimeTopologyBaseline|TestTUIProductEntryHasNoSiblingFrontends" -count=1
                                                      → ok .../test 4.235s
# 超字面护栏（车道波及面）
$ go build ./...                                      → exit 0
$ go test -tags tui ./boot/frontendapp/entry/ -run "TestSplitTUIDependencies|TestSplitFrontend" -count=1 → ok 1.163s
$ go test ./tui/ -run "TestTUILiveMessageDeltaDecodesPublishedWireShape" -count=1 -v → PASS（新增钉子）

# 构建健康度
$ gofmt -l tui/            → （空）
$ go vet ./tui/...         → （空）
$ go build -tags tui ./... → exit 0
```

## 3. 改动文件清单（车道内）

| 文件 | 改动 |
|---|---|
| tui/dependencies.go | EventReader 三方法改返回 `<-chan protocol.Event`（消费方窄端口）；头注"两处例外"→"一处例外"；:66 起注释由"没有搬"改为"已经搬走" + 取消/关闭语义三条 |
| tui/driver_events.go | 订阅面改形：`h.subscription event.Subscription` → `h.events chan protocol.Event`（字段在 driver_client.go）；Subscribe/SubscribeSession/pump/emit/eventOf 全部换 protocol.Event；保留"一次注册""通道不关闭""慢消费者丢事件"三段注释语义 |
| tui/driver_client.go | 字段与 driverClientPorts 编译期断言同步；头注 `Subscribe` 返回形状描述更新 |
| tui/stream.go | applicationEventMsg 载荷换 protocol.Event；waitApplicationEvent 改吃 `<-chan protocol.Event` |
| tui/tui.go | subscription 字段类型 + EventExitRequested 判定换 protocol |
| tui/live_events.go | applyLiveEvent 信封换 protocol.Event、kind 词表换 protocol 威权常量；**新增** `messageDeltaPayload` 本地解码形状（替代 kernel/event.MessageDelta） |
| tui/live_events_test.go | kernelevent → protocol；新增 message.delta 解码钉子（防本地载荷形状与发布端漂移） |
| tui/tui_test.go | fakeApp 去 event.EventHub：直持事件通道 + protocol.Event 断言 |
| tui/queue_edit_test.go | queueFakeApp 同上 |
| tui/subagents_test.go | 单处事件构造换 protocol |
| tui/README.md | 函数索引签名同步（grep 命中的消费文件之一） |

未触碰声明：contract/、kernel/、driver/、boot/、infra/、entry、scripts/、根文件、其它 test/ —— 零改动；
`git status` 里本车道外的在途改动均为既有批次（M0-M3c 未提交交付）与用户并发批（ToolKind 退役），非本波产物。
git commit/push 一律未做。

## 4. 删除/合并的重复实现清单（§8.6 交付证据）

- **删除**（第二实现消失）：
  - tui 测试侧对 `event.EventHub` 的第二套事件源搭建（tui_test.go/queue_edit_test.go 的 fakeApp.hub /
    queueFakeApp.hub + NewEventHub）→ 合并为每个假实现直持一条事件通道；同一判据（"怎么造事件源"）
    现在只有 DriverClient（生产）与窄通道（测试）两处必要形状，无第三份。
  - `kernel/event.MessageDelta` 在 tui 的消费引用 → 本地窄形状 `messageDeltaPayload`（唯一消费点声明，
    json tag 与发布端逐字一致，由新增钉子测试拦漂移；contract/ 不在本车道，无法共享声明——已登记为
    消费方窄端口，非判据复制）。
- **结构性证据**：`EventReader` 三方法的返回类型由编译器钉住（`driverClientPorts` 接口断言 +
  `*fakeApp`/`*queueFakeApp` 结构满足），老形状签名已不存在（`go vet`/编译双向拦截）；
  wire 信封类型身份零新增（protocol.Event 即威权原件）。
- **跨实现一致性用例**：`TestTUIDriverPortsEndToEnd`（test/，tui 标签）同一事件流跑真板协议与
  生产映射全绿；`event_projection_consistency_test.go` 原样保留。

## 5. 取消/关闭语义的新注释位置

1. tui/dependencies.go:66-78（EventReader 注释"**取消/关闭语义**"三条：通道只生产不关闭、
   AckEvents 在事件应用后由 Model.Update 调、订阅只注册一次）。
2. tui/driver_events.go:76-79（pump 注释：通道**不关闭**——谁都不关，忙等防护原因 + 断流停帧 +
   进程退出随进程回收）。
3. tui/driver_events.go:35-36（SubscribeSession：一次注册判据 `h.events != nil` 即复用同份通道）。
4. tui/driver_events.go:27-29（Subscribe 失败路径：交回永不投递也不关闭的通道，与旧形状逐字等价）。

## 6. 阻塞与未决语义

无阻塞。两点登记：
- `messageDeltaPayload` 是本波唯一新增声明（载荷解码形状），因 contract/ 属禁触车道而落在唯一消费点；
  若后续批把 message.delta 载荷威权收进 contract/protocol，本声明应随之退场（死亡条件：协议威权落位时）。
- 旧形状里 `SubscribeSession` 失败返回零值 `event.Subscription{}` + error，新形状返回 `nil, err`——
  调用方 tui.go 的 fallback 分支（err != nil → Subscribe(256)）语义不变，已被编译器与端到端用例钉住。
