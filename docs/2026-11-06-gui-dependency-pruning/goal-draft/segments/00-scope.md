# 目标草案（Goal Draft）：GUI 依赖剪枝与体积收敛

> 状态：草案（已通过 plan 审查 + 代码事实核验），等用户 Gate 确认后生效。
> 事实源：[plan.md](../plan.md)；本文是该 plan 的 GOAL 方法论调度草案。
> 生成方式：分段生成（本目录 `segments/00..06`），逐段验收后合并为本文。

## 0. plan 审查结论（先行提交给用户）

### 0.1 已核验为真的代码事实

| plan 描述 | 核验结果 |
|---|---|
| `internal/startup` 同时拥有 flag、路径、Plugin、bootseed、`store/root` | ✅ 存在 `flags.go / paths.go / plugins.go / exe.go / sessiond_binary.go / modes.go / deepseek_key.go` |
| 根入口 `main.go -> boot/monoapp -> supervisorapp` | ✅ `main.go:11-15` 直接 import `boot/monoapp` + `internal/startup` + `boot/supervisorapp` |
| `gui` 生产面 import `application` 的四个文件 | ✅ `gui/bridge.go / view_stream.go / driver_deps.go / shutdown.go`（test 文件另有约 20 处，是测试专用，不算生产闭包） |
| `boot/frontendapp/entry` 五文件污染 | ✅ 文件名全部吻合；`split_frontend_tui.go` 已带 `!gui` tag，`split_frontend_gui.go` 已带 `gui` tag |

### 0.2 审查发现的问题（实施时必须处理）

| # | 问题 | 严重度 | 处理 |
|---|---|---|---|
| R1 | `AGENTS.md`/`MEMORY.md` 写的装配归属是 `wiring/config`、`wiring/bootstrap`，但仓库**不存在 `wiring/` 目录**；plan 按 `internal/startup`、`boot` 写，与代码一致 | 中（文档漂移） | goal 以代码事实为准（`internal/startup` / `boot`）；M6 顺手登记"AGENTS.md 文档漂移修正"为一次性工作项，不在本方案 M0-M5 中展开 |
| R2 | M1 的新包表未覆盖 `internal/startup` 里已存在的 `exe.go`、`modes.go`、`deepseek_key.go` 的归属 | 中 | `exe.go`→`startup/launch`；`modes.go`→`startup/flags`（词法解析）；`deepseek_key.go` 只依赖 yaml+os，落在 `startup/enginepaths` 兄弟新包 `startup/pluginconfig` 的邻位——M1 批次内显式落库并写入 README，禁止无人认领 |
| R3 | M0 红灯门禁测试**长期红**会让 `go test ./...` 在批次 1 期间持续失败，污染并行批次的测试信号 | 中高 | 见 06（预算）：门禁测试默认 skip（`SEELEX_DEP_GATE=1` 才执行）；A 子代理在批次 1 验收时显式跑红→绿记录；M1/M2 全绿后该变量进入 CI 恒开 |
| R4 | M2 文件清单漏了无 tag 的 `split_frontend.go`（它是 split 装配的唯一入口，gui/!gui 共用） | 低 | M2 实施时先核 `split_frontend.go` 的 import：若它仅经由带 tag 文件触达 tui/headless 则不动；否则它也必须按 tag 拆分。此判断写进 C 代理任务包 |
| R5 | `gui/*_test.go` 大量 import `application/assembly`、`application/admin` 等（`gui/dependencies_test.go`、`tool_full_chain_test.go`） | 低 | M4 范围**只动生产面**（bridge/view_stream/driver_deps/shutdown 城 4 文件）；测试文件允许继续依赖 application，否则范围膨胀。goal 显式声明 |
| R6 | M3 `ProcessAlive` 若在 `store/root` 已有实现，迁 `internal/process` 必须是**搬家**不是第二份（AGENTS §8 单一实现） | 低 | D 代理任务包写明：调用方全部改指新位置，`store/root` 旧导出一层 alias + 删除里程碑 |
| R7 | plan 的"变异自证"要求向 GUI 可达文件临时插入 import | 低 | 用 git 回滚做变异（非手工删），A 代理提交流程：加 import → 跑红 → `git checkout` 恢复 → 跑绿；产出双向日志 |

### 0.3 范围（做什么）

1. 按 plan §3 目标依赖图，把 GUI（`-tags "gui,desktop,production"`）闭包收敛到：`boot/supervisorapp-lite -> boot/frontendapp/entry/gui -> gui -> driver/hubclient, driver/port, contract/*, kernel/event, driver/hubhost, internal/hubstate, startup/flags, startup/launch`。
2. 五条污染路径逐条剪断（root 分支、startup 重型依赖、entry 标签、supervisor 运输依赖、gui application 门面）。
3. 建立 `go list -deps` 结构门禁 + ratchet，先红后绿，只许下降。
4. 记录体积与闭包前后对照；GUI 体积目标 33.15 → 24-27 MiB。

### 0.4 不做事项（边界）

1. **不动 sessiond/hub 的任何依赖**：sessiond 保留 Store、Engine、Tool、MCP、Plugin、团队执行面——这是本方案的立足点，不是可选项。
2. **不改任何用户可见行为**：`--version`、`--diagnose`、split 启动复用 hub、单前端关闭不级联、退出顺序 sessiond→frontend→hub，逐字兼容。
3. **不删 git 历史里的第二实现**：M1-M5 各自独立 commit，可单独回滚；回滚只针对最后一批，不复活旧实现。
4. **不动 `gui/*_test.go` 的 application 依赖**（见 R5）。
5. **不做方案 B（`cmd/gui` 独立入口）**：等 A 完成后另行评审。
6. **不做 linker 参数调优**（方案 C 已否决）。
7. **不 commit/push/clean/reset/rebuild/release**：由用户决定；子代理一律禁止。
8. **不碰 `.seelex/`、`config/`、`dist/` 用户数据**；无任何清理类操作。
9. **不修正 `wiring/*` 文档漂移之外的历史架构文档**（见 R1，属于附带登记，不展开）。
