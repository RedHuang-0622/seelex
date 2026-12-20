# Skill 激活按钮（当前插件范围）开发文档

状态：**已实施（2026-12-20，提交 dfe5d4c2）**　日期：2026-12-20
范围决策：**只暴露当前激活插件下的 Skill**（2026-12-20 用户拍板；不做跨插件目录、跨插件推荐或自动切插件）。
后续裁决（2026-12-20）：**Worker/子代理也开放 `skill_activate`**，作用域按角色装配插件集合（`wiring.Plugins` / Worker 选定插件）锁定；`switch_plugin`/`switch_mode` 对委派面仍隐藏。本文中“委派面仍隐藏 skill_activate”的历史表述已被该裁决覆盖，以 `backend/tool/registry/policy.go`、`backend/engine/skill.Registry.GetForAssembly` 与 `e2e/skill_discovery_gate_test.go` 的当前实现为准。
关联调研：[`docs/research/2026-12-20-skill-discovery-and-auto-recall.md`](../../research/2026-12-20-skill-discovery-and-auto-recall.md)。

---

## 0. 工程纪律（本批硬约束）

1. **范围先钉死**：本批只服务 `activePlugin` 隔离下的技能目录与激活；`skill.Registry` 的 `Get/All/PluginSkillsFor` 现有隔离语义不改。不得新增跨插件目录、跨插件搜索、自动 `switch_plugin`。
2. **契约先行**：先改 `contract/protocol` 的 `SkillInfo` 增量字段与 `kernel/prompt` 目录渲染契约，再改 `loader`、adapter、tool 结果；字段只增不删，旧 JSON 读者忽略未知字段。
3. **先红后绿**：第 3 章每条缺陷必须先写会红的行为用例；不允许先改实现再补断言，也不允许通过放宽旧断言来“转绿”。`visibility_navigation_test.go` 中把 `skill_activate` 钉在 include 后的旧断言属于**显式语义变更**，须在 M1 改写为新的能力面契约并保留 `exclude`/委派面守卫。
4. **单一实现**：
   - 地址/描述/metadata 的权威值只由 `backend/engine/skill` 的加载产物 `Skill` 持有；
   - 目录只由 `kernel/prompt.RenderSkillCatalog` 渲染，不在 coordinator/tool 里拼第二份；
   - 激活只走 `backend/engine/skill.Activator`（工具与用户 `$`/`/` 共用同一判据）；
   - `SkillInfo` 的适配只由一处 helper 产出，`sessionadapter`、`assemble` 不各自复制字段映射。
5. **安全边界不靠文本**：
   - `skill_activate` 的 `name` 仍是唯一选择器；**地址只读、不可作为工具入参**（防止模型/用户传任意路径绕过插件范围）；
   - 激活查询仍走 `activePlugin` 注册表；`goal` 仍不可由模型激活；
   - `exclude` 仍可硬否决 `skill_activate`；委派执行面（子代理/teammate/worker）继续由 `backend/tool/registry/policy.go` 隐藏该工具；
   - 暴露的地址只能来自 loader 规范化后的真实路径，相对资源仍由 `Skill.ResourcePath` 拒绝 `..`/绝对路径逃逸。
6. **不碰用户数据/配置**：不改 `.seelex`、`config/accounts.yaml`/`mcp.yaml`/`search_engine.yaml`、`*.local.yaml`；不改发行包配置白名单；不打印/提交任何密钥。
7. **提交边界**：每个里程碑单独可编译、可回滚；改接口/字段时同步更新受影响模块 README（`backend/engine/skill`、`backend/engine/plugin/visibility`、`kernel/prompt`、`boot/sessiondapp`、`internal/host/sessionadapter`）与关联测试。
8. **无数据迁移**：本批不改持久化格式；激活后的 Trusted Active Skill 事件格式与会话恢复语义保持兼容。

---

## 1. 灵感 + 模型

### 1.1 外部灵感与我们的取舍

| 来源 | 做法 | 我们抄什么 / 不抄什么 |
|---|---|---|
| **Codex Skills** | 初始注入每个启用 Skill 的 `name`、`description`、`file path`；正文渐进披露；隐式触发默认开启（`allow_implicit_invocation: true`） | 抄 **目录带地址** + **先目录后正文**；不抄跨插件/自动读文件绕过，Seelex 仍坚持显式 `skill_activate` 才把正文作为 Trusted Skill 注入 |
| **Claude Code Skills** | 注入 `name` + `description`（`when_to_use` 拼接，1536 字符截断）；通过 `Skill` 工具调用 | 抄 **`when_to_use` 触发说明** 与 **元数据预算上限**；不引入其权限/插件配置体系，沿用 Seelex 现有 `include/exclude` + policy |
| **ZCode Skills** | 初始只给 name + 短 description（1024 字符）；自动匹配只看 description；`$` 显式兜底 | 抄 **短目录 + 显式兜底**；不抄“只有 description 一个信号”的局限，补 `when_to_use` 与地址 |
| **Seelex 离线 A/B** | 当前激活插件目录 A1 R@1 1.6% / R@3 3.2%；正确插件无排序 A2 20.6% / 50.0%；混合方案 D 90.5% / 96.8% | 决策范围限定当前插件后，先补可见性与目录信息质量；当前插件内 BM25 推荐留作后续可选项，默认不在本批实现 |

### 1.2 目标领域模型：模型调用一个 Skill 需要知道什么

**核心结论：模型调用 Skill 需要“选择器 + 语义 + 地址 + 触发时机”；正文只在激活后给。**

#### 目录条目模型 `SkillCatalogEntry`（模型在 `## Available Skills` 看到的内容）

| 字段 | 是否必需 | 来源 | 用途 | 是否进目录 |
|---|---|---|---|---|
| `name` | 必需 | 目录/SKILL.md 名 | **唯一选择器**，`skill_activate(name=...)` 的入参 | 是 |
| `description` | 必需（缺省回退首行） | `SKILL.md` frontmatter `description` | 模型判断“这个技能做什么、是否相关” | 是 |
| `when_to_use` | 可选 | `SKILL.md` frontmatter `when_to_use` | 模型判断“什么时候该激活 / 什么时候别激活”的明确触发条件 | 是（为空不渲染该行） |
| `address` | 必需（有真实文件时） | loader 规范化后的 `FilePath` / `RootDir` | 让模型知道 Skill 文件与资源根在哪：激活前知道位置，激活后可据此读取 `scripts/`、`references/`、`templates/` 等相对资源 | 是 |

地址 DTO：

```go
type SkillAddress struct {
    SkillFile string `json:"skill_file,omitempty"` // 规范化绝对路径：<skill>/SKILL.md（legacy 为 <name>.md）
    RootDir   string `json:"root_dir,omitempty"`   // 规范化绝对路径：技能资源根目录
}
```

**为什么不把地址做成 `skill_activate` 入参**：
- 地址来自文件系统，若允许模型传地址，就能绕过 `activePlugin` 注册表加载任意目录文件，破坏“只给当前插件 Skill”的范围与 Trusted Skill 边界；
- `name` 已经由 `skill.Registry` 保证当前插件内唯一；地址只作为目录/返回中的**信息字段**，供模型理解来源和读取同目录资源。

**本批不新增的字段**（避免“新词表无消费者”孤立实现）：
- `keywords` / `aliases`：当前没有运行时消费者（本批不做自动召回排序）；等做当前插件内 BM25/规则召回时再与消费者一起加；
- `runtime` / `entry` / `requires`：仍是仓库静态门禁字段（`e2e/skill_capability_gate_test.go`），本批不消费；
- `plugin` 字段：范围由注册表 `activePlugin` 保证，目录尾句已说明“listed set belongs to the active plugin”；不额外增字段。

#### 激活工具契约 `skill_activate`

现有入参保持：
```json
{
  "name": "goal",
  "reason": "可选：为什么需要该技能（审计/审批展示用）"
}
```

激活成功返回新增/保留字段：
```json
{
  "status": "activated",
  "skill": "visual-answer",
  "description": "...",
  "address": {
    "skill_file": ".../plugins/default/visual-answer/SKILL.md",
    "root_dir": ".../plugins/default/visual-answer"
  },
  "reason": "...",
  "instructions": "（SKILL.md 正文，仅在激活后返回/注入）",
  "note": "skill activated: ... It stays active ..."
}
```

- `instructions` 仍是唯一正文出口（同时进入 Trusted Active Skill 内部事件）；
- 未知技能仍返回 `unknown_skill` 与 `available`（当前插件技能名列表），不泄露其他插件或正文；
- 删除/重命名字段视为破坏性变更，本批不做。

### 1.3 目录渲染模型（`## Available Skills`）

单条渲染格式（精确契约，字节稳定）：

```text
## Available Skills
- <name>: <description>
  when: <when_to_use>
  address: <skill_file>
  root: <root_dir>
```

- 空字段整行省略；`when` 行在 `WhenToUse` 为空时省略；`address` 行在 `SkillFile` 为空时省略；`root` 行在 `RootDir` 为空时省略；**有 `RootDir` 就始终展示**（因为相对资源路径以 `RootDir` 为准，不依赖 `SkillFile` 是否与其同目录）；
- 按 `name` 字典序排序；同一激活插件 + 同一技能文件内容 → 输出字节恒定，保证 system prompt 前缀缓存稳定；
- 目录只含 `name` / `description` / `when_to_use` / `address`，**永不包含 `Prompt` 正文或资源文件内容**（扩展现有 `TestRenderSkillCatalogNeverLeaksPrompt`）；
- 目录尾句强化为明确纪律（见 1.4 伪代码），保留现有 `skillSigil` 注入机制，不硬编码 `$`；
- 当前插件通常 5–10 个技能，新增地址/when 行预计每技能增加约 30–80 tokens；字段长度设上限并截断（description ≤ 1024 字符、when_to_use ≤ 512 字符，超限保前缀 + `…`，避免目录无限膨胀）。

### 1.4 伪代码（判定/调用链关键分支）

```text
on_turn_start(session):
    skills = registry.All()                     # activePlugin 隔离：只返回当前插件
    catalog = RenderSkillCatalog(skills, sigil) # name + description + when + address
    system_prompt = base + "\n\n---\n\n" + catalog

    hint = FINAL_SKILL_CATALOG_HINT(sigil)      # 见下方 1.4.1 最终提示词

on_model_call("skill_activate", {name, reason?}):
    if name is empty: return error
    if name == "goal": return not model-activatable error
    skill, ok = registry.Get(name)              # 仍只查 activePlugin
    if not ok: return unknown_skill + available names
    apply_skill(skill)                          # push skill layer + Trusted Active Skill 事件
    return {
        status: "activated",
        skill: skill.Name,
        description: skill.Description,
        address: {skill_file: skill.FilePath, root_dir: skill.RootDir},
        instructions: skill.Prompt,
        reason, note
    }
```

#### 1.4.1 最终提示词（实现照此落地）

目录段（`RenderSkillCatalog`）最终输出：

```text
## Available Skills
- <name>: <description>
  when: <when_to_use>
  address: <skill_file>
  root: <root_dir>

When this task matches a skill above, activate it with the skill_activate tool before acting (or ask the user to send <sigil><name>). Only the listed skills belong to the active plugin; switch_plugin changes the list. Use address/root only to locate that skill's own resources; never invent or guess an address. After activation, follow its instructions and use the normal tools for its scripts/references. Only then are its instructions injected as a Trusted Active Skill; never claim an unactivated skill is in effect.
```

实现说明：
- `<name>` / `description` / `when` / `address` / `root` 为空时按 §1.3 省略对应行/字段；
- `<sigil>` 来自 `skillSigil` 参数（当前为 `$`），不得在文案里硬编码；`sigil` 为空时降级为 `or ask the user to recall it by name`；
- 目录主体每行保持单行稳定；`description`/`when_to_use` 折叠换行并截断，避免注入第二个标题或内部标记；
- 提示词中的 “use the normal tools for its scripts/references” 明确不新增 Skill 专用执行工具族（见 §1.9）。

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| **Progressive Disclosure（渐进披露）** | 目录只给决策元数据（含地址）；正文不在 system prompt，只有激活后才注入，节省上下文且保留“未激活不得声称生效”的语义 |
| **Value Object / Descriptor（值对象）** | `SkillAddress` + `SkillInfo` 把“地址/描述/触发条件”作为不可变加载事实随 Skill 一起流动，避免渲染层临时拼 path |
| **Capability Face（能力面）** | `skill_activate` 归入主代理能力面，不受插件 `include` 收窄；由统一 `visibility` 判据决定，不散落每个插件 manifest |
| **Single Selector + Single Activator** | 地址只读、`name` 唯一选择器、`Activator` 唯一激活判据，避免第二条激活路径与越权 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 契约 | `contract/protocol/state.go` | `SkillInfo` 增加 `WhenToUse`、`Address *SkillAddress`；新增 `SkillAddress`（只增字段，JSON 兼容） |
| 领域（Skill） | `backend/engine/skill/loader.go` | `metadata` 解析 `when_to_use`；规范化地址（`FilePath`/`RootDir` 已有，确认 `Clean/Abs`）；长度截断常量 |
| 领域（Skill） | `backend/engine/skill/skill.go` | `Skill` 增加 `WhenToUse`；提供唯一的 `Skill.ToInfo()`/适配 helper 输出完整 `SkillInfo` |
| 领域（Skill） | `backend/engine/skill/activate.go` | 返回体保持，无需新增入参；由 tool 层读取返回的 `SkillInfo` 字段 |
| 适配 | `internal/host/sessionadapter/session_port.go` | `AdaptSkill` 改为委托 `skill.ToInfo()`（单一映射） |
| 适配 | `backend/engine/assemble/runtime_plugin_face.go` | `skillInfosOf` 改为委托同一 helper，不再只填 Name/Description |
| 目录渲染 | `kernel/prompt/skill_catalog.go` | 渲染 `when:`/`address:`/`root:`，强化激活纪律句；字段长度上限与排序稳定 |
| 可见性 | `backend/engine/plugin/visibility/visibility.go` | 把 `skill_activate` 纳入主代理能力面豁免（`exclude` 仍硬否决）；更新注释/README |
| 工具面 | `boot/sessiondapp/tools.go` | `skill_activate` 描述补充“仅当前插件目录内技能”；成功返回带 `description`/`address`；未知技能仍返回当前 `available` |
| 策略守卫 | `backend/tool/registry/policy.go` | 不改逻辑；新增回归断言确认委派执行面仍隐藏 `skill_activate` |
| 文档 | 相关模块 README、`docs/2026-12-20-skill-activate-button/plan.md` | 同步实现、数据流、Review 风险、验证命令 |

### 1.7 这些内容何时进入上下文、放在哪里、是否需要 Tool Search

#### 进入时机与位置

| 内容 | 进入时机 | 上下文位置 | 是否稳定前缀 |
|---|---|---|---|
| `name` / `description` / `when_to_use` / `address` / `root` | **每轮请求前组装 system prompt 时**（`kernel/prompt/coordinator.go` 的 `SystemPromptForActiveTaskLockedFor` → `skillCatalogPart` → `RenderSkillCatalog`）；同一插件+同一技能表下输出字节不变，按会话缓存避免重复下发 | **system prompt 末尾**，`base prompt`（identity / plugin base / effort / instructions）之后，用 `\n\n---\n\n` 分隔 | 是（只随 `switch_plugin`/技能文件变化；`switch_plugin` 立即 `ReapplySessionSystemPrompt` 刷新） |
| Skill 正文（`Prompt` / `instructions`） | **只在激活后**：模型调用 `skill_activate` 或用户 `$`/`/` 输入 | ① 当前 ReAct 循环：`skill_activate` 工具返回 JSON 的 `instructions`；② 后续轮次：`ActivateTaskSkillsLocked` 追加 internal user 事件 `<!-- seelex:active-skill:v1 -->\n## Trusted Active Skill: <name>\n<body>` 到 transcript，跟在激活点之后，append-only、同名去重，随旧压缩窗口自然压掉 | 激活后成为对话历史的一部分，不改写 system 头部 |
| `address.skill_file` / `address.root_dir` | 同上：目录阶段就在 system prompt 可见；激活成功时在工具返回体重复返回 | 目录 `address:`/`root:` 行 + 工具结果 JSON | 目录部分稳定；工具结果随激活轮次进入对话 |
| 技能资源文件（`scripts/`、`references/`、`templates/`）内容 | 不自动进入上下文；模型激活后按需要调用 `read_file` / `bash` 读取 | 由各工具的结果进入上下文 | 不占用常驻前缀 |

**为什么放 system prompt 末尾而不是用户轮/工具结果尾部：**
- 目录是“当前插件稳定事实”，不是每轮变化的动态推荐；放 system 头部之后可跨轮复用前缀缓存（`docs/arch/context-prefix-chain.md` 的前缀稳定纪律）；
- 若以后做当前插件内 BM25 推荐，**动态推荐**必须追加到请求尾部消息，不能写入 system 前缀；本批不实现动态推荐；
- 正文不能回 system：激活会改写 system 头部、破坏前缀缓存，且现有 Trusted Active Skill 设计已明确正文走 append-only internal user 事件。

#### 是否需要 Tool Search 机制

**结论：本批不做 Tool Search / 不新增 `skill_search` 工具。**

理由：
- 当前范围是**当前激活插件**的 Skill 目录，典型 5–10 个（`default` 5 个，领域插件约 5–10 个），目录本身只有几百到一千多 token；直接常驻 system prompt 更省调用轮次，也符合 Codex/ZCode/Claude Code 的“轻量常驻目录”共同做法。
- `skill_activate` 是**激活按钮**，不是搜索入口；它的工具 schema 很小且属于主代理能力面，应该始终可见。把它藏进 Tool Search 会让模型多一次“搜索工具→加载 schema→再激活”的往返，降低触发率。
- Tool Search 适合解决**工具定义/MCP schema 数量爆炸**（例如几十上百个工具），与当前插件内 Skill 目录不是同一问题；Seelex 已有独立的 MCP 延迟加载规划，须与 Skill 目录解耦，不把两者混成一套新机制。
- 未来若单个插件技能数量显著增长（例如 >30–50）或改为跨插件召回，再评估复用 `kernel/textindex` 做**当前插件内**检索/推荐；那是后续 feat，不作为本批依赖。

### 1.8 存储归属与防重复（是不是重复造轮子）

**结论：不新增存储、不新增索引、不复制 Skill 文件；复用现有 `skill.Loader → skill.Skill → skill.Registry → SkillInfo → RenderSkillCatalog → Activator` 链路，只做字段增量与一处映射合并。**

| 数据 | 事实源 / 存放位置 | 本次变化 | 是否新增持久化存储 |
|---|---|---|---|
| Skill 文件与资源（`SKILL.md`、`scripts/`、`references/`、`templates/`） | 磁盘 `plugins/<plugin>/<skill>/`（运行时也可来自 `-plugins` / `$SEELEX_PLUGINS` 等根） | 不改位置、不复制；`SKILL.md` frontmatter 只增可选 `when_to_use` | 否 |
| `name` / `description` / `when_to_use` | `SKILL.md` frontmatter，经现有 `skill.Loader` 解析进 `skill.Skill`（metadata-only + lazy prompt） | `loader` metadata 多解析一个字段 | 否（仍从原文件读） |
| `address.skill_file` / `address.root_dir` | 现有 `skill.Skill.FilePath` / `RootDir`（loader 已持有），加载时规范化 | 只通过 `ToInfo()` 投影进 `SkillInfo`，不另建表/不拼假路径 | 否 |
| `SkillInfo` DTO | `contract/protocol` 现有结构（同时用于 runtime/plugins 投影与 `SkillPort`） | 只增字段：`when_to_use`、`address` | 否（内存值对象拷贝） |
| 当前插件技能集合 | `skill.Registry` 的内存 map（`pluginSkills` + `activePlugin` 掩码） | 不改 Registry 结构、不加索引 | 否 |
| 模型看到的目录 | 每轮组装 system prompt 时由 `RenderSkillCatalog` **临时渲染**的文本投影（纯函数，无 I/O） | 扩展渲染字段 | 否（不落盘、不是存储） |
| 激活后的技能正文 | 当前回合在 `skill_activate` 工具结果；后续轮次按现有设计作为 append-only internal user 事件进 transcript（`ActiveSkill` 元数据记在任务状态） | 不改激活/落盘语义 | 否（沿用现有机制） |

**现有重复点的处理**：`internal/host/sessionadapter.AdaptSkill` 与 `backend/engine/assemble.skillInfosOf` 目前各自复制 `Name/Description`，本次统一收敛到 `skill.Skill.ToInfo()` 一处，属于**删重复**而不是再造轮子。不新增 `SkillDescriptor` 仓库/缓存/索引，不新增 `skill_search`，不做跨插件汇总表。

### 1.9 Skill 调用工具 vs bash：调研与建模（是否需要单独的 skill 工具族）

**结论先行：**

1. **需要且只需要一个通用工具 `skill_activate` 作为“激活按钮”**；不能让模型用 `bash` 直接 `cat SKILL.md` 代替激活。
2. **不需要为 Skill 单独造调用/执行工具族**：不加 `skill_run`、`skill_exec`、`skill_read_resource`、`skill_<name>` 自动生成工具，也不把每个 Skill 的脚本各自注册成工具。执行仍走现有 `bash` / `read_file` / `write_file` / `edit_file` / MCP。
3. **Skill 使用的工具 = 插件装配工具面 ∩ 权限策略**，Skill 本身不拥有第二套工具面；`runtime`/`entry`/`requires` 只做静态能力门禁，运行时按现有工具面执行。

#### 1.9.1 调研：主流 agent 怎么处理“激活”和“执行”

| 产品 | 激活/发现 | 执行 Skill 里的脚本/资源 | 是否给每个 Skill 生成工具 |
|---|---|---|---|
| **Claude Code** | `Skill` 工具加载 `SKILL.md` 正文；`allowed-tools` 只是临时预批准已有工具 | 模型按正文指示用 Bash / Read / Edit 等既有工具跑脚本；脚本留在 skill 目录 | 否 |
| **Codex** | 初始目录给 name/description/path；模型决定使用后读 `SKILL.md` | 按正文用 shell/文件工具执行；skill 目录自带 `scripts/`、`references/` | 否 |
| **OpenCode** | `skill({id})` 加载正文 + base dir + 支持文件列表 | 用既有工具按 base dir 操作 | 否（只提供通用 skill 工具） |
| **Gemini CLI** | `activate_skill` 经确认后加载正文与目录结构 | 用既有工具 | 否 |
| **Seelex 现状** | `skill_activate(name)` + 插件级工具面 | `bash` / `read_file` 等；`e2e/skill_capability_gate_test.go` 静态校验 cli/external 技能所需 bash/写工具 | 否 |

共同规律：**Skill 是“指令包/资源包”，不是“工具包”**。激活是通用的一步；执行复用宿主通用工具。只有需要稳定结构化 API/鉴权/跨平台桥接的能力（如 Seelex 的 `mbd-studio` bridge、插件 MCP server）才作为**插件级**工具/MCP 提供，且不是每个 Skill 自动生成一套。

#### 1.9.2 领域模型：Skill 不拥有工具，只声明能力需求

```text
SkillPackage {
    identity:     name + plugin(active)
    discovery:    description + when_to_use + address(skill_file, root_dir)
    instructions: SKILL.md body（激活后成为 Trusted Active Skill）
    resources:    root_dir 下的 scripts/ references/ templates/（磁盘原文件）
    capability:   runtime / entry / requires（静态门禁声明，不是工具定义）
    tools:        ∅ —— 不拥有工具；可用工具 = activePlugin 的 include/exclude ∩ policy
}
```

两条独立的边界：

1. **激活边界（要有专用工具）**：`skill_activate` 不是“读文件”，它会：
   - 按 `activePlugin` 注册表解析 `name`（拒绝跨插件/任意路径/`goal`）；
   - 把正文压入会话 skill 层并写 append-only Trusted Active Skill 内部事件；
   - 走现有权限/审批与审计（`limit/policy` 的 `skill_activate` 声明）；
   - 支持幂等/去重、恢复、压缩语义。
   
   **为什么不能直接用 `bash cat SKILL.md`**：`bash` 读文件只是一次工具输出，不会进入 Trusted Active Skill 状态、不走 `activePlugin` 注册表、不产生激活事件/审计、不受同一去重与恢复语义约束；而且会让模型拿到任意路径文件并当指令执行，绕过“只给当前插件 Skill”的边界。因此激活必须有专用工具。

2. **执行边界（不要另造工具）**：激活后模型按正文执行，脚本/资源用现有工具：
   ```text
   skill_activate("scipilot-figure")
     → 返回 address.root_dir
     → 模型按正文调用 bash: python3 <root_dir>/scripts/figure_cli.py ...
     → read_file 读取 references/...
     → write_file/edit_file 产出工作区文件
   ```
   权限/沙箱/超时/后台作业/进程树全由既有 `bash` 与策略层负责；Skill 不复制这些语义。

#### 1.9.3 过度设计判断清单

| 候选设计 | 判断 | 原因 |
|---|---|---|
| `skill_<name>` 每个 Skill 自动生成工具 | **过度设计，拒绝** | 工具数量/上下文 token 膨胀、权限审批与缓存碎片化、与插件工具面重复；Skill 数量多时不可维护 |
| `skill_run` / `skill_exec` 通用脚本执行器 | **过度设计，拒绝** | 与 `bash` 的沙箱、审批、超时、后台作业、进程树、编码/cwd 逻辑重复，违反单一实现；脚本语言/参数/跨平台差异会把执行器变成第二套 shell |
| `skill_read_resource` / `skill_list` 新工具 | **拒绝** | `read_file` + `address.root_dir` + `ResourcePath` 已足够；`skills_list` 已有，目录被动注入无需再搜 |
| `skill_search` / Tool Search 包装 Skill | **本批拒绝** | 当前插件 5–10 个技能常驻目录更省轮次；见 §1.7 |
| Skill 级 `allowed-tools` 动态授权 | **本批拒绝** | 会绕过/叠加现有 `include/exclude` + 四模式权限模型，制造第二权限层；能力门禁已在静态门禁校验 plugin include |
| 插件级 MCP/CLI bridge（如 mbd-studio） | **允许，但属于插件能力** | 结构化/有状态/跨进程能力用既有插件 MCP/桥接机制，不按 Skill 自动生成 |

#### 1.9.4 什么时候才需要新增工具

只有同时满足以下条件才考虑，且必须作为**插件级**能力走现有插件/MCP 装配，不是 Skill 工具族：
1. 该能力无法用现有通用工具（bash/read/write/浏览器等）安全、稳定表达；
2. 需要结构化参数/回执/鉴权/平台桥接；
3. 有明确 owner、权限声明（`limit/policy/decls.go`）和独立测试，不与 bash 重复实现。

当前所有内置 Skill 的 `runtime: cli/external` 都能用 `bash` + `root_dir` 完成；`e2e/skill_capability_gate_test.go` 已校验其 `entry` 存在、正文引用、插件 include 有 bash/写工具。因此**本批不新增任何 Skill 专用执行工具**。

### 1.10 User Stories（含极端场景）

范围：**当前激活插件**下的 Skill 发现/激活/使用；所有故事以 §1.2–1.9 模型为准。验收均要求现有通用工具执行，不新增 Skill 工具族。

#### 核心故事

- **US-1 被动发现**：作为 Seelex 用户，我在任意会话里不需要先调用工具，就能让模型看到当前激活插件的 Skill 列表（name / description / when_to_use / address）。
  - 验收：system prompt 末尾出现 `## Available Skills`；只含 activePlugin 的技能；无技能时不出现空段；同插件重复渲染字节一致。
- **US-2 模型主动激活**：作为模型，当任务命中某个 Skill 的 description/when_to_use 时，我可以调用 `skill_activate(name)` 读取正文和资源地址，并按正文执行。
  - 验收：主代理面可见 `skill_activate`；成功返回 `description` + `address.skill_file` + `address.root_dir` + `instructions`；当前 ReAct 循环立即看到正文；后续轮次带 Trusted Active Skill。
- **US-3 用户显式召回**：作为用户，我可以在输入里用 `$<name>` / `/<name>` 直接激活当前插件的 Skill，即使模型没有主动选中它。
  - 验收：`$`/`/` 与工具走同一 `Activator`/activePlugin 判据；成功进入现有 skill 层；未知/跨插件名返回明确错误。
- **US-4 激活后执行资源**：作为模型/用户，Skill 里带的脚本、模板和参考文件能被定位并执行，不需要为每个 Skill 新增工具。
  - 验收：模型用 `address.root_dir` + 现有 `read_file`/`bash`/`write_file`/`edit_file` 操作；脚本走 `bash`；路径/沙箱/审批沿用现有策略；`runtime: cli` 技能仍由静态门禁保证 entry 存在且插件有 bash/写工具。
- **US-5 插件切换**：作为用户，我切换插件后，目录立刻变成新插件的 Skill 集合；旧插件的技能不能被新插件上下文激活。
  - 验收：`switch_plugin` 后 `ReapplySessionSystemPrompt` 刷新目录；`skill_activate`/`$` 只解析新插件技能；不出现 A/B 混合目录；切换后的同名技能指向新插件地址与正文。

#### 极端场景（必须明确行为并有测试）

| # | 极端场景 | 期望行为 / 验收 |
|---|---|---|
| **E1** | 当前插件一个 Skill 都没有（或 activePlugin 为空） | 不渲染空的 `## Available Skills` 段；`skill_activate` 若被调用返回 `unknown_skill` + `available: []`（只引用当前插件），不 panic、不泄露其他插件技能；可正常对话/切插件 |
| **E2** | 插件 `include` 为空 / 不含 `skill_activate` / 显式 `exclude: ["skill_*"]` / 委派面执行 | 主代理面：include 不再隐藏 `skill_activate`（11/11 插件可见）；`exclude` 仍硬否决；子代理/teammate/worker 委派面仍不可见且提示词不能诱导调用成功 |
| **E3** | 跨插件同名技能（A 有 `review`，B 也有 `review`）；企图激活其他插件技能 | 当前插件 A 只显示/激活 A 的 `review`；切到 B 后切到 B 的版本；请求插件 B 技能名返回 `unknown_skill`，`available` 只列 A 的技能名；无跨插件路径/正文泄露 |
| **E4** | 坏元数据：YAML 解析失败、缺 description、只有空描述、description/when_to_use 超长、多行含 `## Available Skills`/内部事件标记 | 门禁拒绝缺/空/超长元数据；运行时多行折叠为单行并截断（不会伪造出第二个目录段或注入内部标记）；正文绝不因元数据解析进入目录；重复 Skill 名在门禁报错而非静默覆盖 |
| **E5** | 地址异常：路径含空格/中文/很长、legacy 扁平 `name.md`、文件被删除/不可读、`..`/绝对路径逃逸、符号链接 | 地址必须是 loader 规范化后的真实路径；目录行用纯文本/JSON 安全表示（空格/中文不破坏解析，bash 使用需引用）；路径不存在或越界时门禁失败或目录省略该行，激活不得读任意文件；legacy 有真实 root 时按真实目录展示 |
| **E6** | 同一会话连续多次激活同一 Skill；激活后经历压缩窗口；不同任务重新激活 | 同名同内容不重复追加 Trusted Active Skill 事件（幂等，去重基准为当前任务 ActiveSkills）；压缩按现有语义由压缩帧/存档承载，本批不改；新任务按现有规则重新记录；不因地址/元数据变化重复注入正文 |
| **E7** | 回合进行中切换插件；两个会话并发，一个读目录一个切插件；插件热重载 | 在途请求使用组装时的目录快照，不中途半更新；切换完成后新请求只看到新插件目录；Registry 读写无数据竞争（`-race`）；文件被改/重载后下一次目录反映新元数据，不残留旧路径 |
| **E8** | 四种权限模式（plan/confirm/auto_high/full）下激活；manual/审批交互 | 激活不扩权、不放宽沙箱/工具面；权限判定继续由现有 `limit/policy` 唯一决定；审批/拒绝路径不产生半激活状态（拒绝后 skill 层不变） |
| **E9** | 自定义插件塞入大量 Skill（例如 50–100 个）或单个 description 很长 | 内置插件（5–10 个/插件）目录成本可控；超长字段截断并告警；总目录超预算时不得静默撑爆上下文——门禁对内置插件超限直接失败，自定义插件至少给出明确诊断/截断策略（预算具体值在 M2 基准后定，不由模板拼无限长） |
| **E10** | `skill_activate("")` / 带空白名字 / 大写或非法名字 / `goal`；脚本依赖缺失（无 python3/ssh/ffmpeg） | 空/空白名字明确报错；名字归一/大小写不匹配按未知技能处理且不误激活；`goal` 仍只允许用户侧路径、模型不可激活；脚本依赖缺失由 `bash` 返回真实失败，模型不得伪造成功，也不新增 `skill_exec` 兜底 |
| **E11** | 激活的正文非常大或为空；模型只调 `skill_activate` 不执行 | 空正文返回明确 `instructions` 为空/无正文的提示（不声称已生效）；超大正文沿用现有上下文/压缩边界（本批不改变），激活本身只追加一次；模型不执行属于行为问题，工具不强制代执行 |
| **E12** | 模型只看目录直接 `bash cat SKILL.md` 绕过激活；模型伪造 `address` 参数 | `skill_activate` 不接受 address 参数，伪造无处可传；即使模型直接读文件，也不产生 Trusted Active Skill/审计/去重状态；提示词明确“必须激活后才生效”，测试断言工具契约/目录范围，不靠提示词保证安全 |

---

## 2. 调研依据与架构

### 2.1 外部条款摘要

- **Codex**：初始给 name + description + file path，正文按需读；隐式调用默认开；skills 列表预算约上下文 2%（或 8000 字符），先截 description 再丢弃并告警。→ 地址是模型看到的目录字段，能提升资源定位与选择质量，但 Seelex 保留显式激活边界。
- **Claude Code**：只注入 name + description，`when_to_use` 拼接后有 1536 字符截断；自动调用通过 `Skill` 工具并受配置/权限约束。→ 触发说明要有，长度要短且前置。
- **ZCode**：description 是唯一自动触发信号，上限 1024 字符；技能过多会缩短描述。→ 当前插件范围技能数少，但仍需给描述/触发行设上限。
- **Seelex 现状调研**：8/11 插件通过 `include` 隐藏 `skill_activate`；目录只给当前插件；默认插件 5 个技能；`SkillInfo` 只有 name/description。→ 先解决“看得到但调不到”，再补目录地址与触发说明。

### 2.2 包级架构图

```mermaid
flowchart LR
    FS["plugins/<plugin>/<skill>/SKILL.md + resources"] --> LOADER["backend/engine/skill.Loader"]
    LOADER --> SKILL["skill.Skill+Address+WhenToUse"]
    SKILL --> REG["skill.Registry (activePlugin 隔离)"]
    SKILL --> TOINFO["skill.ToInfo 唯一映射"]
    TOINFO --> DTO["contract/protocol.SkillInfo"]
    REG --> PORT["contract.SkillPort"]
    PORT --> PROMPT["kernel/prompt.RenderSkillCatalog"]
    PROMPT --> SYS["system prompt: ## Available Skills"]
    SYS --> MODEL["模型"]
    MODEL --> TOOL["boot/sessiondapp skill_activate"]
    TOOL --> VIS["visibility.Face / policy.PolicyDeps"]
    TOOL --> ACT["backend/engine/skill.Activator"]
    ACT --> REG
    ACT --> STACK["application/assembly skill 层 / Trusted Active Skill"]
    STACK --> MODEL
    VIS --> DTO
```

### 2.3 数据流/时序图

```mermaid
sequenceDiagram
    participant FS as SKILL.md / resources
    participant L as skill.Loader
    participant R as skill.Registry
    participant P as kernel/prompt
    participant M as Model
    participant T as skill_activate tool
    participant A as skill.Activator
    participant S as Session prompt stack

    FS->>L: 扫描 + 解析 frontmatter(description, when_to_use) + 规范化地址
    L->>R: PublishPluginSkills(plugin, skills)
    R->>P: All()（仅 activePlugin）
    P->>M: system prompt 目录（name/description/when/address）
    M->>T: skill_activate(name, reason?)
    T->>A: Activate(name)
    A->>R: Get(name)（仅 activePlugin；goal 拒绝）
    R-->>A: SkillInfo（含 address）
    A->>S: apply skill 正文（Trusted Active Skill）
    A-->>T: SkillInfo + instructions
    T-->>M: status/address/description/instructions
    M->>FS: 可按 address.root_dir 读取相对资源（经现有 read_file 校验）
```

跨包边界与判定发生点：
- **加载/地址规范化**：`backend/engine/skill`（唯一事实源）；
- **目录范围/格式**：`kernel/prompt`（只消费 `contract.SkillPort`）；
- **工具可见性**：`backend/engine/plugin/visibility`（主代理能力面）与 `backend/tool/registry/policy.go`（委派面隐藏，先后职责不混）；
- **激活判据**：`backend/engine/skill/activate.go`（`goal`/空名/未知/当前插件查询）；
- **正文注入**：`application/assembly` + `kernel/task`（本批不改状态机）。

---

## 3. 现状与缺陷

### 3.1 现状结构

- `backend/engine/skill/loader.go:20` 只解析 `description`；`Skill`（`skill.go:14-24`）有 `FilePath`/`RootDir` 但未进入 `SkillInfo` 与目录。
- `contract/protocol/state.go:920` 的 `SkillInfo` 只有 `Name`/`Description`/`Prompt`。
- `kernel/prompt/skill_catalog.go:48` 只渲染 `- name: description`，尾句提示较弱（`:25-36`）。
- `internal/host/sessionadapter/session_port.go:1222` 的 `AdaptSkill` 与 `backend/engine/assemble/runtime_plugin_face.go:111` 的 `skillInfosOf` 都只复制 Name/Description，字段会在这里丢失。
- `backend/engine/plugin/visibility/visibility.go:223-234` 只豁免 `switch_plugin`/`switch_mode`；`VisibleName`（`:268`）按 include 过滤，导致 8/11 插件的 `skill_activate` 不可见；`plugins/*/plugin.md` 的 include 列表见下。
- `boot/sessiondapp/tools.go:1102-1155` 注册工具，成功返回没有地址；`application/assembly/input.go:64` 的 `$`/`/` 入口直接激活当前插件技能，不受 include 影响。
- `backend/engine/skill/activate.go:49-67` 激活判据已按 activePlugin 隔离并拒绝 `goal`。

### 3.2 编号缺陷表

> “红测名”是实施前必须先写的用例；当前尚未写入仓库，M0/M1 先落红测并保存失败输出。

| # | 现象 | 根因（文件:行） | 红测名（实施前先写） |
|---|---|---|---|
| **D1** | 8/11 插件激活后，模型能在目录看到技能却调不到 `skill_activate`；只有 default/impeccable/office 可见 | `backend/engine/plugin/visibility/visibility.go:223-234` 只豁免 `switch_plugin`/`switch_mode`；`plugins/*/plugin.md` 的 include 未含 `skill_activate` | `TestSkillActivateVisibleForEveryActivePluginMainAgent`（新增于 `backend/engine/plugin/visibility/visibility_skill_activate_test.go`，对 11 个插件定义断言主代理可执行能力面含 `skill_activate`） |
| **D2** | 目录条目不展示 Skill 地址，模型不知道 `SKILL.md`/资源根在哪，激活后也无法定位同目录 `scripts/`/`references/` | `contract/protocol/state.go:920` 的 `SkillInfo` 无地址字段；`kernel/prompt/skill_catalog.go:48` 不渲染地址 | `TestSkillCatalogRendersAddressAndWhenToUse`（`kernel/prompt/skill_catalog_test.go`，断言目录含 `address:`/`root:` 与 `when:`，且缺地址时省略 address 行） |
| **D3** | `skill_activate` 成功返回只有描述/正文，没有 Skill 地址；模型激活后无法从工具结果得到资源根 | `boot/sessiondapp/tools.go:1145-1153` 返回体未含地址；`SkillInfo` 无地址 | `TestSkillActivateReturnsAddressAndDescription`（`boot/sessiondapp/skill_activate_tool_test.go`，调用工具解析 JSON 断言 `address.skill_file`/`root_dir` 与 `description`） |
| **D4** | `when_to_use` 无法从 `SKILL.md` 进入运行时模型，目录无法表达“何时用/何时别用” | `backend/engine/skill/loader.go:20-22` 的 metadata 只有 `Description`；`skill.go` 无字段；`SkillInfo` 无字段 | `TestSkillLoaderParsesWhenToUse`（`backend/engine/skill/loader_test.go`，fixture 写 `when_to_use: ...`，断言加载结果保留且不会被当成正文） |
| **D5** | adapter 丢失新增字段：`AdaptSkill`/`skillInfosOf` 只复制 Name/Description，目录与工具拿不到地址/触发词 | `internal/host/sessionadapter/session_port.go:1222-1224`；`backend/engine/assemble/runtime_plugin_face.go:111-115` | `TestAdaptSkillCarriesDescriptorAndAddress`（`internal/host/sessionadapter/session_port_test.go`）与 `TestSkillInfosOfCarriesDescriptorAndAddress`（`backend/engine/assemble/runtime_plugin_face_test.go`） |
| **D6** | 目录尾句只是弱提示，模型容易只看目录不动手；且未说明地址只读/仅当前插件 | `kernel/prompt/skill_catalog.go:25-36` 的 `skillCatalogActivationHint` | `TestSkillCatalogHintRequiresActivateOnMatch`（`kernel/prompt/skill_catalog_test.go`，断言含 §1.4.1 的“activate it with the skill_activate tool before acting”“active plugin”与地址只读句） |
| **D7** | 旧可见性用例 `TestSkillActivateStaysBehindInclude` 钉住“include 未列就不可见”，实现能力面豁免后会与既有断言冲突 | `backend/engine/plugin/visibility/visibility_navigation_test.go:101-110` | 语义变更用例：改写为 `TestSkillActivateIsCapabilitySurfaceButExcludeVetoes`（主代理可见 + `exclude` 硬否决 + 委派面隐藏）；同时保留 `TestExcludeStillVetoesNavigationTools` 等原有用例 |

### 3.3 缺陷与用例对应关系

- D1 ↔ `TestSkillActivateVisibleForEveryActivePluginMainAgent` + `TestSkillActivateIsCapabilitySurfaceButExcludeVetoes` + 既有 `TestDelegatedPlaneHidesCapabilitySwitchTools`（委派面回归）
- D2/D4/D6 ↔ `TestSkillLoaderParsesWhenToUse` → `TestSkillCatalogRendersAddressAndWhenToUse` → `TestSkillCatalogHintRequiresActivateOnMatch`
- D3/D5 ↔ `TestSkillActivateReturnsAddressAndDescription` + `TestAdaptSkillCarriesDescriptorAndAddress` + `TestSkillInfosOfCarriesDescriptorAndAddress`
- 目录防泄全文 ↔ 既有 `TestRenderSkillCatalogNeverLeaksPrompt` 扩展（新增字段不得带入 `Prompt` 正文）
- 范围不越界 ↔ `TestSkillActivateUnknownSkillOnlyListsActivePlugin`（未知技能返回的 `available` 只含当前插件名，不含其他插件技能）

---

## 4. 里程碑与测试

### M0 契约与加载元数据（不改变可见性/行为）

- 内容：新增 `SkillAddress`，扩展 `SkillInfo`（`WhenToUse`、`Address`）；`loader.go` 解析 `when_to_use`；`Skill` 增加字段；统一 `skill.ToInfo()` 映射，替换 `AdaptSkill` 与 `skillInfosOf` 的重复映射。
- 测试：`TestSkillLoaderParsesWhenToUse`、`TestAdaptSkillCarriesDescriptorAndAddress`、`TestSkillInfosOfCarriesDescriptorAndAddress`、旧 loader/adaptor 用例全绿。
- 验收门：`go test ./backend/engine/skill ./internal/host/sessionadapter ./backend/engine/assemble -count=1` 通过；不改变现有目录文本（新字段尚未渲染），因此旧 prompt/catalog 测试保持绿。

### M1 可见性：能力面豁免 `skill_activate`

- 内容：在 `backend/engine/plugin/visibility` 将 `skill_activate` 归入主代理能力面豁免（与导航工具同级的统一判据；`exclude` 仍硬否决）；不改 `backend/tool/registry/policy.go` 的委派面隐藏规则；更新 `visibility_navigation_test.go` 与新矩阵用例。
- 测试：
  - `TestSkillActivateVisibleForEveryActivePluginMainAgent`（11 个插件主代理面均可见）
  - `TestSkillActivateIsCapabilitySurfaceButExcludeVetoes`
  - 既有 `backend/tool/registry` 委派面测试保持绿（`skill_activate` 在 delegated plane 仍隐藏）
- 验收门：红测先失败（8 插件为红）→ 实现后全绿；主代理 11 插件矩阵 + 委派面零放宽。

### M2 目录渲染：地址 + 触发说明 + 强化提示

- 内容：`RenderSkillCatalog` 渲染 `when:`/`address:`/`root:`，字段长度上限/截断，强化 `skillCatalogActivationHint`；保持名字排序与字节稳定。
- 测试：
  - `TestSkillCatalogRendersAddressAndWhenToUse`
  - `TestSkillCatalogHintRequiresActivateOnMatch`
  - `TestRenderSkillCatalogStableAndSorted`（新增字段后仍稳定）
  - `TestRenderSkillCatalogNeverLeaksPrompt`（扩展：地址/触发字段存在时正文仍不出现）
  - 更新 `application/assembly/integration/service_input_test.go::Test...` 中的目录断言（`- review: review code` 保留首行，新增行按新契约断言）
- 验收门：目录渲染测试全绿；无正文泄入；同输入重复渲染字节一致。

### M3 工具返回与端到端激活

- 内容：`boot/sessiondapp/tools.go` 的 `skill_activate` 返回 `description` + `address`（`skill_file`/`root_dir`）；工具描述补充“仅当前插件目录内技能”；不新增入参。
- 测试：
  - `TestSkillActivateReturnsAddressAndDescription`
  - `TestSkillActivateUnknownSkillOnlyListsActivePlugin`
  - 端到端 fake LLM/集成：当前插件目录出现 `address` → 模型调用 `skill_activate` → 工具返回含地址/正文 → 下一轮 prompt 带 Trusted Active Skill。
  - **发现门禁** `e2e/skill_discovery_gate_test.go`：`TestSkillDiscoveryGatePositive` + `TestSkillDiscoveryGateNegative`（见 §5.7）。
- 验收门：工具返回/目录/适配/激活链条全绿；`application/assembly/integration` 与 `boot/sessiondapp` 相关测试全绿；一正一反发现门禁全绿。

### 旧测试翻新清单

| 文件 | 处理 | 说明 |
|---|---|---|
| `backend/engine/plugin/visibility/visibility_navigation_test.go` | **改写** | `TestSkillActivateStaysBehindInclude` 按能力面豁免新语义重写；导航工具/ exclude 用例保留 |
| `backend/engine/plugin/visibility/visibility_skill_activate_test.go` | **新增** | 11 插件主代理矩阵 + exclude 否决 |
| `backend/engine/skill/loader_test.go` | **扩展** | 增加 `when_to_use` 解析/截断/主题分离用例；既有 YAML/缓存用例保留 |
| `internal/host/sessionadapter/session_port_test.go` | **扩展** | 断言 `AdaptSkill` 携带地址/when |
| `backend/engine/assemble/runtime_plugin_face_test.go` | **扩展** | 断言 `skillInfosOf` 与 `ToInfo` 一致（跨实现一致性） |
| `kernel/prompt/skill_catalog_test.go` | **改写/扩展** | 更新目录格式期望，新增地址/when/hint/不泄正文用例；空目录/稳定性用例保留 |
| `boot/sessiondapp/tools_test.go`（或新 `skill_activate_tool_test.go`） | **扩展** | 工具成功/未知技能返回新字段；既有 `goal` 不可激活用例保留 |
| `application/assembly/integration/service_input_test.go` | **改写期望** | 目录多行格式更新；`$` 激活与 skill 层断言保留 |
| `backend/tool/registry/policy_delegated_plane_test.go` | **保留** | 确认委派面继续隐藏 `skill_activate`；不因能力面豁免而放宽 |

---

## 5. 验证与保障

### 5.1 lint 与结构门禁

```bash
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./backend/engine/skill ./backend/engine/plugin/visibility ./kernel/prompt ./internal/host/sessionadapter ./backend/engine/assemble ./boot/sessiondapp ./application/assembly/integration ./backend/tool/registry -count=1
node --test gui/frontend/dist/*.test.mjs
```

结构门禁/断言：
- `contract/protocol.SkillInfo` 新增字段只增不删，JSON key 为 snake_case（`when_to_use`、`address.skill_file`、`address.root_dir`）；
- 目录渲染唯一入口 `RenderSkillCatalog`，搜索确认没有第二处拼接 `## Available Skills` / `skill_activate` 提示文本；
- `skill_activate` 主代理可见性判据只在 `backend/engine/plugin/visibility` 一处；
- 委派面隐藏判据只在 `backend/tool/registry/policy.go` 的 `capabilitySwitchTool`/`delegatedExecutionPlane` 一处。

### 5.2 性能

- 热路径：每轮 system prompt 组装的 `RenderSkillCatalog` 是纯函数，无 I/O；不得在渲染时读取文件/计算地址，地址在 loader 加载时规范化一次并缓存。
- 现有基线与目标：`backend/engine/plugin/plugin_skill_bench_test.go` 的 `BenchmarkPluginSkillCatalog` 与 `kernel/prompt` catalog 基准；目标为新增字段后 **catalog 渲染额外延迟 ≤ 1ms/次（当前插件 5–10 技能）**，目录 token 增量按每技能 ≤ 80 tokens 控制（description 1024 字符、when 512 字符上限，超限截断）。
- 不改变 `Prompt` 正文加载时机（仍 lazy `LoadPrompt`/激活时读）。

### 5.3 锁竞争

- 不新增锁；`skill.Registry` 继续用现有 `RWMutex` + `atomic.Pointer` 快照；metadata/地址在加载后不可变，渲染只读快照；
- 并发测试/结构断言：多会话同时读目录与并发 `switch_plugin` 时，不得出现数据竞争或半更新目录；`go test -race ./backend/engine/skill ./kernel/prompt ./backend/engine/plugin/visibility ./internal/host/sessionadapter` 通过。

### 5.4 数据竞争

- `-race` 范围：`backend/engine/skill`、`backend/engine/plugin/visibility`、`kernel/prompt`、`backend/engine/assemble`、`internal/host/sessionadapter`、`boot/sessiondapp`、`application/assembly/integration`；
- 竞态面：`Registry` 快照替换与 `RenderSkillCatalog` 读取、插件切换与目录重算、`AdaptSkill` 复制字段（按值复制 `SkillAddress`，不共享可变切片/指针）。

### 5.5 上游接入口 / 反孤立门禁

- **新字段必须有消费者**：
  - `WhenToUse`：只由 `RenderSkillCatalog` 消费（目录 `when:` 行）；测试证明出现在真实 system prompt；
  - `SkillAddress`：由 `RenderSkillCatalog`（目录 `address:`/`root:` 行）与 `boot/sessiondapp/tools.go` 的 `skill_activate` 返回共同消费；测试证明出现在真实提示词和工具结果；
  - 不新增无消费者的 `keywords`/`aliases`；若后续加，必须同时给消费者（当前插件内推荐器）与端到端用例。
- **被删/改符号零引用**：`skill_activate` 不再依赖各插件 include；`AdaptSkill`/`skillInfosOf` 的旧字段映射删除，统一 `ToInfo()`；搜索确认没有第二份映射实现。
- **消费证据**：至少一条端到端 fake-model 用例证明模型在 system prompt 看到当前插件目录的 description/when/address，调用 `skill_activate` 得到地址/正文，下一轮 prompt 携带 Trusted Active Skill；以及切换插件后目录只含新插件技能。

### 5.6 其他保障

- 未知技能/不可激活技能返回错误路径不泄露其他插件技能；
- `$`/`/` 路径（`application/assembly/input.go`）与工具路径共享同一 `Activator`，测试证明两者行为一致；
- 文档同步：更新 `kernel/prompt/README.md`、`backend/engine/skill/README.md`、`backend/engine/plugin/visibility/README.md`、`boot/sessiondapp/README.md`（本模块有？若无则更新相关 section）与根 `CHANGELOG.md` 的未发布条目。

### 5.7 Skill 发现门禁：lint + 一正一反两个测试用例

**门禁落点**：新建 `e2e/skill_discovery_gate_test.go`，作为 Skill 发现/激活契约的**唯一门禁实现**；CI 的 `go test ./...` 会执行，必要时也可单独跑 `go test ./e2e -run 'TestSkillDiscoveryGate' -count=1 -v`。不另写 Python lint 复制同一判据（避免两份漂移）；如需要脚本化入口，只调用该 Go 门禁/复用同一函数。

#### Lint/静态门禁（Positive + Negative 共用的静态判据）

扫描仓库 `plugins/*/*/SKILL.md` 与 plugin manifest：
1. 每个 Skill 的 `description` 经 trim/正文首行回退后必须非空，且 ≤ 1024 字符；`when_to_use` 若存在必须 ≤ 512 字符；
2. `address.skill_file` 必须指向实际存在的 `SKILL.md` 且为规范化绝对路径；`address.root_dir` 必须存在且包含该 `skill_file`（不允许 `..` 逃逸/指向目录外）；
3. 每个插件主代理可执行能力面必须可见 `skill_activate`（11/11 插件），且委派面不可见；`exclude` 仍可硬否决；
4. 当前激活插件目录只能出现该插件的 Skill；目录永不包含 `Prompt` 正文/资源内容；排序按 name 且字节稳定；
5. 任一内置插件目录缺失/一个技能都没扫描到 → 门禁直接失败（现在 `plugins/` 已入库，不得静默 skip）。

#### 一正一反两个测试用例

**正向：`TestSkillDiscoveryGatePositive`**（合规必须通过）
- 用真实内置插件 + 一个合规合成 fixture 覆盖：
  - 每个插件的目录条目包含 `name`、非空 `description`、真实 `address.skill_file` / `root_dir`（`when_to_use` 有则渲染 `when:`）；
  - 主代理能力面 11/11 可见 `skill_activate`；
  - 用 `skill_activate` 激活某技能，返回 `description` + `address.skill_file` + `address.root_dir` + `instructions`；
  - 激活后下一轮 prompt / transcript 带 Trusted Active Skill 正文；切插件后目录只换成新插件技能；
  - `AdaptSkill` 输出与 `skill.ToInfo()` 字段逐项一致（跨实现一致性）。

**反向：`TestSkillDiscoveryGateNegative`**（违规必须被捕获/拒绝，表驱动子用例）
- `cross_plugin_leak`：激活插件 A 时，插件 B 的 Skill 不得出现在目录、`available` 列表或激活结果中；
- `missing_or_overlong_metadata`：缺 `description`/空描述或 `description > 1024`、`when_to_use > 512` → 门禁判失败；
- `bad_address`：`skill_file` 不存在、相对路径、指向 `root_dir` 外（`..`）或伪造拼接路径 → 门禁失败/目录省略该行，且不能激活；
- `body_leak`：目录输出出现 `Prompt` 正文哨兵字符串 → 门禁失败；
- `hidden_skill_activate`：某插件主代理面缺 `skill_activate` → 门禁失败；
- `delegated_surface`：委派执行面出现 `skill_activate` → 门禁失败；
- `exclude_veto`：`exclude: ["skill_*"]` 时主代理仍不可见 → 断言通过（作为反向边界）；若 exclude 后仍可见则失败；
- `unknown_or_goal`：激活 `goal` 或不存在技能 → 必须被拒绝，且 unknown 的 `available` 只含当前插件名。

这两个顶层测试必须成对存在：正向证明“合规链路可用”，反向证明“越界/缺字段/泄露/隐藏失败会被门禁抓住”，不允许只有正向 happy path。

---

## 6. 红测复跑

实施顺序固定：**先写第 3 章红测 → 运行确认失败 → 按 M0–M3 实现 → 复跑同一命令转绿**。

| 缺陷 | 红测命令（实施前先跑） | 期望结果（未改前） | 转绿判定 |
|---|---|---|---|
| D1 | `go test ./backend/engine/plugin/visibility -run TestSkillActivateVisibleForEveryActivePluginMainAgent -count=1 -v` | 8 个插件失败：include 未列 `skill_activate` 时不可见 | 11/11 主代理可见；`exclude` 仍否决 |
| D2 | `go test ./kernel/prompt -run TestSkillCatalogRendersAddressAndWhenToUse -count=1 -v` | 失败：目录无 `address:`/`root:`/`when:` | 目录含地址/触发行，正文不出现 |
| D3 | `go test ./boot/sessiondapp -run TestSkillActivateReturnsAddressAndDescription -count=1 -v` | 失败：返回 JSON 无 `address` | 成功返回含 `address.skill_file`/`root_dir` + `description` |
| D4 | `go test ./backend/engine/skill -run TestSkillLoaderParsesWhenToUse -count=1 -v` | 失败：`WhenToUse` 为空/字段不存在 | fixture 的 `when_to_use` 进入 SkillInfo，正文不变 |
| D5 | `go test ./internal/host/sessionadapter ./backend/engine/assemble -run 'TestAdaptSkill|TestSkillInfosOf' -count=1 -v` | 失败：字段丢失 | 两处适配输出与 `Skill.ToInfo()` 一致 |
| D6 | `go test ./kernel/prompt -run TestSkillCatalogHintRequiresActivateOnMatch -count=1 -v` | 失败：提示未要求匹配即调用 | 提示明确“匹配先调 skill_activate”并声明当前插件范围 |
| D7（语义变更） | `go test ./backend/engine/plugin/visibility -run TestSkillActivateIsCapabilitySurfaceButExcludeVetoes -count=1 -v` | 新用例失败 / 旧 `TestSkillActivateStaysBehindInclude` 与 M1 后语义冲突 | 新用例绿，旧用例已按新契约重写；委派面测试保持绿 |

补充复跑：

```bash
go test ./backend/engine/skill ./kernel/prompt ./backend/engine/plugin/visibility ./backend/tool/registry ./internal/host/sessionadapter ./backend/engine/assemble ./boot/sessiondapp ./application/assembly/integration -count=1 -v
go test -race ./backend/engine/skill ./kernel/prompt ./backend/engine/plugin/visibility ./internal/host/sessionadapter -count=1
```

判定标准：**行为变正确**（目录含当前插件地址与触发行、主代理可调 `skill_activate`、返回地址可定位资源、委派面仍不可调、跨插件仍不可见），而不是断言被放宽或旧测试被删。未转绿时的归属：D1/D7 归 `backend/engine/plugin/visibility`；D2/D6 归 `kernel/prompt`；D4 归 `backend/engine/skill`；D3 归 `boot/sessiondapp`；D5 归 `internal/host/sessionadapter` + `backend/engine/assemble`。
