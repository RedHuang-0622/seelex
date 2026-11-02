# 阶段 5 证据包：四产物重建 + 版本面校验 + 协议版本实测

> 工作项：`wi-m5-artifacts`（milestone `m5-release`，角色 `gate`，branch `seelex/gate-wi-m5-artifacts`）
> 本文件是这一件的**证据包**：每条判据贴真命令与原文输出，不写"大概过了"。
> 本次改动**只有文档**（本文件 + `README.md` §9.1 那一格读数），未改生产代码、`contract/**`、产物二进制、用户未提交文件。

---

## 0. 起点事实

| 项 | 值 |
|---|---|
| 观测点 | linked worktree `G:/Program/go/seelex-seelex-gate-wi-m5-artifacts`（branch `seelex/gate-wi-m5-artifacts`） |
| HEAD | `337707a280ca859be26f6dd292cdd83164dc3497` — `refactor(assemble): 委派判断与失败落点搬回 spawner 专属文件（BM001/BM005 转绿）` |
| `git status --short`（本 worktree，构建前） | 空（干净） |
| `go version` | `go version go1.26.1 windows/amd64` |
| 本阶段版本串 | `dev`（`scripts/build-dev.sh` 的默认 `VERSION="${SEELEX_DEV_VERSION:-dev}"`，本次未传 `SEELEX_DEV_VERSION`）；协议版本 `contract/hub/version.go` 的 `const ProtoVersion = 6` |
| 构建入口 | `scripts/build-dev.sh all` + `SEELEX_BUILD_IN_WORKTREE=1`（脚本对 linked worktree 的显式开关，见脚本头注释） |
| 产物落点 | `dist/bin/`（`git ls-files dist` 为空 → 产物不入库，进不了提交） |

> **产物基于提交态源码构建**：本 worktree 是干净的（HEAD `337707a2`），`gui/frontend/dist/**`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh` 在这里都是**已提交版本**。
> 用户在主工作区的那 6 个未提交改动**不在**这四个产物里 —— 这是构建口径的正确结果（产物只认提交态），不是遗漏；用户的那 6 个文件本身一个字节没动（见 §6）。

---

## 1. 四产物重建（判据：四份都在 `dist/bin`，重建成功）

```powershell
# 实际执行的命令（Git Bash，脚本自带构建配方，绝不手改产物）
G:\Tools\Git\Git\bin\bash.exe -c 'cd /g/Program/go/seelex-seelex-gate-wi-m5-artifacts && SEELEX_BUILD_IN_WORKTREE=1 bash scripts/build-dev.sh all'
```

原文输出（退出码 **0**）：

```
[build-dev] seelex_tui -> dist/bin/seelex_tui.exe
[build-dev] legacy-launcher(seelex_tui) -> 旧路径转发壳
[build-dev] seelex-hub -> dist/bin/seelex-hub.exe
[build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
[build-dev] seelex_gui -> dist/bin/seelex_gui.exe
[build-dev] legacy-launcher(seelex_gui) -> 旧路径转发壳
[build-dev] config: seelex.yaml -> dist/seelex-gui-dev/config/
[build-dev] config: seele.yaml -> dist/seelex-gui-dev/config/
[build-dev] plugins: plugins/ -> dist/seelex-gui-dev/plugins/（只覆盖，不删包内自加目录）
[build-dev] done: seelex_tui seelex-hub seelex-sessiond seelex_gui -> dist/bin/（旧路径 dist/dev/seelex.exe、dist/seelex-gui-dev/seelex-gui.exe 已换成 D18 转发壳）
```

产物清单（`Get-Item` + `Get-FileHash -Algorithm SHA256`，重建时刻 2026-11-02 21:23:49–21:24:05）：

| 产物 | 字节 | mtime | SHA256 |
|---|---|---|---|
| `dist/bin/seelex_tui.exe` | 29,619,712 | 2026-11-02 21:23:49 | `134C7D03895C7E52C417DE1F1C1D9FE1CF229454DD9D65FC87FCC6572EDBD3D7` |
| `dist/bin/seelex_gui.exe` | 32,507,392 | 2026-11-02 21:24:05 | `21DE46B5C8132F70742C5CD6017B77DEFD7BD080087C977A9FDE5A5589465DC1` |
| `dist/bin/seelex-hub.exe` | 17,904,640 | 2026-11-02 21:23:54 | `37BF0F874FDE196C4D40244CAA1D4963CB54FAF8A491FA5A45415E49819DDBBA` |
| `dist/bin/seelex-sessiond.exe` | 27,908,608 | 2026-11-02 21:23:57 | `D8D88AA9AF880C2D320A2D1FFD670162645D978AB4FBD733602283D7E5734A48` |

`dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 是 D18 转发壳，**不拿来当版本面证据**（见 `docs/2026-11-01-four-artifact-build/README.md`）。

---

## 2. 版本面校验（判据：退出码 0 且四产物逐字相同）

```powershell
G:\Tools\Git\Git\bin\bash.exe -c 'cd /g/Program/go/seelex-seelex-gate-wi-m5-artifacts && bash scripts/version-surface-check.sh --expect dev'
```

原文输出，**退出码 0**：

```
[version-surface] 一致（四个产物逐字相同）：
  seelex_tui:
    dev
    proto v6
  seelex_gui:
    dev
    proto v6
  seelex-hub:
    dev
    proto v6
  seelex-sessiond:
    dev
    proto v6
[version-surface] reference=dev
proto v6（四条完全相同的两行）
```

`--expect dev` 的含义：脚本拿四个产物的第一行（`Version`）逐字比对 `dev`，第二行必须是 `proto vN`，且四份输出按 LF 归一后 `cmp` 逐字相同。三条都过才退 0。

---

## 3. 四份 `--version` 原始输出（逐产物实读）

GUI 是 `-H windowsgui` 子系统，`$out = & exe --version` 读不到 stdout —— 这里一律 **重定向到文件再读字节**（`Start-Process -RedirectStandardOutput` + `File.ReadAllBytes`），与 `scripts/version-surface-check.sh` 头注释里记的坑一致。

| 产物 | 退出码 | 字节数 | 原始字节（hex） | 文本 |
|---|---|---|---|---|
| `seelex_tui.exe --version` | 0 | 13 | `64 65 76 0a 70 72 6f 74 6f 20 76 36 0a` | `dev␊proto v6␊` |
| `seelex_gui.exe --version` | 0 | 13 | `64 65 76 0a 70 72 6f 74 6f 20 76 36 0a` | `dev␊proto v6␊` |
| `seelex-hub.exe --version` | 0 | 13 | `64 65 76 0a 70 72 6f 74 6f 20 76 36 0a` | `dev␊proto v6␊` |
| `seelex-sessiond.exe --version` | 0 | 13 | `64 65 76 0a 70 72 6f 74 6f 20 76 36 0a` | `dev␊proto v6␊` |

读法说明：13 字节 = `dev\nproto v6\n`，**行尾是 LF（0a）不是 CRLF（0d 0a）**；四份 hex 完全相同，这就是"逐字相同"的字节级证据（不是靠肉眼读终端）。

---

## 4. 协议版本实测：真 hub 的 `hello` 回执 `proto_version = 6`

做法：用**重建出来的** `dist/bin/seelex-hub.exe` 起一块独立板子（独立 `--state-dir` + 独立管道 `\\.\pipe\seelex-hub-m5-hello3` + `--debug-endpoint 127.0.0.1:0`，**不碰本机真 hub**），再用同一个二进制 `debug rpc --method hello` 走**真 hello 握手**取值；验完 `taskkill` 掉该实例并确认进程已消失。

板子启动日志（第一行自报 `proto=v6`）：

```
seelex-hub 就绪：pipe=\\.\pipe\seelex-hub-m5-hello3 pid=7308 proto=v6 install=seelex-2c9ec8e8669b3494
```

`hello` 回执**原文**（stdout，`HELLO_EXIT=0`）：

```json
{
  "hub": {
    "install_id": "seelex-2c9ec8e8669b3494",
    "pid": 7308,
    "started_at": "2026-11-02T13:25:28.8070731Z",
    "boot_id": "boot-2026-10-31T11:19:00Z",
    "proto_version": 6
  },
  "proto_version": 6,
  "server_time": "2026-11-02T13:25:33.1677609Z",
  "implemented": [
    "board.state",
    "execution.subagent_list",
    "hello",
    "host.append",
    "host.approval.closed",
    "host.approval.open",
    "host.deregister",
    "host.drained",
    "host.heartbeat",
    "host.register",
    "host.subsession.exited",
    "host.subsession.progress",
    "host.subsession.spawned",
    "interaction.answer",
    "observer.ack",
    "observer.register",
    "observer.unregister",
    "orphan.dispose",
    "orphan.list",
    "session.create",
    "session.evict",
    "session.history",
    "session.list",
    "session.pin",
    "session.resume",
    "session.snapshot",
    "session.unpin",
    "turn.off",
    "turn.on"
  ],
  "features": {
    "backpressure": "wi-p3-backpressure",
    "history_window": "200",
    "lease_rpc": "wi-p1-lease",
    "milestone": "P1",
    "push": "wi-p1-push-rpc",
    "push_assembled": "yes",
    "read_api": "not_wired",
    "reindex": "wi-p3-reindex",
    "workitem": "wi-p1-index",
    "write_timeout": "5s"
  }
}
```

同一次调用的 stderr（回执来自握手后的同一条连接：`pid` 与板子启动日志一致）：

```
seelex-hub debug rpc: hello ok（板子 pid=7308 proto=v6，耗时 7ms）
```

补充读数（另起一块板子做 `board.state`，pid=8536，回执结构同源；用于确认"回执不是缓存的静态 JSON，而是这块活板子给的"）：

```json
{ "hub": { "install_id": "seelex-b41485e7d95b20c3", "pid": 8536, "started_at": "2026-11-02T13:24:48.4303725Z",
           "boot_id": "boot-2026-10-31T11:19:00Z", "proto_version": 6 },
  "proto_version": 6, "sessions": [], "busy_count": 0, "live_hosts": 0, "max_live_hosts": 4,
  "evictable": 0, "generated_at": "2026-11-02T13:24:50.6974315Z" }
```

收尾读数：`HUB_ALIVE=False`（两个实例都被 `taskkill //F` 结束，无遗留进程、无遗留管道）。

另有一条机械守卫在用例层钉住同一件事：`boot/version_surface_test.go` 的 `TestProtoVersionHasOneDeclaration`（`boot.protoVersion == contracthub.ProtoVersion`）与 `TestWriteVersionPrintsVersionAndProtocolVersion`（`<ver>\nproto v<n>\n` 两行格式）——它保证 `--version` 与握手用的是同一个常量（D25）。

---

## 5. 四条回归门槛（逐条读数）

命令一律在本 worktree 跑（`go1.26.1 windows/amd64`）：

| # | 命令 | 退出码 | 结论 | 原文摘录 |
|---|---|---|---|---|
| 1 | `go build ./...` | 0 | **绿** | 无输出（0 字节） |
| 2 | `go vet ./...` | 0 | **绿** | 无输出（0 字节） |
| 3 | `go test ./test/ -run TestTUIDependsOnlyOnContractLayers -count=1 -v` | 0 | **绿** | `--- PASS: TestTUIDependsOnlyOnContractLayers (0.32s)` / `PASS` / `ok  github.com/RedHuang-0622/seelex/test  0.624s`；依赖面读数见下 |
| 4 | `go test ./e2e/ -count=1` | 0 | **绿** | `ok  github.com/RedHuang-0622/seelex/e2e  18.552s` |

第 3 条的依赖面读数（原文）：

```
    tui_imports_test.go:57: tui 的 seelex 依赖面（判据 1 读数）=[github.com/RedHuang-0622/seelex/contract/dto github.com/RedHuang-0622/seelex/contract/hub github.com/RedHuang-0622/seelex/contract/protocol github.com/RedHuang-0622/seelex/kernel/event github.com/RedHuang-0622/seelex/tui/splash github.com/RedHuang-0622/seelex/tui]
```

> **与基线的一处差异（如实记，不是红）**：`docs/2026-11-09-subsession-isolation-baseline.md` §1 第 4 行记的读数没有 `contract/hub`，本次多了它 —— 阶段 3 的读面（`execution.subagent_list` 的索引投影）走的就是 `contract/hub` 的类型。用例本身禁止的是 `application` / `backend` / `store` 三个前缀（`test/tui_imports_test.go` 的 `tuiForbiddenDeps`），`contract/hub` 属允许的契约层，所以判绿成立；这条差异留给复核时对口径，不是回归。

---

## 6. 用户那 6 个未提交文件：前后对比（一字节未动）

对比方法：构建**之前**与**之后**分别对主工作区 `G:/Program/go/seelex` 的 6 个文件取 `Get-FileHash -Algorithm SHA256` + `git status --short`。

| 文件 | 字节 | 构建前 SHA256 | 构建后 SHA256 | 判定 |
|---|---|---|---|---|
| `gui/frontend/dist/assets/seelex-logo.png` | 10,617 | `189F4C245862966736D9EC87B545A2CC6E0A7771077F8FE472BD5AE57939E89B` | 同左 | 未变 |
| `gui/frontend/dist/brand-and-topbar.test.mjs` | 7,817 | `0DF3E701B09A6AF4E12819F2E5308FE772494D8AEFD95CB490362E879A083094` | 同左 | 未变 |
| `gui/frontend/dist/styles.css` | 364,078 | `0B45928CB2100887F9C28FFAD0AA320EAA5A7A00019D998DEDA7673D167495A0` | 同左 | 未变 |
| `gui/icons/seelex.ico` | 47,916 | `F97F8AC018E158ACECBD50EFC409E7D654CCD8324C4A2938200829311E09E3B6` | 同左 | 未变 |
| `rsrc_windows_amd64.syso` | 48,538 | `5A010C1F8A0D51A8DA395819C772150FBDE5DE47EB5732FC7C5B64B1CFBA133E` | 同左 | 未变 |
| `scripts/make-icon.sh` | 3,885 | `6B00FB084B8AD78A2B440EE783E7B003244B6F5C9EA046B86493CBF069C21461` | 同左 | 未变 |

主工作区 `git status --short` 构建后原文（与构建前**逐行相同**，仍只有它们自己的 `M`，没有新增、没有未跟踪废料）：

```
 M gui/frontend/dist/assets/seelex-logo.png
 M gui/frontend/dist/brand-and-topbar.test.mjs
 M gui/frontend/dist/styles.css
 M gui/icons/seelex.ico
 M rsrc_windows_amd64.syso
 M scripts/make-icon.sh
```

为什么重建不会重写它们：`scripts/build-dev.sh` 的 gui 组**不跑**前端构建（`go build -tags gui,desktop,production .`，前端资产由 `go:embed` 吃提交态的 `gui/frontend/dist`），它只往 `dist/seelex-gui-dev/{config,plugins}` 同步包内副本；`make-icon.sh` 不在构建路径上被调用。全部产物写入 `dist/`，而 `dist/` 不在版本库内（`git ls-files dist` 为空）。

---

## 7. 本轮没做的、以及留给复核的口径

- **没跑** `go test ./...` 全量（不在本件四条门槛内；基线 `docs/2026-11-09-subsession-isolation-baseline.md` §2 记的那条满载偶发项 `TestMaintenanceCompactionPushKeepsInteractionFaceLive` 因此本轮未复测）。
- **没重建**主工作区 `G:/Program/go/seelex/dist/bin`：本次四产物建在 worktree 里（`SEELEX_BUILD_IN_WORKTREE=1`），主工作区那份产物与用户的 6 个文件保持原样。要不要把本次产物同步回主工作区，由 leader 决定。
- 产物是 `-s -w` 的 dev 构建（`Version=dev`），不是发布版 tag；版本面判据比的是"四产物彼此逐字相同"，不是"等于某个发布号"。

---

## 8. 阶段 1–4 的判据证据（本阶段只是收口，不重跑）

| 阶段 | 判据（用例 / 文档） | 证据路径 |
|---|---|---|
| 1 真起子进程 | `TestSubsessionChildRegistersWithHubAndAttribution` / `TestSubsessionDepthGateRefusesNestedLayer` / `TestSubsessionProcessSwitchGovernsDelegation` / `TestSubsessionSpawnOriginIsReachable` | `test/subsession_process_test.go` |
| 2 写探针 | `TestSubsessionChildTurnToolStepsReachBoardAsProgress` | `test/subsession_turn_progress_test.go` |
| 3 读面 | `TestSubsessionReadSurfaceInDriverForm` | `test/subsession_read_surface_test.go` |
| 4 结果返回 | `TestSubsessionResultParentReadMatchesDisk` / `TestSubsessionResultFailurePathCarriesErrorAndExitCode` / `TestSubsessionResultHardKillStillYieldsTerminal` / `TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch` | `test/subsession_result_acceptance_test.go`；说明书 `test/subsession_result_acceptance.md` |
| 基线对照 | 阶段 0 的绿/红快照（八组命令 + 满载偶发项） | `docs/2026-11-09-subsession-isolation-baseline.md` |
| 契约与版本面索引 | 阶段 0 契约盘点 §9 交付物与证据索引 | `docs/2026-11-09-subsession-dataflow/README.md` §9 |
