# Prompt Assets

## 生态位

`kernel/prompt/assets/assets/` is the source of truth for Seelex-owned
system, effort, optional Plan prompts, and the subagent charter. Assets are
**embedded at build time** (`//go:embed`) so a release binary has no mutable
prompt-file dependency: 单二进制可部署、提示词与代码同版本。

**外部覆盖层（已实现）**：启动期按责任链确定提示词资产目录——默认
`config/prompt/`（仓库不存该运行时文件；发布产物里 system/instructions.md 落在
`<exe>/config/prompt/system/instructions.md`），
候选链全缺时用内嵌默认词初始化（`internal/bootseed`），随后 `promptassets.SetDir`
把它设为覆盖目录。解析口径三条：**命中即读**（目录里同名文件优先于内嵌）、
**逐文件回退**（只覆盖一份也能用）、**空文件 = 未配置**（回退内嵌，不把该段抹空）。
`Validate()` 读的是解析后的那份，用户改坏的提示词在装配期就报错。

目录布局与内嵌资源一一对应（`config/prompt/<相对路径>`）：

```text
config/prompt/
├── system/identity.md
├── system/instructions.md
├── effort/{lite,medium,high,max}.md
└── subagent/charter.md
```

`subagent/charter.md` 是**模板**（含 `{{...}}` 运行期事实），
外部化后仍需保留模板变量，否则 `Validate()` 会当场失败。

## 架构图

```mermaid
flowchart TB
    subgraph ASSETS["assets/（默认数据）"]
        SYS["system/：identity 与跨领域工程/证据规则"]
        EFF["effort/：各档行为规则"]
        SUB["subagent/：子代理 charter"]
    end

    EMBED["//go:embed"] --> BIN["二进制（单文件可部署）"]
    ASSETS --> EMBED
    ASSETS -.->|默认词| BOOT["internal/bootseed<br/>候选链全缺时落盘"]
    BOOT --> DIR["config/prompt/<br/>（外部覆盖目录）"]
    DIR --> LOAD["promptassets.SetDir + 读取<br/>命中即读 / 逐文件回退 / 空文件=未配置"]
    EMBED -.->|兜底| LOAD
    LOAD --> VAL["启动 Validate() 校验（读解析后的那份）"]
    VAL --> PROMPT["application/prompt：层组合与 effort→policy 映射"]
    PROMPT --> ENGINE["Engine system prompt"]
    NOTE["属性：提示词与代码同版本<br/>单文件可部署"] -.-> BIN
```

## Structure

| Path | Purpose |
|---|---|
| `assets/system/` | Identity and cross-cutting engineering/evidence rules. |
| `assets/effort/` | One user-selected effort policy per level. |
| `assets/subagent/` | Subagent charter (Claude Code 风格结构化提示词：Role/Context/Task/Investigation/Constraints/Verification；含工作强度预判 → 可再开子代理)。 |

## Authoring rules

Read [`AGENTS.md`](AGENTS.md) before changing an asset. It is the mandatory
authoring contract for agents: principle, positive scope, negative scope,
paired do/don't examples, fallback, self-check, privacy boundaries, and test
updates. Template variables are limited to the `SubagentData` / effort fields; do not add
user content, credentials, or hidden runtime state to assets.

System instructions distinguish **tasklist** from **subagent fork**: tasklist
mode runs a bounded serial checklist with the primary Agent's own
project-scoped tools and defers one `task_complete`; child sessions start
with their own Session/worktree, inherit project scope and
parent evidence, and returns job handles for `job_output` retrieval. The Plan
tool family is retired and assets must not teach `plan_load` / `plan_run`.

System instructions also require agents to check `## Available Skills` before
starting, call `skill_activate(name)` when a task matches a listed skill's
description/`when_to_use`, follow the activated instructions, and use
`address`/`root` only to locate that skill's resources with normal tools. Never
claim an unactivated skill is in effect; delegated roles cannot switch plugins
but can activate skills listed for their role's plugin assembly. The line
count gate in `promptassets_test.go` stays `<= 100` lines.

## Terminal protocol

System instructions require a tool-using request to converge through
`task_complete` or `task_failed`. The former records delivery and evidence;
the latter records bounded failure facts. Prompt prose does not replace the
Application-side payload validation or token/checkpoint context controller.

## Task context policy

System instructions distinguish trusted installed Skill policy from user data.
Active task Skills and subagent policy are injected as system layers and
reconstructed from the persisted projection; historical Plan data and
checkpoints remain lower-priority read-only context. Instructions also require
Agents to treat `result_ref` warnings as omitted evidence, use
`read_tool_result` (or the read-only `read_plan` for historical Plan data) for
targeted retrieval, and never infer facts from truncated or omitted content.

## Tool entry boundaries

System instructions state the time boundary between the serial and the background
command entries: a command expected to run longer than five minutes is dispatched
with `bash_bg` (its `description` becomes the work-table row title), the serial
entries refuse a `timeout` above that budget and name `bash_bg` instead, and a
runtime without the background surface falls back to an explicit serial `timeout`.
The number in the asset is the one the code enforces
(`backend/tool/registry.serialBashBudget`): a test there renders this asset and fails
when prose and code drift apart.

## Visual answers

System instructions describe the one rendered-HTML surface the GUI provides:
a `seelex-html` fenced block (optional `title=`/`height=`) that the conversation
draws inside a sandboxed frame with no network and no application access. The
asset states the positive cases (chart/diagram/comparison), the negative cases
(markdown table already answers it; remote assets or fetched data), and that a
bare ```html fence stays a source block. Runtime facts — sandbox attributes,
CSP, height clamp — live in `gui/frontend/dist/html-embed.js`; the asset must
not claim more than that implementation enforces.

## Verification

`PlanActHarnessCases` 是确定性的提示词回归 harness。它覆盖“验证完成后交付”“导出 Markdown 后再答复”和“拒绝未计划的第二轮验证”等正反场景；它检查渲染后的 system + effort 指令仍包含这些收束契约，不以真实模型输出冒充确定性测试。

```text
go test ./kernel/prompt/assets ./application/prompt ./application/assembly -count=1
go build ./...
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### override_test.go

- `func TestSetDirOverridesAndFallsBack(t *testing.T)` — TestSetDirOverridesAndFallsBack 锁定外部覆盖层的三条口径：
- `func TestDefaultFilesCoverEveryRenderedAsset(t *testing.T)` — TestDefaultFilesCoverEveryRenderedAsset 钉住"落盘清单 = 渲染清单"：

### planact_harness.go

- `func PlanActHarnessCases() []PlanActHarnessCase` — PlanActHarnessCases documents positive and negative completion scenarios
- `func ValidatePlanActHarness() error` — ValidatePlanActHarness returns an actionable failure when prompt edits drop
- `func containsPromptClause(prompt, clause string) bool`

### promptassets.go

- `func SetDir(path string)` — SetDir 设置外部覆盖目录（config/prompt）。空串 = 全部走内嵌。
- `func Dir() string` — Dir 返回当前外部覆盖目录（"" = 全内嵌）。
- `func DefaultFS() fs.FS` — DefaultFS 返回内嵌默认提示词的只读资源集，**根就是提示词目录本身**
- `func DefaultFiles() []string` — DefaultFiles 返回内嵌默认提示词的相对路径清单（用 / 分隔，已排序）。
- `func DirOf(entryPath string) string` — DirOf 从"入口文件的绝对路径"反推提示词资产根目录（= SetDir 的入参）。
- `func SystemIdentity() string`
- `func SystemInstructions() string`
- `func Effort() string` — Effort 返回**统一的那一份** effort 工作纪律。
- `func SubagentCharter(data SubagentData) string` — SubagentCharter 渲染子代理章程（Claude Code 风格结构化提示词：
- `func Validate() error` — Validate loads every production prompt and executes each template once.
- `func read(name string) string`
- `func render(name string, data any) string`
- `func readAsset(name string) (string, error)`
- `func readOverride(name string) (string, bool)` — readOverride 按外部覆盖目录解析资产：name 形如 assets/system/identity.md，
- `func renderAsset(name string, data any) (string, error)`

### promptassets_test.go

- `func TestSystemAssetsContainEvidenceAndAuthorityRules(t *testing.T)`
- `func TestPromptCompletionHarness(t *testing.T)`
