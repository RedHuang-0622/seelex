# Skill 能力面治理（Capability Model）

状态：已实现（52 个 Skill 全部声明 runtime；门禁 `e2e/skill_capability_gate_test.go` 通过）。
本文是 AGENTS.md §9「契约优先」与 §12「详细设计文档标准」的产物；实现与本文不一致时先改本文再改代码。

## 0 工程纪律

1. **契约先行**：先给 `SKILL.md` front matter 增加能力声明（`runtime` / `entry` / `requires`），
   再补脚本与正文；不许先写脚本再补声明。
2. **先红后绿**：先落 `e2e/skill_capability_gate_test.go`，在**未修复的当前工作树**上运行并
   记录失败清单；每条缺陷必须有对应的失败子用例，修复后同一用例转绿。
3. **单一实现**：能力判据只允许有一份实现——Go 门禁。禁止再提交任何第二份 Python/bash
   审计脚本；临时排查脚本不入库。
4. **删除顺序**：先让门禁红（暴露悬空引用），再补能力或收敛正文，最后才允许删除
   `SKILL.md` 里指向不存在资源的段落；删完必须重跑门禁到绿。
5. **编译门槛**：`go vet ./...`、`go test ./e2e -run TestSkillCapabilityGate -count=1`
   必须通过；`gofmt -l .` 为空。
6. **备份与 commit 边界**：本变更只改 `plugins/**`、`e2e/**`、`docs/**`，不触碰 `.seelex/`、
   `config/`、`dist/`；不自动 commit。
7. **迁移与告警**：`runtime` 是新增可选字段，旧 Skill 未声明时门禁红并给出逐文件清单，
   **不做静默默认值**（静默默认会让"空有提示词"重新长出 53 份）。

## 1 灵感 + 模型

### 1.1 外部灵感

- **Claude Code / Agent Skills**：`SKILL.md` 是入口，`scripts/` 放确定性代码、`references/`
  放按需加载的文档；技能正文只描述"何时调用哪个脚本"，不假装自己能执行。
- **MCP**：能力必须由宿主真正提供的服务器/工具兑现，提示词不能凭声明获得能力。
- **Anthropic skill-creator**：`package_skill.py` 这类打包/校验脚本是技能的一部分，
  不是可选的装饰。
- **Seelex 自身**：`plugin.md` 的 `include` 是工具面事实源；`skill` 只提供指令。

三者共同结论：**技能 = 指令 + 能力绑定 + 诚实声明**。没有能力绑定的技能只能是
"判断力/写作纪律"类 `prompt` 技能，且正文不得出现可执行命令。

### 1.2 目标领域模型（愿景）

一个 Skill 目录由三部分组成：

```text
<plugin>/<skill>/
├── SKILL.md          # front matter 声明能力类别；正文写"何时做什么"
├── scripts/          # 可选：确定性 CLI（cli 类必须有 entry）
├── references/       # 可选：按需加载的长文（被正文引用就必须存在）
└── ...               # 可选：模板/示例数据
```

`SKILL.md` front matter 新增三项（未知字段当前被 `internal/frontmatter` 忽略，
因此对旧文件向后兼容）：

```yaml
runtime: native | cli | external | prompt
entry: scripts/xxx.py        # runtime=cli 时必填，必须存在于本技能目录
requires: [ffmpeg, python3]  # runtime=cli|external 时必填，供宿主/人判读
```

四类的判据：

| runtime | 含义 | 正文允许 | 机械判据 |
|---|---|---|---|
| `native` | 只靠 Seelex 已注册工具（`read_file`/`grep_search`/`glob`/`web_search`/`bash`/`mcp_*`） | 工具调用步骤 | 不许引用本技能目录内不存在的可执行文件 |
| `cli` | 自带可执行入口，确定性逻辑落在脚本里 | `entry` 与已存在资源 | `entry` 存在且正文引用它 |
| `external` | 依赖宿主外部 CLI（`ffmpeg`/`soffice`/`npx`/`x2t`/MCP server） | 外部命令 | `requires` 非空；插件 include 必须给 `bash`（MCP 例外） |
| `prompt` | 纯判断/写作/教学纪律，不产生外部动作 | 只有方法与模板 | 正文不得出现「运行某脚本/命令」且指向不存在资源 |

插件侧约束（`plugins/<name>/plugin.md`）：

- 只要插件里有 `runtime: cli|external` 的 Skill，`include` 必须含 `bash`
  （MCP-only 的 external 除外，例如 `mbd-studio/modelica`）。
- `cli` 技能若声明会产出文件（PDF/PNG/JSON/文档），插件 `include` 必须含 `write*`
  或 `edit*`。
- 权限面（`tools_policy`）与插件 include 相交后才得到最终工具面；因此
  **只读角色不得承载需要执行脚本的能力**（角色侧治理见
  `docs/arch/agent-role-capability-model.md`）。

### 1.3 可验收效果

1. 52 个 Skill 全部带 `runtime` 声明；无声明即门禁红。
2. 任何 `cli` 技能的 `entry` 必须存在、可被正文引用；任何被正文引用的
   `scripts/*`、`references/*.md`、`*.ps1|sh|mjs` 必须存在（排除
   `$VAR/<placeholder>/*` 形式的运行时产物）。
3. 插件 include 与技能能力匹配：`cli|external` ⇒ 有 `bash`；会写产物 ⇒ 有写工具。
4. 判定"空有提示词"只剩两类合法形态：`prompt` 技能与 `native` 技能的判断段落；
   两者都不再出现"运行一个不存在的脚本"。

### 1.4 伪代码（门禁判定）

```go
for _, skill := range walk(pluginsRoot) {
    fm := parseFrontMatter(skill.SKILLMD)
    switch fm.Runtime {
    case "cli":
        mustExist(skill.dir, fm.Entry, "cli 技能必须给出存在的 entry")
        mustContain(body, fm.Entry, "正文必须告诉模型何时调用 entry")
        requirePluginCapability(skill.plugin, "bash")
    case "external":
        mustNonEmpty(fm.Requires)
        if !isMCPServer(fm.Requires) { requirePluginCapability(skill.plugin, "bash") }
    case "prompt":
        for _, ref := range executableRefs(body) {
            fail("prompt 技能不得引用可执行资源: " + ref)
        }
    case "native":
        for _, ref := range executableRefs(body) {
            mustExistResolved(skill.dir, skill.pluginDir, repoRoot, ref)
        }
    case "":
        fail("缺少 runtime 声明")
    }
    for _, ref := range referencedScriptsAndReferenceDocs(body) {
        if isRuntimePlaceholder(ref) { continue }
        mustExistResolved(skill.dir, skill.pluginDir, repoRoot, ref)
    }
}
```

### 1.5 采用的设计模式

| 模式 | 解决什么 |
|---|---|
| Manifest / 声明式契约 | 能力类别写进 front matter，门禁可机械读取，不靠评审记忆 |
| Compile-time gate（测试即门禁） | 把"提示词承诺"变成 CI 失败，而不是文档建议 |
| Progressive disclosure | `references/` 仍按需加载，但引用必须可解析 |
| Ports & Adapters | `native` = 宿主端口；`cli` = 技能内适配器；`external` = 宿主外部适配器 |

### 1.6 需要改动的文件（分层）

- 契约/门禁：`e2e/skill_capability_gate_test.go`（新增）。
- 技能声明与正文：`plugins/*/*/SKILL.md`（52 份，逐份声明；缺失资源逐份补齐或收敛）。
- 技能脚本：`plugins/academic-writing/literature-review/scripts/literature_review.py`、
  `plugins/prompt-studio/*/scripts/*.py`、`plugins/software-engineering/*/scripts/*.py`、
  `plugins/video-studio/video-use/scripts/*.py`、`plugins/teaching/*/scripts/*.py` 等。
- 插件工具面：`plugins/*/plugin.md` 的 `include`。
- 模块文档：`plugins/README.md`、`backend/engine/skill/README.md`（front matter 新字段）、
  各插件 README 的 Review 指南。
- 临时排查脚本不入库。

## 2 调研依据与架构

### 2.1 外部条款摘要

- Agent Skills 规范把 `SKILL.md` 定义为唯一入口，脚本与参考文档作为同目录资源；
  模型通过工具（bash/read）消费它们，而不是"凭空会执行"。
- `allowed-tools` 一类的工具白名单说明：技能能力受宿主工具面约束；声明不能越权。
- Anthropic skill-creator 把 eval 与打包做成脚本，证明"技能自带 CLI"是主流做法。

### 2.2 包级架构

```mermaid
flowchart LR
    subgraph PLUGINS["plugins/<plugin>/<skill>"]
        SM["SKILL.md<br/>runtime/entry/requires"]
        SC["scripts/*.py"]
        RF["references/*.md"]
    end
    PLUGINMD["plugin.md<br/>include 工具面"]
    LOADER["backend/engine/skill<br/>只解析 name/description"]
    GATE["e2e/skill_capability_gate_test.go<br/>唯一判据实现"]
    CI["go test ./e2e"]
    SM --> LOADER
    SM --> GATE
    SC --> GATE
    RF --> GATE
    PLUGINMD --> GATE
    GATE --> CI
```

依赖方向：门禁（测试包）读取磁盘事实与 `plugin.md`；不反向依赖 `skill` 运行时，
也不修改 loader。

### 2.3 数据流 / 判定发生点

```mermaid
sequenceDiagram
    participant Dev as 维护者
    participant SM as SKILL.md
    participant PM as plugin.md
    participant Gate as e2e gate
    participant Loader as skill.Loader
    Dev->>SM: 写 runtime/entry/requires + 正文
    Dev->>PM: 配 include（bash/write）
    Gate->>SM: 解析 front matter + 引用
    Gate->>PM: 读 include
    Gate-->>Dev: 缺失 entry/悬空引用/工具面不足 => 红
    Loader->>SM: 只读 name/description（忽略新字段）
    Note over Gate,Loader: 判定只发生在门禁；运行时不校验，避免热路径
```

## 3 现状与缺陷

现状：52 个 Skill 目录中，能力声明为零；多份正文直接给出可执行命令，但同目录没有对应脚本。
插件工具面与技能能力也没有交叉校验。

| # | 现象（file:line） | 根因 | 会证明它的红测 |
|---|---|---|---|
| D1 | `plugins/academic-writing/literature-review/SKILL.md:29` 让模型跑 `scripts/literature_review.py`，目录内无 `scripts/` | 技能被复制为纯正文，驱动脚本未随包 | `TestSkillCapabilityGate/literature-review_cli_entry_missing` |
| D2 | `plugins/academic-writing/plugin.md:5` include 无 `bash` | 插件按"读+写+web"设计，未考虑技能要执行脚本 | `.../literature-review_plugin_lacks_bash` |
| D3 | `plugins/prompt-studio/plugin.md:5` include 只有 4 个只读工具 | 同上；skill-creator/prompt-engineer 需要执行与落盘 | `.../prompt-studio_plugin_lacks_bash` |
| D4 | `plugins/video-studio/video-use/SKILL.md:70,78` 声称 `helpers/transcribe.py`、`render.py` 等，目录内无 `helpers/` | 上游 helper 仓库未随包 | `.../video-use_helpers_missing` |
| D5 | `plugins/prompt-studio/skill-creator/SKILL.md:17,238,436` 引用 `eval-viewer/generate_review.py`、`package_skill.py`，均不存在 | 上游脚本未随包 | `.../skill-creator_scripts_missing` |
| D6 | `plugins/software-engineering/code-reviewer/SKILL.md:50-55` 列 6 份 `references/*.md`，均不存在 | 参考文档未随包 | `.../code-reviewer_references_missing` |
| D7 | `plugins/software-engineering/test-master/SKILL.md:61-70` 列 10 份 references，均不存在 | 参考文档未随包 | `.../test-master_references_missing` |
| D8 | `plugins/prompt-studio/prompt-engineer/SKILL.md:47-52` 列 6 份 references，均不存在 | 参考文档未随包 | `.../prompt-engineer_references_missing` |
| D9 | `plugins/product/feature-forge/SKILL.md:49-53` 列 5 份 references，均不存在 | 参考文档未随包 | `.../feature-forge_references_missing` |
| D10 | `plugins/video-studio/clip-skills/SKILL.md` 引用 15 份 `references/*.md`，均不存在 | 参考文档未随包 | `.../clip-skills_references_missing` |
| D11 | `plugins/teaching/scipilot-figure-skill/SKILL.md` 引用 13 个脚本/文档，均不存在 | 上游技能只搬了入口 | `.../scipilot_artifacts_missing` |
| D12 | `plugins/teaching/diagram/SKILL.md` 引用 `bridge.py`/`capture.py`/`lib/elk.bundled.js`，均不存在 | 上游运行时未随包 | `.../diagram_runtime_missing` |
| D13 | `plugins/product/zach-product-research/SKILL.md` 引用 `scripts/render_deliverables.py` 等，脚本目录缺失 | 上游数据管道未随包 | `.../zach_scripts_missing` |
| D14 | 52 份 `SKILL.md` 无 `runtime` 声明 | 没有能力模型，无法机械区分"纪律"与"假执行" | `TestSkillCapabilityGate/missing_runtime_declaration` |
| D15 | `plugins/office/{onlyoffice,office365,wps,libreoffice}/SKILL.md` 依赖 `soffice`/`x2t`/COM，但无 `requires` 声明 | 外部依赖靠人记 | `.../office_external_requires_missing` |

缺陷与用例一一对应：门禁的每个子用例名在实现时以 `t.Run` 精确落地；D14 是总闸，
其余是逐技能用例。

## 4 里程碑与测试

每个里程碑都有验收门，不通过不进下一步。

### 里程碑 A：声明模型 + 门禁（红）

- 新增 `e2e/skill_capability_gate_test.go`，实现 §1.4 判据。
- 验收门：在当前树运行 `go test ./e2e -run TestSkillCapabilityGate -count=1 -v`，
  输出必须包含 D1–D15 的失败子用例（这是首次红证据）。
- 测试设置：表驱动；每行 = `{plugin, skill, runtime, entry, requires, wantErr}`；
  资源解析顺序固定为 skill 目录 → 插件目录 → 仓库根；占位符（`$VAR`、`<...>`、
  `{...}`、`*`、`~`、`|`）不参与存在性判定。

### 里程碑 B：执行类技能补能力（第一批）

- `academic-writing/literature-review`：实现 `scripts/literature_review.py`
  （stdlib、命令 `init/search/screen/fetch/status/list-sessions`、OpenAlex 检索、
  本地 JSON 会话状态），SKILL.md 声明 `runtime: cli`。
- `prompt-studio/skill-creator`：实现 `scripts/skill_lint.py`（front matter/名称/
  悬空引用/体积）与 `scripts/package_skill.py`（打包 `.skill` zip）；
  删掉 `eval-viewer`/`run_loop.py` 等不存在脚本的承诺，eval 改为 Seelex 子代理流程。
- `prompt-studio/prompt-engineer`：实现 `scripts/prompt_lint.py`
  （token 估算、空泛词、冲突指令对、JSON 示例合法性）。
- `plugins/academic-writing/plugin.md`、`plugins/prompt-studio/plugin.md`
  的 `include` 增加 `bash`（prompt-studio 另加 `"write*"`）。
- 验收门：D1/D2/D3/D5/D8 子用例转绿；新脚本 `--help` 可运行，退出码 0。

### 里程碑 C：执行类技能补能力（第二批）

- `video-studio/video-use`：实现 `scripts/video_cli.py`
  （`probe/pack-transcripts/timeline/cut/concat/grade/subtitle`，ffmpeg/ffprobe；
  转写保留 ElevenLabs HTTP，缺 key 显式失败），正文 helper 列表改为真实入口。
- `software-engineering/test-master`：实现 `scripts/test_matrix.py`
  （探测 Go/Node/Python，运行对应测试命令，输出 JSON 矩阵；缺工具显式跳过并注明）。
- `software-engineering/code-reviewer`：实现 `scripts/review_facts.py`
  （变更文件、diff 统计、测试缺口、依赖方向扫描、疑似秘密扫描）。
- `teaching/scipilot-figure-skill`：实现 `scripts/figure_cli.py`
  （`profile/export/check`；matplotlib/PIL 缺失时显式失败）。
- `teaching/diagram`：实现 `scripts/render_diagram.mjs`（mermaid-cli 渲染；
  缺 npx 显式失败），或降级为 `external` + `requires: [npx]`。
- `product/zach-product-research`：实现 `scripts/analyze.py`
  （Top100 解析、交叉矩阵、交付物渲染的最小闭环）。
- 验收门：D4/D6/D7/D11/D12/D13 子用例转绿；每个脚本至少一个 `--help` 冒烟
  （Go 门禁用 `os/exec` 跑 `python3 <entry> --help`，缺解释器时 `t.Skip` 并注明）。

### 里程碑 D：判断类技能诚实化

- `runtime: prompt`：humanizer-zh、canvas-design、theme-factory、feature-forge、
  planning-and-task-breakdown、prose-discipline、spec-driven-development、
  ux-researcher、ai-novice、ai-socratic-tutor、scientific-figure-making、clip-skills
  （若选择收敛而非补 CLI）。
- 对 D6/D7/D8/D9/D10 的 references：优先**收敛为一份真实存在的 playbook** 并在
  正文中改名引用；不伪造 20 份空文档。
- `external`：office 四份套件 Recipe、impeccable（`npx`）、mbd-studio/modelica（MCP）。
- 验收门：全部门禁绿；`prompt` 技能正文零可执行引用。

### 里程碑 E：文档与回归

- `plugins/README.md` 增「能力面治理」一节（四类 runtime 与门禁命令）。
- `backend/engine/skill/README.md` 记录 front matter 新字段（运行时忽略，门禁消费）。
- 各插件 README 的 Review 指南补一条：新增/修改 Skill 必须声明 runtime 并跑门禁。
- 验收门：`go test ./e2e -run 'TestSkillCapabilityGate|TestRepositorySkillAndPluginLayouts' -count=1`。

### 旧测试翻新清单

| 文件 | 处理 |
|---|---|
| `e2e/layout_test.go` | 保留；不把能力判据混进去（单一实现，单独文件） |
| `backend/engine/skill/loader_test.go` | 保留；补一条"未知 front matter 字段不报错"用例 |
| `test/plugin_doc_sigil_test.go` | 保留；不与 runtime 判定重叠 |
| `backend/engine/plugin/plugin_provenance_test.go` | 保留；引用资源存在性由新门禁负责 |

## 5 验证与保障

- lint/结构门禁：`gofmt -l .`、`go vet ./...`、`go test ./e2e -run TestSkillCapabilityGate -count=1`。
- 性能：门禁只做文件 IO 与正则扫描，52 个技能目标 < 2s（本地实测记录在 PR/提交说明）。
- 锁竞争/数据竞争：本变更无并发路径，不需要 `-race`；若脚本使用并发（video 批次），
  脚本自身不引入共享状态。
- 上游接入口：门禁在 CI 的 e2e 包里执行；`plugins/README.md` 指向同一命令；
  技能脚本由 SKILL.md 正文引用（不是孤儿文件）。
- 反孤立门禁：
  - 新词表项 `runtime` 的消费者 = 门禁；`entry` 的消费者 = 正文 + 门禁；
  - 被删除的悬空引用必须零残留：门禁的 `referencedScriptsAndReferenceDocs` 扫描即归零验证；
  - 新脚本必须在对应 SKILL.md 被点名，否则门禁报"孤儿入口"。

## 6 红测复跑

| 缺陷 | 红测 | 期望 |
|---|---|---|
| D1 | `TestSkillCapabilityGate/literature-review_cli_entry_missing` | 补脚本后绿 |
| D2 | `.../literature-review_plugin_lacks_bash` | 改 include 后绿 |
| D3 | `.../prompt-studio_plugin_lacks_bash` | 改 include 后绿 |
| D4 | `.../video-use_helpers_missing` | 补 CLI/改正文后绿 |
| D5 | `.../skill-creator_scripts_missing` | 补脚本/收敛正文后绿 |
| D6–D10 | `.../{skill}_references_missing` | 收敛为真实 playbook 后绿 |
| D11–D13 | `.../{skill}_artifacts_missing` | 补脚本或降级声明后绿 |
| D14 | `missing_runtime_declaration` | 52 份全部声明后绿 |
| D15 | `office_external_requires_missing` | 补 `requires` 后绿 |

复跑命令：

```text
go test ./e2e -run TestSkillCapabilityGate -count=1 -v
```

判定标准：行为变正确（缺失资源存在 / 声明与插件工具面一致），不是"断言被放宽"。
任何子用例被删除或跳过，必须在本文第 3 章同步删除对应缺陷并说明理由。
