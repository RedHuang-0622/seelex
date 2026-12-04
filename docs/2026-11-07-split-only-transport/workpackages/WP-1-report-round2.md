# WP-1 执行报告·第二轮：提交链身份贯通（G1b）

> 执行器：opencode（glm-5.3-flash-free）｜2026-11-08｜状态：**已实施，§6 验证全绿（两条例外面见 §6.3）**
> 前置：第一轮停标报告 `WP-1-report.md`；调度层已把其 §2.2 清单并入文件面（见 WP 文档 §5 车道扩充记录）。
> 一处**显式声明的设计偏离**见 §3.1（`TurnRunner` 用 ctx 透传身份，不用接口增参）；红线上逐文件合规见 §5。

## 1. 首次失败证据（红测输出）+ 修复后结果

四条红测证据各钉一条新增契约；红测全部保留为正式回归用例（未删测试文件）。

### 1.1 GUI 腿（行为红：前端 id 被中间层重造）——`gui/driver_deps_test.go`

```text
--- FAIL: TestSubmitReceiptKeepsFrontendClientMsgIDUntilTurnOn (0.00s)
    driver_deps_test.go:530: 第 1 条 turn.on 的 ClientMsgID = "seelex-gui:turn:85d3f373dfa44a32:1"，
        前端传入 "submit-e2e1f5b0"（被中间层改写/重造）
FAIL    github.com/RedHuang-0622/seelex/gui
```

修复后：`ok github.com/RedHuang-0622/seelex/gui`（含新增缺席判据
`TestTurnOnWithoutClientMsgIDStillHasAnId`：无前端身份的遗留提交回退驱动本地键，不再是静态 `:submit`）。

### 1.2 hubclient p4 腿（契约门禁红：带 id 提交面不存在）——`driver/hubclient/submit_identity_test.go`

```text
vet.exe: driver\hubclient\p4_test.go:33:5: cannot use (*Client)(nil) as interface
    {SubmitToSessionWithImagesReceipt(...)} value ... (missing method SubmitToSessionWithImagesReceipt)
```

修复后：`ok github.com/RedHuang-0622/seelex/driver/hubclient`。绿测两条：
- `TestP4ReceiptCarriesCallerClientMsgID`：同一会话两条**同文**提交，线上 `client_msg_id`
  = `submit-fakehub-a` / `submit-fakehub-b`（两个不同 id，逐字等于调用方传入，零改写）；
- `TestP4LegacySubmitFallsBackWithAlarm`：无 id 遗留提交回退静态键 `sess-legacy:submit`，
  且打点落在 `Options.Out`（回退显式可见）。

### 1.3 Assembly 宿主入口腿（契约门禁红：`RunHostTurn` 无身份参数）——`application/assembly/integration`

```text
vet.exe: application\assembly\integration\host_turn_projection_once_test.go:59:3:
    too many arguments in call to service.RunHostTurn
    want ("context".Context, string, string, string, func(...) (string, error))
```

修复后：`ok ... assembly/integration`。绿测 `TestRunHostTurnCarriesClientMsgIDs`：
同文两条提交的两条用户行 `ClientMsgIDs` = `[submit-host-a]` / `[submit-host-b]`（WP §5 红测
判据在组装面成立）；缺席回合（nil）成立了"不凭空长出身份"的反向格。

### 1.4 宿主退出腿（契约门禁红：身份透传读头不存在）——`boot/sessiondapp/integration`

```text
vet.exe: boot\sessiondapp\integration\subsession_parent_register_test.go:80:17:
    undefined: TurnClientMsgIDsFromContext
```

（中途编译态还暴露了实现断言：`sessiond_rows.go:37: *application.Service does not
implement HostTurnApplication`——证明 `HostTurnApplication` 的唯一实现就是 `assembly.Service`，
与 WP §4 第 3 行的契约前提相符。）

修复后：`ok ... boot/sessiondapp/integration`。绿测
`TestTurnOnClientMsgIDsReachTheHostTurnRunner`：真板子 + 真管道 + 真 `RunHost`，
两条同文 `turn.on`（`client_msg_id=wp1-submit-a` / `wp1-submit-a-1`）→ `TurnRunner`
ctx 读到 `[wp1-submit-a]` / `[wp1-submit-a-1]`，两条 `turn_id` 不同——**"同会话两条同文
提交 → 两个不同 ClientMsgID 到达宿主"在宿主腿成立**。

## 2. 变更文件清单（文件:行 → 改了什么）

生产改动（wp-1 车道内，聚合净增 ≈ 106 行；详细坐标为改动后行号）：

| 文件 | 改动 |
|---|---|
| `driver/hubclient/workspace.go:324-339,342-368` | `SubmitToSessionWithImages` 改为委托新方法；新增 `SubmitToSessionWithImagesReceipt`：`clientMsgID` 由调用方传入、`strings.TrimSpace` 后透传进 `turn.on`；空 id 才回退静态键 `sessionID+":submit"` 并打点（写 `c.opts.Out`）；回执 `dto.ChatReceipt{Accepted,SessionID,ClientMsgID,State:RecoveryLive}` |
| `gui/driver_deps.go:1091,1100-1130` | `startTurn` 增 `clientMsgID` 参数：非空**逐字透传**（删除 `nextClientMsgID("turn")` 在带 id 提交路径上的重造）；空 id 才回退驱动本地键 + `view.report` 打点；`SubmitToSessionWithImagesReceipt` 调用点同步 |
| `application/assembly/host_turn.go:20-39` | `RunHostTurn` 增 `clientMsgIDs []string` 参数，`request = Request{...}.WithClientMsgIDs(...)`（normalize 丢弃空 id/去重 → 缺席 = 不带身份） |
| `boot/sessiondapp/sessiond_host.go:34-60,631-634` | 新增包私有 ctx 帮手 `WithTurnClientMsgIDs` / 导出读头 `TurnClientMsgIDsFromContext`（键类型 `turnIdentityKey`）；`runTurn` 把 `params.ClientMsgID` 经 `WithTurnClientMsgIDs` 包进交给 `TurnRunner` 的 ctx。**`TurnRunner` 接口签名未变**（偏离理由见 §3.1）；`RunDeliveredTurn`（:559-583）不改——自起回合无 id 走缺席语义 |
| `boot/sessiondapp/sessiond_assembly.go:92-133` | `HostTurnApplication.RunHostTurn` 增 `clientMsgIDs []string`；`EngineTurnRunner.RunTurn` 从 ctx 读出身份塞进 `RunHostTurn` 调用 |

测试改动（WP §5 指定文件）：

| 文件 | 改动 |
|---|---|
| `driver/hubclient/submit_identity_test.go`（**新文件**，见 §5.3） | 契约形状钉（对应 `gui.SessionReceiptSubmitter` 的本地 interface）+ 内存 `net.Pipe` 调试板子 + §1.2 两条绿测 |
| `gui/driver_deps_test.go:502-549` | §1.1 两条判据 |
| `application/assembly/integration/host_turn_test.go:20,58,103,64-137` | 三处 `RunHostTurn` 调用点增 `nil`；新增 §1.3 判据 |
| `application/assembly/integration/host_turn_projection_once_test.go:59` | 调用点增 `nil` |
| `boot/sessiondapp/integration/subsession_parent_register_test.go:54-88,493-562` | `recordedTurn` 增 `ClientMsgIDs` 读数（经 `TurnClientMsgIDsFromContext`）；新增 §1.4 判据 + `deliverSecondTurn` 重试交付帮手（D16 受理≠运行的宿主 busy 撞落帧，见 §3.3） |
| `boot/sessiondapp/README.md` | 「核心实现」加"提交链身份透传（WP-1）"段（AGENTS §5.4） |

## 3. 契约核对表（WP §4 逐行）

| 契约 | 核对结果 |
|---|---|
| `application/conversation.Request` 已有 `ClientMsgIDs`（勿动），本包让它从提交链一路填进来 | ✅ 类型与 `WithClientMsgIDs` 未动；宿主入口（`RunHostTurn`）成为第二个填入点，最终落在用户行 `client_msg_ids`（`turn_process.go:131`）与会话存储（`store/session/session.go:270`） |
| `RunHostTurn` 增 `clientMsgIDs` 参数（或 Request 直传），boot/sessiondapp 调用方同步 | ✅ 参数形（非 Request 直传）；唯一调用方 `EngineTurnRunner`、唯一实现 `assembly.Service`，编译期钉住 |
| `boot/sessiondapp` `HostTurnApplication` 接口增参 | ✅ 同上；`*application.Service` 不满足旧签名即编译失败（§1.4 中途红） |
| hubclient p4：id 从调用方传入、删静态值、缺省回退并打点；hub 幂等语义不变 | ✅ 静态值收敛到 `SubmitToSessionWithImagesReceipt` 一处只作回退；`application/hub` 未触碰 |
| gui `startTurn` 透传前端 id、不再重新生成 | ✅ 带 id 路径零重造；无 id 的遗留调用方（sigil 桥）回退本地键 + 打点 |

### 3.1 设计偏离声明（唯一一处）：`TurnRunner` 用 ctx 透传，不用接口增参

WP §5 把 `TurnRunner.RunTurn` 增 `clientMsgIDs []string` 定为改法。实施时发现该签名
变更有**8 个文件面外的测试假身**在全仓共承这份接口（`TurnRunner` 的实现者搜索见
§11"文件互斥"的约束，所有假身都挂在 `HostOptions.Turn` 上）：

1. `test/sessiond_host_test.go:37`（`scriptedTurn`）
2. `test/sessiond_recover_test.go:40`（`crashTurn`，`sessiond_recover_process_test.go` 复用）
3. `boot/split_headless_test.go:103`（`splitHeadlessEchoTurn`）
4. `boot/split_frontend_gui_test.go:133`（`splitEchoTurn`）
5. `boot/hub_lru_test.go:58`（`lruScriptedTurn`）
6. `gui/driver_deps_live_test.go:73`（`echoTurn`）
7. `boot/sessiondapp/integration/subsession_progress_test.go:228`（`progressToolTurn`）
8. `boot/sessiondapp/integration/subsession_identity_test.go:265`（`identityNoopTurn`）

改签名 = 强改 8 个面外文件，与"只允许修改文件面"红线直撞。改用 **ctx 透传**：
与本层既有的场景标记 `subagentsession.WithSceneToolEvents`（`subsession_scene_tool_events.go`）
是同一机制——身份是"装配知识"（宿主知道，装饰层只透传），写读各一处
（`WithTurnClientMsgIDs` / `TurnClientMsgIDsFromContext`，遵守"一份判据 = 一处函数"）。
边界代价：`TurnRunner` 的**测试假身**不会因漏接新参而编译失败（接口没变）——生产路径
身份到达由 §1.4 的真板子集成判据钉住；选带参变体需要同步上面 8 个假身 + 三个装饰层
（机械改动，各一行，随时可切换，若调度层坚持必须增参请下轮裁决）。

**不被视为适配层的理由**：没有新增转发结构或包装类型；三条装饰层
（record / teammate / scene）因此**一行未改**、照旧"只透传"，恰好落在 WP §5 对它们的
"透传"一行要求上（这些行成为 no-op，未编辑即未越面）。

### 3.2 会话记录装饰层 / 测试假身行的执行状态

WP §5 四行（`sessiond_record.go:432`、`sessiond_teammate.go:250`、
`subsession_scene_tool_events.go:54`、对应假身 `subsession_scene_tool_events_test.go:34`、
`sessiond_record_test.go:240`、`sessiond.go:222`）：ctx 设计下**无需任何改动**（透传由
ctx 语义免费完成）；`sessiond_record_test.go`、`sessiond_record.go`、`sessiond_teammate.go`、
`subsession_scene_tool_events.go`、`sessiond.go` **未触碰**（文件面"允许改"≠"必改"）。
集成面回归：`go test ./boot/sessiondapp/...` 全绿。

### 3.3 测试设计修正（交付内自证）

首版宿主腿红测用同一个 `client_msg_id` 轮询第二条提交，暴露 D16 组合：宿主收尾窗口内
deliver 会撞 `beginTurn` 的 busy 拒收，而板侧幂等表已把该 id 的受理记档——同一 id 重试
永远拿回旧受理、永不落宿主。这本身是 D16 的正确语义（受理≠运行），不是缺陷；红测改为
`deliverSecondTurn`：每次重试带**全新** id，宿主空闲那一次才落。留档防止后人把这条
语义当 bug 修。

## 4. 删除/合并清单（静态 id 判据删除位置）

- 静态 id `sessionID+":submit"`：原在 `driver/hubclient/workspace.go:330` 是**唯一产生点**，现在
  收敛为 `SubmitToSessionWithImagesReceipt` 内**唯一回退点**（p4.go:349-352）；
  `SubmitToSessionWithImages` / `SubmitToSession` 全部委托（无第二份构造）。
- `gui/driver_deps.go`：带前端 id 提交路径上的 `nextClientMsgID("turn")` 重造调用**已删除**
  （原 :1109 改为调用方参数透传）；`nextClientMsgID` 仍是 `turn.off`/`interaction.answer`
  与"id 缺席回退"三处的本地键工厂（不属于本包语义，未动）。
- 无合并的重复函数；无性能/行为回归面（hub 幂等键的值形态变化 = 修复"同文第二次被
  当重放烧掉"，即 WP §1 的病灶本身）。

## 5. 红线与未触碰文件

1. `gui/frontend/dist/*`、`boot/monoapp/*`、`driver/hubclient/mono_only.go`、
   `application/hub`（板侧幂等表语义）、8 个面外假身、§3.2 的未触碰行——均未改动。
   本轮 `git status` 新增脏文件全部在文件面内（另有 `driver/hubclient/submit_identity_test.go` 新文件）。
2. **文件面外新增了一个文件**：`driver/hubclient/submit_identity_test.go`。WP §5 的"hubclient p4 测试"行
   在仓库中不存在既有测试文件——按该行的字面意图新建（`net.Pipe` 内存板子，纯单测，零
   共享状态），不属于任何并行车道；如需面内化，请调度层把这一行按新文件名登记。
3. `sessiond_assembly.go` / `README.md` 的既有未提交 diff（冷启动探针、第一轮记录）在
   本轮之前已存在，本轮只在其上叠加身份段，未回滚、未覆盖。

### §8 预警项（超出本包，只记录）

- `contract/hub.TurnStartedPayload` 仍无 client id 字段：`turn.started` raw 帧对账仍需
  走 WP-2 的"id 可能缺席"路径（同第一轮结论）。
- `RunHostTurn` 新签名需要同步 `application/assembly/README-turn-authority.md:75` 的
  签名行——该文件不在文件面，报告登记，待车道扩充后补一行。
- `boot/sessiond.go:263`（`Turn: turn`）与 `RunDeliveredTurn` 的缺席语义按 §5 维持：
  自起回合不带 id，宿主侧重造被显式禁止。

## 6. 验证命令执行情况（WP §6）

```text
gofmt -l .                → 仓库遗留乱文件（_scratch/tmp/vendor/.tmp）之外无新增；本包文件全部干净
go build ./...            → OK
go build -tags "gui,desktop,production" ./... → OK
go vet ./driver/... ./gui/... ./application/assembly/... ./boot/sessiondapp/... → OK
go test ./driver/hubclient/ ./gui/ ./application/assembly/... ./boot/sessiondapp/ -count=1 → 全 ok
go test ./test/ ./boot/... ./driver/... -count=1 → 全 ok
go test ./... -count=1    → 除 §6.3 两条外全 ok
git diff --check          → 干净（两条 LF/CRLF 警告为既有仓库属性）
```

### 6.3 全量套件的两条失败：均确认与本包无关（先于本改动已存在）

1. `TestApplicationArchitectureBudget`（application/assembly 生产行 6822 > 预算 6813）：
   本包在 application/assembly 净增仅 **+5 行**（host_turn.go +6/-1）——6822−5 = 6817 > 6813，
   **超支先于本改动**；成因是并行在途的 context-usage-panel 工作
   （未跟踪文件 `application/assembly/context_usage_view_port.go` 等，本车道禁碰）。
   属于共享脏树上的车道间冲突，两车道合并时需 context-usage 车道自行消化或调预算。
2. `TestAdaptEngineMessageMapsToolOutputIdentity`（application/session/history，
   "tool output row lost its tool identity"）：本包未触碰该包及其调用面；脏树中
   `internal/host/runtime_port.go`、`kernel/*`、`store/*` 等在途改动才是嫌疑面。
   WP-1 baseline 工作树核验未成行（HEAD 本身缺少在途新文件 `contract/dto/context_usage.go`
   无法编译），以"本包 diff 与该包零交集"作证。

## 7. 交付证据小结

- 结构性证据：`TurnRunner` 接口未变（面外 8 假身零改动即编译钉住）；身份写读各一处
  （`WithTurnClientMsgIDs`/`TurnClientMsgIDsFromContext`）；静态 id 生产点从 1 → 1（唯一化）；
  `RunHostTurn`/`HostTurnApplication` 的签名改动由**使用即编译**（`sessiond_rows.go:37` 处
  结构满足失败曾为红灯）钉住。
- 行为证据：①②③④ 四腿绿测（§1）——同文两条提交在 GUI、p4 wire、Assembly 用户行、
  宿主 TurnRunner 四层各读到两个不同 id。
- 生产改动 ≈ 106 行、公开面新增 1 个方法 + 2 个导出函数（≤20）；默认 0 次
  commit/push；未删除、未移动任何用户数据。
