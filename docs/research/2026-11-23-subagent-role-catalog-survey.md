# 子代理角色目录与开源 Skill 调研（2026-11-23）

- 状态：**检索摘要（listing-only）**。本文没有实读任何上游 `SKILL.md` 正文，也没有核到每一条的上游 `LICENSE` 文件；因此**任何一条都不构成“已可用”**。
- 用途：为 `docs/2026-11-23-teamwork-subagent-unification/plan.md` 的 Agent Profile 目录与领域插件提供外部依据。
- 纪律：转正口径沿用 [`plugins/curated.yaml`](../../plugins/curated.yaml) 的四问（可装载性 / 不带权限面 / 许可证 / 上下文成本）；每条入库前必须在 `PROVENANCE.md` 留下 upstream、commit、license、sha256、read_at。

---

## 1. 结论（先看这五条）

1. **Agent Skill 已经收敛成 `SKILL.md` 标准**（agentskills.io），同一份技能可被 Claude Code、Codex、Gemini CLI、Copilot、OpenCode、Cursor 等宿主消费。对 Seelex 的直接含义：技能正文可以整份 vendored，不需要为 Seelex 重写一套。
2. **主流角色集合按“专业分工 + 类别”组织**，不是按模型或按工具组织。VoltAgent 的 `awesome-claude-code-subagents` 以 10 个类别收录 150+ 子代理；`ersinkoc/claude-code-subagents` 以 67 个、类别更窄的集合做轻量替代。Seelex 的 Agent Profile 应沿用“领域 → 角色 → 固定插件/技能搭配”的组织方式。
3. **用户点名的领域都能找到开源资产**：教学、软工（后端/前端/测试）、论文与文献、去 AI 味、前端设计/海报/Figma、视频制作与剪辑。缺的不是资产，而是**许可证核对与可装载性实读**。
4. **许可证差异很大**：Apache-2.0、MIT、CC BY-SA 4.0、CC BY-NC 4.0、source-available 混在一起。**NC（非商业）资产不能进入可分发的发行包**；source-available（如 Anthropic 的 document skills）只能按上游条款使用，不能当作 MIT 再分发。
5. **Seelex 已有正确的落位先例**：`plugins/impeccable` 是逐字 vendored（Apache-2.0，带出处头），`plugins/curated.yaml` 已有 `source` 五字段与 `pending` 四问。新领域应复制这套机制，而不是新建一套“技能商店”。

---

## 2. 通用目录与标准

| 资产 | 定位 | 对 Seelex 的用法 |
|---|---|---|
| [anthropics/skills](https://github.com/anthropics/skills) | Agent Skills 官方公共仓库；`skills/<name>/SKILL.md`；含 pdf/docx/pptx/xlsx、frontend-design、canvas-design、theme-factory、webapp-testing、skill-creator 等 | 作为 `SKILL.md` 格式与部分领域技能的上游；注意 document skills 是 source-available，不是 Apache-2.0 |
| [agentskills.io](https://agentskills.io) | Agent Skills 规范 | 作为 `SKILL.md` front matter 与目录约定的对照，不引入新规范 |
| [skills.sh](https://skills.sh) | 技能包目录 / 安装器生态（`npx skills add`） | 只作发现面；**不作为依赖**，Seelex 的发布包必须自带正文与 provenance |
| [VoltAgent/awesome-claude-code-subagents](https://github.com/VoltAgent/awesome-claude-code-subagents) | 150+ 子代理，10 类 | 角色目录的**命名与分类**参照；不整包依赖 |
| [ersinkoc/claude-code-subagents](https://github.com/ersinkoc/claude-code-subagents) | 67 个子代理，类别更窄 | 轻量角色集合参照 |

> 说明：上表是检索摘要，未逐条打开正文。特别是 anthropics/skills 的许可证按技能分组（document skills 与 creative skills 不同），入库前必须逐技能核对。

---

## 3. 用户点名领域的候选映射

下表只回答“有没有上游”，不回答“已经能用”。`verified` 一律 `listing-only`。

### 3.1 软件工程

| Seelex profile（建议 ID） | 外部候选 | 上游 | 许可证（检索所得） | 备注 |
|---|---|---|---|---|
| `general-purpose` | Claude Code 内置 general-purpose 子代理 | 官方文档 | — | 基线；无插件、默认工具面 |
| `backend-coding` | Backend Developer / API Designer / Database Optimizer | VoltAgent 集合 | 各仓库自述 | Go/Python/API/DB 分桶，别把语言专家与后端专家混成一个 |
| `frontend-taste-review-coding` | Frontend Developer / UI Designer / Accessibility Auditor | VoltAgent + `anthropics/skills` 的 `frontend-design` | Apache-2.0（frontend-design，检索所得） | 与既有 `impeccable` 有重叠，先判重再装 |
| `test-case-building` | `qa-skills`（test-planning / ai-test-generation / testcase-generator） | [petrkindlmann/qa-skills](https://github.com/petrkindlmann/qa-skills)、[joe-qai/qa-skills](https://github.com/joe-qai/qa-skills) | 未核实 | 强调“先覆盖矩阵后写代码”的硬护栏，适合做成 profile 的强制流程 |
| `code-review` | Code Reviewer / Security Auditor | VoltAgent | 未核实 | 只读沙箱；可选，不在用户点名清单内 |

### 3.2 教学

| Seelex profile | 外部候选 | 上游 | 许可证 | 备注 |
|---|---|---|---|---|
| `teacher` | 教育技能库（165 个 `SKILL.md`，20 域）；苏格拉底式教学三件套 | [GarethManning/education-agent-skills](https://github.com/GarethManning/education-agent-skills)、[bstellato/ai-teaching-skills](https://github.com/bstellato/ai-teaching-skills) | CC BY-SA 4.0 / 未核实 | CC BY-SA 有传染性，发行前必须单独裁决；苏格拉底三件套更适合做 profile 的默认教学法 |

### 3.3 论文与学术

| Seelex profile | 外部候选 | 上游 | 许可证 | 备注 |
|---|---|---|---|---|
| `pdf-review` | Anthropic `pdf` skill（读取/合并/OCR/表单） | [anthropics/skills](https://github.com/anthropics/skills) | source-available（检索所得） | 只依赖读取与批注能力；不要把它当成可再分发的 MIT |
| `word-review` | Anthropic `docx` skill | 同上 | source-available | 与 Seelex 既有 `onlyoffice` 有重叠，先判重 |
| `literature-verification` | `ai-skill-scholar`（OpenAlex，免 key）；Academic-Research-Agent-Skill（claim-verify / reviewer-sim） | [dsebastien/ai-skill-scholar](https://github.com/dsebastien/ai-skill-scholar)、[ngtiendong/Academic-Research-Agent-Skill](https://github.com/ngtiendong/Academic-Research-Agent-Skill) | 未核实 | 文献核实必须走外部检索 API，不能靠模型记忆 |
| `paper-review` | Academic Paper Reviewer / ARS 的 review 套件 | [Imbad0202/academic-research-skills](https://github.com/Imbad0202/academic-research-skills) | CC BY-NC 4.0（检索所得） | **NC，禁止进入商业发行包**；只可作内部参考 |
| `de-ai-writing` | Humanizer（25 条规则）；Humanizer-zh（24 类中文 AI 味） | [blader/humanizer](https://github.com/blader/humanizer)、[op7418/Humanizer-zh](https://github.com/op7418/Humanizer-zh) | 未核实 | 中文优先选 Humanizer-zh；目标应是“改写质量”，不是“绕过检测” |
| `no-ai-slop` | 20+ 模式清理 | [petergyang/no-ai-slop](https://github.com/petergyang/no-ai-slop) | 未核实 | 与 Humanizer 重叠，二选一或做组合技能 |

### 3.4 前端、海报与 Figma

| Seelex profile | 外部候选 | 上游 | 许可证 | 备注 |
|---|---|---|---|---|
| `poster-design` | `canvas-design`（静态视觉）、`theme-factory`（10 套主题） | [anthropics/skills](https://github.com/anthropics/skills) | Apache-2.0（检索所得） | 产出 PDF/PNG；与 pdf 工具链配合 |
| `art-direction` / `design-taste` | `frontend-design`、`impeccable` | anthropics/skills、[pbakaus/impeccable](https://github.com/pbakaus/impeccable) | Apache-2.0 | `impeccable` 已在仓库 vendored；新增前先判重 |
| `figma-operator` | Figma 官方 MCP（Remote `https://mcp.figma.com/mcp` / Desktop `127.0.0.1:3845`）+ Code Connect | [figma/mcp-server-guide](https://github.com/figma/mcp-server-guide)、[Figma MCP 文档](https://developers.figma.com/docs/figma-mcp-server/) | 官方服务条款 | 这是 MCP 能力，不是 `SKILL.md`；profile 装配的是 MCP + 设计纪律技能 |

### 3.5 视频

| Seelex profile | 外部候选 | 上游 | 许可证 | 备注 |
|---|---|---|---|---|
| `video-production` | `video-use`（转写 → EDL → FFmpeg/Remotion 渲染 → 自评） | [browser-use/video-use](https://github.com/browser-use/video-use) | 未核实 | 最完整的一条“定式视频制作”链；适合作为 profile 的固定 skill 搭配 |
| `video-editing` | `ClipSkills`（决策逻辑与软件操作分离） | [appergb/ClipSkills](https://github.com/appergb/ClipSkills) | MIT（检索所得） | 覆盖 FFmpeg / Remotion / Whisper+librosa |
| `video-editing`（备选） | 说话人头剪辑 / 去口癖 / 字幕 | [malenaaza/video-editor-skill](https://github.com/malenaaza/video-editor-skill) | 未核实 | 与 ClipSkills 二选一 |
| `motion-graphics` | Remotion + FFmpeg 本地渲染 | [Video Forge](https://everydev.ai/)（检索所得，仓库地址待实读）、[rashidrashiii/GenReel](https://github.com/rashidrashiii/GenReel) | MIT（检索所得） | 需要 Node/Chromium 运行时，成本要单列 |

### 3.6 提示词优化（元能力）

| Seelex profile / skill | 外部候选 | 上游 | 许可证 | 备注 |
|---|---|---|---|---|
| `prompt-optimizer`（skill） | `prompt-engineer`（Understand → Design → Test/Evaluate → Validate → Iterate） | [jeffallan/claude-skills](https://github.com/jeffallan/claude-skills) | 未核实 | 只做“改写系统提示词”，不做权限/模型选型 |
| 备选 | `skills/prompt-engineer/SKILL.md`（CLEAR 框架） | [CenredJun/openclaw-claudecode-setup-kit](https://github.com/CenredJun/openclaw-claudecode-setup-kit) | 未核实 | 作为第二来源对照 |

---

## 4. 对 Seelex 的落位建议

1. **角色提示词归 Seelex，技能正文归上游。** Agent Profile 的 `system_prompt` 是 Seelex 自己维护的“岗位说明书”；它引用的 `skills` 全部来自 vendored 开源正文。用户说的“所有 skill 都不能是自己写的”因此落在技能层，而不是角色层。
2. **一个领域一个 plugin，profile 只做装配。** 沿用 `plugins/<name>/plugin.md` + `plugins/<name>/<skill>/SKILL.md`；profile 的 `plugins` 字段选择能力包，`skills` 可选地做白名单。不要把 20 个技能平铺到根目录。
3. **权限不随 profile/plugin 走。** 沿用 `RoleSpec` 的硬规则：profile 可以声明 `tools_policy`（沙箱档），但权限授予仍由派工单/宿主决定；profile 不携带 `permission_groups`。
4. **许可证是硬门。** 在 `PROVENANCE.md` 里记录 `license` 与 `redistributable`；NC 与 source-available 资产默认 `redistributable: false`，只能本机使用，不得进入 `make release` 产物。
5. **上下文成本是产品指标。** 每个技能的 `name + description` 会进入每轮上下文；入库前记录字节数，超过预算的技能必须做懒加载或拆分。

---

## 5. M5 前必须补做的实读清单

对每条候选，按顺序完成：

1. 打开上游仓库，确认默认分支与当前 commit；
2. 打开目标 `SKILL.md`，确认 front matter 可被 `skill.LoadPluginDir` 装载；
3. 打开上游 `LICENSE`，确认允许再分发；
4. 记录正文体积（bytes / tokens 估算）与依赖的运行时（Node、Python、FFmpeg、Playwright、Figma）；
5. 在 `PROVENANCE.md` 写 `upstream / commit / license / sha256 / read_at / redistributable`；
6. 只有 `redistributable: true` 的条目才能进入 `plugins/curated.yaml` 的 `entries` 与发行包。

> 本文的所有 `verified: listing-only` 条目在完成上述六步前，都不得被读成“路线图已批准”。`pending` 只表示“值得实读”，不表示“将要安装”。

---

## 6. 来源

- [anthropics/skills](https://github.com/anthropics/skills)
- [agentskills.io](https://agentskills.io)
- [skills.sh](https://skills.sh)
- [VoltAgent/awesome-claude-code-subagents](https://github.com/VoltAgent/awesome-claude-code-subagents)
- [ersinkoc/claude-code-subagents](https://github.com/ersinkoc/claude-code-subagents)
- [petrkindlmann/qa-skills](https://github.com/petrkindlmann/qa-skills)
- [joe-qai/qa-skills](https://github.com/joe-qai/qa-skills)
- [GarethManning/education-agent-skills](https://github.com/GarethManning/education-agent-skills)
- [bstellato/ai-teaching-skills](https://github.com/bstellato/ai-teaching-skills)
- [dsebastien/ai-skill-scholar](https://github.com/dsebastien/ai-skill-scholar)
- [ngtiendong/Academic-Research-Agent-Skill](https://github.com/ngtiendong/Academic-Research-Agent-Skill)
- [Imbad0202/academic-research-skills](https://github.com/Imbad0202/academic-research-skills)
- [blader/humanizer](https://github.com/blader/humanizer)
- [op7418/Humanizer-zh](https://github.com/op7418/Humanizer-zh)
- [petergyang/no-ai-slop](https://github.com/petergyang/no-ai-slop)
- [pbakaus/impeccable](https://github.com/pbakaus/impeccable)
- [figma/mcp-server-guide](https://github.com/figma/mcp-server-guide)
- [Figma MCP Server 文档](https://developers.figma.com/docs/figma-mcp-server/)
- [browser-use/video-use](https://github.com/browser-use/video-use)
- [appergb/ClipSkills](https://github.com/appergb/ClipSkills)
- [malenaaza/video-editor-skill](https://github.com/malenaaza/video-editor-skill)
- [rashidrashiii/GenReel](https://github.com/rashidrashiii/GenReel)
- [jeffallan/claude-skills](https://github.com/jeffallan/claude-skills)
- [CenredJun/openclaw-claudecode-setup-kit](https://github.com/CenredJun/openclaw-claudecode-setup-kit)
