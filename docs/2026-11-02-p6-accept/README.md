# P6 验收证据包（可离线复核的那一半）

> 采集人：host（work item `wi-p6-accept`）
> 采集时间：2026-11-02 05:00–05:35（本机 Windows / PowerShell 5.1）
> 分支：`seelex/host-wi-p6-accept-sweep`（worktree `G:\Program\go\seelex-seelex-host-wi-p6-accept-sweep`）
> HEAD：`6599b7e1 feat(hitl): 提案影响面强制标档 ……（wi-p5b-proposal）`，与 `main` 同点
> 基线口径：`74c19c8b`（`docs/arch/session-split-implementation-spec.md` §“P6 前置已知架构红灯”所引用的核实点）+ `git worktree` 无 dirty 改动
> 工具链：`go version go1.26.1 windows/amd64`、`node v24.11.0`
> 约束遵守：全程未使用 `computer_*` 族工具，未置顶/未抢前台/未合成输入；用户 GUI（pid 11316）未被触碰。

**这份文档只写我跑出来的东西。** 凡是我跑不到的（托盘图标、真机冷恢复后 GUI 重开等），第 5 节只列清单，不代劳、不推测。

---

## 1. 四产物 `--version` 一致性

命令（四条同一口径，先重定向再读，避免 GUI 子系统产物无控制台时抓不到输出）：

```powershell
Start-Process -FilePath 'G:\Program\go\seelex\dist\bin\<artifact>' -ArgumentList '--version' `
  -NoNewWindow -Wait -PassThru -RedirectStandardOutput out.txt -RedirectStandardError err.txt
```

| 产物 | 退出码 | stdout 原文 | stderr |
|---|---|---|---|
| `dist/bin/seelex_tui.exe` | 0 | `dev`<br>`proto v4` | 空 |
| `dist/bin/seelex_gui.exe` | 0 | `dev`<br>`proto v4` | 空 |
| `dist/bin/seelex-hub.exe` | 0 | `dev`<br>`proto v4` | 空 |
| `dist/bin/seelex-sessiond.exe` | 0 | `dev`<br>`proto v4` | 空 |

- 四条逐字一致（`Version=dev`，`ProtoVersion=4`）。判据 1 **机械通过**。
- 采集陷阱（如实记录）：`seelex_gui.exe --version` 若直接在当前控制台里跑，**stdout 为空**（GUI 子系统 + 未继承控制台句柄），退出码仍是 0；`seelex_tui.exe` 直接跑时也曾只回显首行 `dev`。**必须用 `Start-Process -RedirectStandardOutput` 才能拿到完整两行**。这不是版本不一致，是采集方式差异 —— leader 复跑时若看到“GUI 无输出”，大概率是踩了同一条。
- 采集时产物时间戳：`seelex-hub.exe` 2026-11-02 04:43:52、`seelex-sessiond.exe` 04:44:00、`seelex_tui.exe` 04:43:20、`seelex_gui.exe` 04:52:14；生成逻辑见 `scripts/build-dev.sh`，版本串来自 `internal/buildinfo` + `boot/health.go:WriteVersion`（`%s\nproto v%d\n`）。

---

## 2. headless `debug rpc --method board.state`

**结论：这条判据当前无法验证 —— CLI 子命令不存在，且 hub 没有 127.0.0.1 环回端点。这是“未实现”，不是“红”。**

实测（`dist/bin/seelex-hub.exe`）：

```powershell
& .\seelex-hub.exe debug rpc --method board.state
```

结果：**不报用法错误、不打印任何输出、进程进入 `boot.RunHub` 服务循环挂住**；本次调用在工具侧跑满 30 分钟后被超时终止，期间零输出、零 RPC 回执。事后核对进程表确认没有遗留 hub 进程（我的超时杀掉的是我自己起的那个，用户 GUI pid 11316 未受影响）。

代码侧证据：

- `infra/hub/main.go` 的 flag 集只有 `--version` / `--health` / `--state-dir` / `--pipe-path` / `--store-path` / `--debug-endpoint`；`flag` 在第一个非 flag 参数 `debug` 处停止解析，剩余 `rpc --method board.state` 被当位置参数忽略，于是走默认 `boot.RunHub` 分支。**没有子命令分发。**
- `boot/hub.go:48-49` 注释原文：`DebugEndpoint ... （P6 见 wi-p6-headless；P1 只透传）`；`boot/hub_endpoint.go` 里 `DebugEndpoint` 只是 `hub.endpoint.json` 的一个字段；在 `boot/*.go` 里搜 `net.Listen` / `127.0.0.1` 无命中 —— **没有监听器，也就没有环回**。hub 对外只有命名管道 `\\.\pipe\seelex-hub`（或 Unix socket）。

因此：§5 第 9 条要等 `wi-p6-headless` 的 `debug rpc` 子命令 + loopback 端点落地后才能机械复核。**我没有用“起一个 hub 再用别的客户端打管道”来冒充这条判据**。

### 2.1 leader 补记（2026-11-02 06:50）：这条判据**现已成立**

`wi-p6-headless` 落地后，子命令与环回端点都存在了。我用**隔离实例**验证——独立 `--state-dir` 与独立 `--pipe-path`，不碰任何在用 hub，也不与 teammate 的测试抢管道：

```powershell
$sd = "$env:TEMP\hub-selfcheck-<rand>"
seelex-hub.exe --state-dir $sd --pipe-path \\.\pipe\seelex-hub-selfcheck-<rand> --debug-endpoint 127.0.0.1:0
```

`hub.endpoint.json` 随即出现 `debug_endpoint`（`--debug-endpoint` 缺省不开时该字段不存在，与 `--help` 一致）：

```json
{ "pipe": "\\\\.\\pipe\\seelex-hub-selfcheck-a3b1cd6f", "pid": 16048,
  "boot_id": "boot-2026-10-31T11:19:00Z", "proto_version": 5,
  "debug_endpoint": "127.0.0.1:55823" }
```

```powershell
& .\seelex-hub.exe debug rpc --method board.state --state-dir $sd     # exit=0
& .\seelex-hub.exe debug rpc --method session.list --state-dir $sd    # exit=0
```

`board.state` 返回（节选）：`{"hub":{"install_id":"seelex-…","pid":16048,"boot_id":"…","proto_version":5},"proto_version":5,"sessions":[]}`；`session.list` 返回 `{"sessions":[],"count":0}`。验证完 `Kill()` 掉该实例，无遗留进程。

顺带确认两条 CLI 行为：`debug rpc` **不接受** `--pipe-path`（它从 `--state-dir` 的 `hub.endpoint.json` 读 `debug_endpoint`），传了会 `exit=2` 并打印用法；非法 flag 有显式报错，不是静默忽略（这正是 §2 原文里旧二进制"不报错直接挂住"的反面）。

**因此 §5.1 第 9 条应从"⛔ 无法验证（未实现）"改判为 ✅ 通过。** §2 原文保留，那是当时的真实读数。

---

## 3. 测试矩阵

### 3.1 `go test ./...`（全量，`-count=1`，2026-11-02 05:00:56 → 05:11:13，墙钟约 10m17s）

```powershell
go test ./... -count=1 -json | Out-File -Encoding utf8 .p6accept-tmp/gotest.json   # 退出码 1
```

汇总：**178 个包 → pass 151 / fail 5 / skip 22（skip 全是“无测试文件/仅文档”的包）**

| 结果 | 包 | 耗时 |
|---|---|---|
| FAIL | `github.com/RedHuang-0622/seelex/application/assembly/integration` | 600.8s（10 分钟测试超时被杀） |
| FAIL | `github.com/RedHuang-0622/seelex/test` | 145.1s |
| FAIL | `github.com/RedHuang-0622/seelex/e2e` | 127.9s |
| FAIL | `github.com/RedHuang-0622/seelex/application` | 41.3s |
| FAIL | `github.com/RedHuang-0622/seelex/backend/engine/schedule` | 6.9s |

逐包明细（178 行，机械生成，`fail` / `skip` 之外的即 `pass`）：

| 缁撴灉 | 鍖?| 鑰楁椂 |
|---|---|---|
| **FAIL** | `./application/assembly/integration` | 600.8s |
| **FAIL** | `./test` | 145.1s |
| **FAIL** | `./e2e` | 127.9s |
| **FAIL** | `./application` | 41.3s |
| **FAIL** | `./backend/engine/schedule` | 6.9s |
| skip | `.` | 0.0s |
| skip | `./application/assembly` | 0.0s |
| skip | `./internal/startup` | 0s |
| skip | `./internal/buildinfo` | 0s |
| skip | `./internal/host` | 0s |
| skip | `./kernel/board/boardtest` | 0s |
| skip | `./internal/winhide` | 0s |
| skip | `./internal/testutil` | 0s |
| skip | `./infra/sessiond` | 0s |
| skip | `./driver/hubclient` | 0s |
| skip | `./docs/2026-10-23-ssh-tool-transport-mvp` | 0s |
| skip | `./docs/2026-10-23-permission-assembly-mvp` | 0s |
| skip | `./infra/hub` | 0s |
| skip | `./headless` | 0s |
| skip | `./driver/port` | 0s |
| skip | `./store/project` | 0s |
| skip | `./tui/splash` | 0s |
| skip | `./store/record` | 0s |
| skip | `./application/assembly/continuation` | 0s |
| skip | `./store/internal/textsanitize` | 0s |
| skip | `./backend/tool/ssh/sshprobe` | 0s |
| skip | `./kernel/state` | 0s |
| ok | `./store` | 207.3s |
| ok | `./backend/tool/worktree` | 132.4s |
| ok | `./backend/engine/assemble` | 126.2s |
| ok | `./store/workspace` | 97.8s |
| ok | `./backend/tool/registry` | 41.8s |
| ok | `./application/hitl/checkpoint` | 36.8s |
| ok | `./store/board` | 25.8s |
| ok | `./application/hub/server` | 22.6s |
| ok | `./boot` | 12.8s |
| ok | `./application/assembly/architecture` | 12.6s |
| ok | `./store/role` | 9.8s |
| ok | `./kernel/goal` | 9.5s |
| ok | `./backend/tool/websearch` | 8.5s |
| ok | `./internal/docker` | 8.0s |
| ok | `./gui` | 7.1s |
| ok | `./backend/tool/ssh` | 7.1s |
| ok | `./store/root` | 6.8s |
| ok | `./backend/tool/search` | 6.7s |
| ok | `./backend/multiagent/teamwork` | 5.9s |
| ok | `./store/decision` | 5.7s |
| ok | `./backend/tool/io/multimodal` | 5.5s |
| ok | `./backend/tool/io/fs` | 5.3s |
| ok | `./backend/tool/node` | 5.2s |
| ok | `./application/conversation` | 5.2s |
| ok | `./gui/terminal` | 5.2s |
| ok | `./store/session` | 4.9s |
| ok | `./store/memory` | 4.8s |
| ok | `./kernel/limit` | 4.7s |
| ok | `./internal/config` | 4.7s |
| ok | `./application/session/viewstate` | 4.6s |
| ok | `./backend/engine/account` | 4.6s |
| ok | `./application/goal` | 4.5s |
| ok | `./store/artifact` | 4.4s |
| ok | `./kernel/prompt` | 4.4s |
| ok | `./backend/engine/context/seelectx` | 4.2s |
| ok | `./internal/model` | 4.2s |
| ok | `./store/teamwork` | 4.1s |
| ok | `./backend/workunit` | 4.1s |
| ok | `./backend/multiagent/resume` | 4.0s |
| ok | `./store/workunit` | 4.0s |
| ok | `./kernel/board` | 4.0s |
| ok | `./middle/view/sessionaccess` | 3.8s |
| ok | `./internal/bootseed` | 3.8s |
| ok | `./backend/tool/fork` | 3.8s |
| ok | `./application/execution/taskcontext` | 3.8s |
| ok | `./application/conversation/edit` | 3.7s |
| ok | `./application/session` | 3.7s |
| ok | `./kernel/session` | 3.7s |
| ok | `./application/decision` | 3.7s |
| ok | `./contract/hub` | 3.5s |
| ok | `./application/conversation/search` | 3.5s |
| ok | `./middle/protocol/event` | 3.5s |
| ok | `./application/workspace` | 3.5s |
| ok | `./backend/multiagent/team` | 3.4s |
| ok | `./kernel/task` | 3.4s |
| ok | `./application/reference` | 3.3s |
| ok | `./backend/limit/accountwindow` | 3.3s |
| ok | `./backend/tool/computer` | 3.3s |
| ok | `./application/admin` | 3.3s |
| ok | `./backend/engine/plugin` | 3.2s |
| ok | `./application/session/query` | 3.2s |
| ok | `./internal/telemetry` | 3.2s |
| ok | `./application/execution/toolhooks` | 3.2s |
| ok | `./internal/jsonobj` | 3.1s |
| ok | `./kernel/contextcontrol` | 3.1s |
| ok | `./application/history` | 3.1s |
| ok | `./backend/engine/mcp` | 3.0s |
| ok | `./backend/engine/context/seelectx/lifecycle` | 3.0s |
| ok | `./backend/tool/jobs` | 3.0s |
| ok | `./backend/multiagent/agentsession` | 3.0s |
| ok | `./application/prompt` | 3.0s |
| ok | `./application/admin/scheduler` | 2.9s |
| ok | `./backend/tool/reference` | 2.9s |
| ok | `./application/execution` | 2.9s |
| ok | `./application/policy` | 2.9s |
| ok | `./application/errorpresentation` | 2.8s |
| ok | `./application/execution/table` | 2.8s |
| ok | `./backend/engine/mcp/mcpstack` | 2.8s |
| ok | `./backend/tool/io/attachment` | 2.8s |
| ok | `./kernel/sessionpolicy` | 2.8s |
| ok | `./internal/frontmatter` | 2.8s |
| ok | `./application/hub` | 2.8s |
| ok | `./store/internal/layout` | 2.8s |
| ok | `./kernel/context/draft` | 2.7s |
| ok | `./store/schedule` | 2.7s |
| ok | `./application/input/command` | 2.6s |
| ok | `./backend/limit/approval` | 2.6s |
| ok | `./backend/multiagent/subagent` | 2.6s |
| ok | `./middle/switch/history` | 2.5s |
| ok | `./application/lifecycle` | 2.5s |
| ok | `./application/session/cold` | 2.5s |
| ok | `./infra/legacy-launcher` | 2.5s |
| ok | `./backend/tool/computer/mcp` | 2.5s |
| ok | `./contract/protocol` | 2.5s |
| ok | `./backend/tool/review` | 2.4s |
| ok | `./backend/limit/overlay` | 2.4s |
| ok | `./middle/protocol/model` | 2.4s |
| ok | `./backend/engine/context/seelectx/compactor` | 2.4s |
| ok | `./application/session/state` | 2.4s |
| ok | `./contract` | 2.3s |
| ok | `./backend/engine/plugin/visibility` | 2.3s |
| ok | `./application/execution/toolrecord` | 2.3s |
| ok | `./backend/limit/policy` | 2.3s |
| ok | `./application/execution/subagentview` | 2.3s |
| ok | `./kernel/limit/tier` | 2.3s |
| ok | `./backend/tool/memory` | 2.2s |
| ok | `./internal/host/boardrouter` | 2.2s |
| ok | `./application/workspace/switch` | 2.2s |
| ok | `./kernel/event` | 2.2s |
| ok | `./application/input` | 2.2s |
| ok | `./store/context` | 2.2s |
| ok | `./kernel/context/prefixprobe` | 2.2s |
| ok | `./backend/engine/mcp/mcpstack/config` | 2.2s |
| ok | `./backend/tool/task` | 2.1s |
| ok | `./tui` | 2.1s |
| ok | `./contract/dto` | 2.0s |
| ok | `./backend/limit/gate` | 2.0s |
| ok | `./application/session/residency` | 2.0s |
| ok | `./backend/engine/context/seelectx/search` | 2.0s |
| ok | `./application/review` | 2.0s |
| ok | `./backend/engine/context/seelectx/memory` | 2.0s |
| ok | `./backend/engine/context/seelectx/tokens` | 1.9s |
| ok | `./internal/stablehash` | 1.9s |
| ok | `./middle/residency` | 1.9s |
| ok | `./backend/engine/skill` | 1.8s |
| ok | `./backend/engine/context/seelectx/provider` | 1.8s |
| ok | `./application/session/runtime` | 1.8s |
| ok | `./kernel/react` | 1.8s |
| ok | `./kernel/worktable` | 1.7s |
| ok | `./application/event` | 1.7s |
| ok | `./kernel/prompt/assets` | 1.7s |
| ok | `./application/window` | 1.7s |
| ok | `./backend/engine/context/seelectx/merger` | 1.6s |
| ok | `./application/observability` | 1.6s |
| ok | `./application/session/fork` | 1.6s |
| ok | `./backend/tool/io/media` | 1.5s |
| ok | `./internal/actor` | 1.5s |
| ok | `./kernel/limit/effort` | 1.4s |
| ok | `./backend/engine/input` | 1.4s |
| ok | `./backend/engine/context/seelectx/snapshot` | 1.3s |
| ok | `./kernel/rolesessions` | 1.3s |
| ok | `./internal/stream` | 1.3s |
| ok | `./kernel/limit/loop` | 1.3s |
| ok | `./kernel/context` | 1.3s |
| ok | `./console` | 0.9s |
| ok | `./e2e/scenario` | 0.9s |
| ok | `./application/conversation/context` | 0.8s |
| ok | `./application/assemblytest` | 0.8s |
| ok | `./application/session/history` | 0.7s |
| ok | `./backend/engine/obs` | 0.7s |
| ok | `./backend/tool/io/imageattach` | 0.6s |

### 3.2 `node --test gui/frontend/dist/*.test.mjs`

```powershell
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object FullName)   # 退出码 0
```

原文尾段：

```text
◇ tests 1079
◇ suites 0
◇ pass 1079
◇ fail 0
◇ cancelled 0
◇ skipped 0
◇ duration_ms 17676.0347
```

判据通过：**1079/1079 绿**，无 skip、无 cancelled。`node v24.11.0`。

---

## 4. 剩余红清单与归因

归因口径（说清我用的尺子，方便 leader 反驳我）：`git log 74c19c8b..HEAD -- <路径>` 判定“本区间内该路径有没有被本会话动过”；`git merge-base --is-ancestor <commit> 74c19c8b` 判定“某改动是否已在基线里”。**没有用 `git stash` 对照**：工作区从 HEAD 起就是干净的（`git status --porcelain` 空），stash 对照在这里不产生信息。

| # | 文件/用例 | 失败原文（摘录） | 归属 | 支撑证据 |
|---|---|---|---|---|
| 1 | `e2e` `TestEveryGoPackageDirectoryHasReadme`（`layout_test.go:343`） | `Go package directory "driver\port" has no README.md`（同类：`driver\hubclient`、`infra\hub`、`infra\sessiond`、`infra\legacy-launcher`、`application\assembly\continuation`） | **本会话引入**（前 5 个包）；`application/assembly/continuation` **既有** | 新增包首次提交：`driver/port`+`driver/hubclient` → `f9af07a1`（2026-11-01，wi-p4-remote-ports）；`infra/hub`+`infra/sessiond` → `e425a42e`（2026-11-01，wi-p0-infra）；`infra/legacy-launcher` → `5ad8cff7`（2026-11-02，wi-p4-build）；`application/assembly/continuation` → `da373609`（2026-10-29，早于基线）。`Test-Path <pkg>/README.md` 六处均为 `False` |
| 2 | `e2e` `TestTUIStaysOnApplicationBoundary`（`application_boundary_test.go:40`） | `tui/dependencies.go 绕过 Application 边界直接依赖 .../kernel/event`（同：`tui/stream.go`、`tui/tui.go`、`tui/queue_edit_test.go`、`tui/tui_test.go`） | **既有**（基线即红；根因是本 goal P4 `tui-wire`） | `git log 74c19c8b..HEAD -- tui/` 无提交；`git merge-base --is-ancestor d26a319d 74c19c8b` → exit 0（`d26a319d` 已在基线内）|
| 3 | `e2e` `TestStoreDDDM10FacadeGate`（`store_ddd_m10_facade_gate_test.go:61`） | `生产文件 boot/hub.go 新增了根 store import：M10 import ratchet 只许收缩`（同：`boot/hub_index.go`、`boot/hub_journal.go`、`boot/hub_reads.go`、`boot/sessiond_assembly.go`） | **本会话引入** | 这些 boot 文件在 `74c19c8b..HEAD` 内有提交（`git log -- boot/`：`32a66c6e`、`b6afd9b5`、`068a5b21`、`06cdb858`、`6599b7e1` 等 P2/P4/P5 提交）|
| 4 | `e2e` `TestStoreDDDMCompactStackReadFaceGate`（`store_ddd_context_gate_test.go:39`） | `backend/engine/assemble/runtime.go does not use the compact-stack read face` | **未定性（保守归既有债）** | 本区间无提交触及该判断点；`runtime.go` 本身在基线即超预算（1036>1024）。我不替它编归属 |
| 5 | `e2e` `TestContractDependencyClosureIsStdlibOrAllowlisted`（`facade_boundary_test.go:489`） | `契约层闭包新增了非 stdlib 依赖（plan §1.2：contract 允许依赖只有 stdlib）：` | **本会话引入（判定强度：中）** | `contract/hub` 于本区间新增（`f9af07a1`/`d4c2238a`/`068a5b21`）。**注意**：失败原文只给了标题行，具体依赖项被 go 的 indent 换行到后续行，我未逐条抄全 —— leader 复跑时请展开该行 |
| 6 | `e2e` `TestFacadeDependencyClosureRatchet`（`facade_boundary_test.go:464`） | `门面依赖闭包新增了未登记 Seelex 包（plan §1.3 I1 只许收缩）：` | **本会话引入（判定强度：中）** | 同上：新增的门面包 `driver/port`、`driver/hubclient`、`contract/hub` 均在本区间落地 |
| 7 | `e2e` `TestFrontendDirectImportsStayInsideFacade`（`facade_boundary_test.go:509`） | `./tui 直接 import 了门面之外的 Seelex 包：` | **既有**（与 #2 同源） | `git log 74c19c8b..HEAD -- tui/` 无提交 |
| 8 | `e2e` `TestStoreTestFilesImportNothingUpward`（`store_boundary_test.go:152`） | `store 的测试文件 import 了向上的 Seelex 包（I6）：` | **未定性（既有嫌疑）** | 本区间无 `store/*_test.go` 进入 HEAD 的提交（store-reads 那件未合入）；未逐条核对依赖项 |
| 9 | `e2e` `TestSubagentStatusVocabularyGate`（`subagent_status_vocabulary_gate_test.go:344`） | `白名单过期：backend/tool/registry/async_exec.go 的 "killed" 已经不再命中` | **本会话引入** | `backend/tool/registry/async_payload.go` 首次提交 `4ebcac8f`（wi-p4-busy-durable 为压回 1069 行预算做的搬迁）—— 字符串随搬迁离开 `async_exec.go`，白名单定位失效 |
| 10 | `application` `TestApplicationArchitectureBudget`（`architecture_budget_test.go:73`） | `application/assembly 生产代码 = 6583 行，预算 = 6467：装配层规模只能保持或收紧` | **未定性（依赖基线起点；按 `74c19c8b` 口径为既有）** | `git log 74c19c8b..HEAD -- 'application/assembly/*.go'` 只有 1 条且是测试文件（`3c9afe47`）；若以 **P0 起点**为基线，则可能由本 goal 装配层接线推高 —— 请 leader 用 P0 起点复核，我不下结论 |
| 11 | `backend/engine/schedule` `TestSchedulerShutdownStopsExecution`（`schedule_test.go:695`） | `task kept running after shutdown: {ID:sched_1793566946284953800 Name:停机任务 ...}` | **既有 + 全量口径下的时序性红** | 本区间无提交触及 `backend/engine/schedule`；单跑复跑 **通过**：`go test ./backend/engine/schedule/ -run TestSchedulerShutdownStopsExecution -count=1` → `ok ... 1.856s` |
| 12 | `test` `TestProjectBoardWriteEndToEndFromTodoTool`（`project_board_write_test.go:131`） | `折叠读 = 0 行，期望 1：[]dto.ProjectBoardRow{}` | **既有 + 全量口径下的偶发红** | 用例与 `store/project` 最后改动分别在 2026-10-16 / 2026-10-28（`53d9fb87` / `ed6d6182`），早于基线；单跑复跑 **通过**：`go test ./test/ -run TestProjectBoardWriteEndToEndFromTodoTool -count=1` → `ok ... 3.504s`（该用例依赖去抖窗，时间驱动）|
| 13 | `test` `TestTwoRunningViewThirdThenSwitchedFinishesCold`（`repro_two_running_view_third_then_switched_finishes_test.go:252`） | `cold C status = "idle", want restoring` | **待人拍板（不是待修 bug）** | 这是冷恢复语义用例：要求“第三个运行中视图在被切走再切回时以 restoring 冷起”。**要不要按这个语义收口，得人拍板**；我只把它归到这一格，没有动它、没有加 skip、没有改断言 |
| 14 | `application/assembly/integration`（整包） | 无 FAIL 行 —— 整包 600.8s 后 `test timed out` 被杀；trace 里最后一个 `run` 是 `TestLifecycleFaultPanicsAfterDegrade`（05:01:46） | **未定性（全量口径 vs 单跑不一致）** | 单跑该用例：`go test ./application/assembly/integration/ -run TestLifecycleFaultPanicsAfterDegrade -count=1 -timeout 150s` → `ok ... 0.426s`。即：全量并发下挂住、单跑过。请 leader 用 `-p 1`（串行）复跑定性 |

---

## 5. 一页结论

> **⚠ 本节写于 2026-11-02 05:44，已过期，不要照它下结论。**
>
> 之后 land 的改动让其中多条事实失效：
> - `arch-gate-repair`（`50eb2b49`）修掉了 7 条被 P0–P5 顶破的 e2e 门禁，"5 包红"的读数不再是当前状态；
> - `store-root-shrink`（`b9555d68`）把 M10 根 store 允许清单从 13 收到 12；
> - `ProtoVersion` 已从 4 升到 **5**，§5.1 里"四条逐字 `dev` / `proto v4`"**已不成立**（现为 `dev` / `proto v5`，4/4 实测见 §6）；
> - §5.1 末行"`debug rpc --method board.state` 子命令与 loopback 端点都不存在（未实现）"**也已不成立**：2026-11-02 06:50 用 `seelex-hub --help` 实测到 `seelex-hub debug rpc --method <name> [--params <json>]` 与 `--debug-endpoint`（只环回）都已存在。
>
> **当前有效结论**见 §6（产物重建与 4/4 版本面）、§7（store 收缩的验收限度与留债）以及 leader 的收口说明。本节原文保留不改写——那是当时那一刻的真实证据来源，改它等于伪造审计。

### 5.1 已经可以机械验证通过的（我这轮亲手跑过）

| §5 判据 | 结论 | 证据 |
|---|---|---|
| 1. 四产物 `--version` 一致 | ✅ 通过 | 第 1 节，四条逐字 `dev` / `proto v4` |
| 10a. `node --test gui/frontend/dist/*.test.mjs` 全绿 | ✅ 通过 | 第 3.2 节，1079/1079、`fail 0` |
| 10b. `go test ./...` | ❌ 未通过：178 包 / 5 包红（2 包为全量口径偶发、1 包挂超时、1 条待人拍板、其余为门面/预算类 gate） | 第 3.1、4 节 |
| 9. `seelex-hub debug rpc --method board.state` | ⛔ 无法验证：子命令与 loopback 端点都不存在（未实现） | 第 2 节 |

### 5.2 必须由人在真实机器上眯一眼（本清单只列出，我不代劳、不截图）

1. `seelex_gui.exe` 起真 hub、开会话、`turn.on` 后关窗 → 托盘图标可见（判据 2）。
2. 托盘右键“退出”后无残留 GUI 进程（判据 3 的下半段）。
3. `kill -9` hub 后 `ps` 无孤儿 A；重启后会话 `resume` 有效（判据 4）—— **这条与 #13 冷恢复用例同源，建议和人拍板一起看**。
4. 开 6 个会话压 `MaxLiveHosts`，最旧空闲被淘汰、`resume` 仍成功（判据 5）。
5. 空闲会话 15 分钟后被清掉、busy 不误杀（判据 6）。
6. 托盘二段式 supervisor：webview 崩了 supervisor/host 还在（`wi-p6-tray2` 的口径）。
7. 真机上的审批卡全链（提案 + 影响面 + 回执）—— 需要人眼确认卡片渲染，不属我这半。

### 5.3 我这半没做/做不了的，明说

- 我没有在**本 worktree 内重新构建**四产物（本 worktree 无 `dist/bin`），用的是主工作区 `G:\Program\go\seelex\dist\bin` 下 04:43–04:52 构建的产物；`--version` 只反映 `buildinfo.Version`，不能证明二进制逐字节等于 HEAD 构建。若要更强证据，需在干净目录跑一次 `scripts/build-dev.sh all` 再比对。
- 我没有做 `-race` 口径的全量复跑（单次 `-race` 全量在本机远超 5 分钟串行预算）；`store/lock_hotspot_test.go` 的 30ms 护栏本包在本次全量里是 **pass**，但**未在 `-race` 下确认**，请以 leader 的 `-race` 复跑为准。
- 失败原文里的中文在多字节截断处有个别乱码字符（`�`），是 PowerShell 采集编码所致，不是测试输出本身有问题；数值与英文原文未受影响。
- 如果 leader 复跑的数字与本文不一致：**以各自的原始输出为准，别抹平**。我这边最可能的分歧点是 #11/#12/#14 —— 它们是“全量并发下红、单跑绿”的三条。

## 6. 补记（2026-11-02 06:32，leader）：`dist/bin` 曾落后一整版，已重建

**发现**：§5.3 已诚实交代本文用的是主工作区 `dist/bin` 里 04:43–04:52 构建的产物。我核了那些产物的 `--version`：**三个控制台产物全报 `proto v4`**，而源码 `contract/hub/version.go` 已是 `const ProtoVersion = 5`（`00a374bf`，05:58:24 落地）。产物时间戳停在 **05:21**。

**后果**（这不是美观问题）：`dist/bin` 正是 §1「四产物 `--version` 逐字一致」这条判据的对象。产物停在 v4、源码是 v5 时，拿旧产物去连新 hub，会被版本门禁回 `VERSION_UNSUPPORTED` **直接拒掉**——P0/P6 这条判据在当时的 HEAD 上是**不成立**的。

**根因（三环相扣，缺一环不成立）**：

1. teammate 的提交是在**自己的 worktree** 里产生的，post-commit 在**那里**触发；
2. `scripts/build-dev.sh` 的 `is_linked_worktree()`（比较 `git rev-parse --git-dir` 与 `--git-common-dir`）默认**在 linked worktree 里跳过构建**，需 `SEELEX_BUILD_IN_WORKTREE=1` 才建；
3. settle 到 main 走 rebase / fast-forward，**不产生新提交事件** → main 侧 post-commit 永不触发。

→ **任何 teammate 交付的改动都不会重建 `dist/bin`**；只有 leader 在 main 工作区亲手 `git commit` 的改动才会（`5bab9ede` 05:20:19 → 产物 05:21，正是如此）。

**已做**：在 main 强制重建（`SEELEX_BUILD_PARTS=all scripts/build-dev.sh`，`exit=0`，四产物 06:32:19–06:32:54）。复核 `seelex-hub` / `seelex-sessiond` / `seelex_tui` 三条 `--version` 均为 `dev` + **`proto v5`**，与源码一致。

**`seelex_gui.exe` 的版本面**：06:52 用仓库自带的机械守卫 `scripts/version-surface-check.sh` 跑过（该脚本对 GUI 专门做了**重定向到文件 + `timeout` 兜底**，见其头部注释的「两个坑」：`-H windowsgui` 子系统下 stdout 不在控制台、CRLF 需按 LF 归一），**exit=0，四个产物逐字相同**：

```text
seelex_tui       dev / proto v5
seelex_gui       dev / proto v5
seelex-hub       dev / proto v5
seelex-sessiond  dev / proto v5
```

（此前记录的"GUI 只印一行 Version"的缺口已不存在——四个产物都印两行。）**因此 P0 判据「四产物 `--version` 与 `ProtoVersion` 完全一致」在 HEAD 上是实测成立的**，不再是 3/4 的待验状态。

**跟进项（未做）**：根治要看 settle 路径——要么用 `git merge --no-ff` 产生提交事件，要么 settle 之后由 leader 显式触发一次重建。仅靠 post-commit 在 ff 落地场景下**不可靠**。在根治之前，每次 teammate 交付落地后都必须手动重建一次，否则 `dist/bin` 会静默变旧。

> **2026-11-02 06:45 更新**：已根治。`git merge`（含 fast-forward）会触发 `post-merge`，而 ff 正是缺的那一环。新增 `.githooks/post-merge` 把 `ORIG_HEAD..HEAD` 交给 `post-commit --range`，**复用同一套产物组判定**（不另立第二份规则）；钩子自测 20/22 → **24/24 全绿**；并用真 `git merge`（`--ff-only` 与 `--no-ff`）实测确认 git **确实会调用**它。仍未覆盖：`git rebase` / `reset` 落盘不触发本钩子，那类落地仍需手动重建。详见 `0f84a276`。

## 7. `wi-p6-store-root-shrink` 的验收限度与留债（2026-11-02 06:52）

**已验收**（`b9555d68`，leader 独立复跑）：`build=0`、`build -tags gui=0`、`vet=0`、`go test ./store/` ok 105.2s、`go test ./boot/` ok 4.7s、`TestStoreDDDM10FacadeGate` **PASS**；`m10_root_store_import_allowlist.json` `count: 13→12`，diff 差集**只有** `boot/sessiond_assembly.go`；e2e 松上限 80→12（收紧方向）；测试改动抽查为纯包前缀替换，**无断言削弱、无 skip**。

**但它没有完成点名的 6 个符号里的 5 个**，这条必须写在明面上，不能算作已完成：

| 符号 | 状态 | 卡在哪（可复核的行号） | 前置工作项 |
|---|---|---|---|
| `Config` | **已下沉**到 `store/session/config.go` | — | — |
| `Router` | 未下沉 | `store/god_type_ratchet_test.go:41` 的 `godTypeNames` 第一条即 `"Router"`；搬它 = 必须改基线 = 放宽门禁（明令禁止） | **god_type 拆分**：先让 `Router` 可被外部构造 |
| `Stores` / `OpenStores` | 未下沉 | `store/stores.go:62/67/69/76` 断言未导出 `jsonRepository`、填未导出字段 `Router{repository:}`、读未导出 `layout` | 同上（先拆 `Router` / `jsonRepository`） |
| `SessionScanner` | 未下沉 | `store/session_scan.go:186/190/211/243/262` 依赖 9 个根包未导出机制（`moduleHeadFile`、`decodeHeadPayload`、`readEventLogFile`、`frameworkEventLogFile`…） | **事件库读取下沉 `store/journal`**（scanner 与 `Router` 共用） |
| `SessionReads` / `SessionPage` | 未下沉 | `store/session_reads.go:136-187` 打穿 `Router` 内部（`withRepositoryAt`、`(*jsonRepository)`、`sessionDir`、`readMessageHead`、`pageHistoryRows`） | 同 `Router` 拆分 |

**为什么按"交付可达子集"验收而不是打回重派**：这 5 个符号各自卡在**另一个前置工作项**上（god_type 拆分、`store/journal` 事件库下沉），本件重派也推不动；打回只会消耗一次迭代并丢掉已成立的 13→12 收缩。副产品：`Config` 归位后 `boot/hub_index.go` 只剩 `store.NewSessionScanner` 一处根 store 依赖，**离清零只差这一个符号**——这也说明再往下走必须先做 `SessionScanner` 的前置项。

**结论**：M10 表从 13 收到 12，是**真实但有限**的收缩；"store 根包实质收缩"这一目标**未达成**，债已在此登记，不随本件验收而消失。

