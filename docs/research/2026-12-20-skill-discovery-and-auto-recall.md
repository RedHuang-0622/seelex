# Skill / Plugin 发现机制与 Skill 自动召回方案调研（含离线 A/B）

> 日期：2026-12-20
> 结论状态：**调研与离线实验已完成；生产实现待用户决策**。本文不修改现有 skill 激活行为。
> 关联：[`docs/2026-12-19-system-prompt-handoff-plugin-switch/plan.md`](../2026-12-19-system-prompt-handoff-plugin-switch/plan.md) · [`docs/arch/context-prefix-chain.md`](../arch/context-prefix-chain.md) · [`docs/2026-12-18-mcp-tool-deferred-loading/plan.md`](../2026-12-18-mcp-tool-deferred-loading/plan.md)

## 0. 结论先行

1. **“从没见 Seelex 主动调用 skill”不是模型不愿调用，而是结构性不可调用**：11 个内置插件里有 **8 个**在 `plugin.md` 的 `include` 白名单中没有包含 `skill_activate`，而 `visibility` 只豁免 `switch_plugin` / `switch_mode` 两个导航工具，没有豁免 `skill_activate`。模型能看到 `## Available Skills` 目录，但工具面里没有激活工具，只能退回 `read_file` 直接读 `SKILL.md`。
2. **当前 skill 目录只暴露“当前激活插件”的技能**，默认 `default` 插件只有 5 个技能；10 个领域插件的 51 个技能不在目录里。离线下，默认激活口径对 63 条正例的任一 gold 召回覆盖率只有 **9.5%**；即使假设正确插件已激活，字典序无排序的 R@1 也只有 **20.6%**。
3. **市面主流 coding agent（Claude Code / Codex / Cursor / Gemini CLI / ZCode / OpenCode）采用同一种渐进披露范式**：启动只注入 name + description 目录，模型按描述判断后调用工具加载正文；显式 `$` / `/` / `@` 作为兜底。没有一家在核心中默认做宿主侧 BM25 自动召回；检索/延迟加载经验主要来自 Tool Search（Anthropic / OpenAI / MiniMax Code）。
4. **离线 A/B 结果：D（规则 + 字段加权 BM25 + 阈值/不可激活过滤，recommend-only）综合最优；C 次之；B 纯 BM25 不可直接上线；A 基线最弱。**
   - 正例 R@1 / R@3：A1（默认插件）1.6% / 3.2%；A2（正确插件已激活但无排序）20.6% / 50.0%；B 84.9% / 92.9%；C 88.1% / 98.4%；D **90.5% / 96.8%**。
   - 负例误召回率（FP@1）：B/C 均为 100%（15/15 全部返回结果）；D 为 **20%**（3 条常见词碰撞）。
   - D 仍是 recommend-only：**建议先默认 `off`，验证后切 `recommend`，暂不 `auto`**。
5. **推荐实施顺序**：P0 先修 `skill_activate` 可见性（这是 bug 级可用性缺口，不做任何召回实验都会被污染）→ P1 离线索引与评测（复用 `kernel/textindex` 规划，避免第四份 tokenizer）→ P2 尾部推荐（不改 system prompt，保前缀缓存）→ P3 真实 LLM 配对 A/B。

---

## 1. 现状：Skill 与 Plugin 的发现、注入、激活

### 1.1 扫描与加载

- 生产启动路径只认插件目录：`boot/sessiondapp/engine_plugins.go` 初始化空 `skill.Registry()`，`plugin.Manager.Load()` 对每个插件的 `plugins/<plugin>/<skill>/SKILL.md` 调 `PublishPluginSkills`。
- `skill.Loader` 支持多 root / legacy，但当前生产启动没有配置全局 skills root；运行期 skill 来源 = 插件随包载荷。
- `skill.Registry` 在 `activePlugin != ""` 时**只暴露当前激活插件**的技能（`Get` / `All` / `sortedSkills` 同理）。默认激活 `default` 插件（5 个技能）。
- 元数据只解析 `description`；`runtime` / `entry` / `requires` 目前只由仓库静态门禁 `e2e/skill_capability_gate_test.go` 检查，运行时不读。当前工作树有 11 插件 / 56 个 `SKILL.md`；`academic-writing/vivid-illustration` 缺 `runtime`，`docs/arch/skill-capability-model.md` 仍写 52 个，存在漂移。

### 1.2 注入链路

- `kernel/prompt/coordinator.go` 把 `RenderSkillCatalog` 拼在 system prompt 末尾：`## Available Skills` + `- <name>: <description>` + 激活纪律句。
- 正文不进入 system prompt；模型调用 `skill_activate` 后，`ActivateTaskSkillsLocked` 追加内部 user 事件 `<!-- seelex:active-skill:v1 -->`（`kernel/task/task_context_state.go`），工具返回本身也携带正文。
- 用户 `$<name>` / `/name` 走同一 `activateSkillAndSubmit`（`application/assembly/input.go`），不受插件 include 工具面影响但受 activePlugin 限制。
- `skills_list` / `plugins_list` 仍受插件 include 过滤；没有 `skill_search` 工具。

### 1.3 为什么没有主动调用

| 原因 | 证据 |
|---|---|
| **1. 8/11 插件把 `skill_activate` 从工具面收走** | 仅 `default`、`impeccable`（空 include）与 `office`（显式 include）可见；`academic-writing`、`design-studio`、`mbd-studio`、`product`、`prompt-studio`、`software-engineering`、`teaching`、`video-studio` 的 include 不含 `skill_activate`。`backend/engine/plugin/visibility/visibility.go` 只豁免 `switch_plugin` / `switch_mode`。 |
| 2. 目录只覆盖当前插件，默认只有 5 个通用技能 | `backend/engine/skill/skill.go` 的 activePlugin 掩蔽；`boot/sessiondapp/sessiond_assembly.go` 默认激活 `default`。 |
| 3. 子代理 / teammate 结构性不可激活 | `backend/tool/registry/policy.go` 的委派面第一规则丢弃 `skill_activate`；`backend/engine/assemble/runtime_plugin_face.go` 提示词写 “cannot activate skills”。 |
| 4. 纯 description 匹配 + 描述质量参差 | 多技能描述为英文，中文任务容易不触发；无别名/触发词/中文描述规范；`goal` 不可由模型激活（`backend/engine/skill/activate.go`）。 |
| 5. 系统指令覆盖有限 | 主提示词只点名少数技能；目录尾句是唯一普遍提示。 |

### 1.4 Plugin 发现与发行分发

- 根目录责任链：`-plugins` > `$SEELEX_PLUGINS` > `<exe>/plugins` > `<exe>/../plugins` > CWD `plugins`（`internal/startup/plugins.go`），first-wins；零插件启动失败。
- `plugin.md` front matter 定义 schema_version/name/description/include/exclude/mcp_servers；插件私有的 `<skill>/SKILL.md` 随目录扫描。
- `plugins/` 在 `.gitignore` 中（外包内容，不入源码库）。`Makefile` package、`scripts/build-gui.ps1`、`scripts/seelex-flow.ps1` 都会把仓库 `plugins/` 复制进发行树并删除 `*.local.yaml`；若构建机没有 `plugins/` 会产出零插件包（运行期 `RequirePlugins` 拒绝启动）。本次发布前需要继续做发行包审计。

---

## 2. 市面 coding agent 的 Skill / 工具召回方式

| 产品 | 初始注入 | 触发 | 正文加载 | 可借鉴点 |
|---|---|---|---|---|
| Claude Code | name + description（可选 when_to_use），不预载正文 | 模型调用 `Skill` tool；用户 `/skill`；`disable-model-invocation` / `user-invocable` | 调用后正文进入对话并跨轮保留 | description 截断预算；压缩后按预算重挂载；权限规则 |
| Codex / OpenAI | name、description、file path（渐进披露） | 显式 `$skill` / `/skills` 或基于 description 隐式选择 | 选择后读取完整 SKILL.md | 目录预算（约窗口 2%，否则省略并告警）；description 前置触发词 |
| Cursor | name + description（约 100 token/技能） | 模型按 description 自动选；手动 `/` `@`；可选 `paths` glob | 命中后加载正文 | Rules 四种自动附件模式（Always / Auto Attached by globs / Agent Requested / Manual），确定性条件与模型判断互补 |
| Gemini CLI | 所有启用 Skill 的 name + description | 模型判断后调用 `activate_skill`，UI 确认 | 用户批准后加载正文+目录结构 | 发现层级覆盖与权限确认 |
| ZCode | name + description | 手动 `$` 或 description 自动触发 | 读取 SKILL.md | 官方明确提示技能过多会截短描述、降低自动选择可靠性 |
| OpenCode | 每步轻量目录 ID/name/description | 模型调用 `skill({id})` 或 `@skill` | 注入正文 + base dir + 最多 10 个支持文件 | 权限 allow/ask/deny；可隐藏自动发现 |
| MiniMax Code / Anthropic / OpenAI Tool Search | 工具过多时只保留紧凑目录，工具定义延迟 | `tool_search`（BM25/regex/精确名/按 server 浏览） | 结果以工具结果进入历史，不改 system | 精确名置顶 + 目录兜底 + 核心常驻；延迟加载不破坏 prompt caching |

**对比结论**：

- 主流都是“**轻量常驻目录 + 模型显式加载正文**”，不是宿主自动召回。
- 显式 `$` / `/` / `@` 是共同兜底。
- 确定性过滤（插件可用性、权限、路径 glob）与模型 description 判断是互补两条路径。
- 检索/延迟加载在工具域的已经验证有效，但跨语言纯 BM25 较弱（MiniMax 报告中文查英文 Schema Recall@5 0.111），需要别名/中文触发词或混合方案。

参考链接：

- Claude Code Skills: <https://code.claude.com/docs/en/skills>
- OpenAI Codex Skills: <https://developers.openai.com/codex/skills>
- Cursor Skills: <https://cursor.com/docs/skills>；Rules: <https://cursor.com/docs/rules>
- Gemini CLI Skills: <https://geminicli.com/docs/cli/skills/>
- ZCode Skill: <https://zcode.z.ai/en/docs/skill>
- OpenCode Skills: <https://opencode.ai/docs/skills/>
- Anthropic Tool Search: <https://www.anthropic.com/engineering/advanced-tool-use>
- OpenAI Tool Search: <https://developers.openai.com/api/docs/guides/tools-tool-search>
- MiniMax Code 技术报告：<https://github.com/MiniMax-AI/minimax-code/blob/main/docs/MiniMax_Code_Technical_Report.pdf>

---

## 3. 候选方案

| 方案 | 机制 | 优点 | 缺点/约束 |
|---|---|---|---|
| **A 基线** | 当前激活插件的静态 name+description 目录，模型自选 `skill_activate`；用户 `$` 兜底 | 零检索成本、前缀稳定、已实现 | 8/11 插件不可激活；只看当前插件；无排序；易漏触发 |
| **B 纯 BM25** | ASCII 词 + CJK 2-gram，按 name+description 打分，取 Top-K 推荐 | 实现简单、离线可复现、确定性 | 负例全误召回；跨语言/同义改写弱；不可激活项泄露 |
| **C 字段加权+精确名** | BM25 name 3x / description 1x / keywords 2x；精确名/别名置顶 | 正例召回最高（R@3 98.4%） | 无阈值仍负例 100% 误召回、泄露 `goal` |
| **D 混合 recommend-only** | 规则/路径/别名 + BM25 + 准入阈值（分数与词覆盖）+ 排除不可激活项；尾部推荐不改 system | 综合最优；负例误召回降到 20%；成本最低 | 仍有常见词碰撞；依赖别名/触发词元数据；需要在线验证 |

**注入位置约束**（所有方案共同）：

- 不动 system prompt 的稳定前缀（`docs/arch/context-prefix-chain.md`）；推荐信息放在当前请求尾部消息或 provider 内部尾块，不写入用户可见历史/队列快照。
- 复用唯一激活链路：`skill_activate` → `applySkill` → Trusted Active Skill 事件；不在 prompt 层复制第二套正文注入。

---

## 4. 离线 A/B 实验（冻结语料与样本）

实验产物位于仓库外评测目录（未写入仓库，未读取真实配置/未调用真实模型 API）：

- 语料：11 插件 / 56 skill，name + description（只读自 `plugins/*/*/SKILL.md`）。
- 数据集：80 条 prompt；正例 63（explicit 16、implicit 39、cross_plugin 8），负例 15，不可激活 2（`goal`）；语言 zh 33 / en 31 / mixed 16；覆盖每个插件与每个 skill。
- 指标：Recall@1/@3/@5、MRR、nDCG@3、负例误召回率、推荐 token/字符成本、不可激活 `goal` 进入 Top3 比例。
- 确定性：同输入重复运行与打乱语料顺序运行结果一致（冻结哈希校验）。

### 4.1 主结果（正例 n=63）

| 方案 | SetCov（gold/任一） | R@1 | R@3 | R@5 | MRR | nDCG@3 | 负例 FP@1 | 负例 FP@3 | goal Top3 | 推荐成本 k=1/k=3 tokens |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A1 default 激活 | 0.071 / 0.095 | 0.016 | 0.032 | 0.071 | 0.035 | 0.024 | n/a | n/a | n/a | 目录 293 |
| A2 正确插件激活（无排序） | 0.960 / 1.000 | 0.206 | 0.500 | 0.714 | 0.407 | 0.380 | n/a | n/a | n/a | 目录均值 664.5 |
| B 纯 BM25 | n/a | 0.849 | 0.929 | 0.952 | 0.941 | 0.918 | 1.000 | 1.000 | 1.000 | 120.2 / 407.4 |
| C 字段加权+精确名 | n/a | 0.881 | **0.984** | **0.984** | 0.976 | 0.969 | 1.000 | 1.000 | 1.000 | 118.5 / 398.6 |
| **D 混合+阈值/抑制** | n/a | **0.905** | 0.968 | 0.968 | **0.992** | **0.970** | **0.200** | **0.200** | **0.000** | **101.6 / 163.1** |

### 4.2 分语言与分插件切片（R@1 / R@3 / R@5）

| 方案 | zh (n=26) | en (n=22) | mixed (n=15) |
|---|---|---|---|
| A1 | 0.038/0.038/0.096 | 0/0/0 | 0/0.067/0.133 |
| A2 | 0.289/0.558/0.769 | 0.091/0.432/0.545 | 0.233/0.500/0.867 |
| B | 0.846/0.885/0.942 | 0.909/0.932/0.932 | 0.767/1/1 |
| C | 0.885/0.981/0.981 | 0.886/0.977/0.977 | 0.867/1/1 |
| D | 0.885/0.962/0.962 | 0.932/0.955/0.955 | 0.900/1/1 |

D 在 `software-engineering`（n=13）达到 R@1 1.0；`academic-writing`（n=8）R@1 0.813（有英文改写仍漏）；`goal` 被完全排除出 Top3。负例 3 条误召回全部来自常见词碰撞（`create/new/and/to/it`、`run/go/test`、`thanks/all/for/now`），需要停用词/信息量覆盖度 v2 再压。

### 4.3 成本口径

- B/C 推荐 k=3 约 400 tokens/回合；D 约 163 tokens/回合（截断到 120 字符后约 76 tokens）。
- A2 静态目录均值 664.5 tokens（各插件 81–1779）；换来的仅是无排序目录。
- 推荐段只在尾部追加，不重写 system，因此不会让前缀缓存整段失效；但仍需实测 cache hit 变化。

### 4.4 诚实限制

离线只证明了**词法检索排序质量与上下文成本**，不等于真实 LLM 的 skill 激活率、激活精确率或任务通过率；D 的负例误召回仍在 20%。必须先修可见性，再做真实 LLM 小规模配对 A/B 才能决定默认开关。

---

## 5. 需要用户拍板的决策点

1. **召回范围（已决策 2026-12-20：选 A）**
   - **已拍板：只暴露当前激活插件下的 Skill**，保持 `skill.Registry` 的 `activePlugin` 掩蔽语义；不做跨插件目录/推荐，也不提示/自动切插件。显式 `$` / `/` 仍只解析当前插件技能。
   - A：只在当前激活插件内召回（最保守，但默认插件只有 5 个技能，领域发现价值有限）；
   - B：跨全部已装插件召回，只建议并提示切插件（**暂不采用**）；
   - C：跨插件且允许直接激活（**暂不采用**；需要回答激活后工具/MCP 不属于当前插件集合怎么办；自动切插件会改 system prompt、破坏前缀缓存，与 2026-12-19 裁决冲突）。
   - 因此后续实现只修**当前插件内**的可见性、元数据与目录提示；跨插件召回留待以后单独设计。
2. **`skill_activate` 可见性修复方式**
   - 数据层：给各 `plugin.md` 的 `include` 补 `skill_activate`（`plugins/` 不入库，发行链与本地自定义插件也要覆盖）；
   - 代码层：在 `visibility` 把 `skill_activate` 列入能力面豁免（保持被委派面在 `policy.go` 先隐藏，不能放宽子代理权限）。
   - 建议：先修并补“主代理 11 插件 × 委派面”矩阵测试，否则召回实验环境不干净。
3. **teammate / 子代理是否允许激活自己装配的技能**
   - 现状结构性禁止（`policy.go` + 提示词 “cannot activate skills”），导致装配的技能目录没有执行入口。
   - 建议：先不改委派面权限；若确认要修，单独做安全评审与红测，不与召回混一起。
4. **默认触发行为**：`off` / `recommend` / `auto`。建议先 `off`（或 `recommend` 且默认关闭），验证后上线 recommend，暂不 auto。
5. **是否引入额外 LLM 预筛选/重排**：每轮增加一次小模型调用有成本与延迟；需给预算、隐私、超时降级口径。
6. **元数据治理**：是否要求 SKILL.md 补 `when_to_use` / `keywords` / `aliases`（中文触发词）；是否修正 `vivid-illustration` 缺 runtime 与文档计数漂移。
7. **注入位置与持久化**：尾部临时消息（不落盘、前缀友好）还是 internal 事件落 transcript；是否需要 GUI 展示推荐 chips。
8. **评测数据与遥测**：离线任务集是否进 `testdata`（`plugins/` 不入库的边界）；是否允许本地 shadow 日志记录推荐结果。

---

## 6. 建议实施拆分（待决策后执行）

| 阶段 | 内容 | 验收 |
|---|---|---|
| P0 可用性修复 | 修 `skill_activate` 可见性；补矩阵测试；修文档漂移 | 红测先证明 8 插件隐藏；`go test ./backend/engine/plugin/... ./backend/tool/registry/... ./boot/sessiondapp/...` |
| P1 离线索引 | 复用/实现 `kernel/textindex`（与 MCP 延迟加载计划协调，避免第四份 tokenizer）；skill 检索端口；扩冻结评测集 | 离线 Recall/MRR/nDCG/误召回/Token 报表可复现 |
| P2 尾部推荐接入 | 默认 `off`；尾部推荐渲染 + 请求冻结；fake/scripted LLM 验证前缀稳定、DisplayInput、队列快照 | 前缀 cache probe UnexpectedMiss=0；用户历史不污染 |
| P3 真实 LLM A/B | 固定模型版本/参数，prompt 级配对，重复 3 次；记录激活率、激活精确率、任务 rubric 通过率、token/延迟 | 预注册主指标与护栏；报告 CI；再决定默认开启 |
| P4 元数据与能力过滤 | 补别名/中文触发词；可选读取 `runtime` / `requires` 做可用性提示 | 门禁 `TestSkillCapabilityGate`；离线指标提升 |
