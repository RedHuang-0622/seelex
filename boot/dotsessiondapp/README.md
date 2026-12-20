# boot/dotsessiondapp：Dot 单二进制组合根

## 生态位

`boot/dotsessiondapp` 是 `seelex-dot-sessiond`（Dot 纯聊天管家宿主，v30 D8/S15）的
**单二进制专用组合根**：它把 Dot 专属工具面、同室多 Dot 人设切换、群聊静默期归并和
Dream 主观摘要刷新接到共享宿主内核 `boot/sessiondapp.RunSessiond` 上。

主要调用方是薄壳入口 [`infra/dot-sessiond`](../../infra/dot-sessiond/)（只解析 flag、
守 `--role` 单闸、走 `--version` / `--health`）。依赖同型先例：
`boot/supervisorapp` + `infra/gui`（GUI 瘦身）——产品专属装配留在 boot，infra 只做
解析/装配/Run（[`docs/arch/infra-binaries-and-entries.md`](../../docs/arch/infra-binaries-and-entries.md) §0/§2）。

## 职责与非职责

职责：

- 导出 `Options` / `Run`：把入口解析出的 dot-session 参数交给
  `sessiondapp.RunSessiond`，并把 `DotMasterHook` / `DotDigestRefresher` 作为装配的
  一部分接好（入口不再引用这两个注入点）。
- 注册 Dot 管家工具（`im_send` / `media_parse` / `dot_*` / 会话读面），包上人设切换
  装饰层（`dotPersonaTurnRunner`）与静默期归并层（`pendingMergeTurnRunner`）。
- 提供 Dream 周期尾的 `store/dot` 主观所有权摘要刷新（`RefreshDotOwnershipDigests`）。
- 提供 `--help` 文案（`Usage`），与旧入口逐字一致。

非职责：

- 不拥有宿主主循环、注册、租约、epoch、回合执行与收尸——全部在 `boot/sessiondapp`。
- 不维护纯管家工具白名单词表：白名单唯一事实源是
  `boot/sessiondapp/dot_steward_contract.go`（`dotStewardToolWhitelist` +
  `ApplyDotStewardToolWhitelist`），本包只在注册面上装配。
- 不 import `infra/`、`application/hub/server`、GUI/TUI/headless；不解析 flag。

## 文件结构

| 文件 | 职责 |
|---|---|
| `run.go` | `Options` / `Run` / `Usage`：单二进制入口面，接 `DotMasterHook` 与 `DotDigestRefresher`。 |
| `dot_hook.go` | `dotMasterHook`：注册工具后依次包 `dotPersonaTurnRunner`（有数据根与 Router 时）与 `pendingMergeTurnRunner`（有数据根时）。 |
| `dot_dream.go` | Dream 摘要刷新链：读 `store/dream` 已处理会话，写回 `store/dot` 的 ownership digest（有界 1200 rune）。 |
| `dot_transcript.go` | `routerDotChatTranscriptReader`：把会话 Router 的读写面适配成 `dotchat.TranscriptReader`。 |
| `sessiond_dot_tools.go` | Dot master 专属工具面：`im_send`（走 application.event 隧道）与 `media_parse`；`registerDotTools` 是注册总入口。 |
| `sessiond_dot_pending.go` | 群聊静默期归并：回合首步 Drain `pending_context.jsonl` 拼进输入（幂等）。 |
| `sessiond_dot_persona.go` | 同室多 Dot 人设切换：按有序 `WakeDots` 逐棒切人设、重投影、协商接力（`maxDotRelayLegs` 封顶）。 |
| `sessiond_dot_roster.go` | `dot_roster` 公共职责名录工具（只读，走工具结果通道）。 |
| `sessiond_dot_summon.go` | `dot_summon` 与懒拨号上行链 `stewardBoardLink`（Kind=dot-steward）。 |
| `sessiond_dot_dispatch.go` | 任务派发四工具：`dot_task_board` / `dot_dispatch_workers` / `dot_cancel_dispatch` / `dot_resume_worker`。 |
| `dot_dispatch_ledger.go` | B7 派工账本端口：`registry.ChildSessions` 的 dot 实现（List / Spawn / Send / Output / Stop / Close），以及 `job_send` 与 `dot_resume_worker` 共用的 `sendDispatchWorkerCommand`。 |
| `*_test.go` | 工具面、归并与接力的判据用例；`*_live_test.go` 需显式环境变量才跑，缺省 skip。 |

## 核心实现

- `Run(opts)` 是唯一装配点：把 `Options` 映射成 `sessiondapp.SessiondOptions`，注入
  `DotMasterHook: dotMasterHook` 与 `DotDigestRefresher: refreshDotOwnershipDigestsHook`。
- 装饰顺序即行为：`dotPersonaTurnRunner` 先包（人设/投影/接力），
  `pendingMergeTurnRunner` 后包（静默期归并后透传）；顺序与归位前逐字一致。
- 人设切换提示词归提示词协调器钉住（2026-12-19）：每棒在跑子回合前调用
  `PinSessionSystemPrompt`（`boot/dotsessiondapp` 经 `application/assembly` 组件图
  取到会话提示词协调器），不再绕过协调器直写引擎槽——否则回合起步的默认合成会把
  该棒 Dot 人设覆盖成 identity 提示词。
- 工具白名单与「物理拔手」只在 `boot/sessiondapp` 维护一份；本包不得出现第二份词表。
- 跨会话操作（派发 Worker、传唤其它 Dot）一律经 `tool calling → seelex-hub` 路由；
  本进程不直接写其它会话磁盘。
- **B7 下级会话作业面**：管家与 agent 用同一套 `session_spawn` / `job_send` /
  `job_list` / `job_output` / `job_kill` / `job_close`，端口实现是派工账本
  （`dot_dispatch_ledger.go`），不是 `boot/sessiondapp` 的 hub 图索引适配器。dot 的
  Worker 关系仍只记在派工账本：Worker 是顶层 `session`，创建走既有
  `dot.dispatch.create`（不带 parents、不写会话图）。`job_send` 与
  `dot_resume_worker` 共用 `sendDispatchWorkerCommand`；撞权限墙仍需人类同意锚点。
- **Worker 插件选择入参（2026-12-20）**：`dot_dispatch_workers` 的 `workers[]` 每项
  可选 `plugin`（空/全空白经共享 helper 归一为 `default`，显式值原样上行）；工具层只
  转发 hub 的错误（含可用插件列表与重派提示），不维护第二份插件名单。需要按任务选
  插件时，管家先调用既有 `plugins_list`（已加入纯管家白名单并复用共享注册实现）查看
  已安装插件及描述。

## 数据流与生命周期

```text
infra/dot-sessiond argv/flag/--role 闸
  -> dotsessiondapp.Run(Options)
  -> sessiondapp.RunSessiond（master 形态校验 + 装配，注入 DotMasterHook / DotDigestRefresher）
  -> --version / --health（只自检）或 app.Serve()（一会话一常驻进程）-> app.Shutdown()
回合：host.deliver -> pendingMerge -> dotPersona（逐棒） -> MasterTurnRunner -> EngineTurnRunner
作业面：session_spawn -> 账本端口 Spawn -> hub dot.dispatch.create（顶层 Worker + 首回合）
        job_list/job_output -> 账本端口 List/Output -> dot.dispatch.list + session.snapshot
        job_send -> 账本端口 Send -> turn.on（撞权限墙拒绝并要求 dot_resume_worker）
        job_kill/job_close -> 账本端口 Stop/Close -> dot.cancel.dispatch（级联收口）
Dream：周期尾 -> refreshDotOwnershipDigestsHook -> store/dream 读 -> store/dot 写 digest
```

## 依赖方向

允许：`boot/sessiondapp`（内核与契约面）、`store/dot`、`store/dream`、
`store/chatsession`、`store/root`、`backend/tool/dotchat`、`kernel/{dream,event}`、
`contract/{hub,dto,protocol}`、Seele 框架类型。

禁止：`infra/`（反向依赖）、`application/hub/server`、GUI/TUI/headless；也不得把
工程工具包（`backend/tool/{computer,search,websearch,schedule}`、`backend/engine/agentprofile`）
拉进本包——`TestDotClosureExcludesEngineeringToolPackages` 在链接级钉住。

## 并发、存储与安全语义

- 宿主是聊天会话分片的唯一写者（epoch 租约不变式）；本包不加第二套写权。
- 归并层 Drain 幂等：读完即清空，不会重复归并。
- 摘要刷新结果有界（`maxOwnershipDigestRunes`），截断显式标记，不静默丢内容。
- 工具面零代码读写/终端能力；白名单由装配点物理拔出，不依赖可见性收窄。

## 扩展方式

新增 Dot 专属工具：在对应 `sessiond_dot_*.go` 注册，并在
`boot/sessiondapp/dot_steward_contract.go` 白名单与 `backend/limit/policy` 分封处登记
（两处都是既有唯一事实源）。新增注入点应经 `sessiondapp` 的显式字段，不在本包
重造宿主能力。

## Review 指南

- 是否把旗标解析、角色判定或白名单词表复制进本包（都应留在 infra/boot 的既有 owner）。
- 装饰层顺序是否被改变（会改变静默期消息是否参与人设切换）。
- 是否引入工程工具包或 `infra/` 的依赖（闭包门禁会红，但先看设计是否已跑偏）。
- 摘要刷新是否触碰了 Dot 之外的数据根路径。

## 测试与验证

```text
go test ./boot/dotsessiondapp -count=1
go test ./boot/dotsessiondapp -run 'TestDotStewardGetsChildSessionTools|TestDotJobOutputReadsWorkerReply|TestDotJobSendUsesTurnOn|TestDotDispatchWorkersToolAcceptsPluginParam|TestDotStewardCanListInstalledPlugins' -count=1 -v
go test ./infra/dot-sessiond ./boot/sessiondapp -count=1
go test ./e2e -run 'TestSessiondBinaryClosureRatchet|TestDotSessiondClosureIsStrictlySmallerThanSessiond|TestDotClosureExcludesEngineeringToolPackages' -count=1 -v
```

## 文件与函数索引

入口：`Run`、`Usage`。注入面：`dotMasterHook`、`refreshDotOwnershipDigestsHook`、
`RefreshDotOwnershipDigests`、`dotChildSessionPortsFactory`。注册面：`registerDotTools`、
`registerDotChatManageTools`、`registerDotRosterTool`、`registerDotSummonTool`、
`registerDotDispatchTools`、`registerDotChildSessionTools`。
下级会话端口：`dotLedgerChildSessions.{List,Spawn,Send,Output,Stop,Close}`、
`sendDispatchWorkerCommand`。
装饰层：`dotPersonaTurnRunner.RunTurn`、`pendingMergeTurnRunner.RunTurn`。
