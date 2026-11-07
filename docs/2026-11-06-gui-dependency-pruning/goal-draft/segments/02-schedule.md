## 2. 工期安排、里程碑与验收门禁

### 2.1 工期与里程碑（单人 Agent 编排，按"批次验收日"计）

| 批次 | 里程碑 | 内容 | 预计工期 | 里程碑标志 |
|---|---|---|---|---|
| 0 | Gate | 用户确认 goal 草案 | 0.5 天 | goal-draft.md 定稿 |
| 1 | M0-M2 | 门禁落红基线；startup 拆包；entry 隔离 | 1.5-2 天 | 红基准文件 + 红→绿日志落盘 |
| 2 | M3-M4 | supervisor-lite + hubstate/hubhost；gui 类型映射 | 1-1.5 天 | supervisor-lite 闭包绿 + gui import 离开 application |
| 3 | M5-M6 | 纯 GUI 入口；收口清理 | 1-1.5 天 | 门禁恒绿 + 最终体积≤27 MiB + ratchet 写死 |
| 总计 | | | **3.5-5 个工作日** | |

关键路径：`M0 → M1 → M3 → M5 → M6`（M2、M4 为并行约等于旁路，各自 float ≥ 0）。

### 2.2 每批验收门禁（逐项可执行）

| 批次 | 结构门禁（必须零命中） | 行为门禁 | 交付证据 |
|---|---|---|---|
| 1 | `go list -deps -tags "gui,desktop,production" .`：M0 红基准生效（skip 态），记录基线数字以验证后续只降不升 | `go build ./...`、`go vet ./...`、`go test ./internal/startup/... ./boot/frontendapp/... -count=1` | 首红日志、变异自证双向日志、`go list` 前后差异、未触碰文件清单 |
| 2 | 上述闭包中不再出现 `boot/sessiondapp`、`boot/hubapp`、`application/*`（白名单除外）、`backend/`、`store/`、`tui`、`headless`、`charmbracelet/` | `go test ./gui ./driver/hubclient ./application/hub/server -count=1`；`go test -tags "gui,desktop,production" ./boot ./boot/supervisorapp -count=1`；`go test ./test -run "Split\|Frontend\|Residency\|Shutdown" -count=1` | 删除/搬家清单（文件:行 → 唯一位置）、闭包快照、体积记录 |
| 3 | 闭包零禁止前缀 + 包数/体积不高于 ratchet（写死数字进测试） | `go build -tags "gui,desktop,production" ./...`；GUI 产物构建 + `--version`、`--diagnose`、split 复用 hub、单前端关闭、退出顺序 | 最终对照表（747→? 包、33.15→? MiB）、README 更新 diff、alias 归零统计 |

### 2.3 ratchet 数值（只降不升，违者门禁红）

| 指标 | M2 验收后 | M4 验收后 | M6 最终 |
|---|---|---|---|
| GUI 总依赖包 | ≤700 | ≤600 | ≤500 |
| 本仓库包 | ≤170 | ≤130 | ≤90 |
| backend / store 包 | ≤47/≤18 | 0 | 0 |
| application 实现包 | ≤54 | ≤2 | ≤2 |
| tui/headless 包 | 0 | 0 | 0 |
| stripped GUI 体积 | ≤32 | ≤30 | 24-27 MiB |

### 2.4 批次冻结验收流程（根 Agent，每批执行）

1. `git status` + `git diff --stat`：核对文件面不越锁表（§1.5）；
2. 跑该批结构门禁 + 行为门禁命令（2.2）；
3. 检查子代理交付证据（红日志、差异、删除清单）与非触碰文件清单；
4. 记录批次验收结论到本目录 `batch-log.md`；通过后派下一批；
5. 任何一项不过 → 停止派遣，回 05（风险表）对应预案，不越批推进。

### 2.5 M0 红基准的时序语义（重要）

- A 代理落盘的 `test/gui_dependency_budget_test.go` 默认 `t.Skip`（环境变量 `SEELEX_DEP_GATE=1` 才执行），保证批次 1 期间 `go test ./...` 不因未来里程碑未完成而常红；
- 批次 1 验收时根 Agent 显式 `SEELEX_DEP_GATE=1 go test ./test -run TestGuiDependencyBudget`，记录**当下红**（TUI/backend 命中）作为"先红"证据；
- M1/M2 转绿后，批次 3 验收官把该变量改为 CI 恒开（同文件改 skip 条件），ratchet 定格。
