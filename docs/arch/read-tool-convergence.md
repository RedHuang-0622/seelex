# 读工具收束设计（Read Tool Convergence）

> 状态：设计门禁产物；M1–M4 已实施并通过合并验证（`go test ./backend/tool/registry/... ./kernel/prompt/... -count=1`、`go build ./...`）。
> 范围：只收敛“查看类”工具（`read_file` / `grep_search` / `glob` 与系统提示纪律），不改 `edit_file` / `write_file` / `bash` / 测试工具语义。
> 需求建模：`G:\seelex-eval\runs\analysis-codex-vs-seelex-att12\read_demand_vectors.json`（脚本 `G:\seelex-eval\guiweb-operator\model_read_demand.py`，Codex CLI attempts 1–2，14 runs）。

## 0. 工程纪律

- **单输出、统一执行模型**：每个读工具只有一种输出格式；读操作是并发为 1 的单元，单读用 `path/offset/limit`，批量用 `reads=[{path,offset,limit},...]` 数组分发后台 goroutine 并发执行（内部 cap 4），二者共用 `readOneFile` 与同一来源块输出。禁止 `raw/line_numbers` 双模式与正交开关堆叠；不做 bash 命令正则匹配。
- **需求驱动的最小参数面**：参数预算规则 = 需求质量占比 ≥3% 的方向轴才暴露为入参；<3% 的方向轴不提供参数（交给默认行为或 bash）。例外：Seelex one-shot 轨迹显示 115 次 bash 读命令里大量是多切片/多文件 `sed -n ...; sed -n ...` 组合（Codex v2 的 `read_multi` 口径低估了该需求），因此提供单个 `reads` 批量参数承接组合读，不新增多个开关。单值上限用固定常量而非模型参数。
- **适配器式简化**：对外 schema 对齐 DSH 的极简定义（`read(path/reads, offset, limit)`、`grep(pattern, path, include)`、`glob(pattern, path)`）；内部复用既有遍历/正则实现，不新增第二套匹配器，不把内部配置面（`max_results`、`regex` 等）暴露给模型。Seelex 统一用 `path`，作为 DSH `file_path` 的适配名。
- **先红后绿**：第 3 章缺陷对应测试先覆盖、再实现转绿；旧测试按新契约改写，不放宽断言。
- **兼容迁移**：`read_file` 的 `start_line`/`end_line` 与 `line_numbers`、`grep_search` 的 `regex`/`max_results`/`glob` 参数全部删除；旧调用方/提示/README/测试同步迁移。工具名保持不变。
- 子代理文件互斥、不 commit/push、不触碰用户数据；文档与实现同步。

## 1. 灵感 + 模型

### 1.1 外部读工具定义（直接抄的基线）

- **DSH `read`**：`{ file_path (required), offset (1-based, default 1), limit (default 2000) }`；返回**带行号**文本，单一输出格式，无 `line_numbers` 开关。
- **DSH `grep`**：`{ pattern (required, ripgrep regex), path (optional), include (optional, 单个 glob) }`；匹配行带行号、按文件分组返回，最多 **250** 条内联，超限报告完整结果落点。
- **DSH `glob`**：`{ pattern (required), path (optional) }`。
- **DSH 提示纪律**：读用 `read`、搜用 `grep`、找文件用 `glob`；不要用 shell `cat/sed/head/tail` 或 `grep/rg/find`。
- **Codex CLI（实测）**：没有独立 read/grep 工具，模型通过 `shell_command` 调 `Get-Content`（`-Raw`/`-Skip`/`-First`）与 `rg`（`-n`/`--glob`），自己限流；说明模型天然需要的就是“窗口读 + 正则搜 + 单 glob 过滤”三种最小原语。

### 1.2 从 Codex 轨迹建模的需求集（v2 与习惯因子）

统计口径：attempts 1–2 共 14 runs，单元 = 一个完成的 tool item；shell 调用 482 次，查看类 277 次（19.79/run，占 57.5%）。

| 需求方向轴（v2） | 次数 | /run | 占比 | 参数决策 |
|---|---:|---:|---:|---|
| `read_file`（读文件） | 151 | 10.79 | 25.9% | 暴露 `path` |
| ├ `read_window`（行窗口） | 79 | 5.64 | 13.5% | 暴露 `offset`/`limit` |
| └ `read_whole`（整文件） | 72 | 5.14 | 12.3% | 默认 `offset=1, limit=2000` |
| `search_content` | 108 | 7.71 | 18.5% | 暴露 `pattern`（正则） |
| `search_glob`（文件过滤） | 67 | 4.79 | 11.5% | 暴露 `include` |
| `read_multi`（同一命令多文件） | 9 | 0.64 | 1.5% | Codex 口径低估；Seelex 轨迹实测 115 次 bash 读中大量多切片组合 → 提供 `reads` 批量数组（并发 1/项，批量 goroutine） |
| `list_files` | 18 | 1.29 | 3.1% | `glob` 工具（`pattern`+`path`） |
| `search_case_insensitive` | 1 | 0.07 | 0.2% | 不设参数（正则 `(?i)` 可表达） |
| `search_files_only` | 1 | 0.07 | 0.2% | 不设参数 |
| `search_context` | 0 | 0.00 | 0.0% | 不设参数 |
| `read_history_diff`（git 历史/diff） | 78 | 5.57 | 13.4% | 留给 bash（不是读文件工具职责） |

**习惯因子（v2 其他维度）**：`search_then_read` 64 次、`self_limit_output` 115 次（模型主动限流 → 固定内联上限 250 合适）、`repeat_read_same_path` 51 次（11/14 run）、`view_commands_per_run` 19.79。没有出现对大小写开关、仅文件列表、上下文行求解的稳定需求。

### 1.3 v1_* 参数/出参向量与极简目标

| 特征 | Codex shell | Seelex 旧 | 收束后 |
|---|---:|---:|---:|
| read 入参 | 1 req + 2 opt | 1 req + 2 opt（start/end） | **单读 path/offset/limit；批量 reads=[{path,offset,limit}]** |
| read 输出 | 无行号原始文本（Get-Content） | 双模式：裸文本 / 行区间 | **来源块 `=== path:start-end ===` + 行号** |
| read 默认窗口 | 模型自选 `-First` | 无上限（整文件 ≤1MiB） | **2000 行 + 截断续读提示** |
| read 批量并发 | 模型拼 sed 指令 | 无 | **后台 goroutine（cap 4），按输入顺序输出** |
| grep 入参 | shell flags | 5 参数（pattern/path/glob/max_results/regex） | **1 req + 2 opt（pattern/path/include）** |
| grep 匹配语义 | 正则（rg） | 默认字面 + `regex` 开关 | **始终正则** |
| grep 输出 | 紧凑文本 | JSON 数组、TrimSpace | **紧凑 `path:line:content`、保留缩进** |
| grep 上限 | 模型管道自限流 | `max_results` 默认 20 静默截断 | **固定 250 内联 + 一行截断提示** |
| grep 文件过滤 | `--glob` 递归 | basename `filepath.Match` | **单个 `include`，复用 `matchGlobPattern` 支持 `**`** |
| glob | `rg --files`/`Get-ChildItem` | pattern+path，匹配绝对路径 | **pattern+path，按相对路径/`basename` 匹配支持 `**`** |
| 模型可见正交开关数 | 0 | 4+（regex/glob/max_results/start/end） | **0** |

**full picture**：需求质量按 v1 覆盖合成，旧实现约 70.2%；收束后非 git 查看需求 100% 由三个工具覆盖。参数面控制为：`grep_search` 3 字段（`search_glob` 由 `include` 承接），`read_file` 单读 3 字段 + 批量 `reads` 数组（承接 Seelex 轨迹中的组合读），`case/files_only` 各 0.2%、`context` 0% 全部不设开关。模型需要记住的调用形状从“带多个可选开关的 JSON 工具”降为 DSH 式极简 schema + 一个批量入口。

### 1.4 目标领域模型（伪代码）

```text
read_file(path, offset=1, limit=2000) 或 read_file(reads=[{path,offset,limit},...]):
    reqs = [path/offset/limit] if path else reads   # 单读 = 1 个并发为 1 的读操作
    if len(reqs) == 1: blocks = [readOneFile(reqs[0])]
    else:
        sem = 4; spawn goroutine per req; sem.acquire/release
        blocks[index] = readOneFile(req)             # 按输入顺序收集
    for each req:
        lines = logicalLines(readFile(path))         # 受 read_file_max_bytes 门禁
        if offset > len(lines): error "offset exceeds file length"
        window = lines[offset-1 : min(offset-1+limit, len(lines))]
        body = join(f"{i+1}\t{line}" for i, line in enumerate(window, start=offset-1))
        block = f"=== {path}:{offset}-{end} ===\n{body}"
        if end < len(lines): block += f"\n[read_file: truncated; next offset={end+1}]"
    return join(blocks, "\n")

grep_search(pattern, path=".", include=""):
    matcher = regexp(pattern)                  # 默认且唯一语义：正则
    for file in walk(path, skip hidden/heavy dirs):
        if include != "" and not matchGlobPattern(include, relPath|basename): continue
        for line in file: if matcher(line): emit(f"{path}:{line_no}:{line}")
        if count >= 250: emit("[grep_search: truncated at 250 matches; narrow path or include]"); stop

glob(pattern, path="."):
    return files where matchGlobPattern(pattern, relPath|basename)  # 支持 **
```

### 1.5 设计模式

- **Facade + Adapter（参数面收束）**：三个读工具对外是 DSH 极简协议；`path/offset/limit/include` 在内部适配既有读文件/正则/glob 实现。
- **Capability Vector Scoring**：用 v2 需求轴与占比决定入参，而不是“能想到的参数都加上”。
- **Fixed Budget / Fail-safe Disclosure**：`250` 命中、`2000` 行是固定常量；只在发生截断时追加一行可执行提示（下一次 `offset` / 缩小 `path`/`include`），不引入开关和结构化元数据协议。

### 1.6 改动文件

| 层 | 文件 | 改动 |
|---|---|---|
| 工具实现 | `backend/tool/registry/grep_tools.go` | 三字段 schema；始终正则；`include` 递归 glob；紧凑文本输出；固定 250 上限与截断提示 |
| 工具实现 | `backend/tool/registry/router.go` | `read_file` 单读 `path/offset/limit` + 批量 `reads` goroutine 并发（cap 4）、来源块输出、默认 2000 行与续读提示；删除 `streamWindowLines`/`windowLines` 旧双模式实现；`glob` 改相对路径匹配并补描述 |
| 权限/路径门 | `backend/tool/registry/path_gate.go`、`backend/limit/policy/decls.go` | `read_file` 的 `PathArgs` 覆盖 `path` 与 `reads[].path` |
| 工具测试 | `backend/tool/registry/grep_tools_test.go`、`read_file_protocol_test.go`、`glob_recursive_test.go`、`router_session_root_test.go`、`backend/engine/assemble/runtime_tools_test.go`、`backend/tool/registry/read_file_batch_bench_test.go` | 新契约覆盖、批量并发/来源块/路径门、旧断言迁移与 A/B 基准 |
| 系统提示 | `kernel/prompt/assets/assets/system/instructions.md` + `kernel/prompt/read_tool_discipline_test.go` | 专用工具纪律与 offset/limit/include 示例 |
| 文档 | `backend/tool/registry/README.md` | 同步 schema/输出格式/测试索引 |

## 2. 调研依据与架构

### 2.1 依据摘要

- DSH read：`file_path` + `offset`（默认 1）+ `limit`（默认 2000），输出带行号；grep：`pattern` + `path` + `include`，ripgrep 正则、250 条内联；glob：`pattern` + `path`。来源：[deepseek-harness](https://github.com/deepseek-ai/deepseek-harness)。
- Codex 实测：查看类 277/482 次 shell 调用（57.5%），需求高度集中在窗口读（79）、整文件（72）、内容搜索（108）、glob 过滤（67）、列文件（18）；大小写/files_only 各 1、context 0。
- 旧 Seelex 工具：`grep_search` 5 参数且默认字面量、JSON 数组、TrimSpace、默认 20 静默截断；`read_file` 3 参数两套输出（裸文本/行区间，均无行号）；结果模型 14 runs 只调用 `grep_search` 6 次 vs bash 搜索 179 次。

### 2.2 包级架构图

```mermaid
flowchart LR
  Prompt["kernel/prompt<br/>专用查看工具纪律"] --> Agent["Agent loop"]
  Agent -->|"read_file(path,offset,limit)"| Reg["backend/tool/registry"]
  Agent -->|"grep_search(pattern,path,include)"| Reg
  Agent -->|"glob(pattern,path)"| Reg
  Reg --> Read["scopedReadFile<br/>始终编号 · 默认2000行"]
  Reg --> Grep["scopedGrep<br/>正则 · include递归 · 250上限"]
  Reg --> Glob["scopedGlob<br/>matchGlobPattern **"]
  Grep --> Matcher["newLineMatcher<br/>唯一正则判据"]
  Grep --> GM["glob_match.go<br/>matchGlobPattern"]
  Glob --> GM
```

### 2.3 数据流/时序图

```mermaid
sequenceDiagram
  participant LLM as LLM
  participant Reg as Registry
  participant R as scopedReadFile
  participant G as scopedGrep
  participant M as matchGlobPattern

  LLM->>Reg: grep_search(pattern, path, include)
  Reg->>G: args
  G->>G: regexp.Compile(pattern)
  G->>M: include 过滤相对路径/basename
  G-->>LLM: path:line:content（超250条附一行截断提示）
  LLM->>Reg: read_file(path, offset, limit)
  Reg->>R: args
  R-->>LLM: "N\tcontent" 行（截断附 next offset 提示）
  LLM->>Reg: glob(pattern, path)
  Reg->>M: 递归 ** 匹配
  M-->>LLM: JSON 路径数组
```

## 3. 现状与缺陷

### 3.1 现状结构（收束前）

- `grep_search`：`grep_tools.go:13-19` 五参数输入（`Pattern/Path/Glob/MaxResults/Regex`）；`:32-43` 字面/正则双判据；`:61-63` 默认 `max_results=20`；`:77-81` `filepath.Match` 只匹配 basename；`:95` `TrimSpace` 丢缩进；`:108` JSON 数组裸输出。
- `read_file`：`router.go:154-158` `Path/StartLine/EndLine`；`:179-185` 整文件返回裸文本；`:198-270` `streamWindowLines`/`windowLines` 第二套行范围实现，均不带行号；无默认窗口/续读提示。
- `glob`：`router.go:309` 用绝对路径匹配 `matchGlobPattern`，`pkg/**/*.go` 在 Windows/绝对路径下不命中；描述只有一句。
- 提示：`instructions.md:21-24` 仅泛泛提及工具名，无“专用查看优先于 bash”的纪律与参数示例。
- 证据：14 runs 中专用 `grep_search` 仅 6 次、`glob` 7 次，bash 搜索 179 次、bash list 35 次、other bash 130 次。

### 3.2 缺陷表

| 编号 | 现象 | 根因 `文件:行` | 覆盖测试 |
|---|---|---|---|
| D1 | 默认字面量导致 `HeadRefName\|headRefName` 返回空，模型改用 bash rg | `grep_tools.go:18,32-43` | `TestScopedGrepRegexAndCompactOutput` |
| D2 | 默认 20 条静默截断，模型不知道结果不全 | `grep_tools.go:61-63,96-98` | `TestScopedGrepIncludeAndCap` |
| D3 | JSON 冗余、TrimSpace 丢缩进 | `grep_tools.go:95,108` | `TestScopedGrepRegexAndCompactOutput` |
| D4 | `glob` 仅 basename 匹配，`pkg/**/*.go` 不支持 | `grep_tools.go:77-81` | `TestScopedGrepIncludeAndCap` |
| D5 | read_file 两套输出（裸文本/行区间）且都不带行号 | `router.go:154-270`（收束前） | `TestScopedReadFileNumberedWindowAndLongLine` |
| D6 | 无默认窗口，大文件只能整读或猜 start/end | `router.go:179-185`（收束前） | `TestScopedReadFileNumberedWindowAndLongLine` |
| D7 | schema 暴露冗余参数（regex/glob/max_results/start/end）增加调用失败面 | `grep_tools.go:13-19`、`router.go:154-158`（收束前） | `TestGrepSchemaDeclaresMinimalFields`、`TestReadFileDescriptionAndSchemaDeclareOffsetLimit`（断言 4 字段含 reads） |
| D10 | 模型把多切片/多文件查看拼成一条 bash `sed -n ...; sed -n ...` 指令，专用读工具没有承接组合读的入口 | Seelex one-shot 7 runs：bash 读 115 次 vs read_file 72 次 | `TestScopedReadFileBatchPreservesOrderAndSource` |
| D11 | 批量读路径未纳入路径门/权限声明会绕过 `path` 校验 | `path_gate.go` / `decls.go` 收束前只声明 `path` | `TestRuntimeProjectScopedToolsUseBoundProject`（含 `reads[].path` traversal） |
| D8 | glob 用绝对路径匹配，`pkg/**/*.go` 漏命中 | `router.go:309` | `TestScopedGlobRecursiveDoubleStar` |
| D9 | 系统提示缺少专用查看工具纪律与示例 | `instructions.md:21-24` | `TestSystemPromptReadToolDiscipline` |

## 4. 里程碑与测试

### 4.1 里程碑

- **M1 grep_search 极简收束**（`grep_tools.go` + `grep_tools_test.go`）
  - schema 固定为 `pattern`（必填）、`path`、`include` 三字段；始终 Go 正则；`include` 复用 `matchGlobPattern` 支持 `**`；输出 `path:line:content` 保留缩进；固定 250 上限 + 截断提示；无命中 `No matches found.`。
  - 验收门：`go test ./backend/tool/registry/... -run 'Grep' -count=1` 全绿；schema 字段数断言 == 3。
- **M2 read_file 极简单协议 + 批量并发**（`router.go`、`path_gate.go`、`decls.go` + `read_file_protocol_test.go`）
  - schema 固定为 `path`/`offset`/`limit`（单读）与 `reads=[{path,offset,limit}]`（批量读，互斥）；单读是并发为 1 的读操作；批量为每项一个 goroutine、内部 cap `readFileBatchConcurrency=4`，按输入顺序输出。
  - 输出统一来源块 `=== path:start-end ===` + `N\t<content>`；块内截断 `[read_file: truncated; next offset=X]`；空文件 `=== path:0-0 ===`；保留 `ReadFileMaxBytes` 门禁与超长行支持；删除 `streamWindowLines`/`windowLines` 旧双模式；权限 `PathArgs` 同时覆盖 `path` 与 `reads[].path`。
  - 验收门：`go test ./backend/tool/registry/... ./backend/limit/policy/... ./backend/engine/assemble/... -run 'ReadFile|Runtime' -count=1` 全绿；schema 字段数断言 == 4。
- **M3 glob 递归匹配**（`router.go` + `glob_recursive_test.go`）
  - 相对路径（slash）或 basename 匹配 `**`；描述声明跳过隐藏/重目录。
  - 验收门：`TestScopedGlobRecursiveDoubleStar` 全绿。
- **M4 系统提示纪律**（`instructions.md` + `read_tool_discipline_test.go`）
  - 加入搜索/读取/找文件纪律与 offset/limit/include 示例；明确 bash 只做测试/构建/git/复杂管道。
  - 验收门：`go test ./kernel/prompt/... -count=1` 全绿。

### 4.2 新增/改写测试矩阵

| 测试 | 覆盖 | 断言点 |
|---|---|---|
| `TestGrepSchemaDeclaresMinimalFields` | D7 | 描述含正则/紧凑格式/250/include；schema 恰好 3 个属性 |
| `TestReadFileDescriptionSteersAwayFromShellOnWindows` | D5/D7 | 描述含 offset/limit/sed -n/Get-Content/Windows |
| `TestScopedGrepRegexAndCompactOutput` | D1/D3 | 默认正则命中 `alpha|beta`；输出 `path:line:content` 保留制表符缩进；无命中返回固定文本 |
| `TestScopedGrepInvalidRegexReturnsExplicitError` | D1 | 非法/空 pattern 显式报错 |
| `TestScopedGrepIncludeAndCap` | D2/D4 | `include:"*.go"`/`"pkg/**/*.go"` 过滤；超过 250 条有截断提示且行数=251 |
| `TestReadFileDescriptionAndSchemaDeclareOffsetLimit` | D7 | 描述含 offset/limit/reads/source-labeled/read_tool_result；schema 恰好 4 个属性 |
| `TestScopedReadFileSizeLimitGate` | — | 超限错误引导 read_tool_result；小文件返回来源块 + 编号文本 |
| `TestScopedReadFileNumberedWindowAndLongLine` | D5/D6 | 来源块头、默认全读、offset/limit、末尾换行、截断提示 `next offset`、空文件、offset 越界错误、超长行 |
| `TestScopedReadFileBatchPreservesOrderAndSource` | D10 | 批量 `reads` 并发后按输入顺序输出、每个块带来源头、错误项/空数组/path+reads 互斥显式报错 |
| `TestScopedGlobRecursiveDoubleStar` | D8 | `pkg/**/*.go` 与 `**/*.go` 递归命中 |
| `TestSystemPromptReadToolDiscipline` | D9 | 提示含 grep_search/read_file/glob/offset/limit/include/Get-Content/bash 与三个示例，且无旧开关文案 |

### 4.3 旧测试翻新清单

| 文件 | 处理 |
|---|---|
| `backend/tool/registry/grep_tools_test.go` | 删除 literal/regex/max_results/glob 旧断言，改写为极简 schema/正则/compact/include/250 cap 用例 |
| `backend/tool/registry/read_file_protocol_test.go` | 删除 start_line/end_line/line_numbers 用例，改写 offset/limit/始终编号/截断提示用例 |
| `backend/tool/registry/router_session_root_test.go` | `own.txt` 期望从 `"own"` 改为 `"1\town"`（编号输出） |
| `backend/tool/registry/router_test.go` | 保持不动（bash/路径用例） |
| `kernel/prompt` 新增 `read_tool_discipline_test.go` | 钉住新提示纪律与示例 |
| `backend/tool/registry/README.md` | 同步极简 schema、输出格式、函数与测试索引 |

## 5. 验证与保障

- 结构与 lint：`gofmt -l`（改动文件为空）、`go vet ./backend/tool/registry/...`、`git diff --check`。
- 兼容回归：`go test ./backend/tool/registry/... ./kernel/prompt/... -count=1`、`go build ./...`。
- 性能/截断：grep 仍受 `walkTimeout` 约束，`include` 复用 `matchGlobPattern` 无新依赖；250 上限避免大结果回灌；read_file 受 `ReadFileMaxBytes`（1 MiB）门禁，默认 2000 行窗口。批量读 goroutine 上限固定为 4。
- **A/B 基准（本地、零 API 成本）**：`go test ./backend/tool/registry -run '^$' -bench 'BenchmarkReadFile' -benchmem -benchtime=100x -count=1`，8 文件 × 60 行读取：
  - `BenchmarkReadFileBatchGoroutines`：~1.27 ms/op（460 KB/op）
  - `BenchmarkReadFileBatchSequential`：~1.86 ms/op（434 KB/op）
  - `BenchmarkReadFileShellAggregated`（一条 bash 聚合 8 个 `sed -n`）：~406 ms/op（116 KB/op）
  - 结论：批内 goroutine 比顺序读快约 32%；相对模型原来的 bash 指令聚合快约 320×（主要是省掉 8 次 shell 进程启动）。因此保留 goroutine 批量实现（cap 4），但交互上更重要的收益是“一次工具调用替代一条 bash 组合指令”与来源块格式化，而不是毫秒级 IO。
- **命令匹配决策**：本轮**不**做 bash 命令正则匹配/守卫。契约已承接组合读与来源标注；正则匹配命令文本在 PowerShell/Git Bash 方言、复杂管道与 `sed -i` 编辑上易误伤/漏判。若新契约后轨迹仍显示 bash 查看占比高，再以 DSH `pwsh-guard` 方式作为独立开关评估，不混入读契约。
- 单一实现：`newLineMatcher` 是唯一正则判据；`glob_match.go` 是唯一 `**` 匹配实现；`read_file` 只保留一条编号输出路径。
- 上游接入口：用例经 Router 工具入口/schema 断言证明模型可见契约与实现同源；提示测试钉住模型侧纪律。
- 反孤立门禁：每个新增/删除参数在 schema、描述、README、测试四处同步；旧 `windowLines`/`streamWindowLines` 删除后无引用。

## 6. 测试复跑

| 缺陷 | 命令 | 通过标准 | 归属 |
|---|---|---|---|
| D1/D3 | `go test ./backend/tool/registry -run TestScopedGrepRegexAndCompactOutput -count=1` | 输出正则命中且保留缩进 | M1 |
| D2/D4 | `go test ./backend/tool/registry -run TestScopedGrepIncludeAndCap -count=1` | include 递归过滤 + 250 截断提示 | M1 |
| D5/D6 | `go test ./backend/tool/registry -run TestScopedReadFileNumberedWindowAndLongLine -count=1` | 来源块 + 始终编号 + offset/limit + 续读提示 | M2 |
| D7 | `go test ./backend/tool/registry -run 'TestGrepSchemaDeclaresMinimalFields|TestReadFileDescriptionAndSchemaDeclareOffsetLimit' -count=1` | grep schema 3 属性；read schema 4 属性（含 reads） | M1/M2 |
| D10 | `go test ./backend/tool/registry -run TestScopedReadFileBatchPreservesOrderAndSource -count=1` | 批量并发按序输出 + 来源块 + 错误路径 | M2 |
| D11 | `go test ./backend/engine/assemble -run TestRuntimeProjectScopedToolsUseBoundProject -count=1` | `reads[].path` 越界被路径门拒绝 | M2 |
| D8 | `go test ./backend/tool/registry -run TestScopedGlobRecursiveDoubleStar -count=1` | `pkg/**/*.go` 命中 | M3 |
| D9 | `go test ./kernel/prompt -run TestSystemPromptReadToolDiscipline -count=1` | 提示纪律/示例齐全 | M4 |
