# 审批事实单一真相面（wi-p5-approval-truth）

P5 的第二件。承 P4 实报的三个缺口，把"审批事实"收成一个真相面：**盘上一条事实、
推送流一条帧、内存一份投影**，三者由同一次上报产生，重启后从盘面折回来。

## 三个缺口与本轮落点

| # | 缺口（P4 实报） | 本轮落点 |
|---|---|---|
| ① | 审批事实只落盘、**不进推送流**（驱动侧待批卡只能 pull） | `application/hub/server/busy_restore.go: emitApprovalFact` —— 先 `approval.opened/closed` 落盘，再按 `host.append` 同形扇出 `event{kind=approval.opened}`；`lru_rpc.go` 的 `host.approval.open/closed` 改走它 |
| ② | `host.approval.open` **无生产接线**；`ApprovalBroker.SetObserver` 只有单槽位（已被 GUI 记账占用） | `backend/limit/approval/broker.go: AddObserver`（叠加面，槽位语义不变）+ `boot/sessiond_approval.go: wireApprovalReporter`（注册后接线，只报本会话） |
| ③ | hub 重启后待批投影**重建不出来**（`ApprovalEventPayload` 只带 `DecisionID`） | `contract/hub/hostevents.go`：载荷新增**可选** `interaction`；`contract/hub/timeline.go: BusyFacts.Prompts`；`busy_restore.go` 重建时 `noteInteractionPrompt`；`ProtoVersion 2→3` |

## 契约变更（只加不删）

- `ApprovalEventPayload` 新增 `interaction *InteractionView`（`json:"interaction,omitempty"`）。
  - **为什么要升版**：这个字段是跨进程事实的一部分。旧板子读不懂它 → 待批卡"在但没选项"，
    比直接拒绝更难查。所以版本必须逐字相等，旧客户端握手一律 `VERSION_UNSUPPORTED`。
  - **缺席不是错误**：老宿主的旧数据只剩"这笔在等人"，读面必须如实显示投影缺失
    （`BusyFacts.Approvals` 有、`BusyFacts.Prompts` 没有）。
- `ProtoVersion = 3`：单一声明点仍是 `contract/hub/version.go`（`TestProtoVersionSingleDeclarationSite`）。
- 方法名、帧头、身份、13 个错误码**零改动**。

## 观察面叠层（不是替换）

```
broker.Request / Resolve / ResolveAllFor / Shutdown / remove
  → fanoutApproval（锁外）
      → 主槽位 observer      ← GUI 记账（SetObserver，语义完全不变）
      → observers...        ← hub 记账（AddObserver，宿主上报口）
  没有观察面时仍退回 events 广播（既有行为）
```

`SetObserver` 换主槽位不会摘掉叠加面（GUI 会话切换要能换）。叠加面无撤销：
观察面与 broker 同生命周期，需要"只管自己那部分"的一方自己在回调里过滤
（`wireApprovalReporter` 就是按 `sessionID` 过滤，跨会话上报会把 A 的卡画到 B 上）。

## 判据读数（本机，`-count=1`）

```
$ go test ./test/ -run TestApprovalOpenedReachesDriverAsPush -v
  推送帧 method=event session=sess-push seq=1 → payload.kind=approval.opened（跳过 1 帧非目标）
  驱动侧只靠推送就拿到待批卡：decision=dec-push-1 question="允许写主工作区吗？" risk=high options=[approve,deny] tool=bash
  推送帧 method=event session=sess-push seq=2 → payload.kind=approval.closed（跳过 0 帧非目标）
  结案也走推送：decision=dec-push-1 option=approve
ok  github.com/RedHuang-0622/seelex/test

$ go test ./test/ -run TestApprovalProjectionRebuiltAfterHubRestart -v
  重启前 session.snapshot → interaction{id=dec-restart-1 question="允许删除临时目录吗？" risk=medium options=2}
  重启后 session.snapshot → interaction{id=dec-restart-1 question="允许删除临时目录吗？" risk=medium options=[approve,deny]}
  board.state.busy_restore → ran=true journal=true sessions=1 approvals=1 prompts=1
  重启后会话 state="dormant"（无活宿主 → dormant；待决项照旧在快照里）
ok  github.com/RedHuang-0622/seelex/test

$ go test ./backend/limit/approval/ -run 'TestObserversLayerOnTopOfSingleSlot|TestSetObserverKeepsSingleSlot' -v
  GUI 记账收到 open：decision=dec-layer-1 question="允许写主工作区吗？" options=2
  hub 记账收到 open：decision=dec-layer-1 question="允许写主工作区吗？" options=2
  GUI 记账 收到 close：decision=dec-layer-1 interaction=nil，累计 2 次
  hub 记账 收到 close：decision=dec-layer-1 interaction=nil，累计 2 次
  换主槽位后：旧槽位=0 次、新槽位=1 次、叠加面=1 次
ok  github.com/RedHuang-0622/seelex/backend/limit/approval

$ go test ./boot/ -run TestWireApprovalReporter -v
  host.approval.open ← decision=dec-wire-1 question="允许写主工作区吗？" risk=high options=2 tool=bash
  host.approval.closed ← decision=dec-wire-1（累计上报 2 条：GUI 记账 2 次）
  sess-other 的待批 500ms 内零上报（归属过滤生效）
ok  github.com/RedHuang-0622/seelex/boot

$ go test ./contract/hub/ -run 'TestProtoVersion|TestApprovalPayload|TestReadMethods' -v
ok  github.com/RedHuang-0622/seelex/contract/hub
  （v1 与 v2 帧都得到 ErrVersionMismatch + VERSION_UNSUPPORTED 语义；v3 帧正常）

$ go test ./application/hub/server/ -run TestHelloRejectsWrongProtoVersion -v
  旧客户端(v2) hello → VERSION_UNSUPPORTED；当前协议 v3
ok  github.com/RedHuang-0622/seelex/application/hub/server

$ go build ./... = 0 · go build -tags gui ./... = 0 · go vet ./contract/... ./application/hub/... = 0
$ go test ./contract/hub/ ./application/hub/... ./backend/limit/approval/ ./boot/ ./driver/... -count=1
ok  github.com/RedHuang-0622/seelex/contract/hub
ok  github.com/RedHuang-0622/seelex/application/hub
ok  github.com/RedHuang-0622/seelex/application/hub/server
ok  github.com/RedHuang-0622/seelex/backend/limit/approval
ok  github.com/RedHuang-0622/seelex/boot
```

## 明确没做的（留给兄弟项，别当成漏项）

- **孤儿审批的人工处置口**属于 `wi-p5-orphan`：本轮只保证"重启后仍可见 + 投影可重建"，
  **刻意不做自动结案**——把人的裁决替人做了是更严重的错误。
- 结案的观察面通知**不带选项内容**（观察面形状只有 `(sessionID, requestID, interaction)`）。
  选的是哪个选项由裁决路径自己报：`interaction.answer` → `host.resolve` → 宿主解析后回
  `host.approval.closed{option_id}`。不在这里补一份"猜测的选项"。
- 驱动侧未加 `ApprovalView` 便捷结构：`event` 推送的 `HostEventView.Payload` 已经是
  `ApprovalEventPayload` 的逐字 JSON，再造一个形状等于第二份真相。

## 已知红灯（接手时就在，不是本轮引入）

- `contract`: `TestBM005` —— `backend/engine/assemble/runtime_tool_epoch.go` 未登记迁移归属
  （由 `6a118560` 引入）。
- `test`: `TestInfraImportsStayOutOfBusinessLayers` —— `infra/hub/main.go` import `kernel/limit`
  （由 `d4c2238a`，P4 `wi-p4-driver-read` 引入）。
