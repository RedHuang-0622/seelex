# 2026-11-12 sessiond 生命周期 + TUI 日志挤占热修（一次性工作包记录）

状态：已实现、已验收、已入库（commit 见下）。本文件是过程与验收记录，不是长期事实来源；实现事实以代码与模块 README 为准。

## 现场（用户四图）

任务管理器 5 个 `seelex-sessiond.exe` 常驻；TUI 事件日志把输入框顶出屏；GUI 会话输入无响应（输入广播可达其他前端）；附带事项：裸 `bash` 解析到 `C:\WINDOWS\system32\bash.exe`（WSL 启动器）。

## 根因（全部真机复现钉死，先复现再修复）

- **RC-1（LRU 失效）**：B4 后台书签轮询（`gui/session_background.go`，5s × ≤8 会话）的 `session.attach` 读面走宿主隧道 → `ensureHostForInvoke` → **Wake 拉起进程**。真机复现：hub 日志出现"唤醒 ↔ over_capacity 淘汰"死循环（epoch 5→7 持续攀升、数十次 spawn），MaxLiveHosts=4 形同虚设；无轮询时 LRU 本身正常（基线实验进程收敛到 4）。
- **RC-2（宿主死亡后输入无响应）**：宿主异常死亡 → 连接 EOF → `dropHost` 只摘路由不释放租约（lease.go 旧注释明言），租约等 TTL 30s 兜底；窗口内 Wake 拉起的新 sessiond 吃 LEASE_HELD 自退 → `waitBind` 20s 超时 → HOST_UNREACHABLE。复现：杀宿主后立刻 attach = 20s 硬失败；35s 后 attach = 183ms 成功。叠加：GUI `conversation.chat` 缺省 CallTimeout 15s < hub waitBind 20s，GUI 先放弃。变体死锁（孤儿活着且心跳续租 → 永久 LEASE_HELD）由红测钉住。
- **RC-3（TUI 日志挤占）**：组合根把驱动帧日志（每事件 ≥1 行）与 hub/sessiond 子进程日志显式接 `os.Stderr`，在 `tea.WithAltScreen()` 下直写同一终端缓冲，帧底（输入框）被滚动日志冲掉；TUI 布局本身健康（bubbletea 截顶保底）。次级：plan high/max 面板 Children 行不计预算、队列 >10 条全量渲染。

## 修复（四批 commit，线性历史）

| commit | 内容 |
|---|---|
| `c2a88308` | fix(hub)：contract v24 `no_wake`（后台 attach 不唤醒宿主，HUB 侧权威拒绝、无竞速）；断连即释放租约（fencing 论证入注释：租约=活性记账，续写必被 EPOCH_STALE 拦）；`conversation.chat`/`turn.on` 改用 LifecycleWakeBudget 35s；`KillHost` 裸吞改 logf；`previousHostReadout` 兜底保崩溃恢复期号归属读数 |
| `bbc2e044` | fix(tui)：`tuiFrontendOut` 数据根按日日志文件（`logs/tui-frontend-YYYYMMDD.log`，失败退 io.Discard **绝不回 tty**）；plan/queue 渲染接入预算硬约束；high/max 两份重复渲染循环并入 `planRenderLines`+`planFoldLines` 一份判据 |
| `cc0fb774` | test：4 条回归用例入库——no_wake wire 兼容、真管道跨层零唤醒、进程级"杀宿主→17ms 接管"（区分判据：修复前 20s+LEASE_HELD）、TUI 组合根日志出口源级门禁 |
| `19bb5296` | fix(scripts)：`require-git-bash.sh` WSL bash 误入防护（判据唯一份；start/build-dev/release 三入口 source；git hooks 不需要——git 自带 sh 启动） |

## 验收

- 红先绿后：W1（T1-T4）、W2（T1-T3）全部先红证据后绿；修复代理交付含删除/合并清单与行数预算（W1 生产 +173/-27，W2 净 +214）。
- 双 worktree 冻结验收（文件面核对、关键 hunks 亲读、受影响包测试亲跑）→ 合并 → `build-jobs.sh --range 55dab0ac..HEAD --sync-guidev` 重建 5 job → worktree 清理归零。
- headless 冒烟 5 场景全 PASS：LRU 收敛（live_hosts=4、轮询零唤醒、进程稳定）、杀宿主 attach **156ms** 成功（修复前 20s 硬失败）、前台唤醒不受影响、TUI 日志落数据根且 stderr 零帧日志、进程清理归零。
- 门禁：受影响包 `go test` 全绿；`go test ./test/` 全集 131.8s ok；`go build -tags "gui,desktop,production"` 与 `-tags tui` 过；gofmt/vet 干净；hooks-selftest 22 过 2 红（`pre-commit/gofmt-unformatted`、`pre-commit/no-toolchain`，暂存复跑证实为 HEAD 既有环境红，与本批无关）。

## 遗留（按优先级）

1. TUI 自拉 hub 的 install_id/state-dir 口径疑似不一致（冒烟场景 D 观察到 HUB_MISMATCH），待排查。
2. `renderPlanMedium` 顶层节点 >15 时理论溢出（本批未动，建议接入 `planFoldLines`）。
3. `TestGUIContractWireGolden` 在 `core.autocrlf=true` 检出下必红（golden JSON 落盘 CRLF vs blob LF）；Linux CI 无此问题，本地可对 `testdata/**` 强制 LF。
4. PTY 原始日志通道 = 后续可选项（go-pty 已在 vendor；本批以文件出口消除挤占，PTY 属新增通道需另行立项）。
5. winpty 本机不可用 → TUI 帧循环无法 headless 冒烟，由源级门禁 + 单元判据覆盖。
6. `%TEMP%` 下 `seelex-repro-lru`、`seelex-smoke-1` 两个 scratch 数据根未删（纯本批复现/冒烟数据，无用户数据，可随手清理）。
