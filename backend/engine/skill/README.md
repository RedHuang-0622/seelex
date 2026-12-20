# Skill Runtime

## 生态位

`skill` 加载目录化 Skill、解析 `SKILL.md`、限制资源路径，并根据当前 Plugin 计算可见 Skill 集合。

主要调用方：`application/assembly`（任务激活时注入 skill 栈）、`backend/engine/plugin`（激活/停用时的可见集切换）、
`backend/engine/assemble`（装配与调用 Skill 指令）。

`skill_activate` 判据经 `application/policy.SkillActivationPort` 消费；
Wiring adapter 只转发本包 `Activator`，错误文案与可激活性判断没有第二份。

## 架构图

```mermaid
flowchart TB
    subgraph SOURCES["加载位置"]
        PRIMARY["配置根目录：name/SKILL.md（标准）"]
        PLUGINDIR["plugins/<plugin>/<skill>/SKILL.md"]
        LEGACY["name.md（legacy 平铺，兼容）"]
    end

    LOADER["skill.Loader<br/>多 root 按配置顺序查找<br/>目录格式优先于 legacy"]
    SEC["ResourcePath：拒绝绝对路径与 .. 逃逸"]
    REG["skill.Registry<br/>manual + loader 合并（RWMutex）"]
    PLUGINSCOPE["plugin scope<br/>激活后按插件覆盖可见集合<br/>不污染 global registry"]
    TASK["ActivateTaskSkillsLocked<br/>task 级 skill 栈"]
    PROMPT["prompt_layer / context_runtime<br/>进入请求上下文"]

    PRIMARY --> LOADER
    PLUGINDIR --> LOADER
    LEGACY --> LOADER
    LOADER --> SEC
    SEC --> REG
    REG --> PLUGINSCOPE
    PLUGINSCOPE --> TASK
    TASK --> PROMPT
```

## 文件结构

- `loader.go`：多 root 查找、目录/legacy flat-file 兼容、create/delete 和 plugin-dir load；
  解析 `SKILL.md` frontmatter 的 `description`/`when_to_use`（折叠单行、按上限截断），
  并将 `FilePath`/`RootDir` 规范化为 clean 绝对路径（目录地址与激活回执的唯一事实源）。
- `skill.go`：`Skill` 模型（含 `WhenToUse`）、`ResourcePath` 安全解析、唯一的 `Skill.ToInfo()`
  协议投影（`sessionadapter.AdaptSkill` 与 `assemble.skillInfosOf` 共用）和线程安全 Registry。
- `activate.go`：`Activator`——"模型侧激活技能"（`skill_activate` 工具后端）的**判据落点**：
  名字校验 / 可激活性（`goal` 不可激活）/ 命中查询；命中后交给宿主注入的落地动作（压 skill 层 + 会话通知）。
  2026-10-16 随 M5-R-skill **接收者转移**从 `application/assembly/skill_activate.go` 归位（plan §2.5）。
- `activate_test.go`：激活判据用例（空名 / 不可激活 / 未知技能 / 名字归一 / 未装配技能表）。
- `role_scope_test.go`：角色装配范围用例（多插件并集/忽略 activePlugin/空集回退/同名先到先得/
  懒加载正文/角色范围错误文案）。

## 加载与优先级

标准格式为 `<root>/<name>/SKILL.md`，资源与脚本留在同一目录。Loader root 按配置顺序优先；目录格式优先于 legacy `<name>.md`。

元数据：`description` 与可选 `when_to_use` 进入 `Skill`（不进入正文）；字段经空白折叠为单行并按
`SkillDescriptionMaxRunes=1024` / `SkillWhenToUseMaxRunes=512`（rune）截断（超限保留前缀 + `…`）。
`Skill.ToInfo()` 是 `contract/protocol.SkillInfo` 的唯一字段映射，带出 `description`、`when_to_use` 与
`address.skill_file/root_dir`（`Prompt` 保持 `json:"-"`）。

Registry 合并 manual 与 loader skills；激活 Plugin 后，只暴露该 Plugin 发布的 skills。Plugin skill 同名覆盖由 plugin scope 决定，不污染 global registry。

**角色装配范围（2026-12-20）**：`VisibleSkillsFor(plugins)` 与 `GetForAssembly(plugins, name)` 是
「角色装配插件集合 → 技能表/按名查找」的唯一判据：`plugins` 非空时只读这些插件的技能并集
（`PluginSkillsFor`，忽略全局 `activePlugin`，同名按入参顺序先到先得）；为空时回退到
`All()`/`Get` 的 activePlugin 既有行为（主代理/未装配宿主兼容）。`GetForAssembly` 会像 `Get`
一样补全懒加载正文；`Activator` 的 `ActivateDeps.Scope` 只把角色装配范围写进未知技能错误文案。
`skill_activate` 对委派面（worker/teammate/子代理）可见且可调用，范围由该判据约束；`goal`
仍不可由模型激活。

## 安全边界

`ResourcePath` 拒绝绝对路径和 `..` 逃逸。Skill 名称必须满足安全模式。删除只作用于 Loader primary root 下解析出的目标。

## 能力面声明（front matter）

`SKILL.md` 的 front matter 可声明能力类别，供仓库门禁
`e2e/skill_capability_gate_test.go` 判定；**运行时加载器不读这些字段**
（`loader.go` 只取 `description`），因此旧文件无声明仍可加载，但门禁会红：

| 字段 | 含义 |
|---|---|
| `runtime` | `native` / `cli` / `external` / `prompt` |
| `entry` | `runtime: cli` 的入口脚本（相对 Skill 目录，必须存在且被正文引用） |
| `requires` | `runtime: cli/external` 的解释器或外部 CLI（`python3`/`node`/`ffmpeg`/`soffice`…） |

四类的目标与插件工具面约束见
[`docs/arch/skill-capability-model.md`](../../../docs/arch/skill-capability-model.md)：
`cli`/`external` 技能要求所属插件 `include` 含 `bash`（纯 MCP 的 `external` 除外），
会产出文件的 `cli` 技能还要求 `write*`/`edit*`。判定只有一份实现——上述 Go 门禁。

## Review 指南

- reload 是否保留 manual skills，并按 root priority 确定性覆盖。
- plugin activate/deactivate 是否原子切换可见集合。
- 角色范围激活是否始终走 `VisibleSkillsFor/GetForAssembly`（非空装配集合不得回退到
  activePlugin，空集合必须保持主代理原有行为）；委派面 `switch_plugin` 仍被策略隐藏。
- front matter body 是否完整保留，resource path 是否 canonical 后再比较。
- 新格式必须保留已有 Skill 的向后兼容或提供迁移。

## Skill 加载位置（Mermaid）

```mermaid
flowchart LR
    subgraph Roots[加载位置]
        DIR["配置根目录：name/SKILL.md（目录格式，资源同目录）"]
        PLUGIN["plugins/插件目录下的 skill 目录"]
        LEGACY["配置根目录：name.md（legacy 平铺，兼容）"]
    end
    LOADER["skill.Loader<br/>多 root 按配置顺序查找<br/>目录格式优先于 legacy<br/>ResourcePath 防逃逸"]
    REG["skill.Registry<br/>manual + loader 合并<br/>plugin 激活后按 scope 覆盖"]
    ACT["激活：ActivateTaskSkillsLocked<br/>task 级 skill 栈"]
    PROMPT["prompt_layer skill 块<br/>进入 provider 上下文"]
    DIR --> LOADER
    PLUGIN --> LOADER
    LEGACY --> LOADER
    LOADER --> REG
    REG --> ACT
    ACT --> PROMPT
```

- 标准格式 `<root>/<name>/SKILL.md`，资源与脚本留在同一 Skill 目录（不跨根引用）；`<root>/<name>.md` 为 legacy 兼容。
- loader root 按配置顺序优先；目录格式优先于 legacy；plugin skill 只在插件激活后可见且不污染 global registry。
- 加载后进入 `skill.Registry`，任务激活时经 `ActivateTaskSkillsLocked` 注入 `prompt_layer` 的 skill 块。

## 测试

```text
go test ./backend/engine/skill/ -count=1
go test ./backend/engine/plugin/ -count=1
go test ./application/assembly/ -run ActivateSkill -count=1   # 门面级集成（压层 + 下一次提交确信它）
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### activate.go

- `func NewActivator(deps ActivateDeps) *Activator` — NewActivator 建落点。
- `func (a *Activator) Activate(name string) (model.SkillInfo, error)` — Activate 把当前插件的一个技能激活进当前会话的 skill 层。

### activate_test.go

- `func (lookup fakeLookup) Get(name string) (model.SkillInfo, bool)`
- `func TestActivateRejectsBadNamesWithoutApplying(t *testing.T)` — TestActivateRejectsBadNamesWithoutApplying：空名 / 不可激活（goal）/ 未知技能都在落地之前拒绝，
- `func TestActivateNormalizesNameAndApplies(t *testing.T)` — TestActivateNormalizesNameAndApplies：命中时名字先 trim，落地动作恰好一次，并回传技能信息。
- `func TestActivateWithoutRegistry(t *testing.T)` — TestActivateWithoutRegistry：技能表未装配时给明确错误（不是静默无效）。

### role_scope_test.go

- `func TestRoleScopedSkillLookupUsesAssemblyNotActivePlugin(t *testing.T)`
- `func TestRoleScopedSkillLookupFirstPluginWinsAndHydratesPrompt(t *testing.T)`
- `func TestActivatorScopedErrorMessage(t *testing.T)`

### loader.go

- `func NewLoader(dirs ...string) *Loader`
- `func (l *Loader) PrimaryDir() string`
- `func (l *Loader) LoadAll() ([]Skill, error)`
- `func (l *Loader) Load(name string) (*Skill, error)`
- `func (l *Loader) Create(name, description, prompt string) error`
- `func (l *Loader) Delete(name string) error`
- `func (l *Loader) primaryDirLocked() string`
- `func loadRoot(root string, seen map[string]Skill) error`
- `func loadRootFiltered(root string, seen map[string]Skill, includeLegacy bool) error`
- `func LoadPluginDir(dir string) ([]Skill, error)` — LoadPluginDir loads skill directories from a plugin root (no legacy flat files).
- `func readSkill(name, path, root string, legacy bool) (Skill, error)`
- `func validateName(name string) error`
- `func childPath(root, name string) (string, error)`
- `func buildMarkdown(name, description, prompt string) string`
- `func extractDescription(content, fallback string) string`

### loader_test.go

- `func TestLoaderDirectorySkillWithResource(t *testing.T)`
- `func TestLoaderDirectoryBeatsLegacy(t *testing.T)`
- `func TestLoaderReadsAndDeletesLegacySkill(t *testing.T)`
- `func TestLoaderRootPriority(t *testing.T)`
- `func TestCreateDeleteCompletesAndUsesDirectoryFormat(t *testing.T)`
- `func TestRejectsUnsafeNamesAndResources(t *testing.T)`
- `func TestLoaderErrors(t *testing.T)`
- `func mustMkdir(t *testing.T, path string)`
- `func mustWrite(t *testing.T, path, content string)`

### registry_test.go

- `func TestRegistryPluginSkillsOverrideGlobal(t *testing.T)`
- `func TestRegistryReloadPreservesManualSkills(t *testing.T)`
- `func TestRegistryLoadedAndPluginLifecycle(t *testing.T)`

### skill.go

- `func (s Skill) ResourcePath(relative string) (string, error)` — ResourcePath resolves a skill-relative resource without allowing root escape.
- `func (s Skill) ToInfo() model.SkillInfo` — ToInfo projects the skill into the protocol DTO (single field-mapping point
- `func NewRegistry() *Registry`
- `func (r *Registry) Register(s Skill)`
- `func (r *Registry) Remove(name string)`
- `func (r *Registry) Get(name string) (Skill, bool)`
- `func (r *Registry) All() []Skill`
- `func (r *Registry) AddLoader(loader *Loader) error`
- `func (r *Registry) Reload() error`
- `func (r *Registry) SetPluginSkills(pluginName string, skills []Skill)`
- `func (r *Registry) ClearPluginSkills(pluginName string)`
- `func (r *Registry) ActivatePlugin(pluginName string)`
- `func (r *Registry) ActivatePluginSkills(pluginName string) error`
- `func (r *Registry) DeactivatePlugin()`
- `func (r *Registry) DeactivatePluginSkills() error`
- `func (r *Registry) PublishPluginSkills(pluginName string, skills []Skill) error`
- `func (r *Registry) Count() int`
- `func (r *Registry) PluginSkillsFor(names []string) []Skill` — PluginSkillsFor 返回**指定插件集合**的技能（按 name 排序；未发布的插件名跳过，
- `func (r *Registry) VisibleSkillsFor(plugins []string) []Skill` — VisibleSkillsFor 是「角色装配范围 → 技能表」的唯一判据（非空走 PluginSkillsFor，空续 activePlugin All）。
- `func (r *Registry) GetForAssembly(plugins []string, name string) (Skill, bool)` — GetForAssembly 在角色装配范围内按名查技能并补全懒加载正文。
- `func hydrateSkill(s Skill) Skill`
- `func sortedSkills(skills map[string]Skill) []Skill`
