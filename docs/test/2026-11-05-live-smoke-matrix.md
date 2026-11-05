# Seelex 会话与工作台实机冒烟矩阵（2026-11-05）

> 状态：**自动化、真实 API 与 headless split 实机已执行；人工 Computer Use 冒烟未执行，
> 因此总体仍为未完成**。未执行项不得写成通过。
> 补充而非替代 [`2026-10-01-computer-use-smoke-checklist.md`](2026-10-01-computer-use-smoke-checklist.md)：
> 旧单覆盖全局控件，本单聚焦会话宿主、会话可用性、团队/子代理和工作台外围能力。

## 1. 执行原则

每个用例都按同一顺序执行：

1. **测试冒烟**：先跑对应自动化用例和契约门禁；失败时先写能稳定复现的红灯用例。
2. **实机冒烟**：在真实二进制和真实 GUI 上完成“操作 → 观察 → 判定”，同时记录前端事件、
   hub 时间线、sessiond 生命周期和持久化结果。
3. **根因闭环**：问题必须落到一次具体数据流断点；修复只动拥有该规则的模块。
4. **红绿复验**：原复现先失败、修复后通过；再跑受影响测试和完整测试冒烟。
5. **替换复验**：构建与替换前按 `MEMORY.md` 检查进程、数据根和配置，中文预警并等待用户确认；
   不把“进程能启动”当作实机通过。

测试冒烟先证明可重复语义，实机冒烟再证明装配、进程边界和 GUI 投影没有断链。两者缺一不可。

## 2. 前置与证据

### 2.1 隔离现场

- 为实机测试使用独立临时数据根，避免与用户正在使用的会话、定时任务和配置互相污染。
- 为测试创建两个明确命名的工作区，并各自准备至少两个会话；其中一个工作区包含根仓库与子仓库，
  用于 BFS 多仓库验证。
- 记录二进制路径、版本/commit、数据根、工作区根、进程启动时间和 PID。
- 禁止读取、打印或提交真实账号配置；真实模型用例只使用既有环境变量门禁。

### 2.2 每条用例必须留痕

| 证据 | 观测点 |
|---|---|
| GUI 观察 | 操作前后截图、当前工作区、会话 ID、可见消息顺序 |
| 前端事件 | Snapshot/Event 的 `revision`、`delivery_seq`、`event_seq` 和 resync 结果 |
| Hub 时间线 | `turn.started`、`item.delta`、`tool.*`、`turn.completed` 的 per-session `seq` |
| Sessiond 生命周期 | PID、epoch、`host.register`、heartbeat、drain、deregister；LRU 淘汰记录 |
| 持久化 | 会话目录、项目绑定、工作表格、teamwork 记录、定时任务 JSONL 的读回结果 |
| 工作区 | `git status`、当前分支/HEAD、commit 列表、diff 摘要、BFS 仓库清单 |

敏感正文只记摘要和长度；失败证据必须包含“期望、实际、第一个断点”，不能只贴最终报错。

## 3. 自动化测试冒烟

### 3.1 通用基线

```text
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1 -timeout=120s
go test ./test/ -count=1 -timeout=120s
node --test gui/frontend/dist/*.test.mjs
python scripts/check_gui_ports.py
```

### 3.2 分域定点测试

```text
go test ./application/hub ./application/hub/server ./boot -run 'Lru|LRU|Evict|Wake|Sessiond' -count=1
go test ./application/workspace/... ./application/assembly/integration -run 'Workspace|Session|Resume|Switch|Cold|Concurrent' -count=1
go test ./test -run 'ReproSession|SessionChain|SessionSwitch|Residency|Sessiond' -count=1
go test ./test -run 'Teamwork|Subsession|Subagent|TodoFullChain' -count=1
go test ./application/admin/scheduler ./backend/engine/schedule -count=1
go test ./gui ./gui/terminal ./application/workspace -run 'Bridge|Terminal|Git|Workspace|Scheduled' -count=1
node --test gui/frontend/dist/work-table.test.mjs gui/frontend/dist/workbench-summary.test.mjs gui/frontend/dist/todo-view.test.mjs gui/frontend/dist/team-board-view.test.mjs gui/frontend/dist/git-log-view.test.mjs gui/frontend/dist/workspace-changes.test.mjs gui/frontend/dist/scheduled-tasks-view.test.mjs gui/frontend/dist/terminal-panel-controller.test.mjs
```

真实 API 冒烟单独执行，缺凭证必须 skip，不得记成通过：

```text
go test -tags manualsmoke ./test/ -count=1 -timeout=10m
```

### 3.3 LRU 口径冲突（已于 2026-11-05 收口）

旧实现会在容量未满时按 `MaxIdleMinutes` 产生 `idle_timeout` 淘汰，和本次期望
“sessiond 只按 LRU 容量规律淘汰、没有超时淘汰”冲突。红灯用例已经补齐并通过：

- 容量未满时，空闲时间跨过旧阈值，宿主 PID 和 `host.register` 状态保持不变；
- 容量超限时，仍按最久未活动顺序淘汰；
- busy 宿主仍绝不淘汰；
- 被容量淘汰的会话切回时能唤醒并继续原时间线。

对应代码入口：`application/hub/lru.go`、`application/hub/server/lru.go`、
`boot/hub_lru_test.go`、`kernel/limit/limits.go`。当前实现已删除空闲时长淘汰路径；
容量判定只数可淘汰的 detached 会话，busy 与显式 attach 均不占容量。

### 3.4 首轮测试冒烟基线（2026-11-05）

| 范围 | 结果 | 证据 / 备注 |
|---|---|---|
| `application/hub` 纯 LRU 判定 | 通过 | `go test ./application/hub -run 'TestSelectEvictions|TestLRULimits' -count=1` |
| 工作区绑定、跨项目新会话、多仓库 Git 查询 | 通过 | `go test ./application/workspace/... -run 'TestBindWorkspace|TestCreateWorkspace|TestGitQueries|TestWorkspaceGitRepos' -count=1` |
| GUI Git / 定时任务 / 会话桥接 | 通过 | `go test ./gui -run 'TestEmbeddedGitCommitDrilldownWiring|TestBridgeWorkspaceGitReposForwards|TestBridgeForwardsScheduledTaskCommands|TestBridgeSessionAwareAPIsRouteToApplication' -count=1` |
| 终端管理器 | 通过 | `go test ./gui/terminal -count=1` |
| 前端工作表 / Todo / 团队看板 / Git / 改动 / 定时任务 / 终端 | 通过 | 8 组 `node --test`，共 186 条 |
| sessiond 空闲、driver 退出、teamwork、定时任务定点集 | 通过或被环境门禁跳过 | `go test ./test -run 'TestSessiondIdleSuspendKeepsHostAndWakesOnDeliver|TestResidencyLifecycleSessionSurvivesDriverDeath|TestTeamworkHeadlessSmoke|TestScheduledTask' -count=1` |
| 进程级容量 LRU | **不稳定红灯** | `go test ./boot -run 'TestLru' -count=1` 曾观察到 5 个活宿主超过上限 4；日志显示 `s-lru-1`、`s-lru-2` 已 drain/淘汰，但测试在收敛完成前断言。同一容量用例单独 `-count=3` 通过；完整 `TestLru -count=3` 仍复现一次 |
| sessiond 仅容量淘汰、无空闲超时 | **未通过** | 当前仍保留 `idle_timeout`；需先落红灯行为用例再迁移代码和配置口径 |
| 跨进程顺序、TTFT、空闲挂起与图片预解析 | **通过（自动化）** | `SEELEX_PROCESS_TEST=1 go test ./boot/sessiondapp/integration -run TestSplitSystemProcessSmokeOrderingTTFTAndMediaPreparse -count=1 -v`；真 sessiond 子进程 + 真 hub 管道 + 本地确定性 provider。实测首轮 TTFT 约 19–39ms、`tool.started` 约 42ms、`tool.completed` 约 185ms；空闲挂起后第二轮 TTFT 约 63–70ms，`seq` 连续；上传图片在发送前返回宽高与 ref，发送后 provider 请求包含 `image_url` data URL |

进程级 LRU 的红灯在修复前必须用“有界等待最终状态”或权威完成信号消除观测竞态；
不得简单删除断言、延长任意 sleep 或把一次通过记成稳定通过。

## 4. 会话管理

| ID | 操作 | 期望与判定 | 测试冒烟覆盖 |
|---|---|---|---|
| S-01 | 新建草稿并确认工作区 | 草稿分配到真实 session ID；绑定只改当前视图；刷新后工作区仍正确 | workspace switch、draft binding 用例 |
| S-02 | 在同一工作区切换会话 | 正文、标题、任务表、todo、工具记录全部切到目标会话，不出现前一会话残留 | session switch、content isolation |
| S-03 | 在两个工作区之间切换会话 | 每个会话仍绑定原工作区；文件树、Git、终端 cwd 随目标会话工作区变化 | workspace/session binding 用例 |
| S-04 | 跨工作区切换后继续回复 | 历史连续、工具上下文不串写；保存键仍是目标工作区的 project scope | `repro_session_workspace` |
| S-05 | 在工作区内连续切换热/冷会话 | 热会话立即切换；冷会话恢复后尾部完整；重复切换不重复消息、不丢消息 | `session_switch_profile`、cold restore |
| S-06 | 空闲观察 sessiond 常驻 | 不触发 LRU 容量淘汰时，等待跨过旧超时阈值后 PID、epoch、租约均不变 | 需新增红灯回归；现有 `LruIdleTimeout...` 与期望冲突 |
| S-07 | 创建超过 LRU 容量的会话 | 只淘汰最久未活动的非 busy 宿主；淘汰有 `cause`、`acked_seq` 且先 drain 后退出 | `TestLruEvictsLeastRecentlyActiveHost...` |
| S-08 | 切回已淘汰会话 | 自动拉起新 sessiond，epoch 增长，历史与 seq 连续，可继续发送消息 | `TestLruWakeAfterEviction...` |
| S-09 | 运行中、后台作业、审批等待、子会话存活、用户 pin | 五种 busy 状态均不被 LRU 淘汰，即使容量暂时超限 | busy reasons 用例 |
| S-10 | 重启前端但保留 hub/sessiond | 前端恢复同一会话；会话运行不因前端退出而中断 | `residency_lifecycle`、split frontend |

## 5. 会话可用性

| ID | 操作 | 期望与判定 | 测试冒烟覆盖 |
|---|---|---|---|
| U-01 | 发送首个问题 | 用户消息立即出现，sessiond 接收回合并最终产生 assistant 回复 | real API、driver submit |
| U-02 | 观察流式回复 | `item.delta` 分批到达；前端增量增长；结束时只有一个 completed 终态 | stream cadence、event chain |
| U-03 | 发起工具调用 | 调用前显示 running，结果后显示 success/error；入参、结果和状态不粘连到相邻消息 | tool full-chain、GUI bridge |
| U-04 | 对账 tracing 顺序 | 前端当前会话顺序与 hub per-session `seq` 一致；工具开始/完成、文本 delta、终态按因果顺序出现 | event projection、per-session push |
| U-05 | 同一会话多轮对话 | 第二轮能引用第一轮结果；历史、工具结果和当前状态均保留 | multi-round、second-round release |
| U-06 | 发起 subagent | 子代理出现在工作表格；running/interrupted/done/failed 状态可见；结束结果回主会话 | subagent headless/live |
| U-07 | 发起 teamwork 并结束 | 计划、派发、teammate 作业、join、终态完整；关闭后无残留 running 项 | teamwork headless smoke |
| U-08 | 查看 Work Item 下 teammate 对话 | 选中 Workspace/Work Item/teammate 后可见该职责会话；不串到主会话或别的 Work Item | teammate session live wire |
| U-09 | 发起 todo | `todo_add` 等工具执行后，todo 面板和工作表格出现同一权威项；完成后状态同步 | todo full-chain、work-table |

每次 U-02、U-03、U-04 共用同一次真实回合取证，避免用不同回合拼出“看起来一致”的假证据。

## 6. 会话之外

| ID | 操作 | 期望与判定 | 测试冒烟覆盖 |
|---|---|---|---|
| X-01 | 创建并触发定时任务 | 任务列表立即出现；到点按指定工作区创建/复用会话；结果和下次运行时间可见 | scheduler、scheduled live smoke |
| X-02 | 打开 Skill 管理 | 全局/插件 Skill 来源可见；激活状态与切会话后的可见性一致 | skill activation |
| X-03 | 打开插件管理 | 插件列表、启用状态和失败回滚可见；切换后工具/Skill/MCP 面同步 | plugin manager/self tools |
| X-04 | 操作 Todo 打点表 | pending/doing/done 三态更新；刷新、切会话、重启后状态不漂移；ID 不按清单索引误解析 | todo registry、work-table |
| X-05 | 打开工具统计 | 成功/失败/总数按工具准确累计；同名工具跨轮聚合；非当前会话数据不串入 | tool accumulator、isolation |
| X-06 | 点击工具柱子看错误饼图 | 只展示所选工具的失败原因分类及占比；无失败时为空态而不是假饼图 | tool-record UI |
| X-07 | 查看工作树与提交记录 | 文件树只读预览可用；提交列表、详情和提交内文件内容一致 | workspace tree/git log |
| X-08 | 查看工作区未提交改动 | 文件状态、路径和截断信息准确；根仓库与选中子仓库互不串用 | git changes、multi-repo |
| X-09 | BFS 多仓库发现与切换 | 根下所有 Git 仓库按 BFS 出现；切换仓库后 Git 子页全部换源；相对路径不能逃逸工作区 | `workspace` multi-repo 用例 |
| X-10 | 打开终端并执行命令 | 终端 cwd 是当前会话工作区根；能执行、看见输出、调整尺寸并关闭；切会话后不继承错误 cwd | terminal bridge/manager |

## 7. 数据流追踪与问题定位

每个失败必须沿一条链记录，不以截图单独结案：

```text
用户操作
  -> Application 命令与 Snapshot/Event
  -> hub 会话路由与持久化 seq
  -> sessiond 回合/工具/子会话
  -> Store 写入与读回
  -> 前端 reducer 与 DOM
```

定位时依次回答：

1. 命令是否到达正确 session ID 和 project/workspace scope？
2. hub 是否先持久化再推送，per-session `seq` 是否连续？
3. sessiond 是否收到正确下行，epoch/租约是否有效？
4. 工具、subagent、teamwork 的结果是否回到拥有该 Work Item 的会话？
5. Snapshot/Event 的 revision、增量类型和前端 reducer 是否一致？
6. 失败发生在生产规则、装配、传输、投影还是纯展示？

根因未确认前不写猜测性修复；修复应落在拥有该规则的唯一模块，并删除被替换的旧路径。

## 8. 修复与替换闭环

### 8.1 每个缺陷

1. 保存实机失败证据与第一个断点。
2. 写最小红灯用例，运行并记录失败。
3. 在领域 owner 内修复；同步 README、DTO/port/wire 和前端契约。
4. 重跑红灯用例变绿，再跑受影响包测试、前端测试和完整测试冒烟。
5. 重新构建，替换对应组件，重跑原实机用例。

### 8.2 构建与进程替换

- 优先构建到显式暂存路径，避免执行含清理动作的 `make clean/release/rebuild-*`。
- 若必须执行清理型构建，先按 `MEMORY.md` 检查运行进程、`.seelex`、`dist` 内数据与真实配置，
  中文列出删除范围、用户数据影响和可恢复性；取得用户确认后才能继续。
- GUI 与 hub/sessiond 分别替换；替换前核对目标 PID、可执行文件路径和版本。
- sessiond 必须走 `host.drain`，等待在途回合收尾并收到 `drained/deregister` 后再替换；
  不允许直接杀进程来假装安全。
- 替换后重新拉起同一会话，验证 epoch、PID、历史连续性、tool/teamwork 读面和下一回合。
- 若目标进程正在承载本任务自身，不得自行替换；先报告阻塞并让用户选择新开实例或安排重启。

## 9. 结论格式

每个分区最后给出：

| 状态 | 含义 |
|---|---|
| 通过 | 自动化与实机均有证据，观测符合期望 |
| 未通过 | 已稳定复现，附首个断点和红灯用例 |
| 未执行 | 写清原因、所需环境和下一步 |
| 不适用 | 写清产品/平台条件，附事实依据 |

总体验收只在以下条件全部满足时为通过：

- 所有 P0 用例通过；
- sessiond 常驻/容量 LRU 口径与本文一致；
- 任一修复均有“红 → 绿 → 实机复验”证据；
- 没有仅在自动化或仅在实机单边通过的关键链路；
- 当前工作树中与本次修复无关的用户改动未被混入。

## 10. 2026-11-05 split 实机回归记录（阶段性）

以下结论来自隔离数据根 `.tmp/computer-use-smoke-20261105-6`，不代表其余用例已通过。

### 10.1 已定位并修复的数据流断点

| 症状 | 首个断点 | 修复 | 证据 |
|---|---|---|---|
| 工具调用只显示裸时间戳，冷恢复后卡片消失 | sessiond 启动时用空 Engine history 把已持久会话误判成 draft，`FrontendSnapshot.conversation` 为空；GUI 只能画 `session.snapshot.rows` | sessiond 先从 store 识别持久会话，卸掉空的 Engine bundle，再走既有冷恢复 | `TestRunSessionAssemblyResumesPersistedHistoryBeforeRegister`；r22 冷切换 ws-b 后 `get_time` 卡片仍存在 |
| 会话短暂落入“未关联会话”/项目分组漂移 | `workspace_index.json` 被多个 sessiond 共享，读侧 Repo 缓存不会自动看到另一个 sessiond 写入的 binding | `Repo.Refresh` + workspace Projection 读前刷新 | `TestRepoRefreshSeesBindingWrittenByAnotherProcess`、`TestProjectionCopiesStoreState`；r21/r22 三个会话均按 ws-a/ws-b 正确分组 |
| hub `session.list.last_seq` 全是 0 | hub `hostEventJournal` 把事件硬编码写到默认 `project-""`，而 guide/message 在真实工作区；扫描器在真实项目目录找不到事件日志 | 新 host event 写入前解析 session→workspace；读取/扫描时兼容合并历史默认项目日志 | `TestHostEventJournalWritesAndReadsTheBoundProject`、`TestSessionScannerFallsBackToLegacyDefaultProjectEventLog`；r22 旧日志 `1..51` + ws-b 新日志 `52..61`，`session.list.last_seq=61` |
| 输入补全固定报“无来源” | split GUI 无条件返回 `UnwiredError` | 快照携带 Application/input 的权威候选目录，GUI 本地复用同一过滤规则 | r21 `/` 实机列出 `/clear`、`/compact`、`/diag` 等命令候选 |
| fork 子会话返回父会话后显示“未关联会话” | `workspaceadapter.Port` 遮住了底层 `Repo.Refresh()` 方法，sessiond 的工作区投影从未重读 hub 写入的 binding | adapter 透传 `Refresh`，Projection 读前刷新 | `TestPortRefreshSeesBindingsWrittenByAnotherProcess`；r24 冷启动后 fork 仍在 ws-a，返回父会话及再次冷切均不再出现未关联项 |
| split 会话无法启动 teamwork | `RunSessionAssembly` 只调用 `RegisterBuiltins`，未调用 `SetTeamworkBackend`，`team_*`/`jobs_manage` 不注册 | 抽出 mono/split 共用的 `ConfigureTeamwork`，store、看板、作业输出、KeyFor 与限额在一处注入 | `TestRunSessionAssemblyRegistersTeamworkToolsInSplitHost` 断言 `VisibleTools` 含全部团队工具；`TestTeamworkHeadlessSmoke` 通过 |

### 10.2 TTFT 样本

- 无效样本：测试实例缺失账号配置，回退到 `gpt-4o`；`turn.started` 到失败共
  `21.40s`，期间没有首 token，错误是 `api.openai.com` 连接超时。
- 有效样本 `deepseek-flash`：提交 `15:06:40.508` → Application running
  `15:06:40.634`（约 127ms）→ 首个 delta `15:06:41.750`（约 1.24s）→ 完成
  `15:06:41.786`。
- 结论：当前没有证据表明应用层固定引入秒级首包延迟；测试启动必须从仓库配置目录运行，
  否则 fallback 账号会把网络超时误判成应用 TTFT 回归。

### 10.3 尚未完成

LRU 容量/常驻、teamwork/Work Item 对话、完整定时任务执行仍需继续实机验收。
subagent、todo、工具统计饼图、审批按钮真实提交、Git/BFS 与工作区改动已完成隔离实例实机验收；
终端面板可打开，终端命令自动化受 Computer Use 的 Windows 终端禁用规则限制。

## 11. 2026-11-05 headless split 最终回归

本节记录 `_tmp/headless-smoke-20261105-1935` 隔离现场的结果。测试数据、事件日志和
工作区均未触碰用户 `dist/`、仓库根 `.seelex/` 或真实账号配置内容。

### 11.1 自动化门禁

| 范围 | 结果 | 证据 |
|---|---|---|
| 串行全仓 Go 测试 | 通过 | `go test -p 1 ./... -count=1 -timeout=10m` |
| 真实 API compact | 通过 | 自动压缩产生 v2 `context_budget` 记录与真实 frame ref；手动 `/compact` 产生 v3，7/7 gates，压缩后继续对话 |
| 真实 API Bash / GUI Bridge / Todo | 通过 | `BashFullChain`、`GUIBridgeBashFullChain`、`TodoFullChain` 全部 PASS |
| 真实 API 后台作业契约与回填 | 通过 | 派发 / observe / kill / fetch；终态摘要无人 `bg_manage` 时自行回填，第二轮零工具调用命中摘要，第三轮 `fetch` 返回全文 |
| 真实 API 定时任务 | 通过 | 创建 → 每分钟触发 → 新建会话回复 → next_run 滚动 → 编辑 → 取消 |
| teamwork / Work Item / teammate | 通过 | `TestTeamworkHeadlessSmoke`：9 个 team 工具在面、里程碑屏障、`bteam-1` 完成、回执尾插、teammate 会话读回、accept 解锁下游 |
| teammate 插件装配 | 通过 | `TestTeamworkPluginAssemblyHeadlessSmoke`：`impeccable` 装配进入员工 system prompt，对照组无目录段 |
| subagent 进程 | 通过 | 独立 PID、父 UPID + `sub_id` 归属、父退出后的 parent-watch/收尾用例 |
| 跨进程顺序 / TTFT / 长连接 | 通过 | `TestSplitSystemProcessSmokeOrderingTTFTAndMediaPreparse`：首轮 TTFT 17.8ms、tool-start 38.6ms、tool-complete 170.5ms，seq `1..9`；第二轮 seq `10..14` |
| GUI 前端 | 通过 | `node --test gui/frontend/dist/*.test.mjs`：1110 passed |

### 11.2 最终 v21 实机

二进制：

- `seelex-hub-v19.exe`
- `seelex-sessiond-v21.exe`
- `seelex-split-headless-v20.exe`

已验证：

- 新建草稿 → 创建并确认工作区 → 首次提交物化；`workspace_index.json` 写入
  `headless-984fa… → ws-179388…`，会话状态从 `draft` 变为 `idle`。
- 第一轮真实工具链一次完成 `bash`、`todo_add`、`todo_done`；工具统计为 3/3 成功，
  Todo 投影为 `headless-final-todo / done=true`。
- 工具失败统计：`read_file` 不存在路径得到 `error`，台账累计 `success=2, failure=1`，
  原因分布为 `refused=1`，可直接供给前端饼图。
- 两个独立 headless 前端 attach 同一会话，收到逐字相同的
  `turn.started → item.delta×4 → turn.completed`，`delivery_seq=1..6`。
- `WaitIdle` 使用 hub `board.state` 的 `last_seq + turn_active` 等待，工具回合约
  3–4 秒收敛；不再由前端猜 `Chat.Running` 或空返回。
- BFS 从 ws-a 发现 `[".":master, "child-repo":master]`；切到 `child-repo` 后 Git log、
  changes 与 commit detail 的 `root` 均切到子仓库。
- 工作树改动读面先看到 `modified + untracked`，提交 `a112b16` 后 changes 清零；
  commit detail 返回 2 个文件，commit file content 正确读回 probe 文本。
- 定时任务 headless RPC 创建、列表、编辑、取消通过；创建回执包含 workspace、
  `permission_tier=full`、`next_run_at`，取消后列表为空。
- Plugin 成功路径：切到 `impeccable` 后 runtime/plugin 与 Skill 清单同步收窄；切回
  `default` 后恢复 12 个默认 Skill。
- Plugin 失败路径：`hardware/freecad` MCP 不可用时约 15.3 秒返回明确
  `context deadline exceeded`，随后 `Snapshot` 仍可返回，宿主不再永久卡住。
- 跨工作区继续回合：有历史会话切换工作区时，headless 先经 hub `session.create`
  注册新会话并唤醒，再在新 draft 上绑定 workspace；列表出现新旧两个真实 ID，
  `Snapshot` 可读，随后 `bash` 回合成功（`CROSS-WORKSPACE-OK`）。
- Sessiond 写作用域：普通运行中仍拒绝跨会话存储写（D11）；teamwork master 的
  `team_message` / 唤醒走目标 Work Item session 的用户身份回合，不绕过 lease 和
  sessiond 单会话写作用域。

### 11.3 本轮修复

| 红灯 | 根因 | 修复 |
|---|---|---|
| workspace bind 返回成功但盘上 bindings 为空 | `BindSession/UnbindSession` 为 void，原子写失败被吞 | port 改为返回 error，usecase/adapter 全链上抛；新增持久化失败回归 |
| split 新草稿无法先确认工作区 | 草稿 record 没有 sessiond，workspace.write 打不到 owner | `BeginNewSession` 唤醒新 session；workspace 写入后按 binding delta 唯一前进到新 session |
| headless 工作区切换后停留在旧 session | 只取分页行身份，忽略 sessiond 的完整 `View` | headless 优先采用 `snapshot.View` 的 session 身份与富会话投影 |
| `WaitIdle` 恒立即成功 | split 下是空实现 | 使用 hub `board.state` 的持久 `last_seq` 与 `turn_active` 等待，带按调用方 ctx 超时 |
| split sessiond 首轮仍保持 draft | host 直跑 engine，绕过 Application 草稿物化 | `EngineTurnRunner.Prepare` 在同一回合前调用 owner materialization |
| split 定时 prompt 任务报执行器未装配 | scheduler executor/restore 只在 mono 注入 | sessiond 装配同一 `ScheduledPromptExecutor`、observer 与 JSONL restore |
| 慢 owner 调用可永久阻塞 sessiond 收件循环 | hub 有 15s 等待但未把 deadline 下传，sessiond 用 `Background` | `host.invoke` 携带 `timeout_ms`，sessiond handler 使用同一 deadline |
| headless 缺 Git/BFS/调度读取口 | split 控制面未暴露 owner 端口 | 新增 `WorkspaceGitRepos/GitLog/Changes/CommitDetail/CommitFileContent/Tree/FileContent` 与 `ScheduleTask` 族 RPC |

### 11.4 尚未执行

- Computer Use 人工 GUI 冒烟尚未执行；终端输入的真实 GUI 路径仍需由人工按 Computer Use
  规程完成。自动化 `gui/terminal` 与前端终端控制器已通过。
- `hardware` Plugin 在未部署 FreeCAD MCP 的机器上按预期失败，不记为 Plugin 成功。

因此本文当前不能标记“全量生产验收完成”；自动化、headless split 实机与人工 Computer Use
三段全部完成前，总体验收仍为未完成。
