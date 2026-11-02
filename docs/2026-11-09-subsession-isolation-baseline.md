# 基线证据包：subsession 隔离开工前的绿/红快照

> 工作项：M0 基线证据包（goal `g-1`，milestone `m0-dataflow`，执行角色 gate）
> 用途：后续判定「是不是这次隔离改造引入的回归」的**对照基线**。这是观测记录，不是承诺；红的如实记为红。
> 唯一的改动就是本文档本身（`docs/` 下一份新文件），**未改动任何生产代码、测试、用户文件**。

## 0. 起点事实

| 项 | 值 |
|---|---|
| 观测点 | 本轮 worktree `G:/Program/go/seelex-seelex-gate-wi-m0-baseline`（branch `seelex/gate-wi-m0-baseline`） |
| 起点 HEAD（worktree） | `1d476d0b7c8fca29318daa83f3ddb0062d308dc2` — `docs(subsession): 交接文档改用稳定基线表述，避免自指过期` |
| `go version` | `go version go1.26.1 windows/amd64` |
| `git status --porcelain`（worktree） | 空（干净，无未提交改动） |
| 包总数 `go list ./...` | 179 |
| 观测期间主仓库 HEAD | 从 `1d476d0b` 前进到 `40da3c6f docs(subsession): 三条线数据流契约盘点与定死（阶段 0）`；该提交只新增 `docs/2026-11-09-subsession-dataflow/README.md`，`*.go` 改动数 = 0，**源码面与本基线等价** |

主仓库 `git status --porcelain`（`G:/Program/go/seelex`）在观测全程保持为用户的 6 个未提交文件，本项一个字节都没碰：

```
 M gui/frontend/dist/assets/seelex-logo.png
 M gui/frontend/dist/brand-and-topbar.test.mjs
 M gui/frontend/dist/styles.css
 M gui/icons/seelex.ico
 M rsrc_windows_amd64.syso
 M scripts/make-icon.sh
```

## 1. 八组命令的结论表

| # | 命令 | 退出码 | 结论 | 耗时量级 | 关键输出摘录 |
|---|---|---|---|---|---|
| 2 | `go build ./...` | 0 | **绿** | 80s（冷缓存） | 无输出 |
| 3 | `go vet ./...` | 0 | **绿** | 94s | 无输出 |
| 4 | `go test ./test/ -run TestTUIDependsOnlyOnContractLayers -count=1 -v` | 0 | **绿** | 29s（含编译）；测试自身 0.98s，包 1.533s | `--- PASS: TestTUIDependsOnlyOnContractLayers (0.98s)`；依赖面读数 `[contract/dto contract/protocol kernel/event tui/splash tui]` |
| 5 | `go test ./e2e/ -count=1` | 0 | **绿** | 57s（包内 51.006s） | `ok github.com/RedHuang-0622/seelex/e2e 51.006s` |
| 6 | `go test ./... -count=1`（空载跑） | 非 0（红） | **红（1 个包）** | 718s（约 12 分钟，全量 179 包跑完，未超时） | 唯一失败：`--- FAIL: TestMaintenanceCompactionPushKeepsInteractionFaceLive (5.18s)` / `FAIL application/assembly/integration 167.021s`；正文见 §2 |
| 7a | `go test ./application/assembly/integration/ -run '^TestExplicitCompactionWhileAutoCompactionInFlightDoesNotInterlock$' -count=1 -v` | 0 | **绿** | 9s；测试 0.76s | `--- PASS (0.76s)` |
| 7b | `go test ./gui/terminal/ -run '^TestManagerRealShellRoundTrip$' -count=1 -v` | 0 | **绿** | 5s；测试 1.16s | `--- PASS (1.16s)` |
| 7c | `go test ./test/ -run '^TestNestedTeammateToolCallDoesNotBlockHistorySwitch$' -count=1 -v` | 0 | **绿** | 30s；测试 24.96s | `--- PASS (24.96s)` |
| 8 | 主仓库 `dist/bin` 四产物 `--version` | 0（四份均 0） | **绿（四份逐字相同）** | 毫秒级 | 见 §3 |

说明：
- 第 6 条那一次运行的进程退出码**没有直读留存**（后台作业日志随销项删除），但同一份输出里有两条独立红证据（`--- FAIL:` 测试行 + `FAIL\t<pkg>` 汇总行）；Go 对任一包 FAIL 的运行恒返回非 0，故整体判红。
- 第 6 条**跑完了全量**，没有采用「分包跑 + 列出未跑到包」的退路；179 个包对每个包都打印了 `ok` / `?   [no test files]` / 唯一的 `FAIL`。
- 未执行 `scripts/build-dev.sh`，也未执行 `scripts/version-surface-check.sh --build`（本项明确不重建产物）。

## 2. 本轮唯一红：一个新发现的满载偶发项（不在交接文档的已知 3 条里）

- 包：`application/assembly/integration`
- 测试：`TestMaintenanceCompactionPushKeepsInteractionFaceLive`
- 失败正文（满载跑）：
  `context_compact_trigger_liveness_test.go:200: 5s 内没有进入推帧（夹具失效）：维护入口压缩`（耗时 5.18s，正好是 5s 等待上限）
- 单跑复核（`-run '^TestMaintenanceCompactionPushKeepsInteractionFaceLive$' -count=1 -v`）：`--- PASS (0.40s)`，退出码 0。

结论：**满载偶发（时序夹具在机器满载时吃满 5s 预算），不是稳定红**。它和已知 3 条一起构成「满载噪声」家族，
后续如果它在满载下变多，需要与本次隔离改造的时序改动区分开——基线就是这条「改动前满载已经会红」。

## 3. 主仓库四产物版本面（`G:/Program/go/seelex/dist/bin`，产物 mtime 2026/11/2 12:16–12:27）

四份 `--version` 的完整 stdout（用 `cmd /c` 重定向到文件后按字节读，`\n` 已如实标出）：

```
=== seelex_tui.exe      EXIT=0 OUT_BYTES=13 ERR_BYTES=0 ===
dev\nproto v5\n
HEX = 64 65 76 0a 70 72 6f 74 6f 20 76 35 0a

=== seelex_gui.exe      EXIT=0 OUT_BYTES=13 ERR_BYTES=0 ===
dev\nproto v5\n
HEX = 64 65 76 0a 70 72 6f 74 6f 20 76 35 0a

=== seelex-hub.exe      EXIT=0 OUT_BYTES=13 ERR_BYTES=0 ===
dev\nproto v5\n
HEX = 64 65 76 0a 70 72 6f 74 6f 20 76 35 0a

=== seelex-sessiond.exe EXIT=0 OUT_BYTES=13 ERR_BYTES=0 ===
dev\nproto v5\n
HEX = 64 65 76 0a 70 72 6f 74 6f 20 76 35 0a
```

判据核对：每份恰好 2 行、第二行 `proto v5`、四份 13 字节逐字相同（十六进制完全一致）→ **绿**。
沿用交接文档 §2 的既有结论「`dist/bin` 四产物 = `proto v5`，与 HEAD 一致」，本轮**没有重建**，只做读面核对。

### 读法陷阱（实测，会造出假红）

1. `seelex_gui.exe` 是 `-H windowsgui` 子系统：PowerShell 里 `$out = & exe --version` 读不到；
   **实测 PowerShell 的 `> file 2>&1` 文件重定向对它同样读到 0 字节**（会误判成「GUI 不印版本」= 假红）。
   只有经 `cmd /c "exe --version > out.txt 2> err.txt"` 重定向才拿到完整 13 字节。
2. 因此 `scripts/version-surface-check.sh` 头部注释里「PowerShell 里必须重定向到文件才能读到」这句话
   对 GUI 产物**不成立**（只有 cmd 重定向成立）；该脚本自身是 bash 重定向，不受影响。
   这一条属于注释与实测不符，本项不改脚本，留给后续维护。
3. 四份输出是纯 LF（无 CRLF）：脚本里的 `tr -d '\r'` 归一在 Windows 产物上实际是空操作，无害。

## 4. 交接文档 §8 与本次执行范围的差异

| §8 命令 | 本项处置 |
|---|---|
| `go build ./...` / `go vet ./...` / `go test ./test/ -run TestTUIDependsOnlyOnContractLayers` / `go test ./e2e/` / `go test ./...` | 已跑，见 §1 |
| `bash scripts/build-dev.sh` | **未跑**（会写 `dist/`；`dist/` 不进 git，worktree 里重建证明不了主仓库；重建是阶段 5 的活） |
| `bash scripts/version-surface-check.sh` | **未跑脚本本体**（它只读 `dist/bin`，等价读面已由 §3 的四份逐字比对手工完成）；`--build` 分支被排除 |

## 5. 开工前确认

- 起点 HEAD：`1d476d0b7c8fca29318daa83f3ddb0062d308dc2`（worktree `seelex/gate-wi-m0-baseline`），go `1.26.1 windows/amd64`。
- 本项**未改动任何生产代码、测试文件**；`git status --porcelain` 从开工到收尾只在 `docs/` 下新增本文档。
- 用户 6 个未提交文件（`gui/frontend/dist/assets/seelex-logo.png`、`gui/frontend/dist/brand-and-topbar.test.mjs`、
  `gui/frontend/dist/styles.css`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh`）
  在观测全程保持原状，未被修改、未被提交。
- 未为了让结果变绿而修改任何源码/测试；第 6 条的红如实记为红，并单独复核给出「满载偶发」的定性。
