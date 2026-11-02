# 交接提示词：执行 W5 → W8（板端搬迁 · teammate 收口 · 首次运行闭环）

> 用法：把 §0–§10 整段作为**新会话的首条输入**。本文是入口，**唯一工作清单是 `WORK-PLAN.md`**；
> 任何一行与代码不符时以代码为准，并回来改文档。

---

## 0. 你是谁、要做什么

你是 Seelex 仓库（`G:\Program\go\seelex`）的接手开发者。上一轮已交付三域常驻 P0–P3
（commit `bf1f245f` / `3cd28953` / `e35faacf` / `e1162c8b`）与全部规划文档。

你这一轮的任务：**按 `WORK-PLAN.md` 的 W5 → W8 顺序推进**，每一项独立提交、独立判据。
不是重做架构，是执行已经拍板的清单。

技术栈：Go（`GOWORK=off`），Wails v2 GUI + Bubble Tea TUI + 自研 hub/sessiond 三域。

---

## 1. 第一件事：核对现场（别信本文表面）

```powershell
cd G:\Program\go\seelex
git log --oneline -6          # 基线应含 666e89e5（WORK-PLAN 总纲）
git status --porcelain        # 必须只剩用户那 6 个文件（见 §5 C1）
```

若 `git log` 与本文基线不符，先读 `WORK-PLAN.md` 的 §1 现状表再判断。
**若 `git status` 出现除那 6 个文件之外的改动，先停下问人，不要接着改。**

---

## 2. 唯一清单与四份必读文档

| 文档 | 角色 | 什么时候读 |
|---|---|---|
| `docs/2026-11-09-residency-and-startup/WORK-PLAN.md` | **唯一工作清单**：W1–W12 + 决策台账 D1–D16 + 约束 C1–C10 + 审美条款 | **开工前通读一遍**，之后每项开工前查对应 W 项 |
| `docs/2026-11-09-residency-and-startup/board-migration-plan.md` | **施工图**：逐端口判定（35 个）、unit 映射（16 个）、协议增量、§8 lift & shift、§10 subagent/teammate、§11 执行核 | 做 W1–W4 前读 §0–§4、§8；做 W6 前读 §11 |
| `docs/2026-11-09-residency-and-startup/README.md` | 已交付 P0–P3 的口径与判据原文 | 想知道"之前做了什么、判据长什么样"时读 §5 |
| `docs/product/roadmap-2026.md` | 产品阶段（阶段 0 = 2026 Q4 = 现在） | 做 W7 / W12 前读 §4、§5 |

---

## 3. 执行顺序（依赖不可跳）

```
W5 ──► W1 ──► W2 ──► W3 ──► W4 ──► W6 ──► W7 ──► W8
 │                                            ▲
 └─ W9 / W10 可任意穿插（W10 的 gui import cycle 是 W1 的门禁前置）
                          W11 / W12 在 W8 之后（W11 暂缓，不要提前开工）
```

**W5 必须先做**：它是纯注释 + 一个默认值定案，最便宜，但决定了后面所有人怎么读
"teammate 走进程、subagent 走协程"这条语义。

---

## 4. 每项开工前必须看的文件

### W5 · teammate 收口（四处改动）

| 文件 | 看什么 |
|---|---|
| `backend/workunit/contract.go:55-90` | `Kind` 的定义与判词：「实现若出现 `if kind == KindTeammate`，说明契约没抽对」；三层递进 `KindJob ⊂ KindSubagent ⊂ KindTeammate` |
| `backend/workunit/ports.go:70-140` | `SubsessionSpawner` 注释（自述服务 subagent/teammate，实际只 teammate）+ `SubsessionSpawnRequest.Kind`（值域含 `KindSubagent` 却写"不是分支判据"） |
| `boot/subsession_spawn.go:1-80` | 两处矛盾：`subsessionProcessEnv` 常量注释"（默认关）" vs 纪律 4「默认就委派（`wi-m5-default-on`）：只有显式 `SEELEX_SUBSESSION_PROCESS=0` 才关」 |
| `backend/engine/assemble/runtime_deps.go:100-110` | **注入引擎**那一格（`SetSubsessionSpawner`，L107）；文档旧稿写"`attachSubsessionSpawner` 已不存在"——**那是错的**，它在 `boot/sessiond.go:396`（构造安装），两格各管一件事 |
| `backend/engine/assemble/runtime_subsession_spawner.go:80` | `delegateWorkerRound` 判据只有两条：`spawner != nil` 且 `!DialogueOnly`——**不含 Kind** |
| `boot/sessiond_teammate.go:1-60` | teammate 装配面（权限轴/插件轴/提示词轴）与 `subsessionDepthEnv` 的累加纪律 |

**必须先用代码定案"默认开还是默认关"**（决定 teammate 首次运行时是进程还是协程），再只留一句注释。

### W1 · 契约搬家

| 文件 | 看什么 |
|---|---|
| `gui/dependencies.go` | **35 个接口 / 105 个方法**（契约源）；其中 **79 个不带 `ctx`**、17 个不返回 `error` |
| `tui/dependencies.go` | 11 个接口（gui 的子集 + 4 个本地兜底） |
| `driver/port/*.go` | 现状 8 接口 / 12 方法——**形状是对的（ctx + error），范围窄**，扩容而非重做 |
| `boot/driver_ports.go` | `DriverPorts` 7 字段 + `Complete()`（现把 6 端口全当关键） |
| `application/application.go:20-112` | 别名表：`Snapshot = model.Snapshot`、`Service = assembly.Service` 等——**证明类型早就在 `contract/`** |
| `middle/protocol/model/model.go` | 纯别名包，指向 `contract/protocol`（`alias_identity_test.go` 有编译期同一性断言） |
| `test/driver_imports_test.go` | 依赖方向门禁（改 `boot/driver_ports.go` 会被它约束） |

### W2 · `Subscribe*` 接 observer 通道

| 文件 | 看什么 |
|---|---|
| `gui/dependencies.go`（`ViewEvents`） | 3 条 `Subscribe*` 返回 `event.Subscription`——**活对象，不可序列化** |
| `contract/hub/methods.go` | 既有 `observer.register/ack/unregister` + `event`/`gap`/`replay`/`synced` 帧 |
| `driver/hubclient/client.go` | 现有 observer 实现（`pid`/`build_id`/`ack` 游标已在 P0 落盘） |
| `application/hub/server/presence.go` | 板侧 frontends 在册与游标 |

### W3 · boardunit 分级 + server/ 收窄

| 文件 | 看什么 |
|---|---|
| `boot/driver_ports.go` `Complete()` | 拆成 `Critical()` / `Optional()` |
| `boot/frontend_gui.go` | `guiResidency()` 失败当前只 stderr + nil——split 形态下应**拒绝启动并点名原因** |
| `tui/dependencies.go` 注释 | 边缘兜底的既有先例（`Queue`/`ToolRecord`/`Subagents` 允许 nil + 面板自述）——把它上升为统一契约 |
| `application/hub/server/*.go` | 50+ 文件平铺，按 `board-migration-plan.md` §2.2 **归位表**收窄 |
| `application/hub/server/methods.go` | 方法表：**只做方法名 → unit 的分发**，不含判据 |

### W4 · 协议升 v8

| 文件 | 看什么 |
|---|---|
| `contract/hub/methods.go` | 现状 21 条驱动→板方法（全表 47）；按 unit 归属表落 26–30 条 |
| `contract/hub/version.go` | v7 版本史写法；升 v8 要写"为什么这样切" |
| `contract/hub/hub_test.go` | 方法计数断言 + 方法表（同批更新） |
| `contract/hub/read_test.go` | `previous` 版本号 + 拒绝样本（同批更新） |
| `contract/hub/errors.go` | **13 个错误码，不得增删** |
| `contract/protocol/`、`contract/dto/` | DTO 直接别名现有类型，不新造 |
| `boot/residency.go` `checkHubCompat` | 兼容矩阵唯一实现 |
| `docs/2026-11-02-tui-hub-driver/README.md` §5 | 四个缺口（`queue.*`/`tool_record.board`/`policy.write`(Effort)/`completion`）——**本批要补，旧约束已失效** |

### W6 · 共享执行核

| 文件 | 看什么 |
|---|---|
| `backend/multiagent/subagent/`（`live_dispatch.go`） | subagent 现状：进程内 channel + `SetSubagentToolCallback` 投影 |
| `backend/multiagent/teamwork/executor.go:52` | teammate 现状：`runner.RunWorker` → 可委派 |
| `backend/engine/assemble/runtime_subsession_spawner.go` | 委派判据与结果折回（`24ed01a0`/`f99b88bf`/`80d6a606`） |
| `boot/subsession_spawn.go` | `SpawnCommand` + 收尸 + Job/父存活双兜底 |

**判据**：宿主选择按"生命周期是否可能超出父回合"，**不按 `Kind` 分支**。

### W7 / W8

- W7：`docs/product/roadmap-2026.md` §5 阶段 0 验收；`boot/app.go`、`boot/frontend.go`、`internal/startup/flags.go`、`infra/hub/main.go`
- W8：`boot/frontend_tui.go`（`SEELEX_TUI_HUB` / `tuiLocalDependencies`）、`boot/app.go`（`-topology` 校验）、`boot/residency.go`（`splitNotWired`）
- **W8 必须在 W7 之后**：`mono` 是运行期回滚开关，先删等于把回滚手段换成"重编产物"

---

## 5. 不可违反的约束（违反即回滚重来）

| # | 约束 |
|---|---|
| **C1** | 用户未提交的 **6 个文件一个字节不许动、不许进提交**：`gui/frontend/dist/assets/seelex-logo.png`、`gui/frontend/dist/brand-and-topbar.test.mjs`、`gui/frontend/dist/styles.css`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh` |
| **C2** | `dist/` 产物不入库；`gui/frontend/dist` 的退出按钮**只出补丁片段**，不落盘 |
| **C3** | 错误码严格 **13 个**；方法名只增不删；新增方法同一次升 `ProtoVersion` |
| **C4** | `boot/residency.go`、`boot/driver_ports.go`、`infra/supervisor/**`、`driver/**` 不得 import `application/*`、`backend/*`、`store/*` |
| **C5** | `gui/`、`tui/` 不得 import `application/*`、`backend/*`、`store/*`（**前端二进制里没有引擎**） |
| **C6** | **hub 是网关不是引擎**：只做「查归属 → 转发 → 翻译」 |
| **C7** | 归属解析唯一入口：`application/hub/server/hostlink.go` 的 `sendHostFrame` |
| **C8** | 收尾只许一处实现（`QuitFromTray`） |
| **C9** | 凭据永不出主机、不进协议正文 |
| **C10** | 关键模块失败不许"继续跑"；边缘模块失败不许"什么都不说" |

完整版见 `WORK-PLAN.md` §7。

---

## 6. 已失效的旧约束（**别照着做**）

- ❌「不许实现 `tui-hub-driver` §5 的 4 个端口方法」→ 属 P0–P3 那一轮；**已失效**，W4 正是要补
- ❌「把 subagent / teammate 都改成独立进程」→ 撤销。**subagent 保持父进程内协程**（本地工具调用），只有 teammate 独立进程
- ❌「`host.query` / `host.query_result`」→ HANDOFF §10 已推翻，代码里不存在，**不得实现**
- ❌「手机端」当作契约判据 → roadmap v1.0 明确不做移动端；判据词用**上级 dot + 跨设备续跑**

---

## 7. 环境事实（决定命令怎么写）

| 事实 | 应对 |
|---|---|
| Shell 是 **Windows PowerShell 5.x** | 没有 `ls -la`/`head`/`grep`/`which`；用 `Get-ChildItem`/`Get-Content`/`Select-String`/`Test-Path` |
| PATH 上的 `bash` 是 **WSL 桩** | `scripts/*.sh` 必须用 `G:\Tools\Git\Git\bin\bash.exe` |
| 控制台打印中文**乱码** | **中文文档/注释必须用 read 工具读**，禁止看控制台输出后臆断（上一轮 `host.query` 误判就是这么来的） |
| `GOWORK=off` | 构建/测试都带上 |
| 进程级用例 | `$env:SEELEX_PROCESS_TEST=1; go test ./test/ -run 'Residency\|BoardShutdown' -count=1` |
| 满载偶发 | 定案要**空载复跑全量**（HANDOFF §7.4 登记 3 条） |

**验收命令模板**：

```powershell
$env:GOWORK="off"
go build ./...
go vet ./...
go test ./contract/... ./driver/... ./boot/... ./gui/... -count=1
go test ./test/ -run TestDriverImports -count=1
$env:SEELEX_PROCESS_TEST="1"; go test ./test/ -run 'Residency|BoardShutdown' -count=1
& 'G:\Tools\Git\Git\bin\bash.exe' scripts/build-dev.sh all
& 'G:\Tools\Git\Git\bin\bash.exe' scripts/version-surface-check.sh
```

---

## 8. 交付纪律

- 每项**一次中文 commit**（`feat(residency): …` / `fix(...)` / `docs(...)`）；改名、重构、行为变更**分开提交**
- 每条判据**贴命令原文与退出码**；不许无原文写"判据通过"；不许用"已知 flaky"掩盖红
- `diff` 最小化：不动与本次目标无关的行
- 做完一项就 `task_check_node` / 打点，再进下一项
- 提交后 `git status --porcelain` 必须回到只剩那 6 个文件

---

## 9. 起点：W5 的四个具体改动

1. `backend/workunit/ports.go` — `SubsessionSpawner` 注释改为"只服务 teammate（作业型 worker）；subagent 是父进程内的本地工具调用，不走此端口"
2. `backend/workunit/ports.go` — `SubsessionSpawnRequest.Kind` 明确"仅为记录/审计标注，永不作判据"，或收紧值域
3. `boot/subsession_spawn.go` — **先用代码定案默认开/关**，再只留一句一致的注释
4. 文档/注释里的 `attachSubsessionSpawner` — **该名字确实存在**（`boot/sessiond.go:396`，构造 + `install.SetSubsessionSpawner`）；要补的是"注入引擎"那一格 `backend/engine/assemble/runtime_deps.go:107`（`SetSubsessionSpawner`）与判据 `runtime_subsession_spawner.go:80`（`delegateWorkerRound`），两格都写清

判据：`go build ./...` = 0；`go test ./backend/... ./boot/... -count=1` 全绿；三处注释与判据一致（人读复核）。

---

## 10. 遇到不确定时

- **叙述失真优先于功能**：注释说 A、代码做 B 时，先把话说准再动手（这是本仓库最贵的缺陷类型）
- **不确定就问，不要猜**：尤其涉及"默认值改不改行为"、"要不要加协议方法"、"要不要动 `dist/`"
- **不要提前做 W11（dot）**：roadmap 把它放 2027 H1，提前造协议就是挖坑
- **不要一次性大改**：每项独立可回滚；回滚手段是"保留旧产物 / `git revert`"，不要自造运行期开关
