# 「允许联网」开关设计说明（allow-net switch）

> 工作包：`docs/2026-12-18-allow-net-switch/`　状态：**已实现并验收（M0–M5）**
> 用户裁决日期：2026-12-18　实现面：Seelex 会话级权限开关

## 0 工程纪律

本变更触碰契约（hub policy op / 协议投影字段 / 会话设置持久化格式）、跨模块（backend 判定 →
application → driver → boot → gui → 前端），按 AGENTS.md §9 先过设计门禁。

硬约束：

1. **契约先行**：先写本设计说明与红测，再写生产代码；实现与文档不一致时先改文档。
2. **先红后绿**：每条语义必须先有会失败的用例名（见 §3 / §6），不许改测试迁就实现。
3. **单一实现（AGENTS.md §8）**：本批**新增判据代码 0 行**。判定面唯一的旋钮是上游
   `defaultpolicy.Env.AllowNet`；宿主只负责"把这个旋钮从硬编码 false 变成读会话开关"。
   不写第二份沙箱表、不写第二份"能不能出网"判据、不写第二份开关状态表。
4. **与「允许操作电脑」同构**：联网开关沿用同一套「进程级默认 + 会话级覆盖 + 注入读面优先」
   机制（`PermissionGate.sessionAllowNet` + `AllowNetFor` 注入读面 + `SetAllowNetFor`）。
   禁止另造并行机制。
5. **不改审批语义**：本批不得新增 `AlwaysAsk`、不得改任何工具的 `Risk` / `Effect`、
   不得放开 `plan` 档出网。审批轴已在上批（`backend/limit/policy/decls.go` 去掉
   `web_search` 的 `AlwaysAsk`）全档 0 卡，本批只解决**能力轴**。
6. **被委派面恒不变**：`AllowNet` 在 delegated 分支保持 false。
7. **删除顺序**：本批不删任何既有面；`AllowNet` 是**新增**能力，不引入兼容 alias。
8. **编译门槛**：每一批改动后 `go build ./...` + `go build -tags "gui,desktop,production" ./...`
   必须通过；接口面（`port.Switches` / `SessionSettingPort` / `kernel/limit/profile` 的
   SettingStore / Units / View / Gate）改动必须**同批**改完所有实现者，否则编译红。
9. **备份 / 用户数据**：本批不触碰 `.seelex/`、`config/accounts.yaml`、`config/*.local.yaml`、
   `dist/` 内配置副本；不读写真实配置。
10. **commit 边界**：不自动 commit / push（交由根 Agent 收口）。

## 1 灵感 + 模型

### 1.1 外部灵感来源

- **上游 `github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy`**：沙箱档与
  "是否允许出网"被拆成**两个正交旋钮**——`SandboxMode.Effects(netEnabled bool)`。
  `read_only` 永不含 `Net`；`workspace_write` 只在 `netEnabled` 时含 `Net`；
  `full_access` 恒含 `Net`。宿主唯一要做的是把 `netEnabled` 接上一个用户开关。
- **Claude Code / Codex 类工具的 "network access" 独立开关**：与 "computer use"
  并列为两个能力域开关，而不是塞进权限档位里。本批直接沿用这条产品口径：
  「允许操作电脑」与「允许联网」**同一处、同级呈现**。

### 1.2 目标领域模型

**领域归属**：权限模型（permission model）中的"能力轴"开关族。聚合根是**会话**
（`SessionUnit` / 会话级设置），不变式是"开关状态只有一份、判定只读那一份"。

- **能力轴**（能不能做）：沙箱档 × 联网开关。
- **审批轴**（要不要问人）：权限档预设里的 `Approval` 旋钮。本批不动。

「允许联网」是**会话级**的独立收窄开关（默认关），与「允许操作电脑」同级、同构、
并列。它**不是第五个权限模式**：模式决定沙箱档与审批档，联网开关只决定
`workspace_write` 这一档的沙箱效果表是否含 `Net`。

### 1.3 需要达到的效果（可验收）

| 会话权限档 | 沙箱 | 开关关 | 开关开 |
|---|---|---|---|
| `confirm` / `auto_high` | `workspace_write` | `web_search` → **deny**（`effect_not_allowed`，不开卡） | `web_search` → **allow，零审批卡** |
| `plan` | `read_only` | deny | **仍然 deny**（上游 `read_only` 永不含 `Net`） |
| `full` | `full_access` | allow（恒含 `Net`） | allow（开关在此档**无实际作用**，UI 如实说明） |
| 被委派面（子代理 / worker / teammate） | mandate `workspace_write` | deny | **仍然 deny**（`AllowNet` 恒 false） |

### 1.4 伪代码（判定与调用链的关键分支）

```text
// backend/tool/registry/permission_judge.go —— knobsFor（唯一改动的判据位）

knobsFor(ctx, sessionID, delegated):
  if delegated:
      sandbox, approval = mandate 派工单解析(...)
      return Env{Sandbox: sandbox, Approval: approval, AllowNet: false}   // 被委派面恒 false
  preset = PresetFor(modeFor(sessionID))                                 // 四模式 → 沙箱 + 审批
  return Env{
      Sandbox:  preset.Sandbox,
      Approval: preset.Approval,
      AllowNet: state.allowNet(sessionID),   // ←←← 本批唯一改动：硬编码 false → 读会话开关
  }

// 上游 defaultpolicy.Judge.Decide 的沙箱轴（**不改**）：
//   if !env.Sandbox.Allows(decl.Effect, env.AllowNet) → deny(ReasonEffectNotAllowed)
//   SandboxWorkspaceWrite.Effects(true)  = FSRead|FSWrite|Proc|Net
//   SandboxReadOnly.Effects(any)         = FSRead                 （永不含 Net）
//   SandboxFullAccess.Effects(any)       = AllEffects             （恒含 Net）
```

推论（**唯一一份推导，不在别处重述**）：

- `web_search` 的声明是 `Net + Routine`（上批已定）。
- `confirm/auto_high` 档：沙箱 `workspace_write`。开关关 → 效果表不含 `Net` → deny
  `effect_not_allowed`；开关开 → 含 `Net` → 审批轴 `all`/`high` 对 `Routine` +
  非状态变更的效果**不 ask** → allow、零卡。
- `plan` 档：沙箱 `read_only` → 效果表恒不含 `Net` → 开关开也 deny（**不得绕过**）。
- `full` 档：沙箱 `full_access` → 恒含 `Net` → 开关无实际作用。
- 被委派面：`AllowNet` 恒 false → 恒 deny、零卡。

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| 依赖倒置（读面注入） | 判定包（`backend/tool/registry`）不反向依赖 application；组合根注入 `AllowNetFor` 读面，未注入时回退本门会话槽（fail-closed=false）。 |
| 单一判据源（AGENTS.md §8） | 沙箱效果表只有上游一份；宿主不复制"哪些档能出网"的表。 |
| 契约先行的 wire 扩展 | hub policy op / 协议投影字段先定契约再落实现；旧后端缺字段时前端按"关"降级。 |
| 并列开关（同构复用） | 前端复用既有开关控件与 token，不新造控件；后端复用既有开关状态表机制。 |

### 1.6 需要改动的文件（分层清单）

**判定层（backend/tool/registry）**

- `registry_state.go`：`PermissionGate` 新增 `sessionAllowNet` / `AllowNetFor` 读面 /
  `SetAllowNetFor` / `AllowNetForSession`。
- `permission_judge.go`：`knobsFor` 主代理面 `AllowNet: state.allowNet(sessionID)`；
  新增 `allowNet` 读面helper。

**运行时端口层**

- `contract/ports.go`：`SetAllowNetFor(sessionID string, allow bool)`。
- `backend/engine/assemble/runtime_permission.go`、`internal/host/runtime_port.go`：转发。

**会话设置层（持久化）**

- `store/session_meta.go`：`PermissionAllowNet` 字段 + `SetPermissionAllowNet` /
  `PermissionAllowNet` 读面 + `Empty()` + 合并规则。
- `internal/host/sessionadapter/session_port.go`：`SessionPermissionAllowNet` /
  `SetSessionPermissionAllowNet`。
- `application/session/state/ports.go` / `runtime_slot.go`：`SessionSettingPort` 增两格；
  `SessionUnit.permissionAllowNet` + 读写面。

**权限档 owner（kernel/limit/profile）**

- `kernel/limit/profile/profile.go`：SettingStore / Units / View / Gate 四张窄口各加一格；
  `EffectiveAllowNet` / `PersistAllowNet` / `ReadAllowNet` / `ApplyStored` /
  `ApplyProfile` / `RestoreFor` / `SyncGateFor` / `SyncViewLocked` 带上联网位。

**应用层**

- `application/policy/switch.go`：`SetAllowNet` / `SetAllowNetFor` + 对应 deps。
- `application/assembly/session_permission_profile.go`、`service_assembler_applications.go`、
  `session_scope.go`、`service_assembler.go`：装配与转发。
- `application/session/viewstate/coordinator.go`、`application/session/query/runtime.go`：
  投影。

**协议与驱动**

- `contract/protocol/state.go`：`RuntimeState.AllowNet` / `SessionRuntime.AllowNet`。
- `contract/hub/policy.go`：`PolicyOpSetAllowNet` / `PolicyResult.AllowNet`。
- `driver/port/policy.go`、`driver/hubclient/policy.go`、`boot/sessiondapp/sessiond_policy_invocations.go`。

**GUI / 前端**

- `gui/bridge_policy.go`、`gui/driver_switches.go`、`headless/driver_actions.go`、
  `headless/dependencies.go`、`tui/driver_deps.go`。
- `gui/frontend/dist/permission-profile.js`：`netToggleAppliesTo` 纯函数。
- `gui/frontend/dist/app.js`：开关渲染与写回（**DOM 由 app.js 就地创建**，见 §2.3）。

**测试桩（接口面同批改完）**

- `gui/dependencies_test.go`、`gui/headless_ports_test.go`、`tui/tui_test.go`、
  `tui/queue_edit_test.go`、`application/assembly/integration/fakes_test.go`、
  `e2e/scenario/harness.go`。

## 2 调研依据与架构

### 2.1 上游条款摘要

```go
// vendor/github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy/vocab.go
func (m SandboxMode) Effects(netEnabled bool) Effect {
    switch m {
    case SandboxReadOnly:      return FSRead
    case SandboxWorkspaceWrite:
        effects := FSRead | FSWrite | Proc
        if netEnabled { effects |= Net }
        return effects
    case SandboxFullAccess:    return AllEffects
    default:                   return 0
    }
}
```

```go
// vendor/.../defaultpolicy/judge.go（沙箱轴，顺序在审批轴之前）
if !env.Sandbox.Allows(decl.Effect, env.AllowNet) {
    return deny(ReasonEffectNotAllowed)   // "effect_not_allowed"
}
```

即：**deny 早于 ask**。沙箱轴不通过时，`AllowNet` 开关打开与否都不会开卡——
「开关关 → deny（不是开卡）」这条语义由上游顺序天然保证，宿主不需要额外判据。

### 2.2 包级架构图

```mermaid
graph TD
    subgraph FE["gui/frontend/dist"]
        PP["permission-profile.js<br/>netToggleAppliesTo"]
        APP["app.js<br/>开关渲染 + 写回"]
    end
    subgraph GUI["gui / headless / tui"]
        BR["gui/bridge_policy.go<br/>SetAllowNet"]
        DRV["driver/hubclient/policy.go<br/>SetAllowNetFor"]
    end
    subgraph WIRE["契约层"]
        CH["contract/hub/policy.go<br/>PolicyOpSetAllowNet"]
        PT["contract/protocol/state.go<br/>AllowNet"]
        DP["driver/port/policy.go<br/>Switches.SetAllowNet"]
    end
    subgraph APP["application"]
        SW["application/policy/switch.go<br/>SetAllowNet / SetAllowNetFor"]
        KF["kernel/limit/profile<br/>EffectiveAllowNet / PersistAllowNet"]
        AS["application/assembly<br/>装配"]
    end
    subgraph BE["backend"]
        RT["backend/engine/assemble<br/>SetAllowNetFor"]
        PG["backend/tool/registry<br/>PermissionGate.sessionAllowNet<br/>knobsFor → AllowNet"]
    end
    UP["上游 defaultpolicy.Judge<br/>SandboxMode.Effects(netEnabled)"]

    APP --> BR
    DRV --> CH
    BR --> DP
    SW --> KF
    AS --> SW
    AS --> KF
    KF --> RT
    RT --> PG
    PG --> UP
    APP --> PT
    PT --> FE
    PP --> APP
    UP -. "唯一效果表" .-> FE
```

依赖方向保持单向：frontend → contract → application → backend → 上游。判定包不反向
依赖 application（读面注入）。

### 2.3 数据流 / 时序图

```mermaid
sequenceDiagram
    participant U as 用户
    participant FE as app.js（前端）
    participant B as gui/bridge_policy.go
    participant SW as application/policy.SwitchApplication
    participant KF as kernel/limit/profile.Deps
    participant ST as store/session_meta.go
    participant RT as backend/engine/assemble.Runtime
    participant PG as registry.PermissionGate
    participant J as defaultpolicy.Judge

    U->>FE: 拨动「允许联网」
    FE->>B: Bridge.SetAllowNet(true)
    B->>SW: SetAllowNet(true)
    SW->>ST: PersistAllowNet(sessionID, true)
    SW->>KF: SetUnitAllowNet / SetRuntimeAllowNet
    KF->>RT: SetAllowNetFor(sessionID, true)
    RT->>PG: permission.SetAllowNetFor(sessionID, true)
    SW->>KF: PublishProfile(...) → 快照 AllowNet
    FE->>FE: 重绘开关（生效值 = 回执）

    Note over PG,J: 之后的一次工具调用
    PG->>PG: knobsFor → AllowNet = allowNet(sessionID)
    PG->>J: Decide(web_search)
    J->>J: workspace_write.Effects(true) 含 Net → allow
    J-->>PG: allow（审批轴 Routine + 非状态变更 → 不 ask）
    Note over J: 零审批卡
```

**DOM 落点说明**：`gui/frontend/dist/index.html` 在本批**不可改动**（他人独占面），
因此「允许联网」开关由 `app.js` 在既有「允许操作电脑」`#perm-desktop-toggle` 之后
**就地创建**同构 DOM（同样的 `<label class="perm-desktop-toggle"><input type=checkbox
aria-label=…><span>…</span></label>` 结构、同样的 CSS token），**不新增 CSS 规则**、
不注册进 `elements` 白名单（该白名单要求 id 必须存在于 index.html，见
`element-registry.test.mjs`）。这是"复用既有开关控件"与"不碰他人独占文件"两条约束的交点。

## 3 现状与缺陷

| # | 现象 | 根因（文件:行） | 会红的用例 |
|---|---|---|---|
| D1 | `confirm` / `auto_high` 档下 `web_search` 恒被拒，开关开也没用 | `backend/tool/registry/permission_judge.go` 的 `knobsFor` 把 `AllowNet` **硬编码 false**（主代理面与 delegated 面各一处） | `TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite` |
| D2 | 宿主没有"会话级允许联网"这个状态可言（无处落盘、无处投影） | `backend/tool/registry/registry_state.go` 的 `PermissionGate` 只有 `sessionAllowDesktop` | `TestAllowNetDefaultsOffAndIsPerSession` |
| D3 | `plan` 档（`read_only`）可能因为开关被误放开出网 | 若宿主自行判断"开关开 = 放行"，就会绕过上游 `read_only` 永不含 `Net` 的事实 | `TestAllowNetSwitchCannotOpenPlanProfile` |
| D4 | 被委派面（子代理 / worker / teammate）可能被顺手放开出网 | delegated 分支若复用主代理面读面就会带出 `AllowNet=true` | `TestAllowNetSwitchNeverOpensDelegatedPlane` |
| D5 | `full` 档开关"看起来生效"其实无作用（恒含 `Net`） | 前端没有"是否生效"的如实口径 | `TestNetToggleAppliesToProfiles`（前端）、`TestAllowNetSwitchHasNoEffectUnderFullProfile` |
| D6 | 前后端没有"允许联网"的 wire 字段与 op | `contract/hub/policy.go` 无 `PolicyOpSetAllowNet`；`contract/protocol/state.go` 无 `AllowNet` | `TestPolicyOpSetAllowNetIsAccepted`、`TestRuntimeStateProjectsAllowNet` |

**缺陷 ↔ 用例对应**：D1→T1、D2→T2、D3→T3、D4→T4、D5→T5/T6、D6→T7/T8。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M0 | 设计说明（本文件）+ 红测 | 红测在实现前**失败**（§6 附命令原文） |
| M1 | 判定核心（registry_state / permission_judge） | T1–T4 转绿；`go build ./...` 通过 |
| M2 | 会话设置与 owner 链（store / sessionadapter / session state / kernel profile / application policy / assembly） | 投影用例 T8 转绿；`go test ./application/... ./kernel/... ./store/...` 通过 |
| M3 | 契约与驱动（hub op / port / hubclient / sessiondapp / gui / headless / tui） | T7 转绿；`go build -tags "gui,desktop,production" ./...` 通过 |
| M4 | 前端（permission-profile.js 纯函数 + app.js 并列开关） | T5/T6 转绿；`node --test gui/frontend/dist/*.test.mjs` 全绿 |
| M5 | 文档同步（arch / 各模块 README） | `git diff --check` 干净；README 索引与源码一致 |

未过验收门不进入下一里程碑。

### 4.2 新增测试设置

| 用例名 | 位置 | 钉住 |
|---|---|---|
| `TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite` | `backend/tool/registry/permission_net_switch_test.go`（新） | `workspace_write` 档开关开 → `web_search` allow 且**零审批卡** |
| `TestAllowNetSwitchDeniesWebSearchWhenOff` | 同上 | 开关关 → deny，reason = `effect_not_allowed`，零卡 |
| `TestAllowNetSwitchCannotOpenPlanProfile` | 同上 | `plan` 档开关开 → 仍 deny（`effect_not_allowed`） |
| `TestAllowNetSwitchNeverOpensDelegatedPlane` | 同上 | 被委派面开关开 → 仍 deny + 零卡 |
| `TestAllowNetSwitchHasNoEffectUnderFullProfile` | 同上 | `full` 档开关开/关都 allow |
| `TestAllowNetDefaultsOffAndIsPerSession` | 同上 | 默认 false；会话间不泄漏；写入面优先于注入面 |
| `TestPolicyOpSetAllowNetIsAccepted` | `contract/hub` | 新 op 通过 `PolicyParams.Validate()` |
| `TestRuntimeStateProjectsAllowNet` | `application/session/viewstate` 或既有投影用例 | 快照含 `allow_net` |
| `TestNetToggleAppliesToProfiles` | `gui/frontend/dist/permission-profile.test.mjs` | 前端"是否生效"口径：仅 `workspace_write` 档受影响；`full` 无作用；`plan` 不可用 |
| `TestAllowNetToggleRendersNextToDesktopToggle` | `gui/frontend/dist/permission-profile.test.mjs`（读源码断言） | 前端并列呈现：复用 `perm-desktop-toggle` 结构，`SetAllowNet` 写回 |

### 4.3 下游影响矩阵

| 面 | 生产者 | 消费者 | wire / 存储 | 前端 reducer | 测试 | 兼容 alias |
|---|---|---|---|---|---|---|
| hub policy op | `driver/hubclient` | `boot/sessiondapp` | `contract/hub.PolicyOpSetAllowNet = "switch.allow_net"` + `PolicyResult.AllowNet *bool` | — | `contract/hub`、sessiondapp | 无（新 op；旧驱动不发） |
| 端口 | `application/policy` | `gui` / `headless` / `tui` | `port.Switches.SetAllowNet(ctx, on)` | — | 各宿主 fake | 无 |
| 运行时端口 | `application/assembly` | `backend/engine/assemble` | `contract/ports.go SetAllowNetFor` | — | `fakes_test.go`、`harness.go` | 无 |
| 会话设置 | `internal/host/sessionadapter` | `kernel/limit/profile` | `store.SessionDisplayMeta.PermissionAllowNet`（json `permission_allow_net`） | — | store / sessionadapter | 无（新字段，旧 blob 无此键 = false） |
| 协议投影 | `application/session/viewstate` | GUI 前端 | `contract/protocol.RuntimeState.AllowNet`（json `allow_net`） | `app.js` 读 `runtime.allow_net` | `application/session/query` | **旧后端缺字段 → 前端按 false 降级**（`Boolean(runtime?.allow_net)`） |
| 判定 | `backend/tool/registry` | 上游 `defaultpolicy` | `defaultpolicy.Env.AllowNet` | — | `backend/tool/registry` | 无 |

**兼容口径**：

- 旧 blob 无 `permission_allow_net` 键 → 读成 false（默认关），**不报错**。
- 旧后端不下发 `allow_net` → 前端 `Boolean(undefined) === false`，开关显示为关；
  旧后端收到 `switch.allow_net` → `PolicyParams.Validate()` 报 unknown policy op（**显式失败**，
  不静默当关）。
- 旧驱动不发新 op → 宿主行为不变。

### 4.4 旧测试翻新清单

| 文件 | 动作 |
|---|---|
| `backend/tool/registry/permission_judge_test.go` | **保留**：`TestWebSearchNeedsNoApprovalUnderFullAccess` 的 `confirm` 档 deny 断言仍然成立（默认开关关）；补一句注释说明开关默认关。 |
| `backend/tool/registry/permission_profiles_test.go` | **保留**：桌面开关用例不受影响；新增联网开关同构用例（见 §4.2）。 |
| `application/policy/switch_external_test.go` | **改写**：`SwitchDeps` 新增联网相关字段后，`PublishProfile` 签名变化 → 逐个补参数。 |
| `gui/frontend/dist/permission-profile.test.mjs` | **改写**：补 `netToggleAppliesTo` 用例；既有 desktop 用例不改。 |

## 5 验证与保障

### 5.1 lint 与结构门禁

- `gofmt -l .` → 本批触碰的 Go 文件**无输出**。
- `go build ./...` / `go build -tags "gui,desktop,production" ./...` 通过。
- `go vet ./...` 通过。
- **单一实现门禁**：`grep -rn "AllowNet" backend/ application/ kernel/ contract/` 的命中处
  必须全部是「读开关 / 转发 / 投影 / 端口」；**不得**出现第二份"哪些档能出网"的表
  （唯一效果表在上游 `defaultpolicy`）。
- **开关状态唯一存放位置**：`PermissionGate.sessionAllowNet`（判定面唯一事实源）
  + 会话级设置 `store.SessionDisplayMeta.PermissionAllowNet`（持久化事实源）。
  前端**不持有**独立状态，只读快照投影。

### 5.2 性能

本批不引入热路径新开销：`allowNet(sessionID)` 是与 `allowDesktop(sessionID)` 同形的
一次 `RLock` + map 查找 + 一次注入读面调用，发生在**每次工具调用的 Env 解析里**
（已在 `knobsFor` 的既有开销内，无新增 IO、无新增分配）。

### 5.3 锁竞争

- `PermissionGate.mu`（`sync.RWMutex`）读写同 `sessionAllowDesktop`，不新增锁对象。
- `SessionUnit.mu` 写 `permissionAllowNet`，与 `permissionAllowDesktop` 同一把锁。
- **结构断言**：`TestAllowNetDefaultsOffAndIsPerSession` 覆盖"写入面优先于注入面"的读序。

### 5.4 数据竞争

- 判定面读写面：`state.mu.RLock` 取 reader → 释放 → 调用 reader（与 `allowDesktop` 同形，
  避免在持锁时回调外部代码）。
- `-race`：Linux CI 覆盖 `./...`；Windows 本地若 `CGO_ENABLED=0` **不得声称 race 已执行**。

### 5.5 上游接入口

| 新能力 | 谁消费 | 哪条用例证明消费发生 |
|---|---|---|
| 会话级联网开关 | `backend/tool/registry.knobsFor` → 上游 `Env.AllowNet` | `TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite`（行为从 deny 变 allow，即消费发生） |
| hub op | `boot/sessiondapp.applyPolicy` | `TestPolicyOpSetAllowNetIsAccepted` + sessiondapp 既有 op 用例 |
| 协议投影 | 前端 `renderPermissionControls` | `TestRuntimeStateProjectsAllowNet` + 前端渲染用例 |

### 5.6 反孤立门禁

- 新词表项 `switch.allow_net`：消费者 = `driver/hubclient`（发）+ `boot/sessiondapp`（收）。
- 新字段 `allow_net`：消费者 = 前端 `app.js`。
- 新方法 `SetAllowNetFor`：消费者 = `application/assembly`（经 `kernel/limit/profile` 的 Gate）。
- 新方法 `SetAllowNet`：消费者 = `gui/bridge_policy.go`、`headless/driver_actions.go`。
- 新纯函数 `netToggleAppliesTo`：消费者 = `app.js` + `permission-profile.test.mjs`。

## 6 红测复跑

| 缺陷 | 红测 → 期望 | 未转绿时的归属 |
|---|---|---|
| D1 | `TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite` → allow + 0 卡 | `backend/tool/registry`（`knobsFor` 未接开关） |
| D1' | `TestAllowNetSwitchDeniesWebSearchWhenOff` → deny + `effect_not_allowed` | `backend/tool/registry` |
| D3 | `TestAllowNetSwitchCannotOpenPlanProfile` → deny | `backend/tool/registry` |
| D4 | `TestAllowNetSwitchNeverOpensDelegatedPlane` → deny + 0 卡 | `backend/tool/registry`（delegated 分支） |
| D5 | `TestAllowNetSwitchHasNoEffectUnderFullProfile` → allow | `backend/tool/registry` |
| D2 | `TestAllowNetDefaultsOffAndIsPerSession` → 默认 false / 会话隔离 | `backend/tool/registry`（`registry_state.go`） |
| D6 | `TestPolicyOpSetAllowNetIsAccepted` → Validate 通过 | `contract/hub` |
| D6' | `TestRuntimeStateProjectsAllowNet` → 投影含 `allow_net` | `application/session/viewstate` + `contract/protocol` |
| D5' | `TestNetToggleAppliesToProfiles` / `TestAllowNetToggleRendersNextToDesktopToggle` | `gui/frontend/dist` |

**判定标准**：行为变正确（deny→allow / 字段出现 / op 被接受），**不是**放宽断言。

复跑命令（Windows PowerShell）：

```powershell
go test ./backend/tool/registry/... -run 'AllowNet' -count=1 -v
go test ./contract/... ./application/... -run 'AllowNet' -count=1 -v
node --test gui/frontend/dist/permission-profile.test.mjs
```
