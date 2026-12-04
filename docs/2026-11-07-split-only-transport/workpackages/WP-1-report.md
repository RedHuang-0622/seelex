# WP-1 执行报告：提交链身份贯通（G1b）

> 执行器：opencode（glm-5.3-flash-free）｜2026-11-08｜状态：**未实施，按包契约第 11.8 条停标**
> 结论先行：完整工作包无法在本文档 §5『文件面』宣布的车道内闭环。提交链宿主侧的**唯一**身份丢失点在
> `boot/sessiondapp/sessiond_host.go`（`TurnRunner` 接口声明 + `runTurn` 调用点），该文件**不在文件面内**。
> 按本包头部契约（"遇到…契约跨包变化立即停止并在交付里报告"）与调度纪律（"交叉即冲突，先停后报"），未改任何生产代码。

## 1. 首次失败证据（红测输出）+ 修复后结果

红测（已执行，跑完即删临时文件 `gui/wp1_red_tmp_test.go`，不留红测污染并行车道）：

```text
--- FAIL: TestWP1RedSubmitToSessionWithImagesReceiptPassesThroughFrontendClientMsgID (0.00s)
    wp1_red_tmp_test.go:44: 第 1 条 turn.on 的 ClientMsgID = "seelex-gui:turn:a9e174f8db252222:1"，
        前端传入 "submit-e2e1f5b0"（被中间层改写/重造）

FAIL    github.com/RedHuang-0622/seelex/gui
```

用例内容（驱动 `SubmitToSessionWithImagesReceipt` 两次同文提交、断言 `turn.on` 逐字透传前端 id）：

```go
for want, id := range []string{"submit-e2e1f5b0", "submit-77aa9e21"} {
    if got := turns.started[want].ClientMsgID; got != id {
        t.Fatalf("第 %d 条 turn.on 的 ClientMsgID = %q，前端传入 %q（被中间层改写/重造）", want+1, got, id)
    }
}
```

**修复后结果：无**。红测目前只有 GUI 腿可修绿；§5 的红测判据"同会话两条同文提交 → 两个不同 ClientMsgID
**到达宿主**"需要宿主腿（§2 阻塞项）才能转绿——只修 GUI 腿会留下一条**永远红**的判据与一条死管道
（`RunHostTurn` 增参却无任何上游喂 id），故整包停标，不留半成品。

## 2. 阻塞项（停标原因）

### 2.1 文件面缺口：宿主侧唯一丢失点不在车道内

提交链逐格核对结果：

| 腿 | 现状 | 需变更文件 | 在文件面内？ |
|---|---|---|---|
| ① GUI → hubclient（turn.on） | 前端 id 被丢弃：`gui/driver_deps.go:1091` 调 `startTurn` 时不透传 receipt 的 `clientMsgID`，`:1108-1109` 用 `nextClientMsgID("turn")` 重造（红测已证）；另一支：split GUI 的 `SessionSubmit` 是 `hubclient.Client` 本尊（`boot/frontendapp/driver_ports.go:311`、`entry/split_frontend_gui.go:208`），未实现 `SessionReceiptSubmitter`，桥面回退到 `SubmitToSessionWithImages` → `driver/hubclient/workspace.go:324-330` 静态 `sessionID+":submit"` | `driver/hubclient/workspace.go`、`gui/driver_deps.go` | ✅ 在面内 |
| ② hub 板 | `handleTurnOn` 已按 `client_msg_id` 幂等并把 id 带进 `DeliverTurn`（`application/hub/server/hostlink.go:225-237,294-317`）；`HostDeliverParams.ClientMsgID` 已存在（`contract/hub/hostevents.go:236`） | 无 | —（无需改） |
| ③ 宿主 → 回合入口 | `boot/sessiondapp/sessiond_host.go:589-616`（`runTurn`）**手里有** `params.ClientMsgID` 却不传：`:608` 调 `h.opts.Turn.RunTurn(ctx, sessionID, turnID, params.Input.Text, emit)`；`TurnRunner` 接口（`sessiond_host.go:38-40`）没有身份参数 | `boot/sessiondapp/sessiond_host.go`（接口 1 处 + `runTurn` 调用点 1 处）、`boot/sessiondapp/sessiond_assembly.go`（`HostTurnApplication` :94-100 与 `EngineTurnRunner.RunTurn` :104）、`application/assembly/host_turn.go` | ❌ **`sessiond_host.go` 不在面内** |

即使只改面内三个 Go 文件，③ 的 id 仍然断在 `runTurn` 调用点，`RunHostTurn` 的 **Request.ClientMsgIDs 恒为空**：
- "同文第二次被当重放烧掉"的病灶在**板侧幂等表**（腿②），腿①修完后该症状确实会消失；
- 但**"收件人签收回执对账"**（`Request.ClientMsgIDs` → 用户行 `client_msg_ids`，WP-2 消费的身份来源）依赖腿③，
  缺了它 WP-1 §1 的目标（"从 GUI 一路走到宿主回合入口"）只完成一半。

### 2.2 契约跨包变化（连带改动超出面）

`TurnRunner.RunTurn` 增身份参数会把签名同步波及（全部在 `boot/sessiondapp` 与 `application/assembly/integration`，均不在文件面）：

| 文件:行 | 改动 |
|---|---|
| `boot/sessiondapp/sessiond_host.go:38-40` | `TurnRunner` 接口 `RunTurn` 增 `clientMsgIDs []string`（可空，中间层不改写） |
| `boot/sessiondapp/sessiond_host.go:608` | `runTurn` 调用点把 `params.ClientMsgID` 塞进（单元素切片；`RunDeliveredTurn`（:559-567）自起回合无 id，留空走缺席语义，不宿主侧重造） |
| `boot/sessiondapp/sessiond_record.go:432` | `subsessionRecordTurnRunner` 透传 |
| `boot/sessiondapp/sessiond_teammate.go:250` | `TeammateTurnRunner` 透传（先经 Inner） |
| `boot/sessiondapp/subsession_scene_tool_events.go:54` | `subsessionSceneTurnRunner` 透传 |
| `boot/sessiondapp/integration/subsession_parent_register_test.go:74` | `recordingTurnRunner` 假身同步 |
| `boot/sessiondapp/subsession_scene_tool_events_test.go:34`、`sessiond_record_test.go:240` | 假身/调用点同步 |
| `application/assembly/integration/host_turn_test.go:18,57,102`、`host_turn_projection_once_test.go:57` | `RunHostTurn` 增参后调用点同步（也可按 §4 "或 Request 直传"新增带 id 变体并钉唯一实现，避免双路径） |
| 模块 README（`boot/sessiondapp/README.md` 既有未提交 diff 之上需再增身份段） | AGENTS §5.4 文档同步义务 |

### 2.3 工作树现状（冻结纪律要求记录的去留）

`git status` 显示仓库内有 **49 个未提交改动文件**，与本包相关且**均未被我触碰**：

- `boot/sessiondapp/sessiond_assembly.go`：已有"冷启动分段探针"（probeOut/probeStage）未提交 diff——地理上与本包要改的 `EngineTurnRunner.RunTurn` / `HostTurnApplication` 接口区相邻但**不重叠**；重派发时可直接在其上继续，无回滚需求。
- `contract/dto/queue_item.go`、`application/conversation/queue.go` 等：G1a（M1 已完成、未 commit）的生产面。
- `gui/frontend/dist/*` 多文件：疑为 WP-2 并行车道的在途改动（README 派发记录显示 WP-2 同 Wave 同时运行）——这正是"先停后报"而不是"顺手扩面"的直接原因。

## 3. 变更文件清单（文件:行 → 改了什么）

**无**（生产代码零改动；仅创建并删除了一条临时红测，工作树已恢复原状）。

## 4. 契约核对表（WP §4 逐行）

| 契约 | 核对结果 |
|---|---|
| `application/conversation.Request.ClientMsgIDs` 勿动、从提交链一路填进来 | ✅ 已读：类型与 `WithClientMsgIDs` 就绪（`application/conversation/request.go:17-74`），`turn_start.go:243-244` 取尾 id；**待宿主腿打通后自然生效** |
| `RunHostTurn` 签名增参（或 Request 直传），boot/sessiondapp 调用方同步 | ⚠️ 可行；但上游喂点（`sessiond_host.go`）不在面内，见 §2.1 |
| `boot/sessiondapp` `HostTurnApplication` 接口增参 | ⚠️ 同上；接口唯一实现确为 `assembly.Service`（已核对 `RunHostTurn` 的落点 `application/assembly/host_turn.go:13`） |
| hubclient p4 提交参数取调用方 id、删静态值、缺省回退并打点 | ✅ 设计在面内可行：建议给 `Client` 增 `SubmitToSessionWithImagesReceipt`（结构上达成 `gui.SessionReceiptSubmitter`，split GUI 桥断言处自动透传），静态 `sessionID+":submit"`（p4.go:330）保留为空 id 时的回退并打点；勿改 `port.SessionSubmitter` 双方法面（否则翻出 monoapp/其他车道） |
| gui `startTurn` 透传前端 id、不再重新生成 | ✅ 红测已证病灶；修法：`startTurn` 增 `clientMsgID` 参数、`TurnRequest{ClientMsgID: clientMsgID}`；遗留无 id 调用方（sigil 提交）按 p4 同款"缺省回退 + 打点"，避免把幂等键整个丢掉 |

## 5. 删除/合并清单（静态 id 判据删除位置）

未实施。静态 id 的唯一产生点仍为 `driver/hubclient/workspace.go:330`（`sessionID + ":submit"`）；重派发时该处改
"取调用方 id，缺省回退 + 打点"，同时删除 `nextClientMsgID("turn")` 在**带前端 id 提交路径**上的重造调用
（`gui/driver_deps.go:1108-1109`；`turn.off`/`interaction.answer` 的重造不在本包语义内，勿动）。

## 6. 验证命令执行情况

```text
已跑：go test ./gui/ -run TestWP1Red… -count=1       → 红（预期失败证据）
未跑：gofmt / build / vet / 全量 test                → 生产代码零改动，跑巡省略；
                                                     临时测试文件删除后 gui 包已回到基线状态
```

## 7. 阻塞与未触碰文件

1. **阻塞（唯一硬阻塞）**：`boot/sessiondapp/sessiond_host.go` 不在文件面，却是宿主腿（腿③）的全部丢失点；
   连带 3 个装饰实现 + 2..3 个测试假身 + `application/assembly/integration` 4 处调用点（§2.2 清单）。
2. **调度建议**：把上述 §2.2 的文件并入 WP-1 文件面（与 WP-2/WP-3 车道均不相交——WP-3 红线只碰 monoapp/宽接口，WP-2 只碰 `gui/frontend/dist`），随后原 WP 内容可按本报告 §4 的修法一波流重放。
3. **未触碰**：全部生产文件、全部未提交改动（含 WP-2 疑似在途的 `gui/frontend/dist/*` 与 G1a 的 `contract/dto/queue_item.go`）、`boot/monoapp`、`driver/hubclient/mono_only.go`、`application/hub`（板侧幂等表语义未动）。
4. **§8 预警项**：`contract/hub.TurnStartedPayload` 无 client id 字段，`turn.started` 推送只带 turn_id/input——前端若想用 raw 帧对账仍需走 WP-2 的"id 可能缺席"路径；对齐问题超出本包，仅记录不扩面。
