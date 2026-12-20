# prompt_layer

## 生态位

system prompt 层组装与引擎同步：identity/instructions/base 栈 + 活跃任务
skill 层 + Plan 执行策略；前缀缓存友好（内容不变不重复 `SetSystemPrompt`）。

## 职责与非职责

- 做：`BuildSystemPrompt`、`ApplyActiveTaskSystemPrompt`、
  `SystemPromptForActiveTaskLocked`、`PinSessionSystemPrompt`（会话钉住提示词：
  角色 wiring / Dot master / Dot 人设棒的唯一入口；钉住优先于默认合成，默认合成
  永不覆盖它）、`ReapplySessionSystemPrompt`（模型侧回合内切插件后强制下发最新
  完整合成）。
- 不做：skill 请求信封编解码（根包）、prompt 栈实例所有权（组合根持有并
  注入）。

## 依赖方向

依赖 `state.Core` + 注入的 `PromptStackPort`/`EffortManagerPort` +
`TaskContextView` 窄只读面（`task_context.Coordinator` 满足）。

本域不再 import `application/prompt`：装配层仍可传 `*prompt.PromptStack` 与
`*prompt.EffortManager`，它们结构满足本包消费者端口，无需适配器。

## 文件

| 文件 | 职责 |
|---|---|
| `coordinator.go` | `BuildSystemPrompt` / `ApplyActiveTaskSystemPrompt` / `SystemPromptForActiveTaskLocked`（稳定 system 层组装 + 锁外同步引擎）+ `PinSessionSystemPrompt`（会话钉住提示词，默认合成不覆盖） |
| `validation.go` | `ValidateAssets`：Application 启动期校验的窄入口，内部唯一转发 assets 校验。 |
| `skill_catalog.go` | 激活插件的可用技能目录段：唯一渲染器 `RenderSkillCatalog` 输出 `- name: description` + 可选 `when:`/`address:`/`root:`（空字段省略、字段折叠单行并截断、按 name 排序字节稳定），永不包含 `Prompt` 正文；尾句要求匹配即先调 `skill_activate`、声明当前插件范围与地址只读 |
| `role_prompt_optimize.go` | **员工提示词的一次有界改写**（P21-15 从 `backend/engine/assemble/runtime_role_prompt.go` 归位）：`RolePromptOptimizer` + `RolePromptOptimizerDeps{Complete, Model}` + 固定的改写器元指令 + `parseRolePromptOptimization`（宽松解码、`optimized` 必填、`notes` 去空截断到 5 条、每条 ≤60 rune）+ `ErrOptimizerUnavailable`。**只返回候选文本**：不落盘、不写会话消息 |
| `role_prompt_optimize_test.go` | 解析用例（随实现搬入，断言逐字）+ 回合编排/缺省兜底/无执行面/回合失败包一层/理由有界 |

## 数据流图

```mermaid
flowchart LR
    STACK["PromptStack（组合根注入）"] --> BUILD["BuildSystemPrompt<br/>只组装稳定 system 层"]
    CATALOG["skillCatalogPart<br/>激活插件的可用技能目录段"] --> BUILD
    TASK["TaskContextView<br/>活跃任务 + plan_ref"] --> BUILD
    PIN["PinSessionSystemPrompt<br/>角色 wiring / Dot 人设"] --> SYNC
    BUILD --> APPLY["ApplyActiveTaskSystemPrompt<br/>锁内读任务状态"]
    APPLY --> READ{"该会话被钉住？"}
    READ -->|是| PINNED["返回钉住文本<br/>不拼默认合成"]
    READ -->|否| SYNC["setEngineSystemPrompt<br/>锁外同步引擎"]
    SYNC --> CACHE{"内容与上次相同？"}
    CACHE -->|是| SKIP["跳过 SetSystemPrompt<br/>保住前缀缓存"]
    CACHE -->|否| WRITE["写入引擎 system prompt"]
```

激活技能的**正文**不在这里：它由 `context_runtime` 作为请求侧上下文注入，
避免成为持久 system 层。

## 并发/安全语义

`ApplyActiveTaskSystemPrompt` 锁内读任务状态，锁外同步引擎；plan 投影只放
稳定信息（`plan_ref`），不放随节点变化的 `current_node`。会话钉住提示词用独立的
`pinnedMu`（`SystemPromptForActiveTaskLockedFor` 在持有 `Core.ViewMu` 时也会读它），
默认合成的应用缓存按会话分格（`lastBySession`），不再用单一进程级缓存跨会话比较。

## 扩展与 Review

新增 prompt 层改 `BuildSystemPrompt`。Review 重点：skill 内容不得成为持久
system 层、前缀缓存失效面、锁外 `SetSystemPrompt`、角色/Dot 人设是否经
`PinSessionSystemPrompt` 进入（不允许绕过协调器直写引擎槽，否则回合起步会被
默认合成覆盖）；技能目录只渲染元数据（name/description/when/address/root），
字段多行折叠/截断防止注入第二个目录段，`Prompt` 正文与资源内容绝不进入目录。

## 测试

`go test ./kernel/prompt -count=1` 覆盖组装、缓存稳定性、端口注入与钉住语义
（`pinned_prompt_test.go`：钉住不被每回合 apply 覆盖、BuildSystemPrompt 后补回、
取消钉住回到默认合成、按会话隔离）。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### coordinator.go

- `func NewCoordinator(deps Deps) *Coordinator` — NewCoordinator 构造 prompt 域协调器。
- `func (c *Coordinator) PinSessionSystemPrompt(sessionID, prompt string)` — PinSessionSystemPrompt 为指定会话钉住一份 system prompt（角色 wiring / Dot master / Dot 人设棒）。
- `func (c *Coordinator) pinnedSystemPromptFor(sessionID string) string` — pinnedSystemPromptFor 返回该会话钉住的提示词（未钉住 = ""）。
- `func (c *Coordinator) BuildSystemPrompt()` — BuildSystemPrompt 只组装稳定 system 层（激活技能正文由 context_runtime 作为
- `func (c *Coordinator) ApplyActiveTaskSystemPrompt(requestID string)` — ApplyActiveTaskSystemPrompt 按活跃任务刷新 system prompt（锁内读取任务
- `func (c *Coordinator) ApplyActiveTaskSystemPromptFor(sessionID, requestID string)` — ApplyActiveTaskSystemPromptFor 按指定会话活跃任务刷新 system prompt（锁内
- `func (c *Coordinator) applySessionSystemPrompt(sessionID, promptText string)` — applySessionSystemPrompt 把该会话的提示词推给引擎；按会话缓存上一次下发的值，
- `func (c *Coordinator) ReapplySessionSystemPrompt(sessionID string) string` — ReapplySessionSystemPrompt 重新解析指定会话此刻该有的 system prompt 并立即下发给
- `func (c *Coordinator) SystemPromptForActiveTaskLocked() string` — SystemPromptForActiveTaskLocked 组装活跃任务 system prompt（调用方持有
- `func (c *Coordinator) SystemPromptForActiveTaskLockedFor(sessionID string) string` — SystemPromptForActiveTaskLockedFor 组装指定会话活跃任务 system prompt
- `func (c *Coordinator) skillCatalogPart() string` — skillCatalogPart 返回当前激活插件的"可用技能"被动目录段（无技能/无插件
- `func (c *Coordinator) setEngineSystemPrompt(sessionID, promptText string)` — setEngineSystemPrompt 设置指定会话引擎的 system prompt（支持会话路由的
- `func (c *Coordinator) activeSessionID() string` — activeSessionID 返回当前活跃会话（快照归属会话）。

### pinned_prompt_test.go

- `func TestPinnedSessionPromptSurvivesPerTurnApply(t *testing.T)` — 钉住核心不变式：每回合 apply 与读取点都返回钉住文本，不被默认合成覆盖，且按会话隔离。
- `func TestPinSurvivesBuildSystemPromptReapply(t *testing.T)` — 全局重建提示词后当前会话的钉住文本被补回。
- `func TestUnpinRevertsToDefaultComposition(t *testing.T)` — 取消钉住后回到默认合成。

### environment_section_test.go

- `func TestEnvironmentSectionIsInjectedAndStable(t *testing.T)` — TestEnvironmentSectionIsInjectedAndStable：**执行面的环境事实**（这台机器上 bash 工具落到
- `func renderSystemPrompt(coordinator *pl.Coordinator) string` — renderSystemPrompt 走**生产同一条路**：先 BuildSystemPrompt（推段 + 同步引擎），再读回。
- `func (engine *environmentPromptEngine) SetSystemPrompt(promptText string)`
- `func (engine *environmentPromptEngine) SetMaxLoops(int)`
- `func (environmentPluginStub) All() []model.PluginInfo`
- `func (environmentPluginStub) Activate(context.Context, string) error`
- `func (environmentPluginStub) Deactivate(context.Context) error`
- `func (environmentPluginStub) Current() (model.PluginInfo, bool)`

### role_prompt_optimize.go

- `func NewRolePromptOptimizer(deps RolePromptOptimizerDeps) *RolePromptOptimizer` — NewRolePromptOptimizer 装配优化器（装配点是组合根的 `Runtime.OptimizeRolePrompt`）。
- `func (optimizer *RolePromptOptimizer) Optimize(ctx context.Context, request dto.RolePromptOptimizeRequest) (dto.RolePromptOptimizeResult, error)` — Optimize 跑一次有界改写回合，返回候选提示词与改动理由。
- `func parseRolePromptOptimization(raw string) (string, []string, error)` — parseRolePromptOptimization 从模型输出里抽出 JSON 对象并校验：optimized 必填，
- `func nonEmptyOr(value, fallback string) string` — nonEmptyOr 取第一个非空值（空白视为空）。
- `func truncatePromptRunes(value string, max int) string` — truncatePromptRunes 把原文压到 max 个 rune 并加省略号（只用于错误文案的原文摘录）。

### role_prompt_optimize_test.go

- `func TestParseRolePromptOptimization(t *testing.T)` — TestParseRolePromptOptimization：优化回合的 JSON 解析容忍围栏/前后噪声，缺
- `func TestOptimizeRolePromptRoundTripsContext(t *testing.T)` — TestOptimizeRolePromptRoundTripsContext 钉住这一回合的编排：元指令固定（不可被登记提示词
- `func TestOptimizeRolePromptDefaultsAndGuards(t *testing.T)` — TestOptimizeRolePromptDefaultsAndGuards：缺省项有兜底（未命名 / agent / 未装配），
- `func TestOptimizeRolePromptWrapsRoundFailure(t *testing.T)` — TestOptimizeRolePromptWrapsRoundFailure：回合失败要包一层"提示词优化回合失败"
- `func TestOptimizeRolePromptTrimsNoteLength(t *testing.T)` — TestOptimizeRolePromptTrimsNoteLength：每条理由截到 60 rune（有界回执），且不因为

### skill_catalog.go

- `func skillCatalogActivationHint(skillSigil string) string` — skillCatalogActivationHint 是目录尾的激活纪律：目录只宣告可激活技能，
- `func RenderSkillCatalog(skills []model.SkillInfo, skillSigil string) string` — RenderSkillCatalog 把当前插件的技能清单渲染为字节稳定的目录段（被动技能

### skill_catalog_test.go

- `func (s catalogSkillsStub) All() []model.SkillInfo`
- `func (catalogSkillsStub) Get(string) (model.SkillInfo, bool)`
- `func (s catalogTasksStub) CurrentTaskExecution() *task_context.TaskExecutionState`
- `func (s catalogTasksStub) CurrentTaskExecutionFor(string) *task_context.TaskExecutionState`
- `func (catalogTasksStub) ActivePlanID() string`
- `func (catalogTasksStub) ActivePlanIDFor(string) string`
- `func (catalogTasksStub) PlanSequence() uint64`
- `func (catalogTasksStub) PlanSequenceFor(string) uint64`
- `func newCatalogCoordinator(t testing.TB, skills contract.SkillPort, tasks *task_context.TaskExecutionState) *pl.Coordinator`
- `func systemPromptFor(t testing.TB, c *pl.Coordinator) string`
- `func TestRenderSkillCatalogEmpty(t *testing.T)` — TestRenderSkillCatalogEmpty：无技能表 → 不占 system 字节（返回空）。
- `func TestRenderSkillCatalogStableAndSorted(t *testing.T)` — TestRenderSkillCatalogStableAndSorted：字节稳定（同输入同输出）+ 按 name 排序。
- `func TestRenderSkillCatalogNeverLeaksPrompt(t *testing.T)` — TestRenderSkillCatalogNeverLeaksPrompt：目录只含 name/description，指令正文
- `func TestCoordinatorInjectsPassiveCatalog(t *testing.T)` — TestCoordinatorInjectsPassiveCatalog：目录段自动进 system prompt（模型零
- `func TestCoordinatorSystemOmitsActiveSkillBody(t *testing.T)` — TestCoordinatorSystemOmitsActiveSkillBody：激活技能存在时，system 也只含
- `func TestCoordinatorCatalogFollowsPluginSwitch(t *testing.T)` — TestCoordinatorCatalogFollowsPluginSwitch：目录内容随"当前插件技能表"变化
- `func TestCoordinatorEmptyCatalogOmitsSection(t *testing.T)` — TestCoordinatorEmptyCatalogOmitsSection：插件无技能 → 目录段整体不出现，
- `func TestRenderSkillCatalogHintUsesInjectedSigil(t *testing.T)` — TestRenderSkillCatalogHintUsesInjectedSigil：激活纪律句里的用户入口前缀来自

### validation.go

- `func ValidateAssets() error` — ValidateAssets validates the resolved embedded-or-overridden prompt set.
