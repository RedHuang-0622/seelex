# Seele 权限体系插件化（上游设计 + 更新方案）

状态：**设计（未实施）**　面向仓库：`github.com/RedHuang-0622/Seele`（本文件放在 Seelex 侧，作为上游提案）
下游消费者：Seelex（`docs/arch/permission-model-v2.md`）
决策日期：2026-11-22
触发：下游要做破坏性的权限替换（两旋钮 + 工具自带声明），发现上游只有一个"补丁式"接管点（`BitEnforcer`），无法干净地承载自定义判据，也没有可复用的合规测试。

---

## 0. 工程纪律（上游侧）

1. **只做加法**：本次全部为兼容性新增；既有 API 一个不删、一个不改签名。破坏性留给下游自己的迁移。
2. **默认行为逐字不变**：不接新钩子的装配，判定结果必须与今天完全一致（用同一批既有测试 + 新增兼容矩阵证明）。
3. **先红后绿**：每个新能力先写会失败的用例（例如"自定义 Policy 生效"在改动前必然红）。
4. **合规测试先行**：`Policy` 是对外契约，必须先有 conformance 套件（外部实现能自测），再有实现。
5. **废弃要有台账**：标注 `Deprecated` 的字段/接口，必须写清替代物与删除里程碑。
6. **结构化标记不可抹**：`ToolMeta.AlwaysAsk` 一旦置位，任何 Policy、配置、Hook 都不得把它降级为 allow。
7. **版本策略**：新增走 minor（建议 `v0.4.0`）；Deprecated 的删除排到下一个 major，且需先给出迁移指南。
8. **文档同步**：`tools/permission/README.md`、包注释、示例目录（`example_Implement/`）与 CHANGELOG 同步。

---

## 1. 灵感、模型与落地方式

### 1.1 灵感来源

| 来源 | 机制 | 抄什么 |
|---|---|---|
| Codex CLI | 判定输入极少：沙箱档 + 审批档 + 工具属性；框架不做命令语义分析 | 框架只做编排，判据交给宿主 |
| ZCode | 三态 + `deny > ask > allow` 聚合；模式；`alwaysAsk` 为**结构化标记**，Hook 与配置不可覆盖 | 聚合优先级 + 结构化 alwaysAsk |
| 本仓库现状 | `BitEnforcer` 只能"接管或交回"，不能组合、无处放 alwaysAsk、`full_access` 短路藏在 Checker 里 | 需要把"补丁点"升级为"策略插件" |

### 1.2 愿景

> 框架负责**编排与保障**（调用时机、审批通道、提权台账、错误语义、审计），
> 判据由宿主以 `Policy` 插件提供；框架内置的"主体 × 组 × 位 + 规则"降级为**默认插件**。

三条设计公理：

1. **一个调用一次判定**，判定是纯函数（无副作用），副作用（审批、审计）由框架在执行阶段做。
2. **可组合**：多个 Policy 可聚合，聚合规则固定为 `deny > ask > allow > pass`。
3. **可退出**：Policy 返回 `pass` 表示"我不判"，交回框架原有链路——这样"部分自定义"不需要 fork 框架。

### 1.3 需要达到的效果

1. 宿主可以**替换整套判据**，不碰框架源码、不依赖 `ok bool` 这种补丁语义。
2. 宿主可以**只接管一部分**（返回 `pass` 回落），与内置模型共存。
3. `AlwaysAsk` 成为**框架级不变量**：无论 Policy 怎么判，allow 都会被抬成 ask；只有 deny 能压过它。
4. 多个 Policy 可组合成链，结果确定、可测。
5. 外部实现有一套**合规测试**可自证（conformance suite）。
6. 旧装配（只配 `PermissionConfig` / 只挂 `BitEnforcer`）行为零变化。

### 1.4 伪代码

```go
// ── 新契约（tools/permission）────────────────────────────────
type Call struct {
    Subject   Subject
    SessionID string
    Tool      roottools.ToolMeta   // 含新增的 AlwaysAsk 与宿主的 Effect/Risk 声明位
    Name      string
    ArgsJSON  string
}

type Decision struct {
    Outcome Action // allow | ask | deny | pass
    Reason  string // 稳定小写码，供日志/审计（框架不解释）
}

type Policy interface {
    Decide(ctx context.Context, call Call) Decision
}

// 组合：deny > ask > allow > pass
func Chain(policies ...Policy) Policy

// ── 判定顺序（Gate.evaluate 新版本）─────────────────────────
func (g *Gate) evaluate(ctx, subject, name, meta, argsJSON) outcome {
    call := Call{Subject: subject, Tool: meta, Name: name, ArgsJSON: argsJSON}

    // 1) 策略插件
    if g.Policy != nil {
        d := g.Policy.Decide(ctx, call)
        switch d.Outcome {
        case ActionDeny:
            return outcomeDeny                    // deny 最硬，AlwaysAsk 也压不过
        case ActionAllow:
            if meta.AlwaysAsk { return outcomeAsk } // 结构化抬升：allow → ask
            return outcomeAllow
        case ActionAsk:
            return outcomeAsk
        case ActionPass:
            // 继续走旧链路
        }
    }

    // 2) 旧钩子（Deprecated 适配层，语义不变）
    if g.Enforcer != nil {
        if action, ok := g.Enforcer.Enforce(ctx, subject, meta, name, argsJSON); ok {
            if action == ActionAllow && meta.AlwaysAsk { return outcomeAsk }
            return outcomeOf(action)
        }
    }

    // 3) 控制类 root 限制（既有）
    if meta.Kind == roottools.ToolKindControl && subject != SubjectRoot {
        return outcomeInvisible
    }

    // 4) 内置模型（Checker）
    ...
}
```

要点：
- **`pass` 是插件化的关键**：没有它，"部分接管"只能靠 `ok=false` 这种隐式协议。
- **`AlwaysAsk` 抬升点有两处**（Policy 允许 与 Enforcer 允许），因为它们都是"可能放行"的入口；集中到一个 `lift(outcome, meta)` 函数里，避免第三处出现时漏加。
- **`full_access` 不再是全局短路**：它今天藏在 `Checker` 里（`if pc.mode == ModeFullAccess { ... }`），只对内置模型生效；新链路里，想"全放"就装一个返回 allow 的 Policy。文档必须写清这一点，否则宿主会以为 `Mode=full_access` 能跳过 Policy。

### 1.5 设计模式

| 模式 | 用在哪 | 解决什么 |
|---|---|---|
| **策略模式** | `Policy` 接口 | 判据可替换，框架不感知实现 |
| **责任链 + 固定聚合** | `Chain(...)` + `deny>ask>allow>pass` | 多策略可组合、结果确定 |
| **适配器** | `BitEnforcer` → `legacyEnforcerAdapter` | 旧实现不改一行即可继续工作 |
| **不变量守卫（Invariant）** | `meta.AlwaysAsk` 的抬升 | 结构化安全标记不可被任何插件抹掉 |
| **显式弃用（Deprecation）** | `PermissionConfig.Groups/Subjects/MissingBit/Rules` | 旧模型仍在但不鼓励新宿主使用 |
| **合规测试（Conformance）** | `permission/conformance` | 外部实现可自证满足契约 |

### 1.6 改动文件与 API 变更

| 文件 | 动作 |
|---|---|
| `tools/permission/policy.go`（新） | `Call` / `Decision` / `Policy` / `Chain` / `ActionPass` |
| `tools/permission/middleware.go` | `Gate` 增加 `Policy` 字段；`evaluate` 改为新顺序；`lift` 统一抬升 |
| `tools/permission/types.go` | `ToolMeta` 增加 `AlwaysAsk bool`；`PermissionConfig.Groups/Subjects/MissingBit/Rules` 标注 `Deprecated` |
| `tools/permission/legacy.go`（新） | `BitEnforcer` 弃用说明 + 适配器（保持旧签名） |
| `tools/permission/conformance/`（新） | 合规测试套件（对任意 `Policy` 实现跑同一批断言） |
| `tools/permission/policy_test.go`（新） | 优先序、pass 回落、AlwaysAsk 抬升、Chain 聚合 |
| `example_Implement/12_custom_policy/`（新） | 最小可运行示例（一个"只放行只读 + 高危必问"的策略） |
| `tools/permission/README.md`、根 `CHANGELOG` | 同步：插件化模型、弃用台账、版本说明 |

**API 兼容矩阵**

| 装配 | 今天 | 改动后 |
|---|---|---|
| `Checker` only | 内置模型判定 | 逐字不变 |
| `Enforcer` only | Enforcer 优先 | 逐字不变（`Enforcer==nil` 时 `Policy` 才生效） |
| `Policy` only | 不支持 | Policy 判；`pass` 时回落 → 无 Checker → allow |
| `Policy` + `Checker` | 不支持 | Policy 优先，`pass` 时用 Checker |
| `Policy` + `Enforcer` | 不支持 | Policy 优先，`pass` 时用 Enforcer |
| 全空 | allow | allow |

---

## 2. 架构与数据流

### 2.1 分层

```mermaid
flowchart TB
    subgraph HOST["宿主（如 Seelex / TUI / headless）"]
        P["Policy 实现<br/>（自带 Effect/Risk/沙箱判据）"]
        A["ApprovalHandler<br/>（人类/IM/脚本）"]
    end
    subgraph FRAME["Seele tools/permission（框架）"]
        G["Gate"]
        CH["Chain（聚合 deny>ask>allow>pass）"]
        LIFT["lift(meta.AlwaysAsk)"]
        LEG["legacy adapter<br/>（BitEnforcer）"]
        CK["Checker（内置模型：Mode/Groups/Subjects/Rules）"]
        AP["审批通道<br/>ApprovalRequest/Response"]
    end
    subgraph TOOLS["Seele tools"]
        REG["Registry / MetaMiddleware"]
        TH["ToolHandler"]
    end

    REG --> G
    G --> P
    G --> LIFT
    G --> LEG
    G --> CK
    G --> AP
    AP --> A
    P --> CH
    G -->|allow| TH
```

### 2.2 一次调用的数据流

```mermaid
sequenceDiagram
    autonumber
    participant R as Registry
    participant G as Gate
    participant P as Policy（宿主）
    participant L as lift(AlwaysAsk)
    participant C as Checker（内置）
    participant A as Approval

    R->>G: Decide(ctx, name, meta, args)
    G->>P: Decide(Call)
    P-->>G: allow / ask / deny / pass
    alt deny
        G-->>R: DenialError（不经审批）
    else allow
        G->>L: allow 是否被 AlwaysAsk 抬升
        L-->>G: allow | ask
        G-->>R: 放行 或 进入审批
    else ask
        G->>A: ApprovalRequest
        A-->>G: allow / deny
    else pass
        G->>C: DecideForMeta（旧链路）
        C-->>G: allow / ask / deny / invisible
    end
```

---

## 3. 现状与缺陷（每条给出会红的用例）

| # | 缺陷 | 现象 | 根因 | 红测（改动前必红） |
|---|---|---|---|---|
| **U-D1** | 接管是"补丁式"的 | `Enforcer` 只能返回 `(Action, ok)`；`ok=false` 才能交回，**无法表达"我不判这一条"的更细语义** | `BitEnforcer` 接口设计 | `TestPolicyCanPassAndFallBack`：写一个只判 `bash` 的策略，期望 `read_file` 回落给 Checker（今天无法表达） |
| **U-D2** | 无法组合多个判据 | 只能有一个 Enforcer；"宿主策略 + 团队策略"无法叠加 | 无 Chain | `TestChainAggregatesDenyOverAsk`：两个策略一个 ask 一个 deny，期望 deny（今天做不到） |
| **U-D3** | alwaysAsk 无处安放 | 结构化"必须问"只能由宿主 Enforcer 自己返回 ask；别的装配（不装 Enforcer）直接丢 | `ToolMeta` 没有该字段 | `TestAlwaysAskSurvivesAllow`：ToolMeta.AlwaysAsk=true 且 Policy 返回 allow → 期望 ask（今天编译不过） |
| **U-D4** | `full_access` 短路藏在 Checker | 宿主以为 `Mode=full_access` 会跳过一切；实际上它只影响内置模型 | `checker.go` 的 `if pc.mode == ModeFullAccess` | `TestFullAccessDoesNotBypassPolicy`：Mode=full_access + Policy=deny → 期望 deny（今天 Policy 不存在，无法测；改后必须是 deny） |
| **U-D5** | 外部实现没有合规测试 | 每个宿主自己猜语义（我们 Seelex 的适配器就是猜出来的） | 无 conformance | `TestConformanceSuiteExists`：套件对"故意返回非法 Outcome"的策略必须判定失败 |
| **U-D6** | 弃用没有台账 | `Groups/Subjects/Rules` 与 `BitEnforcer` 与两种新形状并存，无删除里程碑 | 无声明 | `TestDeprecatedSurfacesAreMarked`：反射/源码扫描确认这些符号带 `Deprecated:` 注释 |

---

## 4. 里程碑与测试

### 4.1 上游里程碑（先上游、后下游）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **U0 文档与红测** | 本文件落地到上游 `docs/`；写 U-D1…U-D6 六枚红测 | 六枚红，且失败原因是"能力不存在"而非编译噪音 |
| **U1 契约** | `policy.go`：`Call` / `Decision` / `ActionPass` / `Policy` / `Chain`；`ToolMeta.AlwaysAsk` | 契约单测全绿；`go vet` 干净 |
| **U2 接线** | `Gate.Policy` + `evaluate` 新顺序 + `lift` 统一抬升；旧路径行为不变 | 兼容矩阵六种装配全绿；既有 `permission` 包测试不改一行仍绿 |
| **U3 合规与示例** | `permission/conformance` 套件 + `example_Implement/12_custom_policy` | 套件能判出违规实现；示例 `go run` 可跑 |
| **U4 弃用与发布** | `BitEnforcer` 适配层 + `PermissionConfig.*` 标注 `Deprecated` + README/CHANGELOG + `v0.4.0` | 弃用台账齐；下游升级后行为不变 |

### 4.2 下游（Seelex）采纳顺序

1. 升依赖到 `v0.4.0`（本文件 §1.6 的兼容矩阵保证不破）。
2. 把 `judgeAdapter`（现在是 `BitEnforcer`）改成 `Policy` 实现——**一行接口替换**，判据不变。
3. 用 `ToolMeta.AlwaysAsk` 表达"不可抹掉的确认"，删掉 Enforcer 里的 alwaysAsk 分支。
4. 删掉 `PermissionConfig` 相关装配（`Checker=nil` 从"必需"变成"不传"）。
5. 在 Seelex 侧加一条跨仓钉子 `TestEnforcerPrecedenceOverChecker` 的继任者：`TestPolicyPrecedenceOverChecker`（Checker 永远 deny，Policy 允许 → 必须放行）。

### 4.3 测试设置

**A. 契约与行为（上游）**

1. `TestPolicyCanPassAndFallBack`（U-D1）
2. `TestChainAggregatesDenyOverAsk`（U-D2）+ `TestChainPassOnlyWhenAllPass`
3. `TestAlwaysAskSurvivesAllow`（U-D3）+ `TestAlwaysAskDoesNotOverrideDeny`
4. `TestFullAccessDoesNotBypassPolicy`（U-D4）
5. 兼容矩阵六种装配各一枚（`TestCompat*`）

**B. 合规套件（对外契约）**

`conformance.Run(t, newPolicy)` 断言：
- `Outcome` 必须是四个合法值之一；
- 同输入同输出（确定性）；
- 不 panic、不阻塞（给定 ctx 超时要能返回）；
- `alwaysAsk` 场景下 allow 被抬升、deny 不被降级；
- `pass` 只在"确实不判"时使用（由套件提供探针输入）。

**C. 性能与并发（上游）**

6. `BenchmarkEvaluateWithPolicy` / `BenchmarkEvaluateChain3`：目标 ≤1µs、0 alloc（判定是热路径）。
7. `TestPolicyConcurrentDeterministic`：100 goroutine × 100 次；配合 `-race`。
8. `TestGateHasNoSharedMutableState`：`Gate` 装配后只读（构造期可写，运行期无写）。

**D. 上游接入口（防"能力加了没人用"）**

9. `example_Implement/12_custom_policy` 必须在 CI 里 `go build`（示例即消费者）。
10. `TestConformanceSuiteIsUsedByExample`：示例的 Policy 跑一遍合规套件——证明套件与示例都被真实使用。
11. 下游 Seelex 的升级 PR 必须引用本文件的 §1.6 兼容矩阵，作为"上游能力确实被消费"的证据。

---

## 5. 验证与保障

| 项 | 命令 | 通过标准 |
|---|---|---|
| 格式/静态 | `gofmt -l .`、`go vet ./...` | 零输出 |
| 上游全量 | `go test ./... -count=1` | 全绿（含既有 `tools/permission` 全部用例） |
| 兼容 | `go test ./tools/permission/ -run TestCompat -count=1` | 六种装配全绿 |
| 合规 | `go test ./tools/permission/conformance/ -count=1` | 套件自身用例绿 |
| 性能 | `go test ./tools/permission/ -bench Evaluate -benchmem` | ≤1µs/op，0 alloc |
| 并发 | `go test -race ./tools/permission/ -count=1` | 无竞态；`GORACE=halt_on_error=1` |
| 下游接入 | Seelex 升级 PR 后跑 `go build ./... && go test ./backend/limit/policy/ ./backend/tool/registry/` | 全绿 |

---

## 6. 红测复跑（验证缺陷消失）

| 缺陷 | 复跑用例 | 期望 |
|---|---|---|
| U-D1 补丁式接管 | `TestPolicyCanPassAndFallBack` | 绿：`pass` 回落可用 |
| U-D2 无法组合 | `TestChainAggregatesDenyOverAsk` | 绿：deny 压过 ask |
| U-D3 alwaysAsk 无处安放 | `TestAlwaysAskSurvivesAllow` | 绿：allow 被抬升为 ask |
| U-D4 full_access 短路 | `TestFullAccessDoesNotBypassPolicy` | 绿：Policy 的 deny 不被 Mode 绕过 |
| U-D5 无合规测试 | `TestConformanceSuiteRejectsBadPolicy` | 绿：套件能判出违规实现 |
| U-D6 无弃用台账 | `TestDeprecatedSurfacesAreMarked` | 绿：源码扫描命中 `Deprecated:` |

复跑纪律：每条贴 `-v` 输出；未转绿写清"为什么 + 归到哪个里程碑"；禁止通过放宽断言转绿。

---

## 7. 与下游（Seelex）的关系

- Seelex 的 `permission-model-v2.md` 把"两旋钮 + 工具自带 `Effect/Risk/AlwaysAsk`"放在**宿主侧**，本文件只提供**承载它的框架形状**。两者是分层关系，不重复实现：
  - 上游：`Policy` 接口、聚合、结构化 `AlwaysAsk`、审批通道、合规套件；
  - 下游：`Judge` 的判据内容（沙箱档、审批档、路径包含、逃逸构造）。
- 本文件的 U1–U3 一旦发布，Seelex 侧的 `BitEnforcer` 适配器与"自己实现 alwaysAsk 抬升"都可以删除——这正是"从上游开始改动"的收益：删掉下游的重复实现。

---

## 8. 第二阶段：默认权限体系（D0–D4）

P1 只给"形状"；**没有默认体系的插件化等于把猜语义的成本推给每个宿主**（Seelex 今天就猜错了一次：把 `full_access` 当成全局短路）。所以第二阶段在上游提供一套**可直接用的默认体系**，落在 `tools/permission/defaultpolicy`。

### 8.1 默认体系的内容（两旋钮 + 工具事实）

```go
type SandboxMode string   // read_only | workspace_write | full_access
type ApprovalPolicy string // never | high | all   （三档：high 只在"严重度 ≥ Dangerous / 越界 / 目标不可知"时问）
type Risk string           // Routine | Dangerous | Irreversible
type Effect uint8          // FSRead | FSWrite | Proc | Net | Desktop

type Decl struct {
    Effect    Effect
    Risk      Risk
    AlwaysAsk bool     // 结构性：Allow 会被抬成 Ask
    PathArgs  []string // 调用期抽目标路径用（空 = 不碰文件）
}
```

**模式预设（上游唯一一份）**

| 模式 | Sandbox | Approval |
|---|---|---|
| `confirm`（变更前确认） | `workspace_write` | `all` |
| `auto_high`（自主编辑） | `workspace_write` | `high` |
| `plan`（计划模式） | `read_only` | `high` |
| `full`（完全访问） | `full_access` | `never` |

**默认沙箱能力表（Effect × SandboxMode）**

| Effect | read_only | workspace_write | full_access |
|---|---|---|---|
| `FSRead` | ✓ | ✓ | ✓ |
| `FSWrite` | ✗ | ✓（仅可写根内） | ✓ |
| `Proc` | ✗ | ✓ | ✓ |
| `Net` | ✗ | ✗（需显式开网络） | ✓ |
| `Desktop` | ✗ | ✗ | ✓ |

### 8.2 默认 Judge（唯一实现）

```go
func Judge(in Input) Decision {
    if !in.Declared { return Decision{Deny, "undeclared_tool"} }
    d := in.Decl

    // 沙箱轴
    if !in.Sandbox.Allows(d.Effect) { return Decision{Deny, "effect_not_allowed"} }
    if len(d.PathArgs) > 0 && !in.Roots.ContainsAll(in.Targets) {
        return Decision{Deny, "outside_roots"}
    }
    if in.Escapes { return Decision{Deny, "sandbox_escape"} }

    // 审批轴（deny > ask > allow，AlwaysAsk 只抬升不降级）
    if d.AlwaysAsk { return Decision{Ask, "always_ask"} }
    switch in.Approval {
    case ApprovalNever:
        return Decision{Allow, ""}
    case ApprovalHigh:
        if d.Risk >= Dangerous || in.OutsideRoots || in.Opaque {
            return Decision{Ask, "high_risk"}
        }
        return Decision{Allow, ""}
    default: // ApprovalAll
        if d.Effect.TouchesState() { return Decision{Ask, "state_change"} }
        return Decision{Allow, ""}
    }
}
```

### 8.3 第二阶段的验收门

| 里程碑 | 交付 | 验收门 |
|---|---|---|
| **D0** | 四个词表 + 沙箱能力表 + 模式预设表 | 词表封闭（未知值拒绝）；每个 Effect 位在能力表里有定义；四模式组合与文档表一致 |
| **D1** | `defaultpolicy.Judge` 纯函数 | 4 模式 × 6 类动作矩阵全绿；`grep -c "func Judge" == 1`；无锁（结构断言 `TestJudgeHasNoMutex`） |
| **D2** | 旧档位映射（`manual/edit/auto/full` → 四模式） | 映射逐条断言；旧值读入即重写 |
| **D3** | `cwd_gate` 下的"破坏性 + 逃逸构造"两张封闭清单 | 同一命令在 `strict` 与 `cwd_gate` 下判定不同；清单可枚举、可用例覆盖 |
| **D4** | 过 conformance + 一个最小宿主示例 + `v0.5.0` | 套件全绿；示例进 CI；benchmark ≤1µs/0 alloc；`-race` 干净 |

### 8.4 第二阶段为什么放上游

- 两旋钮 + Effect/Risk 是**通用**的（Codex/ZCode 同形），不是 Seelex 特有；
- 上游给默认值，任何宿主（TUI、headless、未来产品）不用再猜一遍；
- **下游只保留真正特有的部分**：每个工具是什么（`Decl` 内容）、mandate 语义、界面呈现。

这条分工写进 `permission-v2-program.md` §5：**上游定形状与默认值，下游只填"每个工具是什么"与"界面怎么呈现"。**
