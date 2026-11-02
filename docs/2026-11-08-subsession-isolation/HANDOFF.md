# 交接：subagent / teammate 真进程隔离

> 用法：把 §1–§9 整段作为下一轮会话的首条输入。本文件是唯一权威，代码库为准。

## 1. 任务

把 subagent / teammate 从「父进程内的 goroutine + 回调」改成「独立 `seelex-sessiond --role=subsession` 进程 + hub 契约」，
并补齐三条跨进程数据流向：**读面**（前端/父看子代理）、**写探针**（子进程上报进度与状态）、**结果返回**（子 → 父）。

**前提已由用户拍定：真起进程，不是只备契约。**

## 2. 交接时的仓库现场

- 代码基线 = `4fe32b47`（`main`）；此后如有新提交，应只含 `docs/`。开工前用 `git log --oneline -3` 自行核对，别信本文字面
- 团队已 `team_close`；goal `g-1` 仍开着（P0–P6 已交付，未收口）
- **未提交的 6 个文件是用户的**（`gui/frontend/dist/assets/seelex-logo.png`、`gui/frontend/dist/brand-and-topbar.test.mjs`、
  `gui/frontend/dist/styles.css`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh`）——**一个都不要提交、不要改**
- `dist/bin` 四产物 = `proto v5`，与 HEAD 一致
- 已冻结、未实现的三份契约文档（开工前都要读）：
  - `docs/2026-11-08-driver-control-methods/README.md`（前端四端口 8 方法）
  - `docs/2026-11-08-host-query-channel/README.md`（板 ↔ 宿主请求/回执通道）
  - 本文件（交接与现状）

## 3. 已查实的现状（每条都可复核）

| 事实 | 证据 |
|---|---|
| subsession 独立进程入口**已建、无人调用** | `boot/sessiond.go:21 SessiondRoleSubsession`；`:316-330` 校验 `--role=subsession` 必须带 `--parent-upid`。全仓搜 `SessiondRoleSubsession|ParentUPID` 只命中该文件自身 |
| subagent / teammate **全在父进程内跑** | `backend/multiagent`、`backend/workunit` 下 `exec.Command` / `os.StartProcess` **零命中** |
| subagent 工具事件是**进程内投影** | `backend/multiagent/subagent/tool_events.go:14` 自述；`backend/engine/assemble/runtime_node.go:65` `SetCallback`；消费端 `application/execution/subagentview/coordinator.go HandleSubagentToolEvent` |
| teammate 看板是**进程内派生文件** | `store/board/board.go:31 TeamworkFile`、`store/board/markdown.go:29` 生成 `BOARD.md`，落在项目根 `.seelex/board/` |
| 生命周期**已在上报**，但只有计数 | `boot/sessiond_host.go:479/485` 发 `host.subsession.spawned/exited`；hub 侧 `application/hub/server/lru_rpc.go:295-305` 只做 `SubsessionCount ± delta` |
| `contract/hub` 里**没有** subagent/teammate 词汇 | 对全部 `contract/hub/*.go` 搜 `subagent\|teammate` 零命中 |
| `board.state` 只回会话级 | `application/hub/server/methods.go handleBoardState` → `{Sessions, BusyCount, LiveHosts, MaxLiveHosts, Evictable, GeneratedAt}` |
| `SessiondOptions` 已备齐启动参数 | `boot/sessiond.go:41-55`：Role / ParentUPID / SessionID / StorePath / PipePath / StateDir / SpecPath / SystemPrompt(File) / ToolsPolicy / PermissionGroups / ModelPolicy / StartedAt |

## 4. 目标拓扑

```
gui / tui / bot          前端层（只渲染）
      │ driver/*（hubclient）
      ▼
     hub                 网关：登记 worker 从属、路由、持有索引与持久投影
      │ host.*  上行（register/heartbeat/append/probe/result）
      │ host.*  下行（deliver/interrupt/resolve/drain/kill/spawn）
      ▼
 seelex-sessiond          一会话一进程
      ├── session 角色    承载父会话
      └── subsession 角色 承载 subagent / teammate（--parent-upid 指向父）
```

## 5. 必须遵守的约束（违反会被门禁打红）

1. **前端不碰 worker**：`tui/`、`gui/` 不得 import `application/*`、`backend/*`、`store/*`。
   守门：`test/tui_imports_test.go`（传递闭包 = 0）+ `e2e` 的 `TestTUIImportsStayOnContractLayers`（直接 import 面）。
2. **hub 是网关不是引擎**：只做「查归属 → 转发 → 翻译」。可以读**持久投影**（`store/record`、`store/session_reads`），
   不得持有运行时状态、不得自己做补全/排队/档位。
3. **归属解析只有一个入口**：`application/hub/server/hostlink.go` 的 `sendHostFrame(sessionID, ...)`，不得自建会话 → 进程查找。
4. **方法名是身份**：新增方法必须先升 `ProtoVersion`；只加不删；`contract/hub/errors.go` 的 **13 个错误码不多不少**。
5. **`--spec` 读完即删**（`boot/sessiond.go:63` 注释）——不要把装配面缓存到句柄上，并发回合会被后写覆盖。
6. **产物必须与源码同步**：`scripts/build-dev.sh` 重建四产物，`scripts/version-surface-check.sh` 必须报「四产物逐字相同」。

## 6. 做事顺序（每步可独立验证，不要跳）

**阶段 0 · 契约盘点（先写文档，不写代码）**
出一份 `docs/<date>-subsession-dataflow/README.md`，把三条线逐条列：谁产生、谁消费、现在走什么、隔离后走什么、新增哪个方法。
**判据**：三条线每条都能指到具体 `file:line`，不留"大概"。

**阶段 1 · 把子进程真拉起来（最小闭环）**
- 父 sessiond 在收到 spawn 请求时 `exec.Command(seelex-sessiond, --role=subsession, --parent-upid=…, --session-id=…, --state-dir=…, --store-path=…)`
- 子进程 `register` 到 hub，hub 按 `parent_upid` 登记从属
- 父进程退出时必须**收尸**（kill 子进程或让子进程优雅 drain），不得留孤儿
**判据**：一次 teammate 派活后，进程树里能看到 `sessiond --role=subsession` 的独立 PID；父退出后子进程不残留。

**阶段 2 · 写探针（子 → hub 上行）**
- 现扩 `host.subsession.spawned/exited` 的载荷：必须带 **子进程身份**（pid / role / parent_upid / work item id），
  而不只是现在的 `SubsessionCount ± delta`
- 新增子进程进度上报方法（工具事件、状态、产物）——**走 push，不要用 query**（见 §10.6）
**判据**：hub 侧能回答"某会话下有哪些子进程、各自在干什么"。

**阶段 3 · 读面（前端看子代理）**
- 新增 driver→board 读方法，返回子代理树/明细；`board.state` 从会话级扩到能下钻
  （分流见 §10.6：**列表与详情都走索引投影 + `host.subsession.progress` 推送增量**；原文"详情走 `host.query`"**已砍（2026-11-02 决定），不要实现**）
**判据**：TUI/GUI 在**驱动形态**下能显示子代理列表与详情，且不 import 实现层。

**阶段 4 · 结果返回（子 → 父）**
- 子进程结束把结果写回（持久化 + 父读取，或带回执的契约，二选一，在阶段 0 文档里定死）
**判据**：父会话拿到的结果与子进程实际产出一致，含失败/超时路径。

**阶段 5 · 版本与产物 — 已完成**
- `ProtoVersion` **一次升到 6**（阶段 1–4 期间一直是 5，本阶段 5 → 6 只升这一次）：常量唯一真相 `contract/hub/version.go` 的 `const ProtoVersion`，升版口径与理由见 `docs/2026-11-09-subsession-dataflow/README.md` §4.4。
- 四产物重建：`dist/bin` 的 `seelex_tui` / `seelex_gui` / `seelex-hub` / `seelex-sessiond` 四个 exe（重建与出数由 `wi-m5-artifacts` 做，读数贴在该文档 §9.1）。
- 版本面校验：`scripts/version-surface-check.sh` 报「四产物 `--version` 逐字相同」（Version + ProtoVersion），期望值走 `--expect <ver>`。
- 证据包：`docs/2026-11-09-subsession-dataflow/README.md` §9「阶段 5 交付物与证据索引」——版本史段、四产物清单、版本面读数位、阶段 1–4 各自的判据用例。
**判据**：`scripts/version-surface-check.sh` 退出码 0 且四产物版本一致；方法名总数 **43** 与 `contract/hub/hub_test.go:364` 的断言一致（唯一真相 `contract/hub/methods.go`）。

## 7. 已知陷阱

1. **`host.subsession.spawned/exited` 现在只调计数**（`lru_rpc.go:295-305`），不带身份。直接扩载荷会改既有语义 →
   要么加字段（协议只加不删，可行），要么新开方法。**在阶段 0 文档里定，别边写边改。**
2. **`subsessionDepthEnv` 是递归深度闸**（`boot/sessiond.go:136`）：子进程再起子进程要能正确累加与回落，
   否则深层嵌套会被误判超限或无限递归。
3. **冷切换不变量别回退**：`application/assembly/session_scope.go` 刚修好「进程繁忙时切到已卸载会话走 restoring 空壳 + 后台冷加载」
   （提交 `ddf8d34f`，判据 `TestTwoRunningViewThirdThenSwitchedFinishesCold`）。跨进程化会碰同一条路径，改完必须复跑。
4. **`go test ./...` 有 3 条满载偶发**（`TestExplicitCompactionWhileAutoCompactionInFlightDoesNotInterlock`、
   `TestManagerRealShellRoundTrip`、`TestNestedTeammateToolCallDoesNotBlockHistorySwitch`）。它们单独跑都绿、
   且不在 tui 下游；定案要**空载**复跑全量，别在满载时把它们当回归。
5. **`dist/bin` 与旧路径**：`dist/seelex-gui-dev/seelex-gui.exe` 与 `dist/dev/seelex.exe` 是 2.13MB 转发壳，
   真身永远在 `dist/bin/`。别去改那两个壳。
6. **`.githooks/post-merge` 只在 merge / ff 落地时触发**；`rebase` / `reset` 落地的提交不会自动重建产物。

## 8. 验收命令

```powershell
go build ./...
go vet ./...
go test ./test/ -run TestTUIDependsOnlyOnContractLayers -count=1 -v
go test ./e2e/ -count=1
go test ./... -count=1                       # 空载跑，偶发项单独复核
bash scripts/build-dev.sh
bash scripts/version-surface-check.sh        # 必须「四个产物逐字相同」
```

## 9. 开工前先读这 7 个文件

0. `docs/2026-11-08-host-query-channel/README.md`（板 ↔ 宿主请求/回执通道设计——**已砍，仅历史稿：不要按它实现**）
1. `boot/sessiond.go`（`SessiondOptions` / Role / ParentUPID / `--spec` 生命周期）
2. `boot/sessiond_host.go`（宿主主循环与 `switch frame.Method` 分发，含 subsession 上报点 479/485）
3. `boot/sessiond_teammate.go`（subsession 装配面：权限面 / 插件面 / 系统提示）
4. `application/hub/server/hostlink.go`（`sendHostFrame`：会话 → worker 的唯一归属解析）
5. `application/hub/server/lru_rpc.go:280-305`（现 subsession 计数逻辑）
6. `docs/2026-11-08-driver-control-methods/README.md`（前端四端口契约，注意它可能与本次隔离冲突）

## 10. 板 ↔ 宿主 请求/回执通道（**已被推翻，仅作历史稿**）

> **⚠️ 这一整节已作废（2026-11-02 决定）**：`host.query` / `host.query_result` 已被砍，代码里不存在（`contract/hub/methods.go` 无 `MethodHostQuery`；`contract/**`、`application/hub/server/**`、`boot/**` 全无该字符串）。§10.3 的帧形状、§10.4 的 `target` 路由、§10.5 的超时/pending 纪律**都不要实现**。读面现状：**列表与详情都走索引投影 + `host.subsession.progress` 推送增量**（见 `docs/2026-11-09-subsession-dataflow/README.md` §1.1 / §6.4）；方法名总数以 `contract/hub/methods.go` 为唯一真相，现在 43 个（判据 `contract/hub/hub_test.go:364`）。
>
> 下面的原文保留只为记录"当初为什么这么设计、后来为什么不要它"。

**完整设计见 `docs/2026-11-08-host-query-channel/README.md`（该文件同样已标为历史稿），本节只放执行时必须记住的部分。**

### 10.1 为什么非要有它

两条现有路径都落不进去：

- `host.deliver` / `interrupt` / `resolve` / `drain` / `kill` 全是**只发不等**（`sendHostFrame` 只回 `*ProtocolError`）——
  拿不到返回值。
- `session.snapshot` / `session.history` 靠板子持有投影——只对**可重放、有界、无参数**的状态成立。
  `protocol.Snapshot`（`contract/protocol/state.go:15-37`）里没有 `ToolRecordBoard`，也没有子代理维度。

### 10.2 边界准则（先背下来，否则一切退化成一问一答）

> **状态走投影，问答走通道，历史走存储。**

- 投影条件（三条同时成立）：可重放、大小有界、无业务参数
- 通道条件（至少一条）：带业务参数 / 一次性副作用 / 数据量随输入变化
- 两者都不许：要跨会话聚合或要历史全量 → 走 `store/*` 存储读面

### 10.3 帧形状

```jsonc
// host.query（板 → 宿主）——已砍，仅留档，不要实现
{"query_id":"q-3f9a1c","session_id":"ws_xxx_1",
 "target":{"kind":"session"},      // 或 {"kind":"subsession","id":"wi-p4-tui-swap"}
 "op":"suggest.list","payload":{"input":"git "},"deadline_ms":5000}

// host.query_result（宿主 → 板）——已砍，仅留档，不要实现
{"query_id":"q-3f9a1c","ok":true,"payload":{...}}
{"query_id":"q-3f9a1c","ok":false,"code":"CAPABILITY_MISSING","message":"..."}
```

- `query_id` **由板生成**（`crypto/rand`，与既有帧 id 同法），宿主不得自造——否则并发查询会串。
- `code` 只能取 13 个协议错误码之一，**不扩表**；宿主内部异常折成 `CAPABILITY_MISSING`，细节进日志不上线。
- `payload` 是 `op` 的私有形状，**板子不解释**，只透传。

### 10.4 路由与归属（越权防线）

- `target.kind = session`（缺省）→ 该会话的 sessiond
- `target.kind = subsession` → 该会话下的子进程（按 `parent_upid` 匹配）

板子在转发前**必须**校验：`session_id` 归属发起查询的驱动，且 `target.subsession.id` 确实是它的子进程。
不匹配一律回 `SESSION_NOT_FOUND`（**不要用 `SURFACE_MISMATCH`**，那个码的语义是驱动类型不符）。

### 10.5 生命周期纪律

| 事项 | 规则 |
|---|---|
| 超时 | 默认 5s，`deadline_ms` 可调但**上限 30s** |
| 超时后 | 回 `HOST_UNREACHABLE` + 清 pending |
| **迟到回执** | **丢弃 + 记一行日志，不得重放**（重放会让驱动看到"先失败后成功"的错觉） |
| 宿主死亡 | 该宿主名下所有 pending 一次性失败，**不自动重投** |
| 宿主重启 | 查询不跨重启重放；只给"至多一次"语义 |
| 背压 | 每连接 pending ≤ 64，超限直接拒（本地码 `LocalCodeTooManyQueries`），**排队比拒绝更糟** |
| 帧大小 | `payload` ≤ 256 KiB |

### 10.6 三条线各走哪条路（**最容易做错的地方**）

| 线 | 走什么 | 为什么 |
|---|---|---|
| **写探针**（子进程上报进度） | **push 上行，不用 query** | 单向事实，不需要回答；塞进 pending 表会把它变成热点 |
| **读面 · 有哪些子进程** | **板子索引投影**（子进程 `register` 时按 `parent_upid` 登记） | 列表有界可重放 → 典型投影条件 |
| **读面 · 某子进程详情** | **索引投影里的 `subsessions` 摘要 + `host.subsession.progress` 推送增量**（~~`host.query{op:"subagent.detail", target:subsession}`~~ —— **已砍（2026-11-02 决定），代码里不存在，不要实现**） | 投影有界可重放；增量已由 push 维护，没有需要一问一答的业务参数 |
| **结果返回**（子 → 父） | **不经过 hub**，倾向「子写 store，父在子退出事件后读」 | hub 是网关不是数据总线；穿过去会让板子变中转站，还多出"板子挂了结果就丢"的故障面 |

`op` 白名单首批：`suggest.list`（幂等）/ `queue.recall`（**不幂等**）/ `subagent.detail`（幂等）。
未知 `op` 必须显式拒绝，不得回空结果。
