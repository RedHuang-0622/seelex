# Seelex Agent Profile 目录

本目录存放产品预置（`origin: builtin`）的 Agent Profile。每个子目录 `<id>/agent.md` 由 YAML front matter 与岗位说明书正文组成，在 Subagent 派发时装配为不可变快照。

## 生态位

- 角色（Agent Profile）回答"这个岗位拿不拿得到某项能力"，插件（`plugins/`）回答"这个能力包会不会执行"。
- 运行时装配：`backend/engine/agentprofile` 解析 front matter，`backend/engine/plugin` 提供工具面，
  最终 `工具面 = 权限面（tools_policy） ∩ 插件面（plugins 的 include/exclude/mcp_servers）`。
- 调用方：Subagent 派发（`ResolveForDispatch`）、`agent_*` 工具、主代理 overlay。

## front matter 契约

| 字段 | 取值 | 说明 |
|---|---|---|
| `kind` | `main` / `subagent` | `main` 不可派发 |
| `plugins` | 真实插件名，1–3 个 | 未知插件在派发期显式拒绝 |
| `tools_policy` | `readonly` / `readwrite` / `full` | 闭集；写错一个词加载即失败 |
| `workspace_mode` | `ephemeral` / `bound` / `inherit` | 闭集；写错一个词加载即失败 |
| `domain` | 插件名，或别名 `baseline→default`、`hardware→mbd-studio` | 仅作分类标签，但必须能解析到真实插件 |
| `requires` | `bash` / `write` / `mcp:<server>` / `skill:<name>` | 岗位真正依赖的能力，由门禁推演是否可兑现 |
| `skills` | 内置角色**禁止声明** | 运行时未消费该字段（设计文档 R9），声明即门禁红 |

`requires` 不参与 `PromptHash`：它是角色目录元数据，不改变人设身份。

判据（唯一实现：`backend/engine/agentprofile/agent_role_capability_gate_test.go`）：

```text
bash    ⇒ tools_policy != readonly 且 某插件 include 为空或含 bash
write   ⇒ tools_policy != readonly 且 某插件 include 为空或含 write*/edit*
net     ⇒ 失败（委派面 AllowNet 恒 false，请降级或登记例外）
mcp:x   ⇒ 某插件 mcp_servers 声明 x
skill:x ⇒ x 在该角色装配插件的技能集合里
```

`readonly` 只给 FSRead：拿不到 bash，也拿不到 MCP 工具（MCP 声明的 Effect 是 Proc）。
需要解析/执行的角色必须升 `readwrite`，并在提示词里自我约束"不修改源文件"。

## 角色清单

- `main-agent`：主代理（`kind: main`，不可派发，供目录展示与主代理 overlay 复用）。
- `general-purpose`：通用子代理基线。
- 领域角色覆盖产品、软工、硬件/MBD、教学、论文、设计、视频与元能力。
- 当前内置角色共 23 个；`hardware-cad` 与 `firmware-embedded` 均基于 `mbd-studio`
  的真实能力（FreeCAD 机械 CAD + Modelica 建模/仿真），不再承诺 PCB/固件。

## Skill 使用纪律

所有内置角色正文都包含同一条引导：工作前查看 system prompt 的 `## Available Skills`；
任务命中技能描述或角色 `requires` 时先用 `skill_activate` 激活再按正文执行，脚本/模板用
技能 `address`/`root` 定位并用常规工具运行；未激活技能不得声称生效；委派角色不能
`switch_plugin`（只能激活本角色装配插件内的技能）且不得再派生子代理。主代理保留
`switch_plugin` 与派发子代理职责，并在派发任务中要求子代理遵循同一纪律。角色域可点出
本插件推荐先考虑的技能（如 `code-reviewer`/`test-master`/`understand-*`、`theme-factory`、
`humanizer-zh`、`modelica` 等），不得捏造不存在的技能名。门禁：
`e2e/skill_discovery_gate_test.go` 的 `TestSkillDiscoveryGatePromptGuidance`。

## 测试与验证

```text
go test ./backend/engine/agentprofile -count=1 -run 'TestRoleCapabilityGate|TestEveryBuiltinProfileResolves' -v
```

门禁读真实 `agents/` 与 `plugins/` 目录：逐角色校验枚举、domain 解析、requires 兑现，
并反向核对插件 `include` 里的工具名是真实注册名（`job_*` 是 `job_*` 的
历史笔误，写错后工具永久不可见）。

## 约束

覆盖优先级：`project (.seelex/agents) > user (~/.seelex/agents) > builtin (agents/)`；`builtin` 角色不可删除。
新增角色必须同时登记到 `agent_role_capability_gate_test.go` 的 `roleCapabilityCases`，否则门禁红。
