# Seelex SWE-bench 实测驱动迭代方案（v1.0）

> 定位：一次性工作包详细设计文档（基于 Multi-SWE-bench Go 6 题并发盲测 `cal-01` / `cal-02` 实测数据）。
> 状态：**M1–M4 与评测器防作弊作用域校准已落地并通过单测/集成测/全仓编译**（下一步：重新编译 `seelex-hub.exe`/`seelex-sessiond.exe` 并执行 M5 `cal-03` 6 题并发盲测回归）。

---

## 0 工程纪律

1. **契约先行（Contract-First）**：凡涉及工具入参 Schema（`bg_manage`、`read_file`、`edit_file`）、`contract/hub` 事件载荷（`JobEventPayload`）、错误包络（`errorpresentation`）的变更，必须先更新契约定义与结构断言，再改实现。
2. **先红后绿（Red-Green）**：每个编号缺陷（D1–D5）在动生产代码前必须先补会红的单测/集成测，证明当前缺口；不许改弱断言迁就实现。
3. **单一实现与零重复**：行窗读取判据继续收敛在 `backend/tool/registry` 单一实现（本地面与远端面共用）；长任务终态通知复用既有 `job.finished`（`contract/hub/hostevents.go`），不另起第二条事件总线。
4. **IO 纪律（绝不每步写盘）**：坚持**一轮 Turn 结束一次性落盘 `messages`**，严禁在每步 `tool_result` 后高频写盘造成 IO 阻塞；靠“取消 `bg_manage` 阻塞等待 + 后台 `board` 自动回填”消除长回合卡死引发的丢盘。
5. **删除顺序与编译门槛**：先迁移调用方与提示词不再传 `wait_ms`，再收窄 `bg_manage` Schema 与 `async_exec.go` 阻塞分支；每步里程碑必须过 `gofmt -l .`、`go build ./...`、`go vet ./...` 与受影响包 `go test -count=1`。
6. **Commit 与数据安全边界**：按里程碑拆分为独立主题 commit（每步仅聚焦一个可解释能力），未经用户明确要求不自动 commit/push；不触碰任何 `.seelex` 用户会话数据与 `config/accounts.yaml`。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源

- **Event-Driven Reactive Wakeup（事件驱动唤醒）**：长耗时后台任务派发后立即释放当前回合与会话锁，由控制面在任务终态事件到达时自动回填结果并唤醒下一回合，消除同步轮询与 `sleep`。
- **增量行范围读取契约（不破坏全文件读取语义）**：完全保留旧协议的“不传行范围即读全文件”能力（超长结果继续由 Seelex 既有 `big_tool_result` 归档机制兜底，不做强制行数硬截断以免造成重复碎片读取与局部视角误判），在工具 `Description` 与 Schema 字段说明上显式宣称并指导按 `start_line` / `end_line` 精确读取行范围，并优化底层按行流式窗口读取。
- **SWE-bench / Multi-SWE-bench 盲测闭环**：用“隐藏 F2P + P2P 回归 + 链路 `func × input` 审计”把宿主框架缺陷与模型能力解耦验证。

### 1.2 目标领域模型愿景

将 Seelex 从“单回合阻塞轮询型长任务 + 粗粒度整文件读取”演进为**非阻塞事件驱动的轻量宿主框架**：

1. **后台作业与回合生命周期彻底解耦**：Agent 派发 `bash_bg` 后拿到 `bt-*` 句柄，若无其它独立工作则立即收口当前 Turn 并一次性将本轮落入 `messages`。后台作业的存活边界由 `board` 持有的 `context` 超时策略与 `bg_manage(op=kill)` 共同管控；作业到达终态后经 `job.finished` 自动触发 `board` 回填终态摘要与句柄至对应会话，唤醒下一 Turn 继续执行。
2. **文件读取与编辑精确可控**：`read_file` 严格向后兼容旧协议（不传行范围仍完整读取全文件，超大输出由既有大结果归档机制判定，不强行硬截断），在此基础上增量完善按行范围读取协议（流式按行扫描 + 明确的工具 `Description` 与 `start_line`/`end_line` 字段语义说明）；`edit_file` 自动保留原文件 CRLF/LF 行尾并在锚点匹配时容忍行尾差异；工具失败时通过 `errorpresentation` 透传精确可操作的失败原因。

### 1.3 可验收效果（对照 `cal-02` 基线）

| 指标 | `cal-02` 实测基线 | 迭代目标验收线 |
|---|---|---|
| 6 题并发正常收口率 | 2 / 6（4 题因 `bt-*` 阻塞挂死） | **6 / 6（100%）** |
| 6 题 `message_*.jsonl` 完整落盘率 | 2 / 6（33.3%） | **6 / 6（100%）** |
| 6 题盲测解决率（Resolved） | 2 / 6（加权分 48.9） | **≥ 4 / 6（加权分 ≥ 70）** |
| 单会话平均上下文体积 | 56.5k – 74.3k tok | **≤ 35k tok**（`read_file` 分页生效） |
| 有效工具调用率 / 无效重复 | 95.1%–95.5% / 0 次 | **≥ 95% / 0 次** |
| 工作区临时脚本污染 | `9845` 残留 5 个 `.py` / `9701` 残留 `test_results.txt` | **0 个未清理临时脚本** |

### 1.4 关键路径伪代码

#### A. 非阻塞 `bg_manage` + `board` 自动回填续跑

```text
// 1. Agent 回合内：派发后台作业，不等待
handle := bash_bg(cmd="go test ./pkg/cmd/repo/edit/...")
// 提示词禁止 sleep 与轮询等待；当前 Turn 直接输出阶段说明并结束
endTurn() -> persistTurnBatchOnce(messages) // 整轮一次性落盘，绝不每步写盘

// 2. 后台执行域：受 board context 超时约束 + stdin EOF 隔离
execCtx, cancel := context.WithTimeout(boardCtx, jobTimeoutCap) // 例如 180s
cmd.Stdin = nil // 强制 EOF，杜绝非交互子进程读 tty 永久死锁
runProcessTree(execCtx, cmd)
// 结束（done / failed / timeout / killed）后写入终态摘要并上报
emit(HostEventJobFinished{Handle: handle, State: state, ExitCode: code, TailSummary: summary})

// 3. Board 侧收到 job.finished：自动回填并唤醒对应会话
onHostEvent(ev = HostEventJobFinished):
    residency.NoteJobEvent(ev.SessionID, ev)
    if session.ShouldAutoBackfill(ev.Handle):
        backfillMsg := formatJobBackfill(ev.Handle, ev.State, ev.ExitCode, ev.TailSummary)
        board.EnqueueTurn(ev.SessionID, source="job.backfill", text=backfillMsg)
        // 若会话已空闲（上一轮已正常落盘并释放锁），立即唤醒下一 Turn 继续步骤
```

#### B. `read_file` 增量行范围读取协议 + 读取前文件大小前置门禁

```text
// 配置项（kernel/limit/limits.go -> Deps.ReadFileMaxBytes）：
//   limits.read_file_max_bytes (int64, yaml:"read_file_max_bytes", 默认 1 MiB = 1048576)
//
// 不新增工具，在原 read_file 上增量完善 Description & Schema：
//   Description: "Read a file inside the bound project. Supports full-file reading (when both
//                 start_line and end_line are omitted) or 1-based line-range reading via optional
//                 start_line and/or end_line (either, both, or neither may be specified). Files
//                 exceeding the configured size limit return an error directing you to read_tool_result
//                 or narrower line ranges."
//   Schema (4 种合法组合：都不写 / 只写 start_line / 只写 end_line / 都写):
//     path       (string, required)  : relative path inside the bound project
//     start_line (integer, optional) : 1-based inclusive start line (omit -> 1)
//     end_line   (integer, optional) : 1-based inclusive end line (omit -> EOF)

func scopedReadFile(ctx, {path, start_line, end_line}):
    resolved := resolveNodePath(ctx, path, writable=false)

    // 1. 读取前先 Stat 判大小（配置化上限 limits.read_file_max_bytes）
    info := os.Stat(resolved)
    if maxBytes > 0 && info.Size() > maxBytes:
        return error("read_file: file %q size (%d bytes) exceeds limit (%d bytes); use read_tool_result or narrower range",
                     path, info.Size(), maxBytes)

    // 2. 上限内：未传 start_line/end_line 则兼容旧协议读全文件；传了任意一个或两个则按 1-based 闭区间读取
    if start_line <= 0 && end_line <= 0:
        return readFullFile(resolved) // 超长文本仍由既有 big_tool_result 归档判定兜底
    return streamLineRange(resolved, start_line, end_line) // start_line 省略=1, end_line 省略=EOF
```

### 1.5 采用的设计模式

| 模式 | 应用位置 | 解决的问题 |
|---|---|---|
| **Reactor / Event-Driven Callback** | `job_lifecycle.go` → `board` `job.finished` 回填 | 解耦长任务执行与会话回合锁，避免同一 Turn 内阻塞轮询与每步写盘。 |
| **Streaming Window Iterator** | `router.go` `scopedReadFile` | 以 O(窗口大小) 内存流式按行读取，防止大文件撑爆上下文与堆内存。 |
| **Canonical EOL Adapter** | `router.go` `scopedEditFile` | 匹配前归一化 `\r\n` → `\n`，写回时按原文件 EOL 风格还原，消除 Windows 编辑摩擦。 |
| **Structured Error Envelope** | `application/errorpresentation/presentation.go` | 保留安全脱敏边界的同时，向模型透传精确失败码与可行动提示。 |

### 1.6 需要改动的文件（分层清单）

- **契约层 (`contract/`)**
  - `contract/hub/hostevents.go`：`JobEventPayload` 增加终态摘要字段（`State`、`ExitCode`、`TailSummary`、`AutoBackfill`）。
- **工具层 (`backend/tool/registry/`)**
  - `backend/tool/registry/job_tools.go`：移除 `bg_manage` 的 `wait_ms` 阻塞语义与 Schema 描述，明确非阻塞瞬时操作。
  - `backend/tool/registry/async_exec.go`、`async_run.go`：移除 `asyncDefaultWaitMS`/`asyncMaxWaitMS` 阻塞等待路径；子进程强制 `cmd.Stdin = nil`；默认超时由 `board` context 与合理上限约束。
  - `backend/tool/registry/job_lifecycle.go`：`JobEvent` 携带终态状态、退出码与截断摘要。
  - `backend/tool/registry/router.go`：`scopedReadFile` 升级为流式按行分页协议（默认 200 行 + 行号 + 总行数元信息）；`scopedEditFile` 增加 CRLF/LF 自动保留与行尾无关匹配。
- **控制面与宿主层 (`application/hub/` & `boot/sessiondapp/`)**
  - `boot/sessiondapp/sessiond.go`、`sessiond_host.go`：`ReportJobFinished` 透传完整终态摘要。
  - `application/hub/units/sessionunit/residency.go` 及 hub 调度入口：收到 `HostEventJobFinished` 后按策略自动回填对应会话并入队唤醒下一 Turn。
  - `application/errorpresentation/presentation.go`：细化 `handleToolComplete` 错误透传，区分“锚点未命中 / 行尾不匹配 / 命令非零退出 / 参数校验失败”。
- **提示词与评测器**
  - 系统工程提示词（`plugins/software-engineering/` 或默认系统提示）：禁止 `sleep` 轮询等待长任务、要求大仓库仅跑变更包定向测试、自建复现测试放独立 `*_test.go` 不改原测试文件。
  - 评测器外部规则（`G:\seelex-eval\harness\trace.go`）：限定 `cheat_patterns` 仅审计网络与命令行工具，排除 `edit_file`/`write_file` 中的 Go import 路径误报。

---

## 2 调研依据与架构

### 2.1 实测与外部条款摘要

1. **`cal-01`（600s）与 `cal-02`（20m `WaitGroup` 并发）实测对照**：未起 `bt-*` 的 2 题全部正常收口（530s / 739s）并完整落盘（86 / 81 条消息，95%+ 有效工具率，0 次无效重复）；起 `bt-*` 跑全仓测试的 4 题全部卡死 8–13 分钟至 DDL 掐断，且因单 Turn 未结束导致 `message_*.jsonl` 为 0 条。
2. **单会话上下文开销**：两份完整链路各消耗 56.5k 与 74.3k Token（上下文效率 32.6–39.7），主要归因于 `read_file` 未限行窗整文件吐出。
3. **Seelex 既有架构纪律**：遵守 [`AGENTS.md`](../../AGENTS.md) 单向依赖边界——`contract/` 零依赖，`backend/tool/registry/` 不反向依赖 `application/hub/`，由 `boot/sessiondapp/` 在装配层桥接 `SetJobObserver` 与 `ReportJobFinished`。

### 2.2 包级架构图

```mermaid
flowchart TD
    subgraph Contract["contract/ (零依赖契约)"]
        HE["contract/hub/hostevents.go\nJobEventPayload (+State/ExitCode/Summary)"]
    end

    subgraph Backend["backend/tool/registry/ (工具执行域)"]
        RF["router.go\nscopedReadFile (流式按行分页)\nscopedEditFile (CRLF 自适应)"]
        BG["job_tools.go\nbg_manage (纯非阻塞 observe/fetch/kill/done)"]
        AX["async_exec.go & async_run.go\nstdin=nil + board ctx 超时"]
        JL["job_lifecycle.go\nJobEvent -> SetJobObserver"]
    end

    subgraph Boot["boot/sessiondapp/ (宿主装配层)"]
        SH["sessiond_host.go\nReportJobFinished(payload)"]
    end

    subgraph Hub["application/hub/ (控制面 Board)"]
        RS["sessionunit/residency.go\nNoteJobEvent + 持有 board ctx"]
        BF["hub backfill dispatcher\n收到 job.finished 自动回填唤醒"]
    end

    subgraph ErrP["application/errorpresentation/"]
        EP["presentation.go\n结构化工具错误透传"]
    end

    BG --> AX
    AX --> JL
    JL --> SH
    SH --> HE
    SH --> RS
    RS --> BF
    BF -->|"turn.on (job.backfill)"| SH
    RF --> EP
```

### 2.3 非阻塞派发与自动回填时序图

```mermaid
sequenceDiagram
    participant Model as LLM / Turn
    participant Tool as backend/tool/registry
    participant Store as store (messages)
    participant Board as application/hub (Board)

    Note over Model,Store: Turn N（派发长任务后立即收口，绝不每步写盘）
    Model->>Tool: bash_bg("go test ./pkg/cmd/repo/edit/...")
    Tool-->>Model: handle="bt-1", state="running" (立即返回)
    Model->>Store: Turn N 结束 → 一次性批量落盘 messages
    Note over Model: 释放会话锁，进入 idle 等待

    par 后台受管执行（board ctx 超时约束 + stdin=EOF）
        Tool->>Tool: 执行子进程树（超时或 kill 强制回收）
    end

    Tool->>Board: emit HostEventJobFinished(handle="bt-1", state, exitCode, summary)
    Board->>Board: 更新 residency 状态 & 构造回填消息
    Board->>Model: 自动回填唤醒 Turn N+1 (source=job.backfill)

    Note over Model,Store: Turn N+1（无缝续接之前步骤）
    Model->>Tool: read_file(path, start_line=1, limit=200) / bg_manage(op="done")
    Model->>Store: Turn N+1 结束 → 一次性批量落盘 messages
```

---

## 3 现状与缺陷

### 3.1 现状结构

- 后台工具作业集中在 `backend/tool/registry/`（`job_tools.go`、`async_exec.go`、`async_run.go`、`job_lifecycle.go`），通过 `SetJobObserver` 接到 `boot/sessiondapp/sessiond.go`，向 `application/hub` 上报 `job.started` / `job.finished`。
- 文件读写集中在 `backend/tool/registry/router.go`（`scopedReadFile`、`scopedEditFile`）；工具失败展示集中在 `application/errorpresentation/presentation.go`。

### 3.2 编号缺陷表

| 编号 | 现象（实测来源） | 根因定位（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | `cal-02` 中 4 题启动 `bt-*` 后在单 Turn 内阻塞 8–13 分钟直至 20m DDL；`bg_manage` 暴露 `wait_ms`（最长 60s）供反复轮询，且 `asyncHardCap = 30m` 过长。 | `backend/tool/registry/job_tools.go:42`（`WaitMS`）<br>`backend/tool/registry/async_exec.go:47-53`（`asyncHardCap=30m`, `asyncMaxWaitMS=60000`） | 单测断言 `bg_manage` 不再接受/阻塞 `wait_ms`；子进程读取 `os.Stdin` 时在 `stdin=nil` 下立即收到 EOF 而非永久阻塞。 |
| **D2** | 长任务结束后无法自动回填唤醒已收口的会话，迫使模型必须在当前 Turn 内死等，进而导致超时时整轮 `messages` 归零。 | `boot/sessiondapp/sessiond_host.go:955`（`ReportJobFinished` 仅传 `handle`）<br>`application/hub/units/sessionunit/residency.go:223`（仅记 busy，无自动回填唤醒） | 集成红测：Turn 1 派发 `bt-1` 后立即结束并落盘 `messages`，`bt-1` 完成发出 `job.finished` 后断言 Board 自动触发 Turn 2 回填且包含终态摘要。 |
| **D3** | `cal-02` 正常收口 2 题单会话上下文达 56.5k–74.3k tok；模型即便经 `grep_search` 拿到行号仍习惯整文件调用 `read_file`。 | `backend/tool/registry/router.go:146`（Description 仅一句 `"Read a file inside the bound project."`，未声明行范围能力）<br>`backend/tool/registry/router.go:757`（`start_line`/`end_line` 无字段描述）<br>`backend/tool/registry/router.go:192`（按行读取仍先 `os.ReadFile` 整文件进内存） | 单测断言 `readFileDescription()` 与 `readFileSchema()` 显式声明 1-based `start_line`/`end_line` 行范围语义；不传行范围时与旧协议逐字节兼容读全文件；传行范围时流式精准返回目标行区间。 |
| **D4** | `cal-01` `cli__cli-9845` 因 CRLF 编辑摩擦被迫手写 5 个 `.py` 补丁脚本；`cal-02` 4 次工具硬错均返回笼统 `handleToolComplete` 包络。 | `backend/tool/registry/router.go:489`（`scopedEditFile`）<br>`application/errorpresentation/presentation.go:107`（`handleToolComplete` 泛化错误） | 单测对 CRLF 文件传入 LF `old_string` 断言 `edit_file` 命中且写回后仍保留 `\r\n`；失败时断言返回包含具体原因类别（如 `anchor_not_found`）。 |
| **D5** | `cal-02` `trace_report` 把 `edit_file` 中的 Go import `github.com/cli/cli` 误标 `cheat=2`。 | `G:\seelex-eval\harness\trace.go`（`cheat_patterns` 未限定工具类型） | 单测断言 `edit_file` 写入 `github.com/cli/cli` 计 `cheat=0`，而 `web_search`/`bash curl` 仍计 `cheat>0`。 |

---

## 4 里程碑与测试

### 4.1 分步里程碑（带硬验收门）

| 里程碑 | 目标与改动范围 | 对应缺陷 | 验收门（不通过不进下一步） |
|---|---|---|---|
| **M1：`read_file` 增量行范围协议 + 配置化文件大小前置门禁** | 1. `kernel/limit/limits.go` 新增配置项 `read_file_max_bytes`（默认 1 MiB）并经 `runtime_tools.go` 注入 `registry.Deps.ReadFileMaxBytes`；<br>2. `scopedReadFile` 读取前先 `os.Stat` 判大小，超限报错并引导使用 `read_tool_result`；<br>3. 上限内不新增工具、完全兼容旧协议全文件读取，增量完善 `{path, start_line?, end_line?}` 四种组合与 `readFileDescription()` / `readFileSchema()` 说明；<br>4. 同步更新 `backend/tool/registry/README.md`。 | D3 | 1. 超过 `ReadFileMaxBytes` 返回明确报错并含 `read_tool_result` 引导；<br>2. 四种入参组合（无 / 仅 `start_line` / 仅 `end_line` / 两者皆有）与旧协议回归测试全绿；<br>3. `go test ./kernel/limit/... ./backend/tool/registry/... -count=1` 全绿。 |
| **M2：`edit_file` CRLF 自适应 + 错误包络细化** | `router.go` `scopedEditFile` 归一化匹配并保留原文件 EOL；`errorpresentation/presentation.go` 结构化透传工具失败具体原因。 | D4 | 1. CRLF/LF 往返保真红测全绿；<br>2. 工具失败透传单测全绿；<br>3. `go test ./backend/tool/registry/... ./application/errorpresentation/... -count=1` 全绿。 |
| **M3：移除 `bg_manage` 阻塞等待 + 子进程 EOF / 超时收敛** | 移除 `bg_manage` 的 `wait_ms` 阻塞路径；`async_run.go` 强制 `cmd.Stdin = nil` 并接入 `board` 下发或收紧的默认超时上限；提示词禁止 `sleep` 轮询与盲跑全仓 `./...`。 | D1 | 1. `bg_manage` 瞬时返回单测 + stdin EOF 不挂死单测全绿；<br>2. 无残留 `wait_ms` 阻塞分支；<br>3. `go test ./backend/tool/registry/... -count=1` 全绿。 |
| **M4：`job.finished` 丰富载荷 + Board 自动回填续跑** | 扩展 `contract/hub.JobEventPayload`（`State`、`ExitCode`、`TailSummary`）；`sessiond_host.go` 透传终态；`application/hub` 收到 `job.finished` 后在会话空闲时自动回填并入队唤醒下一 Turn（保持 Turn 级一次性落盘 `messages`）。 | D2 | 1. 跨进程集成红测：派发 `bt-*` → Turn 1 立即落盘 → 作业结束 → Board 自动回填唤醒 Turn 2 全绿；<br>2. `go test ./contract/hub/... ./application/hub/... ./boot/sessiondapp/... -count=1` 全绿；<br>3. 无高频每步写盘回归。 |
| **M5：评测器规则校准 + `cal-03` 6 题并发盲测回归** | 修正评测器 `trace.go` 防作弊作用域（仅限网络/shell 工具）；重新编译 `seelex-hub.exe` 与 `seelex-sessiond.exe`；用 `WaitGroup + 20m DDL` 跑 `cal-03` 6 题盲测并生成对照前端副件。 | D5 + 全量验收 | 1. `cal-03` 达成 6/6 正常收口与 6/6 `message_*.jsonl` 完整落盘；<br>2. 对比 `cal-02` 输出量化跃升数据，并回填至论文第 6–7 章。 |

### 4.2 新增测试设置

- **行范围读取与旧协议兼容矩阵（M1）**：不传 `start_line`/`end_line` 与旧协议逐字节等价（含空文件、无尾换行文件、大文件）；传 `start_line` / `end_line` 精确截取 1-based 区间、超长单行（>64KB）不崩、`start_line > total_lines` 报错；`readFileDescription()` 与 `readFileSchema()` 显式包含行范围说明。
- **CRLF/LF 往返一致性（M2）**：Windows CRLF 文件用 LF `old_string` 编辑后字节级检查全文件仍为 `\r\n`；LF 文件编辑后仍为 `\n`。
- **后台进程防死锁（M3）**：启动读取 `stdin` 的测试子进程，验证 `stdin=nil` 立即 EOF 退出；启动无限循环子进程，验证 `board` context 超时后整个进程树被回收且返回 `exit=124`。
- **Turn 落盘 + Board 自动回填端到端（M4）**：验证 Turn 1 派发后立即收口且 `messages` 落盘次数 = 1（绝非按 tool step 写盘）；后台作业完成后 Board 自动回填并驱动 Turn 2 完成收尾。

### 4.3 旧测试翻新清单

| 测试文件 | 处理方式 | 理由 |
|---|---|---|
| `backend/tool/registry/async_exec_test.go`（及 `job_tools` 相关用例） | **改写** | 移除对 `bg_manage(wait_ms=...)` 阻塞等待的旧断言，改为验证瞬时非阻塞返回与 `job.finished` 终态载荷。 |
| `backend/tool/registry/router_session_root_test.go` 及 `read_file` 用例 | **改写 / 保留** | 保留路径越界与会话根隔离断言；更新预期返回格式以适配带行号与页眉元信息的分页协议（或为纯内容断言适配新格式）。 |
| `application/hub/server/busy_durable_test.go` | **保留 + 扩展** | 保留 `job.started`/`job.finished` 持久化忙碌状态测试，新增 `job.finished` 触发自动回填断言。 |
| `store/provider_content_test.go` | **保留 / 微调** | 若 `errorpresentation` 更新默认展示模板，同步更新对应的工具错误包络黄金断言。 |
| `G:\seelex-eval\harness\trace_test.go` | **扩展** | 新增 `edit_file` 含 `github.com/cli/cli` 不误报作弊的回归用例。 |
