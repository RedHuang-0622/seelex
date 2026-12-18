# 模型请求携带 system prompt 与插件切换权限收口（设计文档）

- 日期：2026-12-19
- 状态：**已实施**（M1 `52d6ce80`、M3 `58a1a2a0`、M2 `742c0693`、M4 `de29ffb2`）
- 起因：调研「`academic-writing active:false`、四个绘图 skill 靠直接读 SKILL.md 运行」时实测发现
  sessiond 发给模型的请求**完全不带 system prompt**，并顺带测得模型侧切插件 / 派发 role 的多处失灵。
- 用户裁决（2026-12-19）：子代理不能切 plugin（自己或 main）；main agent（worker）可自切；用户可手动切；
  **Dot 不可替 worker agent 切**。动因是成本与模型注意力——切插件破坏稳定前缀与上下文缓存。

## 0 工程纪律

1. **契约先行**：先写红测证明缺口，再实现；红测必须经过**生产装配函数**或被修判据的唯一实现。
2. **单一实现**：
   - 「这次调用是不是被委派面」只读 `delegatedExecutionPlane`（`backend/tool/registry/permission_worker_gate.go`），不写第二份判据；
   - 「会话的 system prompt 是什么」只由 `kernel/prompt.Coordinator` 回答，角色 wiring / Dot 人设不再直接写引擎槽；
   - 「插件 include 准不准入」只有 `visibility.VisibleName` 一份判据，`Filter` 与 `Face` 同解。
3. **删除顺序**：可选注入面 `EnginePort.ApplyDeps` 删除（它就是这次回归的入口）；`ApplyPluginPrompt`（plugin.md 原文直写）删除。
4. **编译门槛**：`go build ./...`、`go vet ./...`、`gofmt -l .`、`contract` 架构预算（BM001）全绿。
5. **备份**：不触碰真实 `config/accounts.yaml`、`*.local.yaml`、用户数据根与运行中的 Seelex 实例；用例一律用临时目录里的假账号文件。
6. **commit 边界**：一个里程碑一个 commit（message 带本文路径与里程碑 ID），只 add 该里程碑文件、不 `add -A`、不 push；post-commit dev 构建不跳过（跳过须先问）。
7. **迁移与告警**：无持久化 / wire / JSON 变更。`host.NewEnginePort` 签名变更属于 Go API 变更，调用方（生产 1 处 + 用例 6 文件）同批改完。

## 1 灵感 + 模型

### ① 外部灵感来源

- **Anthropic Messages API / OpenAI Responses API**：system prompt（`system` / `instructions`）是请求的**独立顶层段**，
  不混在对话消息里，所以「恢复历史」在结构上不可能把它冲掉。Seelex 走的是非 block 模式（system 是工作历史首条），
  等价保障只能落在「每次 restore 都把应用装配好的历史原样交回去」——这正是 `DurableHistory.PrepareNextLoad` 交接的设计意图。
- **Anthropic Prompt Caching 指南**：稳定前缀 = system + tools，前缀一变缓存全失效。这是「子代理不许切插件」
  与「切完提示词必须立即稳定下来」的依据。
- **Go 标准库 `database/sql`**：必需依赖走构造参数，可选能力才走 `Open` 后再设。这次回归正是因为把**必需**依赖做成了
  可选的后置注入（`ApplyDeps`），重写装配根时被静默丢掉。

### ② 目标领域模型的愿景

> 每一次模型请求，开头都是这个会话**此刻**该有的 system prompt；它是谁、由谁合成、能不能被别人改写，只有一处答案。
> 插件切换是主代理的权限：切得进去、切得回来、切完提示词立刻是新插件的完整合成；
> 被委派面（子代理 / teammate）结构性看不到切换工具。

三个不变式：

- **I1（历史交接）**：应用层每次替换引擎历史之后，框架下一次 `Load` 拿到的必须是这份历史（含 system 行）。
- **I2（提示词单一属主）**：`Coordinator.SystemPromptForActiveTaskLockedFor(sessionID)` 是会话 system prompt 的唯一出处；
  会话钉住提示词（角色 wiring / Dot 人设）优先于进程默认合成，且任何全局同步都不得把它冲掉。
- **I3（能力面权限）**：切换工具只对主代理面（有人可问的 root）可见；include 只收窄「干活」的工具面，不吞掉切回去的导航工具。

### ③ 需要达到的效果（可验收）

| # | 效果 | 验收 |
|---|---|---|
| E1 | 根会话每个请求首条是 system（identity + instructions + 插件人设 + 技能目录） | `TestAssemblyModelRequestCarriesSystemPrompt` |
| E2 | 子会话请求首条是角色提示词（agent.md 正文 + Available Skills） | `TestAssemblySubsessionRequestCarriesRolePrompt` |
| E3 | 被委派面工具面无 `switch_plugin` / `switch_mode` / `skill_activate` | `TestPolicyDelegatedPlaneHidesCapabilitySwitchTools` |
| E4 | 切进未把切换工具写进 include 的领域插件后，`switch_plugin` 仍可见、可切回 | `TestFilterKeepsNavigationToolsOutsideInclude` |
| E5 | 模型侧切换后，同回合与下一回合的 system 都是完整合成（identity + **新**插件人设 + 新插件技能目录） | `TestModelSideSwitchRebuildsComposedPrompt` |
| E6 | 驻留释放时桥侧 bundle 真的被放掉 | `TestAssemblyReleaseSessionBundleReachesRuntime` |

### ④ 伪代码

```text
# 回合起步（根会话）
ApplyPrompt(sessionID, requestID):
    text = prompts.SystemPromptForActiveTaskLockedFor(sessionID)     # I2：钉住的优先
    engine.SetSystemPromptFor(sessionID, text)
prepareExecutionContextFor(sessionID, requestID, input):
    existing = engineHistory(sessionID)
    engine.SetSystemPromptFor(sessionID, sentinelRule(text))
    assembled = retainedSystem(existing) + 窗口内事件
    enginePort.ReplaceRawHistoryFor(sessionID, assembled)             # I1
        └─ 空闲：新引擎装好历史 → armHandoff → runtime.PrepareMainSessionHistory
        └─ 在飞：引擎自己排队到下一检查点
ChatStream → restoreHistory → historyOwner.Load() → 返回 prepared（含 system）
```

```text
# 工具可见性（每个请求）
Filter(ctx, tools):
    if delegatedExecutionPlane(ctx) and capabilitySwitchTool(name): drop   # I3：子代理
    if inProcessSubagent(ctx) and sharedStateTool(name): drop              # 既有行为不变
    if not ToolFace(ctx, name): drop
    PluginFace(ctx, tools)   # include 不卡导航工具；exclude 硬否决
```

```text
# 模型侧 switch_plugin（主代理面）
activate(name) → InvalidateToolEpochs()
prompts.BuildSystemPrompt()                    # 刷新 base = 新插件人设
prompts.ReapplySessionSystemPrompt(sessionID)  # base + 技能目录，立即稳定
```

### ⑤ 采用的设计模式

| 模式 | 解决什么 |
|---|---|
| 必需依赖走构造参数（构造注入） | 历史交接不可再被「忘了接」；`ApplyDeps` 这个可选后置面删除 |
| 单一事实源 + 外观（prompt coordinator） | 会话提示词只有一个合成点，角色 / 人设通过「钉住」进入，不再旁路写引擎 |
| 策略对象（visibility `Filter` / `VisibleName`） | 能力面规则集中在两处纯函数，面与读数同解 |
| 一次性交接（one-shot prepared） | 沿用 Seele `DurableHistory.PrepareNextLoad`，不新造通道 |

### ⑥ 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 适配 | `internal/host/engine_port.go` | `NewEnginePort` 增加 `deps EnginePortDeps` 形参；删除 `ApplyDeps` |
| 装配根 | `boot/sessiondapp/sessiond_assembly.go` | 构造端口时传 `PrepareHistory` / `ReleaseSessionBundle`；切换工具改在 Application 之后注册 |
| 装配根 | `boot/sessiondapp/tools.go` | `RegisterPluginSwitchTools` 改为注入激活闭包；删除 `ApplyPluginPrompt` |
| 装配根 | `boot/sessiondapp/sessiond_teammate.go` | 角色 wiring 改为向协调器钉住提示词 |
| 装配根 | `boot/dotsessiondapp/sessiond_dot_persona.go`、`dot_hook.go` | 人设棒改为向协调器钉住提示词 |
| 领域 | `kernel/prompt/coordinator.go` | 会话钉住提示词、按会话的前缀缓存、`ReapplySessionSystemPrompt` |
| 领域 | `backend/tool/registry/policy.go` | 委派面隐藏能力面切换工具 |
| 领域 | `backend/engine/plugin/visibility/visibility.go` | 导航工具不被 include 吞掉 |
| 应用 | `application/policy/switch.go`、`application/assembly/service_assembler_applications.go` | 新增 `SwitchPluginInTurn` 用例与依赖 |
| 集成 | `test/tool_full_chain_test.go` | 全链路台架的端口补上历史交接（与生产同构） |

## 2 调研依据与架构

- Seele v0.4.0 `session/loop.go:253-256,634-641`：每次 `ChatStream` 先 `restoreHistory` → `historyOwner.Load` →
  `replaceWorking(stored)`，再追加 user；`session/session.go:19-21`：system prompt「不持久化，每次请求前装配」。
- `store/durable_history.go:127-168`：`Load` 先取一次性 `prepared`，否则落到事件尾窗（事件流里没有 system 行）。
- `git log -S "PrepareHistory: func(sessionID string"`：最后一次触及是 `7684775ce`（2026-11-24）删除 `boot/monoapp/app.go`，
  其中的 `appEngine.ApplyDeps(host.EnginePortDeps{...})` 一并消失；新装配根未接回。

```mermaid
flowchart LR
    subgraph boot["boot/sessiondapp · dotsessiondapp（装配根）"]
      ASM[sessiond_assembly.go]
      TM[sessiond_teammate.go]
      DP[sessiond_dot_persona.go]
      TOOLS[tools.go]
    end
    subgraph app["application"]
      POL[policy.SwitchApplication]
      ASMV[application/assembly]
    end
    subgraph kernel["kernel"]
      PC[prompt.Coordinator]
      CC[context.Coordinator]
    end
    subgraph host["internal/host"]
      EP[EnginePort]
    end
    subgraph backend["backend"]
      RT[assemble.Runtime]
      VIS[plugin/visibility]
      REG[tool/registry.Policy]
      DH[store.DurableHistory]
    end

    ASM -- "NewEnginePort(..., deps{PrepareHistory, ReleaseSessionBundle})" --> EP
    ASM --> RT
    TM -- "PinSessionSystemPrompt" --> PC
    DP -- "PinSessionSystemPrompt" --> PC
    TOOLS -- "SwitchPluginInTurn" --> POL
    POL -- "BuildSystemPrompt / Reapply" --> PC
    CC -- "SystemPromptForActiveTaskLockedFor + ReplaceRawHistoryFor" --> EP
    EP -- "handoff（锁外交接）" --> RT
    RT --> DH
    EP -- "每请求 VisibleTools(ctx)" --> REG
    REG --> VIS
```

```mermaid
sequenceDiagram
    participant U as 用户输入
    participant A as Application 回合
    participant P as prompt.Coordinator
    participant E as EnginePort
    participant R as Runtime/DurableHistory
    participant S as Seele ReActLoop
    participant M as 模型

    U->>A: 提交
    A->>P: ApplyActiveTaskSystemPromptFor(sid)
    P-->>E: SetSystemPromptFor(sid, 合成提示词)
    A->>E: ReplaceRawHistoryFor(sid, [system, …事件])
    E->>E: installSessionEngineLocked（空闲）
    E->>R: PrepareMainSessionHistory(sid, 历史)（port.mu 之外）
    R->>R: DurableHistory.PrepareNextLoad
    A->>S: ChatStreamFor(sid)
    S->>R: Load()
    R-->>S: prepared（首条 system）
    S->>M: 请求 = [system, …, user]
```

## 3 现状与缺陷

| # | 现象 | 根因（文件:行） | 证明它的红测 |
|---|---|---|---|
| D1 | sessiond 每个请求都不带 system（identity / instructions / 插件人设 / 技能目录全丢，只剩工具 schema） | `internal/host/engine_port.go:155`：`prepareHistory == nil` 时 `armHandoffLocked` 静默返回未武装；`boot/sessiondapp/sessiond_assembly.go:335` 构造端口后从未注入；于是 `store/durable_history.go:143` 永远落到事件尾窗，Seele `session/loop.go:640` 的 `replaceWorking` 把引擎里的 system 冲掉。自 `7684775ce`（2026-11-24）起 | `TestAssemblyModelRequestCarriesSystemPrompt`（`boot/sessiondapp`）、`TestEnginePortHandoffArmsNextLoad`（`internal/host`） |
| D2 | 跨进程子会话（`general-purpose`=default、`mbd-studio` 系角色）看得到 `switch_plugin`，父无上限时调用成功并翻了进程全局激活 | `backend/tool/registry/policy.go:68`：`sceneScopeExcludedTool` 只在 `SceneScope.Role == RoleSubAgent` 时生效；`WithDelegatedExecution`（`permission_worker_gate.go:82`）写入的委派面没有这层排除，只靠插件 include 兜 | `TestPolicyDelegatedPlaneHidesCapabilitySwitchTools`（`backend/tool/registry`） |
| D3 | 主代理 `switch_plugin("academic-writing")` 后工具面只剩 7 个，再切回报 `unavailable in toolset epoch 1`（单向门） | `backend/engine/plugin/visibility/visibility.go:211,257`：include 卡所有原生工具；7 个领域插件的 include 没列切换工具，而 `plugins/` 是 git-ignored 数据，只能在代码层修 | `TestFilterKeepsNavigationToolsOutsideInclude`（`backend/engine/plugin/visibility`） |
| D4 | 子会话 wiring 钉入的「角色提示词 + Available Skills」（5048 字节，含 4 个新绘图 skill）在回合起步 3ms 内被默认 identity 提示词覆盖；Dot master 人设、Dot 多人设棒同形 | `kernel/prompt/coordinator.go:125-140`、`kernel/context/coordinator.go:670-673` 每回合用进程默认合成无条件改写会话 system；`boot/sessiondapp/sessiond_teammate.go:278`、`boot/dotsessiondapp/sessiond_dot_persona.go:124` 绕过协调器直写引擎槽 | `TestPinnedSessionPromptSurvivesPerTurnApply`（`kernel/prompt`）、`TestAssemblySubsessionRequestCarriesRolePrompt`（`boot/sessiondapp`） |
| D5 | 模型侧切换后同回合 system 是 plugin.md 原文（无 identity / instructions / 技能目录），还写穿了进程默认槽；下一回合 base 段仍是旧插件人设 | `boot/sessiondapp/tools.go:646,922-931`：`ApplyPluginPrompt` 用单参 `SetSystemPrompt` 直写原文；promptStack 的 `base` 只在 `BuildSystemPrompt`（`kernel/prompt/coordinator.go:101-106`）刷新，而它唯一的调用点是初始化（`application/assembly/service_assembler.go:609`） | `TestModelSideSwitchRebuildsComposedPrompt`（`test/`） |
| D6 | 驻留逐出 / `ReleaseIdle` 之后桥侧 bundle（框架 Session + 上下文存储 + 主历史）不释放 | 同 D1：`ReleaseSessionBundle` 也在那次删除里丢掉，`EnginePort.ReleaseSessionBundle`（`engine_port.go:379`）恒返回 false | `TestAssemblyReleaseSessionBundleReachesRuntime`（`boot/sessiondapp`） |

已核对、**无需改动**的一条：用户裁决里的「Dot 不可替 worker agent 切插件」——仓库内不存在 Dot → worker 的插件切换通路
（切换入口只有本会话模型工具、驱动 RPC `PolicyOpPlugin`、`#` 命令，均作用于调用方自己的进程）。

缺陷与用例的对应关系见第 4 章与第 6 章。

## 4 里程碑与测试

| 里程碑 | 内容 | 验收门（不通过不进下一步） |
|---|---|---|
| **M1** 历史交接结构化接线（D1、D6） | `NewEnginePort` 必带 `EnginePortDeps`；删除 `ApplyDeps`；装配根传 `PrepareHistory` / `ReleaseSessionBundle`；全链路台架同构 | `go test ./internal/host/ ./boot/sessiondapp/ ./contract/` 绿；`go build ./... && go vet ./...` |
| **M2** 会话钉住提示词（D4） | 协调器 `PinSessionSystemPrompt`；角色 wiring / Dot master / 人设棒改走协调器 | `go test ./kernel/prompt/ ./boot/sessiondapp/ ./boot/dotsessiondapp/` 绿 |
| **M3** 能力面权限（D2、D3） | 委派面隐藏切换工具；导航工具不被 include 吞 | `go test ./backend/tool/registry/ ./backend/engine/plugin/... ./boot/sessiondapp/` 绿 |
| **M4** 模型侧切换的提示词合成（D5） | `SwitchPluginInTurn` 用例；退役 `ApplyPluginPrompt` | `go test ./test/ -run 'Switch|Prompt'` 与 `./boot/sessiondapp/` 绿 |

新增测试设置：

- **矩阵**：委派面 × 插件集合（`default`、`mbd-studio`、`academic-writing`）× 父上限（无 / confirm）→ 切换工具恒不可见；
  主代理面 × include（列 / 未列切换工具）→ 恒可见；`exclude` 命中 → 不可见。
- **跨实现一致性**：`visibility.Filter`（全局激活态）与 `visibility.Face`（按会话装配集合）对同一 Def 给出同一判决。
- **生产装配入口**：`boot/sessiondapp` 用例一律经 `runSessionAssemblyWithScope`（进程内生产装配 + 脚本化假模型录原始请求体），
  不经测试自建的端口——「用例里接上了、生产里没接」正是这次回归的形状。
- **边界**：在飞回合的替换走引擎排队、不武装交接；并发两次替换只交出最后一次（序号闸）。

旧测试翻新清单：

| 文件 | 处置 |
|---|---|
| `test/tool_full_chain_test.go` | **改**：端口构造补 `EnginePortDeps`（历史交接 + 释放），与生产同构 |
| `boot/sessiondapp/sessiond_rows_test.go`、`sessiond_live_event_single_semantics_test.go` | **改**：端口构造补空 deps（一行） |
| `backend/engine/assemble/engine_port_session_tag_test.go`、`test/repro_hot_attach_background_tool_order_test.go` | **改**：同上 |
| `boot/dotsessiondapp` 人设棒用例 | **改**：`Engine` 字段换成钉住端口后按新契约断言 |
| `boot/sessiondapp` wiring 用例 | **保留**：断言的是 wiring 文本与工具面，不改语义 |

## 5 验证与保障

- **lint 与结构门禁**：`gofmt -l .`、`go vet ./...`、`go test ./contract/`（BM001 文件 / 依赖预算）、
  `go test ./e2e/ -run Naming`（§13 命名门禁）。
- **性能**：热路径新增成本 = 每回合一次 `PrepareNextLoad` 拷贝（与 `7684775ce` 之前相同）；无新的模型调用。
- **锁竞争**：交接仍在 `port.mu` 之外兑现（`runHandoff`），用例 `TestPrepareHistoryIsCalledOutsidePortLock` 钉住。
- **数据竞争**：`-race` 范围 = `./internal/host/ ./kernel/prompt/ ./boot/sessiondapp/`（本机 `CGO_ENABLED=0` 时不声称已跑）。
- **上游接入口**：`runSessionAssemblyWithScope`（生产）与 `newFullChainHarnessWithLimits`（全链路台架）是 `EnginePortDeps`
  仅有的两个构造点，均有用例证明消费发生（E1、E5）。
- **反孤立门禁**：`PinSessionSystemPrompt` 的消费者 = 角色 wiring、Dot master wiring、Dot 人设棒；
  `SwitchPluginInTurn` 的消费者 = `switch_plugin` / `switch_mode` 工具；被删符号 `ApplyDeps`、`ApplyPluginPrompt` 零引用。

## 6 红测复跑

| 缺陷 | 红测 | 修复前 | 期望 | 未转绿的归属 |
|---|---|---|---|---|
| D1 | `TestAssemblyModelRequestCarriesSystemPrompt` | `roles=[user]`，system 为空 | 首条 `system`，含 identity、instructions、技能目录 | M1 |
| D6 | `TestAssemblyReleaseSessionBundleReachesRuntime` | 端口恒返回 false | 释放到 Runtime，返回 true | M1 |
| D2 | `TestPolicyDelegatedPlaneHidesCapabilitySwitchTools` | 委派面仍可见 | 不可见 | M3 |
| D3 | `TestFilterKeepsNavigationToolsOutsideInclude` | 被吞 | 保留；`exclude` 仍否决 | M3 |
| D4 | `TestPinnedSessionPromptSurvivesPerTurnApply`、`TestAssemblySubsessionRequestCarriesRolePrompt` | 被默认合成覆盖 | 钉住文本原样 | M2 |
| D5 | `TestModelSideSwitchRebuildsComposedPrompt` | 原文 / 旧 base | 完整合成 + 新 base | M4 |

复跑命令：

```text
go test ./boot/sessiondapp/ -run 'TestAssembly(ModelRequest|SubsessionRequest|ReleaseSessionBundle|DotMaster)' -count=1 -v
go test ./internal/host/ -run 'Handoff|PrepareHistory' -count=1 -v
go test ./backend/tool/registry/ -run 'DelegatedPlane' -count=1 -v
go test ./backend/engine/plugin/visibility/ -count=1 -v
go test ./kernel/prompt/ -run 'Pinned' -count=1 -v
go test ./test/ -run 'ModelSideSwitch' -count=1 -v
```

判定标准是「行为变正确」：请求里真的出现 system、工具面真的没有切换工具，而不是断言被放宽。

## 7 实施记录（2026-12-19）

- **M1 `52d6ce80`**：`EnginePortDeps` 改为 `NewEnginePort` 构造参数并删除 `ApplyDeps`；装配根与全链路台架同构接线。
  红测原文：`TestAssemblyModelRequestCarriesSystemPrompt` 修前 `请求角色序列 = [user]，期望 [system user]` / `system=""`；
  `TestAssemblyReleaseSessionBundleReachesRuntime` 修前 `端口的 ReleaseSessionBundle 没有接到 Runtime`。
- **M3 `58a1a2a0`**：委派面隐藏 `capabilitySwitchTool`；`navigationTool` 不被 include 吞。红测原文：
  `被委派面看得到 "switch_plugin"：visible = [switch_plugin switch_mode skill_activate read_file bash]`、
  `visible = [read_file write_file], want [read_file write_file switch_plugin switch_mode]`。
- **M2 `742c0693`**：`PinSessionSystemPrompt` / `pinnedSystemPromptFor` / `applySessionSystemPrompt`；角色 wiring 与 Dot 人设改走协调器。
  红测原文：`回合 1：system 缺少 "你是学术论文写作子代理。…"`（请求里是默认 identity + plugin-default）。
- **M4 `de29ffb2`**：`SwitchPluginInTurn` + `ReapplySessionSystemPrompt`；删除 `ApplyPluginPrompt` 与 `pluginPromptEngine`。
  红测原文：`同回合切换后：system 不是完整合成，缺少 "<identity>"`（system 是 `# Academic Writing` 原文）。
- **真进程复验**：现编 dev 二进制 `dist/seelex-gui-dev/bin/seelex-sessiond.exe`（post-commit 同步）跑真 hub + 真 sessiond，
  两回合 3 次请求均为 `roles=[system user…]`，system 含 `<identity>`、`<base name="plugin-default">`、instructions、技能目录。
- **已知既有红（与本次无关）**：`go test ./test/` 首次全跑时 `TestFrontendHubSessiondE2E/Scenario2` 一次
  `turn.failed (socket 已关闭)`，单测复跑与二次全跑通过（见交付记录）。

