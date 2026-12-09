# Agent Role 能力面治理（Role Capability Model）

状态：已实现（23 个内置角色声明 `requires`；门禁
`backend/engine/agentprofile/agent_role_capability_gate_test.go` 通过）。
本文是 AGENTS.md §9 / §12 的产物，与
[`skill-capability-model.md`](skill-capability-model.md) 配套：技能回答"这个能力包会不会执行"，
角色回答"这个岗位拿不拿得到它"。

## 0 工程纪律

1. **契约先行**：先给 `agent.md` 增加 `requires` 声明、给 `tools_policy` / `workspace_mode`
   加闭集校验，再改角色内容与插件。
2. **先红后绿**：先落 `backend/engine/agentprofile/agent_role_capability_gate_test.go`，
   在当前树上运行并记录失败；每条缺陷有对应失败子用例。
3. **单一实现**：能力推演只允许一份——Go 门禁。禁止在 Python/脚本里再写一套角色审计。
4. **fail closed**：未知 `tools_policy` / `workspace_mode` 在加载期报错，不再静默落到
   `workspace_write`（现状是"写错一个词 = 悄悄放宽权限"）。
5. **不擅自开网**：委派面 `AllowNet` 恒 false 是现状安全口径。角色治理**不**通过打开
   网络来"让角色能检索"；需要联网的角色要么降级承诺，要么单独走产品裁决。
6. **不动会话数据**：本变更只改 `agents/**`、`backend/engine/agentprofile/**`、
   `backend/engine/assemble/runtime_subsession_spawner.go`、`docs/**`；不触碰 `.seelex/`、
   `config/`、`dist/`。
7. **删除清单**：每批交付必须列出被修正的角色声明（旧值 → 新值）与被删除的错误承诺。

## 1 灵感 + 模型

### 1.1 外部灵感

- **Kubernetes RBAC / capability manifest**：主体只声明"需要哪些能力"，由准入控制校验
  请求是否落在授权集合内；声明不能越权。
- **Agent Profile（Claude Code / OpenCode）**：profile 是"人设 + 工具白名单"，
  白名单必须与宿主真实工具表求交。
- **Seelex 自身**：插件 `include` 是工具面事实源，`tools_policy` 是权限面事实源；
  最终的 `工具面 = 权限面 ∩ 插件面`。

### 1.2 目标领域模型

角色声明三件事：

1. **装配面**（已有）：`plugins[]` —— 用哪些能力包；
2. **权限面**（已有）：`tools_policy` —— `readonly` / `readwrite` / `full`；
3. **能力需求**（新增）：`requires[]` —— 这个岗位**必须**拿到的东西，供门禁推演：
   - `bash`：需要执行命令（Proc）；
   - `write`：需要落盘（FSWrite）；
   - `net`：需要联网（当前明确不可用）；
   - `mcp:<server>`：需要某个 MCP server；
   - `skill:<name>`：需要某个技能可见。

判据（机械）：

```text
bash   ⇒ tools_policy != readonly               且 某插件 include 为空或含 bash
write  ⇒ tools_policy != readonly               且 某插件 include 为空或含 write*/edit*
net    ⇒ 失败（AllowNet 恒 false；强制角色显式降级或登记例外）
mcp:x  ⇒ 某插件 mcp_servers 里有 name=x
skill:x⇒ x 在 plugins 的技能集合里
domain ⇒ domain 是插件名，或在别名表 {baseline: default, hardware: mbd-studio}
```

`readonly` 的真实含义是"只允许 FSRead"：**它拿不到 bash，也拿不到 MCP 工具**
（MCP 声明的 Effect 是 Proc）。因此"只读评审角色"要么只做文本判断，要么升为
`readwrite` 并在提示词里自我约束"不写文件"——不允许继续声称"我会解析 PDF/跑脚本"。

### 1.3 可验收效果

1. 所有内置角色的 `tools_policy` / `workspace_mode` 合法；写错一个词加载即失败。
2. 每个角色的 `requires` 都能由它的 plugins 兑现；不能兑现的必须在声明里体现
   （降级或不为该能力声明 require）。
3. 派发期（fork / dispatch）对未知插件显式拒绝，不再等到子进程 `Faulted` 成空工具面。
4. 插件 `include` 里的工具名必须是真实注册名（先修 `bg_manage → bg_job_manage`）。
5. 角色目录的"域"字段与插件名/别名一致，不再出现 `hardware`/`baseline` 这类无解析目标的死值。

### 1.4 伪代码

```go
for _, p := range profiles {
    assertEnum(p.ToolsPolicy, readonly, readwrite, full)
    assertEnum(p.WorkspaceMode, ephemeral, bound, inherit)
    pluginNames := resolveDomain(p.Domain, p.Plugins)
    face := unionFaces(pluginNames)          // include/exclude/mcp_servers
    for _, need := range p.Requires {
        switch need.Kind {
        case "bash":  assert(p.ToolsPolicy != readonly && face.HasBash)
        case "write": assert(p.ToolsPolicy != readonly && face.HasWriter)
        case "net":   fail("AllowNet=false 未开放；请降级或登记例外")
        case "mcp":   assert(face.MCPServers[need.Name])
        case "skill": assert(face.Skills[need.Name])
        }
    }
}
// dispatch 期
if defs, missing := mgr.DefsFor(member.Plugins); len(missing) > 0 {
    return error("未知插件，派发期显式拒绝: %v", missing)
}
```

### 1.5 设计模式

| 模式 | 解决什么 |
|---|---|
| Capability manifest + admission gate | `requires` 与插件面求交，声明不能越权 |
| Fail-closed enum | 写错策略词立刻报错，不静默放宽 |
| Single dispatch choke point | fork 与 team 都走同一派发入口，未知插件只拒一次 |
| Declarative role catalog | 角色差异落在数据（agent.md），内核不写角色分支 |

### 1.6 需要改动的文件

- 契约/加载：`contract/dto/subagent_dispatch.go`（`requires`）、
  `backend/engine/agentprofile/loader.go`（枚举校验、requires 解析）、
  `backend/engine/agentprofile/registry.go`（Format/Clone）。
- 派发：`backend/engine/assemble/runtime_subsession_spawner.go`（未知插件显式拒绝）。
- 门禁：`backend/engine/agentprofile/agent_role_capability_gate_test.go`（新增）。
- 角色内容：`agents/*/agent.md`（policy、requires、description、plugins）。
- 插件：`plugins/*/plugin.md`（`bg_job_manage` 更正、必要的 include）。
- 文档：`agents/README.md`、`backend/engine/agentprofile/README.md`、`plugins/README.md`。

## 2 调研依据与架构

### 2.1 现状条款

- `WithDelegatedExecution` 把 `readonly` 折叠成 `read_only`、其余折叠成
  `workspace_write`；未知值走 `default` 分支（继承宿主默认）。
- `SkillCatalog` 只按插件渲染，从不读 `AgentProfile.Skills`。
- `ResolveForDispatch` 只拒绝 `kind: main`，不校验 plugins / policy / skills。
- 委派面 `AllowNet` 恒 false；`web_search` 对子代理不可见。

### 2.2 包级架构

```mermaid
flowchart LR
    AG["agents/*/agent.md<br/>plugins/policy/requires"]
    AP["backend/engine/agentprofile<br/>parse + enum 校验"]
    GATE["agent_role_capability_gate_test.go"]
    SPAWN["assemble/runtime_subsession_spawner.go<br/>派发期未知插件拒绝"]
    VIS["plugin/visibility<br/>include / mcp_servers"]
    AG --> AP
    AG --> GATE
    AP --> SPAWN
    VIS --> SPAWN
    VIS --> GATE
    GATE --> SPAWN
```

### 2.3 数据流

```mermaid
sequenceDiagram
    participant Dev as 维护者
    participant MD as agent.md
    participant Loader as agentprofile.Loader
    participant Spawn as DispatchSubagentUnit
    participant Vis as visibility.Manager
    Dev->>MD: 写 plugins/tools_policy/requires
    Loader->>MD: 解析 + 枚举 fail-closed
    Spawn->>Loader: ResolveForDispatch
    Spawn->>Vis: DefsFor(member.Plugins)
    Vis-->>Spawn: missing > 0 => 显式拒绝
    Note over Spawn: 拒绝发生在 spawn 之前，不产生子进程
```

## 3 现状与缺陷

| # | 现象（file:line） | 根因 | 红测 |
|---|---|---|---|
| R1 | `agentprofile/loader.go:62-65` 只小写化 tools_policy；`permission_worker_gate.go:88-93` 未知值落到 default | 加载期不校验闭集，失败开放 | `TestRoleCapabilityGate/unknown_tools_policy_fails_closed` |
| R2 | `runtime_subsession_spawner.go:435-445` 不校验 plugins | 未知插件到子进程才 Faulted 成空工具面 | `TestRoleCapabilityGate/unknown_plugin_rejected_at_dispatch` |
| R3 | `plugins/{product,software-engineering,teaching,video-studio}/plugin.md:5` 写 `bg_manage`，注册名是 `bg_job_manage` | include 词表没有真实性校验 | `TestRoleCapabilityGate/plugin_include_names_resolve` |
| R4 | `agents/pdf-review/agent.md`、`word-review`、`literature-verification`、`paper-writing`、`code-reviewer` 岗位要求解析/执行，但 `tools_policy: readonly` | readonly 只剩 FSRead | `.../{role}_requires_bash_but_readonly` |
| R5 | `agents/figma-operator/agent.md` 声称 Figma MCP；`plugins/design-studio/plugin.md` 无 `mcp_servers` | 角色声明没有对应服务器 | `.../figma-operator_requires_missing_mcp` |
| R6 | `agents/firmware-embedded`、`hardware-cad` 声称固件/PCB；`plugins/mbd-studio/README.md:9-10` 明确不做 | 岗位能力超出插件域 | `.../{role}_domain_capability_mismatch`（人工核对 + 描述收敛） |
| R7 | `agents/frontend-taste-review-coding/agent.md` 不含 `impeccable` | 前端品味审查缺检测器 | `.../frontend_role_missing_impeccable` |
| R8 | `domain: hardware` / `domain: baseline` 无同名插件 | domain 是死字段，无解析 | `.../domain_resolves_to_plugin` |
| R9 | `AgentProfile.Skills` 被解析/哈希/格式化，但运行时从不消费 | 死字段，制造"角色能指定技能"的假象 | `.../skills_field_must_not_be_declared`（声明即红，直到实现白名单） |
| R10 | 委派面 `AllowNet=false`，`literature-verification`/`ux-researcher`/`ecom-product-radar` 声称检索 | 产品口径：委派面不联网 | `.../{role}_requires_net_but_delegated_net_disabled`（登记为已知限制） |

## 4 里程碑与测试

### 里程碑 A：fail-closed + 派发期拒绝（红→绿）

- `loader.go` 校验 `tools_policy ∈ {readonly,readwrite,full}`、`workspace_mode ∈
  {ephemeral,bound,inherit}`，非法即返回错误。
- `DispatchSubagentUnit` 在 `ResolveMemberAssembly` 之后用
  `r.plugins.DefsFor(member.Plugins)` 拒绝未知插件。
- 验收：`go test ./backend/engine/agentprofile ./backend/engine/assemble -count=1`。

### 里程碑 B：requires 声明 + 能力门禁

- `agent.md` 增加 `requires`（front matter）；`AgentProfile` 增加 `Requires []string`
  （**不进 PromptHash**：它是目录元数据，不改变人设身份）。
- 新增 `agent_role_capability_gate_test.go`，按 §1.2 判据逐角色推演；插件 include /
  mcp / 技能名从真实插件目录读取。
- 验收：红测先列出 R1–R10 的失败清单，修完后全绿。

### 里程碑 C：角色内容对齐

- 执行型角色升 `readwrite`：`pdf-review`、`word-review`、`literature-verification`、
  `paper-writing`、`code-reviewer`；提示词保留"只读评审/不写源文件"的纪律。
- `frontend-taste-review-coding` 增 `impeccable`。
- `figma-operator`：删掉"MCP"承诺，改为"基于导出的 Figma JSON/截图的映射与实现"，
  `requires` 不声明 `mcp:figma`。
- `firmware-embedded`、`hardware-cad`：描述收敛到 mbd-studio 真实能力
  （Modelica + FreeCAD），删掉 PCB/固件承诺。
- 所有角色补 `requires`；`literature-verification`/`ux-researcher` 显式登记
  "net 不可用"的降级口径（或由用户裁决开网）。
- `domain`：`hardware → mbd-studio`、`baseline → default`，或改用插件名。

### 里程碑 D：文档与回归

- `agents/README.md` 记录 `requires` 与 fail-closed 口径。
- `backend/engine/agentprofile/README.md` 记录枚举/派发校验。
- 验收：

```text
go test ./backend/engine/agentprofile ./backend/engine/assemble -count=1
go test ./e2e -run 'TestSkillCapabilityGate|TestRepositorySkillAndPluginLayouts' -count=1
```

### 旧测试翻新清单

| 文件 | 处理 |
|---|---|
| `agentprofile_test.go` | 保留；补非法 policy/workspace_mode 用例 |
| `builtin_profile_catalog_test.go` | 保留；能力推演移入新门禁，避免两份判据 |
| `runtime_subsession_spawner_test.go` | 补未知插件拒绝用例 |
| `plugin_assembly_test.go` | 保留；不改"显式优先/Profile 兜底"语义 |

## 5 验证与保障

- lint：`gofmt -l .`、`go vet ./...`。
- 性能：门禁只读 23 份 agent.md 与插件目录，目标 < 1s。
- 并发/竞态：派发校验在构造请求前完成，无新增共享状态；无需 `-race` 专项。
- 上游接入口：`requires` 的消费者 = 门禁；`DefsFor` 拒绝的消费者 = `DispatchSubagentUnit`；
  角色内容改动由 `agent_get` / 派发回执实际读取。
- 反孤立：新增 `requires` 词表项必须有对应门禁分支；删除的错误承诺必须零残留
  （门禁扫描角色描述中的 `MCP`/`PCB`/`固件` 关键词）。

## 6 红测复跑

| 缺陷 | 红测 | 期望 |
|---|---|---|
| R1 | `unknown_tools_policy_fails_closed` | 加载报错后绿 |
| R2 | `unknown_plugin_rejected_at_dispatch` | 派发前拒绝后绿 |
| R3 | `plugin_include_names_resolve` | 改名后绿 |
| R4 | `{role}_requires_bash_but_readonly` | 升 policy 后绿 |
| R5 | `figma-operator_requires_missing_mcp` | 删承诺后绿 |
| R6 | `{role}_domain_capability_mismatch` | 收敛描述后绿 |
| R7 | `frontend_role_missing_impeccable` | 加插件后绿 |
| R8 | `domain_resolves_to_plugin` | 改 domain/别名后绿 |
| R9 | `skills_field_must_not_be_declared` | 内置角色零声明；字段去留另行裁决 |
| R10 | `{role}_requires_net_but_delegated_net_disabled` | 登记降级后绿（或用户裁决开网） |

复跑：

```text
go test ./backend/engine/agentprofile -run TestRoleCapabilityGate -count=1 -v
go test ./backend/engine/assemble -run 'TestDispatch|TestRole' -count=1
```

判定标准：行为变正确（非法声明无法加载、缺能力无法派发），不是放宽断言。
