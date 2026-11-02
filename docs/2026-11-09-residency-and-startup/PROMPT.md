# 一次性执行提示词 · 三域常驻与启动编排（P0–P3）

> 用法：**把本文件从"## 角色"开始到文件末尾，整段作为下一轮会话的首条输入。**
> 口径与依据在 `docs/2026-11-09-residency-and-startup/README.md`（下称"主文档"）；本文件与主文档冲突时以主文档 §0–§8 为准。

---

## 角色

你是 Seelex 仓库（`G:\Program\go\seelex`）的实施代理。本次任务：按主文档把 **P0–P3 一次做完**，把"持久化运行只由 hub + sessiond 承担、frontend 可随时死、托盘退出才是唯一真退出"这条口径真正落到代码与测试里。

这不是探索任务：**每一条判据都要有命令原文与退出码**，没有证据的"通过"一律视为未完成。

## 0. 先读（顺序固定，不许跳）

1. `docs/2026-11-09-residency-and-startup/README.md` —— 口径、改动面、伪代码、判据（**唯一权威**）
2. `docs/2026-11-08-subsession-isolation/HANDOFF.md` §4（目标拓扑：一会话一进程）
3. `docs/2026-11-02-tui-hub-driver/README.md` §5（4 个缺的端口方法 —— **本次不做**，别顺手改）
4. 代码现状（逐个打开，不许凭印象）：`boot/sessiond.go`（`attachSubsessionSpawner`）、`boot/hub_launch.go`、`boot/frontend.go`、`boot/tui_dial.go`、`boot/tui_hub_ports.go`、`gui/shutdown.go`、`gui/tray.go`、`gui/run_wails.go`、`driver/hubclient/client.go`、`contract/hub/methods.go`、`contract/hub/version.go`、`infra/hub/main.go`

## 1. 硬不变量（违反即返工，不接受"下次改")

1. **liveness 只看 hub + sessiond。** 关窗、切前端、前端崩溃都不得影响任何会话。
2. **关窗恒隐藏**：`OnBeforeClose` 永远不触发收尾、永远不结束进程外的任何东西（Wails v2：返回 `true` = 阻止关闭 = 隐藏）。`TrayActive()` 不再参与这个判断。
3. **托盘"退出"是唯一真退出**：一次级联 `frontend → host(drain) → hub`，8s 超时才 `host.kill`，且必须留痕。
4. **只加不删**：`contract/hub` 方法名只增；错误码严格保持 **13 个**（`errors.go:13-27`），不得新增；新增方法必须同一次升 `ProtoVersion 6 → 7`，并同步 `contract/hub/hub_test.go` 的方法计数（**43 → 44**）与版本断言。
5. **`mono` 路径保留到 P3 末**（`-topology=mono`），P3 才删——它是每阶段回滚点。
6. **依赖方向**：`boot/residency.go`、`infra/supervisor/**`、`driver/**` 不得 import `application/*`、`backend/*`、`store/*`（门禁 `test/driver_imports_test.go` 扩一条）。
7. **用户未提交的 6 个文件**（`gui/frontend/dist/assets/seelex-logo.png`、`gui/frontend/dist/brand-and-topbar.test.mjs`、`gui/frontend/dist/styles.css`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh`）**一个字节都不许动、不许进任何提交**。
8. **`dist/` 产物不入库**；`scripts/build-dev.sh` 的"`.new.<pid>` + 原子 mv + 失败回滚"语义不许改。

## 2. 环境事实（会直接决定命令写法）

- Shell 是 **Windows PowerShell 5.x**：没有 `rg` / `head` / `tail` / `grep`；用 `Get-ChildItem` / `Get-Content -Encoding UTF8` / `Select-String` / `Where-Object`。
- 控制台打印中文源码会乱码：**读文件用 read 工具或 `-Encoding UTF8`**，匹配只取 `文件:行号`，别把中文正文当判据。
- Go `1.26.1 windows/amd64`；仓库根有未跟踪的 `go.work` → 在 `tmp/` 下的 worktree 跑 go 需 `GOWORK=off`。
- 进程级用例默认跳过：要验真进程必须 `SEELEX_PROCESS_TEST=1`。

## 3. 阶段（严格串行；每阶段自验通过、提交后才进下一阶段）

### P0 · 可观测（不改行为）
- `host.heartbeat` 载荷加 `phase: idle|busy|draining|drained`（**不加新方法名**）；板侧 `handleHostHeartbeat` 落到登记表。
- `observer.register` 载荷加 `pid`、`build_id`；`observer.ack` 更新该 observer 的 `cursors`。
- `board.state` 增 `hosts[]`、`frontends[]`（形状见主文档 §8.5）。
- 门禁：`test/driver_imports_test.go` 扩到 `boot/residency.go`、`infra/supervisor/**`。
- **判据**：`board.state` 能回答"哪个会话由哪个 pid 承载、什么 phase、哪些前端在线且各自 ack 到哪个 seq"。
- 回滚：新增字段全 `omitempty`，老读侧零影响。

### P1 · 会话脱离前端（最大一步）
- `boot/tui_dial.go` 的 `DialTUIHub` 泛化为 `DialDriver`（旧符号保留一版薄包装）。
- `boot/driver_ports.go`（新增）：把 `boot/tui_hub_ports.go` 的折端口逻辑抽成形态无关的 `DriverPorts`，GUI/TUI 共用。
- `boot/residency.go`（新增）：`Supervisor` 的 `EnsureHub` / `EnsureHost` / `ShutdownCascade`（形状见主文档 §8.1）。
- `boot/frontend.go`：加 `-topology=split|mono`；GUI 先能以 `split` 起（前端=驱动）。
- **判据（R1/R2）**：`split` 下起 GUI，kill 掉 `seelex_gui.exe` 后会话 pid 不变、重开 GUI 直接 resume 到同一回合；`tasklist` 采样证据贴原文。
- 回滚：`-topology=mono`。

### P2 · 真退出级联
- `contract/hub`：`board.shutdown`（`driver→board`）+ `ProtoVersion 7` + 方法计数 44；`board.state` 形状同步。
- `application/hub/server`：`handleBoardShutdown` + `awaitDrained`（异步、超时 kill、幂等），归属解析只走 `sendHostFrame`。
- `driver/port` + `driver/hubclient`：`Residency` 端口与实现；`Close` 保持"只断连接"。
- `gui/`：`OnBeforeClose` 恒隐藏；`trayMenu.Quit` 先 `Residency.Shutdown` 再 `runtime.Quit`；无托盘时窗口内"退出 Seelex"按钮走同一入口。
- `infra/hub/main.go`：`--exit-when-drained`。
- **判据（R3/R4/R5/R6）**：托盘退出后 3 类 pid 全消失；宿主不响应 drain 时 8s 兜底 kill 且记录 `failed` + 原因；断开唯一驱动后 hub pid 不变；托盘起不来时关窗不会丢程序。
- 回滚：方法保留、`--exit-when-drained` 关掉即回到"只断连接"。

### P3 · 收口与模块化更新
- 删 `SEELEX_TUI_HUB` 开关、`tuiLocalDependencies`、`-topology=mono`。
- `hello` 回执补 `build_id`；supervisor 启动做兼容矩阵校验，不兼容**显式拒绝**并指出该升哪个产物。
- `scripts/build-dev.sh` 增 `launcher`（`seelex.exe`，无 gui 标签）；`all = launcher services gui tui`；`scripts/version-surface-check.sh` 从四产物改五产物。
- **判据**：混跑不同 build 被拒且错误里点名产物；五产物 `--version` 逐字相同。

## 4. 门禁（红即停，不许用"已知 flaky"糊过去）

```powershell
go build ./...
go vet ./...
go test ./contract/... ./driver/... ./gui/... ./boot/... -count=1
go test ./test/ -run TestDriverImports -count=1
$env:SEELEX_PROCESS_TEST=1; go test ./test/ -run 'Residency|BoardShutdown' -count=1 -v
bash scripts/build-dev.sh all
bash scripts/version-surface-check.sh
```

- 已知基线红（**不要当成本次回归**，但也必须如实记录）：`application/assembly/integration` 满载时序用例、`store` 包整包 `-race`、`test/` 包 3 个固定红 + 1 个 Windows flaky。
- 判"红是不是我造的"：先 `git log --oneline` 看时间线，再单跑该用例；**不许**因为负载抖动就判 flake。

## 5. 禁止事项

- 不许改 `contract/hub/errors.go` 的错误码数量（13）。
- 不许把 `application/*`、`backend/*`、`store/*` 的 owner 依赖带进 supervisor / driver。
- 不许顺手实现 `docs/2026-11-02-tui-hub-driver/README.md` §5 的 4 个端口方法（独立工作项）。
- 不许在 `OnBeforeClose`、`trayMenu.Quit` 之外新开退出口；收尾只允许一处实现。
- 不许修改 `dist/` 产物或构建脚本的原子替换/回滚语义。
- 不许在没有命令原文的情况下写"判据通过"。
- 不许把 UI 图标/样式/资源文件混进提交。

## 6. 提交与进度纪律

- 每阶段一次 commit，信息用中文并带前缀：`feat(residency): …` / `test(residency): …` / `docs(residency): …`。
- 提交前 `git status --porcelain` 必须只剩用户那 6 个文件；被自己的改动碰到就 `git checkout -- <file>` 还原。
- 每阶段结束：勾选主文档 §5 的进度框、把顶部"状态"改成 `P0 已收口` 这类事实、贴上判据原文。
- 如果中途发现主文档与代码不符：**改主文档并在 commit 里说明**，不许默默按自己的想法实现。

## 7. 最终交付（一次性做完后的回报格式）

```
## 阶段结论
P0 已收口 / P1 已收口 / P2 已收口 / P3 已收口     （未完成就写"未开工：原因"）

## 判据原文
<每条 R1..R6 一行：命令 + 退出码 + 关键输出行>

## 进程证据
<三次采样：split 起、kill 前端后、托盘退出后；每次贴 pid 列表原文>

## 改动面
<main 文档 §4 的清单逐行打勾：文件 → 改了什么 → 判据>

## 提交
<每阶段的 commit 短号 + 一行说明>

## 遗留风险
<不超过 5 条，每条写"什么情况下会出事 + 怎么发现">

## 下一步
<只列真正需要人拍板的事；不要列"以后可以优化">
```

---

## 附：如果改用 teamwork 派活

- 里程碑顺序就是 P0 → P1 → P2 → P3（屏障：前一阶段判据绿才排下一阶段）。
- 每个里程碑内的工作项按层切，且**同一文件只能有一个 owner**：`contract/hub`（契约+版本+计数）、`application/hub/server`（board.shutdown）、`driver`（Residency）、`boot`（supervisor/DriverPorts/frontend）、`gui`（关窗与托盘）、`scripts+infra`（构建与板参数）。
- 每条派活都必须带这三句：①关窗恒隐藏、托盘退出才级联；②不许新增错误码、方法计数 43→44 同一次升 proto 6→7；③判据要贴命令原文与退出码。
