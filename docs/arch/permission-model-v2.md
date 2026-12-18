# 权限模型 v2：两个旋钮 + 路由组自带判据

状态：**部分实施**（S0/S1 已实施；**S2 判定接线已实施**；**S3a 主体层 / 位运算 / 向量层已删除**：2026-11-22，三个本地 checkpoint commit；**S3b 规则表层 / TierVector / Checker 壳 / 提权归属读面已删除**：2026-11-22，四个本地 checkpoint commit；**S3c 角色权限面板（权限向量）全链已删除**：2026-11-22；S4 前端、S5 迁移未实施）　决策日期：2026-11-22
触发：用户裁决「就路由组直接决定权限判据，什么主体啊越复杂越出错。调研 zcode、codex 怎么做的，我们直接抄。当前的权限不是退役而是完全的删除然后替换，做出破坏性的更新。」

---

## 0. 工程纪律（本批的硬约束）

1. **契约先行**：先落 `contract/dto` 的封闭词表与值对象，再改实现；顺序不可倒置（AGENTS.md §9）。
2. **先红后绿**：每条缺陷先写一枚会红的用例，跑出失败证据，再改实现；不许改测试去迁就实现。
3. **单一实现**：同一判据只允许一处定义。交付必须列"删掉了哪些重复实现（文件:行 → 新唯一位置）"。
4. **按层删除**：删旧按 前端 → 桥 → application → contract → policy 的顺序，**每层删完立刻 `go build ./...`**；禁止"一次全删再修"。
5. **手术期只编译**：删除阶段只跑 `go build ./...` / `go build -tags im ./...` / `go build -tags "gui,desktop,production" ./...`；全量测试留到收尾。
6. **破坏性更新的迁移义务**：旧配置键忽略并**告警一次**；旧档位值做映射后重写；不许静默失效。release notes 必须写明这是破坏性变更。
7. **备份先于删除**：删任何文件前，把 `git diff` 与未跟踪文件备份到 `%TEMP%\seelex-perm-v2-backup\`（工作树大量未提交，删了没有 git 历史可救）。
8. **checkpoint commit（本批唯一例外）**：仅 S3（删旧）期间、每删完一层且编译通过后可打**本地** commit——只 `git add` 本批文件（禁止 `add -A`）、message 前缀 `chore(checkpoint): permission-v2 S3 <层名>`、**绝不 push**、不打 amend/rebase/reset --hard；打点必须登记 hash + 文件清单 + 当时编译状态。
9. **文档同步**：删模块必须同时修上级 README 与文档索引；被删能力的 README 整份删除，不留"规划中"。
10. **安全边界不靠文本**：任何"危险命令"判定都不得作为唯一防线（见 §1.3 与 §3 的 D3）。

---

## 1. 灵感来源、目标模型与落地方式

### 1.1 灵感来源

| 来源 | 机制 | 我们抄什么 |
|---|---|---|
| **Codex CLI** | 两个**独立**旋钮：`sandbox_mode`（只读 / 工作区写 / 全放）+ `approval_policy`（按需问 / 从不问）；网络默认关；`workspace-write` 下 `.git`/`.agents` 等受保护路径只读 | 两个旋钮、沙箱为界面、受保护路径、`never` 只关提问不拆边界。**我们把审批旋钮扩成三档**（`never/high/all`），否则"只在高危才问"无处表达 |
| **ZCode** | 判定恒为 `allow / ask / deny`；聚合优先级 `deny > ask > allow`；模式（plan/build/edit/yolo/guarded）；**结构性 `alwaysAsk`**（配置与 Hook 都抹不掉）；显式 deny 与计划禁令不可被 hook 放行 | 三态 + 优先级、模式化用户面、alwaysAsk 结构性标记、服务与协商分离 |
| **Grok Bot / Cursor**（形态） | 审批只出现在"要不要派活"与"判断类动作"，其余自动执行 | 审批点在委派面（已落地） |
| **Super-agent**（DeepSeek Harness） | Router 物理拔手、Worker 隔离上下文与目录、只向 Router 汇报、回传只回指针 | mandate 派工单、执行面零卡、指针回执（已落地） |

### 1.2 目标领域模型（愿景）

权限不再是一个"多维授权矩阵"，而是**一个函数 + 两个旋钮**：

```
             ┌──────────────┐
   工具 ────►│  工具自带声明  │  Effect / Risk / AlwaysAsk / PathArgs
             └──────┬───────┘
                    ▼
             ┌──────────────┐        ┌──────────────┐
             │   Judge      │◄───────│ 两个旋钮      │  Sandbox × Approval
             └──────┬───────┘        └──────────────┘
                    ▼
            allow / ask / deny
```

- **工具自带声明**：注册期只写**与旋钮一一对应的事实**——`Effect`（要什么沙箱能力，对应沙箱轴）+ `Risk`（后果多严重，对应审批轴），外加 `AlwaysAsk` 与 "哪几个入参是路径"（`PathArgs`）。**不写判定结论**，中央手写名字表消失。
- **调用期算"超没超工作空间"**：从 `PathArgs` 抽出实际目标，与当前任务的可写根（ProjectScope / worktree）比包含——不是声明出来的，也不是正则猜的。
- **两个旋钮**：`SandboxMode`（能碰什么）× `ApprovalPolicy`（从多严重开始问：`never / high / all`）。
- **委派面用 mandate**：派活时把两个旋钮钉进一张不可改的派工单，被委派者按单执行，越界被沙箱拒、零审批卡。
- 用户面只剩四个"模式"（= 两旋钮的预设）与两个并列的会话级能力开关：「允许操作电脑」与「允许联网」（两者默认关，不是第五个模式）。

### 1.3 需要达到的效果（验收口径）

1. **判定可一句话解释**：任意一次工具调用，都能只用"这工具属于哪族 + 你选的哪个模式"说清结果。
2. **删除即消失**：主体（root/sub/emp_*）账本、钥匙位、权限向量、`!tag`、档位预设表、高危 pattern 长名单、提权页面全部不存在。
3. **未声明的工具启动期报错**（fail-closed 且立即可见），不再靠测试兜底。
4. **执行面零审批卡**：被委派者（subagent/teammate/worker）永远不产生给用户的卡，越界只回一行结构化理由。
5. **alwaysAsk 不可绕过**：配置、Hook、模式切换都盖不掉（含"完全访问"模式）。
6. **安全不靠读命令**：强沙箱下只判"是否越界"；弱沙箱（`cwd_gate`）下的文本清单是**显式标注的临时兜底**。
7. **工具面与判定同源**：列工具与判工具读同一份声明，不再两套。
8. **前端目录由注册面生成**：不再手抄"工具→组"。

### 1.4 声明：注册期填什么，调用期算什么

**先回答"4 个字段是不是太多"：是。** 收敛成 **3 个静态字段 + 1 个调用期推导**，且每个静态字段都只对应一个旋钮——声明只写**事实**，不写**结论**。

#### 注册期（每个工具一次，跟着工具走）

| 字段 | 取值 | 对应哪个旋钮 |
|---|---|---|
| `Effect` | 位掩码：`FSRead / FSWrite / Proc / Net / Desktop` | **沙箱轴**（这族操作沙箱允不允许） |
| `Risk` | `Routine / Dangerous / Irreversible` | **审批轴**（后果多严重） |
| `AlwaysAsk` | bool | 旁注：即使审批=never 也要问一次（不可逆/对外） |
| `PathArgs` | 入参里哪几个字段是路径（可空） | 不参与判定，只让调用期能抽出目标 |

```go
r.Register("read_file",      Decl{Effect: FSRead,  Risk: Routine,   PathArgs: []string{"path"}})
r.Register("write_file",     Decl{Effect: FSWrite, Risk: Routine,   PathArgs: []string{"path"}})
r.Register("bash",           Decl{Effect: Proc,    Risk: Dangerous})                   // 目标不可知
r.Register("web_search",     Decl{Effect: Net,     Risk: Routine})
r.Register("computer_click", Decl{Effect: Desktop, Risk: Dangerous})
r.Register("im_send",        Decl{Effect: Net,     Risk: Irreversible, AlwaysAsk: true})

// 未声明的工具：启动期报错（不是运行期静默降级）
```

#### 调用期（每次调用算一次）

```go
targets := extractPaths(decl.PathArgs, args)   // 复用 path_gate 的 pathGateTargets
outside := !scope.Roots.ContainsAll(targets)   // 与"当前任务的可写根"对比
opaque  := len(decl.PathArgs) == 0 && decl.Effect&(FSWrite|Proc) != 0
```

#### "是否超出工作空间"不该由声明回答

- ❌ **让 agent 自述**"我要写外面"：模型可以不说，也可以说谎。
- ❌ **用正则匹配命令/入参**：`sh -c`、编码、变量拼接全能绕（D3 就是这条的代价）。
- ✅ **工具在调用期报出它实际作用的路径，中间件与"当前任务的可写根"做包含判断**。这套机器**已经存在**：`backend/tool/registry/path_gate.go` 的 `pathGateTargets`（登记"哪个工具的哪个入参是路径"）+ `backend/limit/gate/project_scope.go`（当前根）。v2 只把那张表并进 `Decl.PathArgs`，让**路径门与权限门读同一份**，不再各写一张。
- **目标不可知的工具**（`bash`：入参是一整串命令）：不猜。要么沙箱物理围住（`strict`），要么按 `Risk=Dangerous` 走审批——这就是弱沙箱档下"高危"的真实来源。

#### 审批旋钮取三档（不是两档）

四个模式里"自主编辑"与"变更前确认"的差别不是"问不问"，而是"**从多严重开始问**"：

| `Approval` | 含义 | 用在哪 |
|---|---|---|
| `never` | 一次不问 | 完全访问；被委派面 mandate |
| `high` | 只在 `Dangerous` / `Irreversible` / **超出可写根** / 目标不可知时问 | 自主编辑 |
| `all` | 只要会改状态（写 / 执行 / 桌面）就问 | 变更前确认 |

#### 判定期：两个旋钮各判一轴

```go
func Judge(c Call) Verdict {                    // Verdict = Allow | Ask | Deny
    if !c.Declared { return Deny }              // 兜底（正常应启动期就失败）
    d := c.Decl

    // ── 沙箱轴：这族操作允不允许 ──
    if !c.Sandbox.Allows(d.Effect) { return Deny }        // 只读档不许写；工作区档不许桌面/出网
    if len(d.PathArgs) > 0 && !c.Roots.ContainsAll(c.Targets) { return Deny }
    escapes := c.EscapesSandbox()                          // 子壳/解释器/下载即执行

    // ── 审批轴：要不要问 ──
    if d.AlwaysAsk { return Ask }                          // 结构性标记，盖过 never
    switch c.Approval {
    case Never:
        return Allow
    case High:
        if d.Risk >= Dangerous || c.OutsideRoots || escapes || c.Opaque {
            return Ask
        }
        return Allow
    default: // All
        if d.Effect.TouchesState() { return Ask }
        return Allow
    }
}

// ── 委派期：不可变派工单 ─────────────────────────────────────
mandate := Mandate{
    Sandbox:  WorkspaceWrite,
    Approval: Never,                 // 执行面没有人类
    Roots:    []string{worktree},
    Deadline: now.Add(2 * time.Hour),
}
// 被委派者的一切判定 = Judge(Decl, mandate)；永不 Ask（AlwaysAsk 也只回拒绝理由）
```

**父子封顶（2026-12-07 用户裁决）**：被委派者的 mandate 还要按**父会话**封一次。

> "子代理派发这个权限要看父亲是什么样的，如果是 dot 那么肯定是全权受理的；如果是
> worker agent 派出来的，那么需要小于等于父代理。"
> "子代理必须 0 卡，即越权直接否决不用上报，**派出的工单下面审批挡位直接干掉不用，
> 跟着权限档来**，然后解耦的东西直接不抽象出来一个共用函数。"

口径（判定面与留痕面各算各的，一致性靠测试钉）：

| | 父是主会话 / Dot master（root 主体） | 父是 worker agent（被委派面再派一层） |
|---|---|---|
| 上限来源 | 父自己的**权限档**（`PermissionGate.modeFor` 那一份唯一读面） | 父自己收到的那条上限（继承，`delegatedPlane.ParentCap`） |
| 上限值 | 四模式 id：`confirm/auto_high/plan/full` | 同上（空 = 不设上限） |
| 落地 | `PresetFor(档)` → 沙箱取 `stricter(请求, preset.Sandbox)`（更严者胜）、审批取 `preset.Approval` | 同左 |
| 常规路径 | 主会话按口径全权（`full` → `full_access × never`）→ 上限是**恒等**，逐字不变 | — |

- **上限只搬权限档**（`parent_cap` 一格，四模式 id；各层原样搬运不解读）。`ParseMode`
  解出来的闭集之外的值（含旧档位名 `manual/edit/auto`——那归 `MigrateLegacyTier`）
  **fail-closed 到 `confirm`**：一次拼写错误不得静默放宽子代理。空串 = 不设上限。
- **审批不再是独立旋钮**：`DelegatedMandateAudit` 只返回沙箱一格（`mandate_sandbox`），
  会话首事件不再落 `approval_policy`。审批取父档预设里的那一格，而它的**处置永远是
  拒**：Judge 的 `ask` 由 `delegatedDenyAsk` 折成 `deny`（越权直接否决，不上报）。
  父档 `confirm/plan/auto_high` 的子代理若把危险调用默默放行，就是替父会话偷偷批了
  ——所以这一位必须保住。
- 判定面（`knobsFor`）、留痕面（`DelegatedMandateAudit`）、工具面
  （`ToolFaceForContext`）**各算各的，不抽共用函数**（用户裁决）；三者一致由
  `permission_judge_test.go` 的 `TestDelegatedPlaneParentCapClampsMandate` 钉住。

**委派点跟着权限档走，不再结构性 AlwaysAsk（2026-12-17 用户裁决）**：委派点
（`session_spawn` / `job_send`）也是"子代理派发"的一部分，用户裁决的口径是
"子代理派发权限要看父亲：如果是 dot 那么肯定全权受理；如果是 worker agent 派出来的，
那么需要小于等于父代理"、"子代理必须 0 卡，越权直接否决不用上报……跟着权限档来"。
因此声明表里委派点保留 `Effect: FSWrite|Proc`、`Risk: Dangerous`，但**去掉
`AlwaysAsk: true`**：

| 会话权限档 / 父档 | session_spawn / job_send 的判定 | 说明 |
|---|---|---|
| `full` | allow，零审批卡 | 父全权 ⇒ 子全权（Dot / 主会话常规路径） |
| `confirm` / `auto_high` | ask（confirm 触碰状态；auto_high 因 Dangerous/目标不可知） | 最保守且自洽：委派仍要人点头 |
| `plan` | deny（read_only 沙箱） | 不派生 |
| 被委派面（父档封顶 confirm/auto_high/plan） | Judge ask → `delegatedDenyAsk` 折成 **deny**（`AccessRefusal`，零卡） | 子不得替父会话偷偷批 |
| 被委派面（父档全权 / 不设上限） | allow，零审批卡 | worker ≤ 父时父全权则子全权 |

`AlwaysAsk` 只保留给真正对外 / 不可逆 / 本地控制面动作（`im_send`、`memory_delete`、
`dot_*`、`dot_dispatch_workers` 等），`full` 下仍必须开卡问一次；
`policy.DelegationAskTools` 随之更名为 `policy.DelegationTools`（纯识别名单，
判定只读声明表）。测试：`TestDelegationPointsFollowSessionProfile`、
`TestAlwaysAskToolsStillAskUnderFullAccess`、`TestDelegatedPlaneParentCapClampsMandate`。

**出网搜索不再结构性询问（2026-12-18 用户裁决）**：裁决原文是"web_search 本质不用 ask"。
`web_search` 的声明去掉 `AlwaysAsk: true`，只保留 `Effect: Net` + `Risk: Routine`——
它是**只读检索**（读公开信息），不是对外投递、也不是不可逆动作；真正撤不回来的是
"已经发出去"，那是 `im_send` 一类工具的性质。裁决后 `AlwaysAsk` 的准入收紧为
"**这一步有没有对外或不可逆的后果**"，出网本身只由**沙箱轴**表达：

| 会话权限档 | `web_search` 的判定 | 说明 |
|---|---|---|
| `full` | **allow，零审批卡** | `full_access` 含 `Net`，审批档 `never` |
| `confirm` / `auto_high`（开关关） | **deny**（`effect_not_allowed`） | `workspace_write` 不含 `Net`——**沙箱轴拒绝，不是开卡** |
| `confirm` / `auto_high`（开关开） | **allow，零审批卡** | 会话级「允许联网」开关打开后 `workspace_write.Effects(true)` 含 `Net`；`web_search` 为 `Net + Routine`，审批轴不 ask |
| `plan` | **deny**（`effect_not_allowed`） | `read_only` 永不含 `Net`，开关开也不得绕过 |
| 被委派面（子代理 / 员工） | **deny**（`effect_not_allowed`），零审批卡 | mandate 沙箱上限 `workspace_write`，delegated 分支 `AllowNet` 恒 false |

**会话级「允许联网」开关（2026-12-18）**：与「允许操作电脑」并列、同构的会话级能力开关，
默认关；它不改变权限模式，只把会话取值经 `PermissionGate.AllowNetFor` 送给上游
`defaultpolicy.Env.AllowNet`。沙箱效果表仍只有上游 `SandboxMode.Effects(netEnabled)` 一份
（宿主不复制"哪些档能出网"的表）。持久化字段 `store.SessionDisplayMeta.PermissionAllowNet`
（json `permission_allow_net`，旧 blob 缺键 = false），hub op `switch.allow_net`（旧板收到
显式报 unknown policy op），协议投影 `RuntimeState.AllowNet` / `SessionRuntime.AllowNet`
（json `allow_net`，旧后端缺字段时前端 `Boolean(undefined) === false` 降级为关）。
测试：`TestAllowNetSwitchLetsWebSearchPassInWorkspaceWrite`、
`TestAllowNetSwitchDeniesWebSearchWhenOff`、`TestAllowNetSwitchCannotOpenPlanProfile`、
`TestAllowNetSwitchNeverOpensDelegatedPlane`、`TestAllowNetSwitchHasNoEffectUnderFullProfile`、
`TestAllowNetDefaultsOffAndIsPerSession`、`TestRuntimeStateProjectsAllowNet`。设计说明见
[`docs/2026-12-18-allow-net-switch/plan.md`](../2026-12-18-allow-net-switch/plan.md)。

迁移口径与受影响的下游（broker 自动放行、卡片提案链、full 与非 full 的差异）见
[`docs/2026-12-18-web-search-no-approval/plan.md`](../2026-12-18-web-search-no-approval/plan.md)。
旧配置 `permission.rules`（含 `config/seele.yaml` 里那条 `web_search`）**早已被忽略**、
不参与判定（权限 v2 S3b 删除规则层），因此**没有任何配置能让它恢复成"每次必问"**——
要恢复只能改声明表。测试：`TestWebSearchNeedsNoApprovalUnderFullAccess`、
`TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess`。

**与 Codex 的一处刻意偏离**：Codex 的 `never` 表示"一次都不问"；我们让 `AlwaysAsk` 在 `never` 下仍然问一次——因为弱沙箱档还不够强，不能把不可逆/对外动作完全交给边界。等 `strict` 沙箱普及后，这条退回 Codex 语义。

这条偏离只针对**真正不可逆 / 对外投递 / 本地控制面**的动作；只读检索类工具
（`web_search`，2026-12-18 裁决起）不声明 `AlwaysAsk`，在 `full` 档按 Codex 语义直接放行。

### 1.5 采用的设计模式

| 模式 | 用在哪 | 解决什么 |
|---|---|---|
| **值对象 + 封闭词表** | `SandboxMode` / `ApprovalPolicy` / `Risk` / `Effect` / `Verdict` | 未知值显式拒绝，杜绝"字符串漂移" |
| **声明式注册（表驱动）** | 工具自带 `Decl`，替代 `DefaultPermissionGroupList` 的 84 条手写 Match；`Effect` 只对沙箱轴、`Risk` 只对审批轴 | 消除第二事实源，且每个字段都能被一个旋钮直接消费 |
| **策略模式** | 四个"模式"只是两旋钮的组合，`Judge` 不变 | 用户面可换、判据不繁殖 |
| **装饰器/中间件** | `Middleware` 包装每个工具 handler，前置 `Judge` | 判定入口唯一，工具实现无感知 |
| **不可变契约** | `Mandate` 是值对象，派发时快照，执行期只读 | 委派边界不可被下游改写 |
| **Fail-closed 默认** | 未声明工具、未知词表、缺沙箱能力 | 配置缺失时收窄而非放宽 |
| **端口与适配器** | 沙箱 `Provider`（native / AppContainer / bwrap / seatbelt） | 判定与平台强制解耦 |
| **派生而非复制** | 前端"工具→组"目录从注册面生成 | 两端永不分叉 |

### 1.6 需要改动的文件（分层，不含里程碑）

| 层 | 文件 | 动作 |
|---|---|---|
| 契约 | `contract/dto/permission.go` | **删除**：词表（`SandboxMode/ApprovalPolicy/Risk/Effect/Decl`）由上游 P2 的 `tools/permission/defaultpolicy` 提供，下游不再自建 |
| 契约 | `contract/dto/permission_model.go`（新） | 只放下游特有：`Mandate`（派工单）+ 旧档位→上游模式的映射表 |
| 契约 | `contract/dto/sandbox.go` | 补网络策略与可写根取值（`SandboxMode` 归一交给上游） |
| 判定 | `backend/limit/policy/judge.go`（新） | 下游只做**接线**：调上游 `defaultpolicy.Judge` + 注入 Effect/Risk 声明与可写根（不重复实现判据） |
| 判定 | `backend/limit/policy/effects.go`（新） | 只放"沙箱档 → 允许 Effect"的下游补充（上游已有默认表时这里留空或直接引用） |
| 判定 | `backend/limit/policy/policy.go` | 删 `DefaultPermissionGroupList` / `DefaultPermissionSubjects` / `RoutePermissionGroup` |
| 判定 | `backend/limit/policy/tiers.go`、`vector.go` | 删 |
| 判定 | `backend/limit/policy/policy_shell.go` | 留"逃逸构造 + 破坏性"两张清单 + 只读免问白名单；删 `PermissionRulesForShell` |
| 判定 | `backend/limit/policy/tool_meta.go`、`execution_class.go` | 并入 `Effect`（取代组默认 + 8 条例外表） |
| 判定 | `backend/limit/policy/mandate.go` | 改为 `Mandate` 值对象 + 被委派面判定 |
| 执行 | `backend/tool/registry/permission_enforce.go` | 改为调 `Judge`；删主体分支与提权路径 |
| 执行 | `backend/tool/registry/permission_policy.go` | 删 classFor / callVector / ToolFaceForSubject / 员工主体解析 |
| 执行 | `backend/tool/registry/permission_worker_gate.go` | 保留 `AccessRefusal`；删 `workerVerdict` 的位判定 |
| 执行 | `backend/tool/registry/registry_state.go` | `Middleware` 接入 `Judge`；删 checker/tier 状态 |
| 注册面 | 85 个 `RegisterTool` 调用点 + 18 个 `DeclaredToolMeta` 点 | 补 `Decl`（**按包聚合**：同包同族共用一条） |
| 装配 | `backend/engine/assemble/runtime_tools.go` | 前端目录改为从注册面生成 |
| 装配 | `boot/sessiondapp/permission.go` | 删"强制追加委派 ask 规则"（改由 `AlwaysAsk` 表达） |
| 应用 | `application/policy/application.go` | 只留模式读写 + 迁移告警 |
| 桥 | `gui/bridge_policy.go` | 删 `PermissionRoles` / `PermissionVector` / 角色权限写面；留模式读写 |
| 配置 | `config/seele.yaml`、`internal/bootseed/assets/config/seele.yaml` | 键换成 `agent.sandbox` / `agent.approval`；旧键声明忽略 |
| 前端 | `permission-tier.js` → `permission-profile.js` | 四模式单选（非升序） |
| 前端 | `role-settings.js`、`tool-permission-icon.js` | 删权限格子面板；图标按新组集合 |
| 前端 | `app.js`、`snapshot-shape.js` | 芯片渲染新目录；目录由后端下发 |
| 测试 | `backend/tool/registry/*_test.go`（10 个）、`backend/limit/policy/*_test.go`、`test/permission_config_test.go`、前端 3 个 `.test.mjs` | 见 §4.3 |

---

## 2. 调研依据（外部资料索引）

### 2.1 外部条款摘要

- Codex CLI：`--sandbox`（`read-only` / `workspace-write` / `danger-full-access`）与 `--ask-for-approval`（`on-request` / `never`；`untrusted` 已退役、`on-failure` 为弃用别名、`granular` 分类勾选）；网络默认关，`workspace-write` 下 `.git`/`.agents`/`.codex`/`.aws` 受保护；`--full-auto` = `on-request` + `workspace-write`；`--yolo` 两者全开。
- ZCode：三态 `allow/ask/deny` 与 `deny > ask > allow` 聚合；模式 `plan/build/edit/yolo/guarded`；`alwaysAsk` 为结构化标记（Hook 与配置不可覆盖）；显式 deny、Plan 写入禁令、工具契约硬限制不可被 hook allow 绕过；`PermissionService`（同步策略）与 `PermissionBroker`（异步协商）分离。参见 `zcode.z.ai/docs/safety-confirm` 与仓库 `apps/zcode-cli/docs/usage/05-permissions.md`、`docs/design/v2/permission-broker.md`。
- 形态与权限的完整对比：`docs/research/2026-11-21-grokbot-frontend-and-permissions.md`。

### 2.2 目标架构（包级）

```mermaid
flowchart TB
    subgraph FE["gui/frontend/dist（原生 JS）"]
        CHIP["permission-profile.js<br/>四模式单选"]
        ICON["tool-permission-icon.js<br/>工具→组图标"]
        APPJ["app.js<br/>芯片/面板接线"]
    end

    subgraph BR["gui（Wails 桥）"]
        BP["bridge_policy.go<br/>SetPermissionProfile / 目录读数"]
    end

    subgraph APP["application/"]
        POL["policy/application.go<br/>模式读写 + 旧值迁移告警"]
        SESS["session/<br/>会话级设置持久化"]
    end

    subgraph CT["contract/dto（零依赖契约）"]
        DTO["SandboxMode · ApprovalPolicy · Risk<br/>Effect · Decl · Mandate"]
    end

    subgraph POLP["backend/limit/policy（判据）"]
        GRP["effects.go<br/>Effect 位掩码 + 沙箱允许表"]
        JUDGE["judge.go<br/>Judge 唯一实现"]
        TXT["policy_shell.go<br/>逃逸构造 / 破坏性清单<br/>只读免问白名单"]
    end

    subgraph REG["backend/tool/registry（执行门）"]
        MW["Middleware<br/>前置 Judge"]
        REF["AccessRefusal<br/>被委派面结构化拒绝"]
    end

    subgraph SBX["backend/limit/{sandbox,gate}"]
        PROV["Provider<br/>native / AppContainer / bwrap / seatbelt"]
        SCOPE["ProjectScope · cwd gate · 可写根"]
    end

    subgraph TOOLS["backend/tool/* 与 boot/sessiondapp（注册面）"]
        REGI["RegisterTool(name, Decl{Effect,Risk,AlwaysAsk,PathArgs})"]
    end

    subgraph BOOT["boot/sessiondapp（装配）"]
        ASM["sessiond_assembly.go<br/>装配 registry + 沙箱 + 判据"]
        SUB["subsession_spawn.go<br/>派发时构造 Mandate"]
    end

    CHIP -->|invoke| BP --> POL --> SESS
    SESS -->|快照 runtime.*| APPJ --> CHIP
    BP -->|目录读数| ICON
    REGI -->|Decl| GRP
    GRP --> JUDGE
    DTO --- GRP
    JUDGE --> MW
    TXT --> JUDGE
    SCOPE --> JUDGE
    PROV --> MW
    MW -->|Allow| TOOLS
    MW -->|Deny| REF
    MW -->|Ask| BR
    ASM --- REG
    SUB -->|Mandate| REG
```

### 2.3 一次工具调用的数据流（含包边界）

```mermaid
sequenceDiagram
    autonumber
    participant AG as Agent 回合<br/>(backend/engine/assemble)
    participant MW as registry.Middleware
    participant J as policy.Judge
    participant T as policy 文本兜底<br/>(policy_shell)
    participant SB as sandbox/gate
    participant H as 工具 handler<br/>(backend/tool/*)
    participant BR as gui 桥 / IM
    participant U as 用户

    AG->>MW: 调用 tool(name, args)
    MW->>MW: 取 Decl（注册期声明）+ 当前 Mandate/模式
    MW->>J: Judge(Decl, Sandbox, Approval, Paths)
    J->>T: 仅 cwd_gate 档：查"破坏性/逃逸构造"
    T-->>J: Dangerous / 越界 / 无命中
    J->>SB: 需要时校验可写根、网络、桌面能力
    SB-->>J: 是否越界
    alt Allow
        J-->>MW: Allow
        MW->>H: 执行
        H-->>AG: 结果
    else Deny
        J-->>MW: Deny
        MW-->>AG: AccessRefusal（被委派面）<br/>或框架拒绝（主代理）
    else Ask
        J-->>MW: Ask
        MW->>BR: 审批请求（仅主代理面）
        BR->>U: 卡（判断类动作）
        U-->>BR: allow / deny
        BR-->>MW: 结论
        MW->>H: 执行 或 拒绝
    end
```

要点：**判定只发生在一个地方**（`registry.Middleware` → `policy.Judge`）；工具实现、沙箱与前端都不自己做权限判断；被委派面（任何 mandate）不存在 Ask 分支。


---

### 2.4 上游 Seele 的接入改动（是否要改、改哪些）

**结论：可以零改动接入。** 依据是 Seele v0.3.6 `tools/permission` 的 `Gate.evaluate` 顺序：

```
Enforcer.Enforce(...) → （ok=false 时）control-kind 的 root 检查 → Checker
```

`BitEnforcer` 是现成的挂载点：只要 `Enforce` 返回 `ok=true`，框架**不再看 Checker、也不再做 control-kind 的 root 限制**。所以 v2 的接法是：

```go
gate := &permission.Gate{
    Checker:           nil,                  // 位检查不再使用
    Enforcer:          judgeAdapter{},       // 我们的 Judge，永远返回 ok=true
    Approval:          approvalHandler,      // Ask 分支仍用框架的审批通道
    DenyWithoutPrompt: true,                 // 拒绝直接返回英文错误，不弹提权页
}
registry.Use(gate.Middleware())
```

**责任转移（必须写进上游与本地 README）**：一旦 Enforcer 接管，框架**不再**替我们做"control 类工具仅 root 可路由"与位检查；这部分语义全部由 `Effect/Risk/AlwaysAsk` 承担。不写清的话，后人会以为框架还在兜底。

**必须改的上游：无。** 但"只能补丁式接管"这件事本身值得上游修，因此另出了一份上游提案：
[`seele-permission-pluggable.md`](seele-permission-pluggable.md)——把 `BitEnforcer` 升级为 `Policy` 插件契约（`allow/ask/deny/pass` + `Chain` 聚合）、把 `AlwaysAsk` 提升为框架级不变量、并附合规测试套件与 U0–U4 上游里程碑。本文件只依赖它的结论：

| # | 上游改动 | 对本文件的影响 |
|---|---|---|
| U1 | `tools.ToolMeta` 增加 `AlwaysAsk` | 我们的 `AlwaysAsk` 从"只有本宿主 Enforcer 认"变成"框架级不可抹"，其它宿主自动继承 |
| U2 | `BitEnforcer` → `Policy`（旧名保留适配） | 我们的 `Judge` 从"补丁适配器"变成"一等策略"，可返回 `pass` 实现部分接管 |
| U3 | `PermissionConfig.Groups/Subjects/Rules` 标 `Deprecated` | 旧模型不再被新宿主误用；我们删旧层时上游不会反过来拉回 |

上游未发布前，本文件按"零改动接入"推进（`Enforcer` + `Checker=nil`），**不阻塞**；U1–U3 落地后再把适配器换成 `Policy`，只改一行接口与一处 `AlwaysAsk` 表达。

**确认可复用、无需改**：`Gate` 允许 `Checker == nil`（源码 `if g.Checker == nil { return outcomeAllow }`）；`ApprovalRequest / ApprovalResponse / ApproveOption / ElevationEvent` 原样复用（Ask 分支与审计台账）；`MetaMiddleware / ToolHandler / ErrPermissionDenied / ErrToolNotVisible` 原样复用；上游 `bench_test.go` 已有基准，我们的 Judge 基准放 Seelex 侧。

**升级路径**：U1 是纯增量字段（`omitempty`），可先发 Seele 小版本、Seelex 再升依赖；U2/U3 是别名与标注，不破坏编译。

**需要钉住的跨仓契约**：如果上游将来把 `evaluate` 改成"Checker 优先"，我们的接管会静默失效。因此 Seelex 侧必须加一条契约测试 `TestEnforcerPrecedenceOverChecker`——构造一个 **Checker 永远返回 deny** 的 Gate，断言我们的 Enforcer 仍能让 allow 通过。这条测试就是"Enforcer 优先"这条隐含约定的钉子。

---

## 3. 现状：在哪、长什么样、有什么缺陷、怎么用测试证明
### 3.1 现状结构

**五张词表并立**

| 词表 | 取值 | 位置 |
|---|---|---|
| 路由组（9） | `ro / rw / rw_session / rw_desktop / ctl / adm / bash / sched`（`ssh` 已删） | `policy.go` `DefaultPermissionGroupList` |
| 位 | r=4 / w=2 / x=1 | 同上（`Mode`）与 `DefaultPermissionSubjects` |
| 主体 | `root / sub / emp_ro / emp_rw` + 每人 `emp_<角色>` | `DefaultPermissionSubjects` + 装配期分配 |
| 档位（4） | `manual / edit / auto / full` | `tiers.go` `tierPresets`（**档位就是向量预设**） |
| 规则 | 按工具名 ask/deny + bash pattern | `policy_shell.go` `PermissionRulesForShell` |

**判定链**：工具名 →（LMRW glob）→ 组 → 组要的位 → 主体/档位持有的位 → `Enforce` 三态 → 规则层兜底 → `ExecutionClass` 决定是否走沙箱。

**路由**：一张手写有序表，Match 里 84 条工具名；最后命中者胜。四个消费方：`DeclaredToolMeta`、`Enforce`、`groupExecutionClasses`（另有 8 条例外）、前端 `tool_permission_groups`。唯一校验是 `test/tool_meta_declaration_test.go`。

### 3.2 缺陷清单（每条都给"能证明它"的用例）

| # | 缺陷 | 现象 | 根因位置 | 验证用例（应先红） |
|---|---|---|---|---|
| **D1** | **档位与向量是同一件事** | 用户以为四档管"要不要问"，实际管"给哪几族钥匙"；`full` 下仍会被规则层 ask 拦，"全权"名不副实 | `tiers.go` 文件头自述"档位就是向量预设" | `TestTierAndVectorAreTheSameThing`：同一工具在 `full` 档仍返回 Ask（规则层兜底），证明档位不是唯一权威 |
| **D2** | **两套权威互相覆盖** | 角色显式向量优先于档位：用户切档不生效，且没有提示 | `callVector` 的 root 分支：`RolePermissionVector` 先于 `TierCells` | `TestTierSwitchIgnoredWhenRoleVectorExists`：设显式向量后把档切到 full，某高危动作仍 Ask |
| **D3** | **高危靠文本黑名单，可绕** | `bash -c "rm -rf /"`、`ls; rm -rf /`、`curl … \| sh` 均绕过 pattern | `policy_shell.go` 的 bash pattern 列表 | `TestHighRiskBypassViaSubshell`：把危险命令包进 `bash -c` 后判定变为 Allow |
| **D4** | **组是能力/风险/资源混合体** | `ro` 同组内既有读文件、截屏、联网搜索；风险差一个数量级，只能靠例外表补 | `DefaultPermissionGroupList` 的 `ro` Match 27 条 + `toolClassOverrides` 8 条 | `TestGroupConflatesRisk`：同一组内两个工具在"自主确认"下应一问一不问，现状只能同判 |
| **D5** | **中央名字表与注册面不一致** | 新工具忘了加 Match → 运行期静默降级为 ask/deny，只有测试能抓 | `policy.go` Match 手抄；校验仅 `test/tool_meta_declaration_test.go` | `TestUndeclaredToolFailsOnlyInTests`：运行期构造未分封工具调用，进程照常启动（应启动即报错） |
| **D6** | **提权页把人类放回执行面** | root 侧位缺仍弹选择页（sudo 口令）；被委派面已改 deny，但 root 路径留着两套语义 | `Enforce` 的 Ask 分支 + `approval` broker | `TestRootOutOfPlaneStillPrompts`：root 调位外工具时仍产生审批请求 |
| **D7** | **工具面与判定是两套读法** | `ToolFaceForSubject` 用位覆盖判断"面上有没有"，`Enforce` 另算一次；两者条目缺失时语义相反 | `permission_policy.go` 两个函数 | `TestFaceAndEnforceDisagree`：构造主体条目缺失，`ToolFace` 返回 true 而 `Enforce` 返回 deny |
| **D8** | **弱沙箱下"沙箱内全权"不成立** | `cwd_gate` 只改工作目录，命令仍可写根外、可出网；此时 mandate "全权"名不副实 | `sandbox/manager.go`：`cwd_gate` 用 native provider | `TestCwdGateAllowsWriteOutsideRoot`：`cwd_gate` 下 bash 写根外路径成功（证明边界不在） |
| **D9** | **`rw_session` 语义夹缝** | "会话写"既不算项目写也不算执行，档位/主体表里各写一份，压缩上下文这类动作归属摇摆 | `policy.go` 组表 + `tiers.go` 四档 | `TestSessionWriteGroupAmbiguity`：同一工具在 manual 与 full 下归属组表现不一致 |
| **D10** | **前端目录手抄第二份** | 工具→组目录由后端"生成"但依赖手写 Match，名字漂移时图标错、面板错 | `runtime_tools.go` + `tool-permission-icon.js` | `TestFrontendGroupCatalogDrifts`：注册一个新工具后目录里没有它 |

> 这 10 条里 D3/D5/D7/D8 是"用户能感知的真缺陷"（绕权限、静默降级、两套判定、沙箱没围住）；D1/D2/D4/D9 是"设计债"（能跑但说不清）；D6/D10 是"语义债"。

### 3.3 缺陷与用例的对应关系

- 每条缺陷一枚红测，全部放在**新增** `backend/limit/policy/judge_contract_test.go`（契约与判定）或就近包，命名 `Test<缺陷号>_<现象>`，便于 `-run 'TestD[0-9]'` 一次跑出全部。
- 红测的断言必须是**行为**（判定结果 / 是否弹卡 / 是否启动失败），不是"代码里有没有某个字符串"。

---

## 4. 里程碑与测试设置

> 本文件的里程碑是**第三阶段（下游 Seelex）**。前两阶段（P1 上游机制、P2 默认体系）见
> [`permission-v2-program.md`](permission-v2-program.md) 与 [`seele-permission-pluggable.md`](seele-permission-pluggable.md)。

### 4.1 里程碑（S 系列；每步都有验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **S0 契约切换** | `SandboxMode` / `ApprovalPolicy`（三档）/ `Risk` / `Effect` / `Decl` / `Mandate` 落 `contract/dto`；四模式预设表；旧档位→新模式映射表；旧配置键"忽略并告警"的读取口径 | 契约测试：词表封闭（未知值拒绝）、映射表覆盖四个旧档、**每个 Effect 位都在沙箱允许表里有定义** |
| **S1 路由重构** | 删中央 Match 表；工具注册自带 `Decl`（按包聚合）；未声明启动期报错；`toolClassOverrides` 与 `ToolKindForGroup` 删除；前端目录由注册面生成 | `TestUndeclaredToolFailsAtStartup` 绿；`TestEveryRegisteredToolHasDecl` 绿；全量 `go build` 三种 tag 绿 |
| **S2 判定接线** | `Judge` 唯一实现；`deny>ask>allow`；`AlwaysAsk` 三条不可绕过用例；两旋钮矩阵 | §4.2 的 4×6 矩阵全绿；`grep -c "func Judge"` == 1 |
| **S3 删旧**（✅ S3a/S3b；档位键读面留 S4） | 按 §0.4 分层删：主体层 → 位 → 向量 → 档位 → 规则表 → 提权面；每层编译 + checkpoint | 每层 `go build ./...` 绿；删除台账（文件:行 → 新位置）齐；`grep` 关键词零命中 |
| **S4 前端 + 档位→模式** | 四模式单选（`confirm` / `auto_high` / `plan` / `full`，显示顺序**非升序**：plan 排在 auto_high 之后，因为 plan 的读更宽、写更严）+「允许操作电脑」收窄开关 + 计划模式产品入口；档位层（`DefaultPermissionTiers`、`SetPermissionTier` 写面、`switch.permission_tier` 桥面、前端档位芯片）整体替换为 profile；旧档位值只留**读时映射**（`defaultpolicy.MigrateLegacyTier`） | `node --test` 全绿；wiring 守卫绿；真机点选四模式行为与 §4.2 矩阵一致；旧档位会话读出新模式且不回写错误值 |
| **S5 文档与迁移** | `agent-permission-subjects.md` 整份替换；README/release notes 破坏性说明；旧配置告警实测；读到的旧档位值写回 profile | 文档链接检查；用旧配置启动一次，确认"忽略 + 告警一次" |

> **Desktop 与「允许操作电脑」的边界（S4 必读）**：上游沙箱允许表里 `workspace_write` 只含
> `FSRead|FSWrite|Proc`，`Desktop` **只有 `full_access` 才含**。因此"允许操作电脑"不是第五个
> profile，而是作用在模式之上的**收窄开关**：关掉时宿主在 Judge 之前把 `Effect&Desktop != 0`
> 的调用直接拒绝（与 `delegatedDenyAsk` 同层，属宿主策略，不改上游判定）。四个 profile 始终
> 是上游 `AllModes()` 的四项，下游不得自造第五个名字。
>
> **Net 与「允许联网」的边界（2026-12-18）**：Net 不是宿主自己拦的——宿主只把会话级开关
> 送进上游 `Env.AllowNet`，由 `SandboxMode.Effects(netEnabled)` 决定谁含 `Net`：
> `read_only` 永不含、`workspace_write` 仅在开关开时含、`full_access` 恒含。开关**默认关**，
> 按会话持久化（`permission_allow_net`），hub op 为 `switch.allow_net`，快照投影字段为
> `allow_net`；被委派面 `AllowNet` 恒 false。它同样不是第五个 profile，宿主不复制效果表。

### 4.2 新增测试设置

**A. 判定矩阵（核心，4 模式 × 6 类动作）**

| 动作（Effect/Risk） | 变更前确认 | 自主编辑 | 计划模式 | 完全访问 |
|---|---|---|---|---|
| `FSRead` / Routine | allow | allow | allow | allow |
| `FSWrite` / Routine（根内） | ask | allow | deny | allow |
| `FSWrite` / Routine（**根外**） | ask | **ask** | deny | **ask** |
| `Proc` / Routine（安全命令） | ask | allow | deny | allow |
| `Proc` / Dangerous（弱沙箱下的高危） | ask | **ask** | deny | **ask**(AlwaysAsk) |
| `Desktop` / Dangerous | ask | ask | deny | allow |
| `Net` / Irreversible（对外，AlwaysAsk） | ask | ask | deny | **ask** |

**B. 结构断言（不测行为但防漂移）**

1. `Judge` 只有一处定义。
2. 每个注册工具都有 `Decl`；没有 `Decl` 的工具在**启动期**报错（不是测试期）。
3. `Effect` 位掩码封闭：每个位都在"沙箱档 × 允许 Effect"表里有定义；`Risk` 只有三个取值。
4. `AlwaysAsk` 的三条绕过路径（配置、Hook、模式切换）各一枚用例。
5. 被委派面（任意 mandate）任何调用都**不产生审批请求**（沿用既有 `TestDelegatedExecutionPlaneHasNoHumanApproval` 的思路）。

**C. 沙箱强度相关**

6. `cwd_gate` 下破坏性命令 → `Risk=Dangerous`；`strict` 下同样命令 → 只看越界（`TestRiskDependsOnSandboxStrength`）。
7. 逃逸构造（子壳/解释器/下载即执行）在**任何**档位都判越界。
8. 网络默认关：不显式开启时，`network` 组一律 deny。

**D. 迁移**

9. 旧 `manual/edit/auto/full` → 四模式映射逐条断言。
10. 旧 `permission.subjects` / `permission.rules` 键：读取时忽略、告警恰好一次、不影响判定。

### 4.3 旧测试用例翻新清单

| 旧文件 | 处理 | 说明 |
|---|---|---|
| `backend/tool/registry/permission_tiers_test.go`（350 行） | **删** ✅ S2 | 档位概念消失；其中"full 覆盖全部组"的意图迁到 §4.2 A 的矩阵 |
| `backend/tool/registry/permission_vector_test.go`（375） | **删** ✅ S2 | 向量消失；"并发不互相污染"的意图迁成"并发 mandate 判定无共享状态" |
| `backend/tool/registry/permission_subject_test.go`（411） | **删** ✅ S2 | 主体类消失；"位缺直接拒绝"迁成"被委派面越界 → AccessRefusal" |
| `backend/tool/registry/permission_employee_binding_test.go`（76） | **删** ✅ S2 | 员工主体消失 |
| `backend/tool/registry/permission_employee_grant_test.go`（234） | **删** ✅ S2 | 逐格授权消失 |
| `backend/tool/registry/permission_face_test.go`（183） | **删** ✅ S2（该文件此前已随 SSH 退场） | face/ssh 已随 SSH 删除退场 |
| `backend/tool/registry/permission_teammate_test.go`（124） | **改写** ✅ S2（删除旧用例；意图迁入 `permission_judge_test.go` 的被委派面用例） | "越权走提权页" → "mandate 内 allow / 外 AccessRefusal" |
| `backend/tool/registry/permission_inherit_test.go`（169） | **改写** ✅ S2（同上：mandate / 零卡 / 宿主模式无关） | 继承档语义改为两旋钮 + mandate 地板（当前已改过一次，v2 再收口） |
| `backend/tool/registry/permission_framework_gate_test.go`（280） | **改写** ✅ S2（删 subject/位用例；ask 通道与 deny 口径迁入新矩阵文件） | 只留 judge 三态与 alwaysAsk；删 subject/位相关用例 |
| `backend/tool/registry/permission_delegation_ask_test.go`（248） | **保留 + 升级** ✅ S2（语义迁入 `TestDelegationPointsAskThroughAlwaysAsk`，实现改为 `AlwaysAsk`）；**2026-12-17 再修订**为 `TestDelegationPointsFollowSessionProfile` + `TestAlwaysAskToolsStillAskUnderFullAccess`（见 §7） | 委派点改为跟着权限档走，AlwaysAsk 只留对外/不可逆动作 |
| `backend/tool/registry/permission_mandate_test.go`（228） | **保留 + 改写** ✅ S2（两旋钮 mandate 用例在 `permission_judge_test.go`） | mandate 从"组名单"改为 `Sandbox/Approval` 两旋钮 |
| `backend/tool/registry/permission_sched_group_test.go`（151） | **保留 + 改断言** ✅ S2（组判定消失：`scheduled_task_manage` 的放行并入被委派面用例） | sched 仍存在；组数实测为 **8**（`ro/rw/rw_session/rw_desktop/ctl/sched/adm/bash`，`ssh` 退役后 9→8），不是早期设想的 6。进一步收敛属**路由组重构**独立批次（需先定哪一族合并、对应工具图标与审查口径），S4 不擅自删有效组 |
| `backend/tool/registry/permission_session_test.go` / `_isolation_test.go` / `_state_test.go` | **保留** ✅ S2 仍绿 | 测的是会话隔离与门状态，只改构造入参 |
| `backend/limit/policy/policy_test.go`（`TestGroupTableShape`） | **改写** ⏳ S3 | 组表结构从"9 组 + Match"变"Effect 允许表 + 注册面声明" |
| `backend/limit/policy/mandate_test.go` | **改写** ⏳ S3 | 判据表换成两旋钮 |
| `backend/limit/policy/permission_inherit/vector/tier` 相关（若存在同包副本） | **删** | 与 registry 侧重复，只留一处 |
| `test/permission_config_test.go` | **改写** ✅ S2 部分（删 root 逐工具表/bash 白名单用例；被委派面改按 mandate 断言；配置键换代与告警留 S5） | 配置键换代；加"旧键忽略 + 告警一次"断言 |
| `test/tool_meta_declaration_test.go` | **升级** ⏳ S5（S1 已落地启动期校验，测试作为双保险保留） | 从"测试期扫未分封"改为"启动期必定失败"的守门（保留测试作为双保险） |
| `gui/frontend/dist/role-settings.test.mjs` | **删** ✅ S3c | 角色权限面板退场（同批删 `role-permission-board.test.mjs`） |
| `gui/frontend/dist/permission-tier.test.mjs` | **改写** ✅ S4b | 已改名 `permission-profile.test.mjs`；断言四模式**不是**升序、互斥 |
| `gui/frontend/dist/tool-permission-icon.test.mjs` | **改写** ✅ S4b | 图标按**当前 8 组**逐一钉住（含"旧 ssh 组不得残留"）；收敛到更少组留给路由组重构批次 |
| `gui/dot_wiring_test.go`、`test/driver_ports_grade_test.go` | **保留 + 同步** ✅ S3c（端口台账 12→2 方法） | 桥方法与端口台账跟着删改 |

### 4.4 成本估算（实测标定）

基准：2026-11-22 完成的四个子代理批次实测合计 **104M token / 693 次调用 / 1.7 小时**（单次调用均价 11–20 万）。

| 阶段 | 预计 token |
|---|---|
| S0 契约切换 | 10–18M |
| S1 路由重构（按包聚合声明） | 50–90M（逐点写 80–140M） |
| S2 判定接线 + 矩阵 | 20–35M |
| S3 删旧 | 90–160M |
| S4 前端 | 15–30M |
| S5 文档与迁移 | 10–15M |
| **合计** | **≈195–350M（中位 ~270M）** |

省钱三条：按包聚合声明、手术期只编译、按层删除并每层编译。

---

#### 4.3.1 S2 实测记录（2026-11-22）

接线：`backend/tool/registry/permission_judge.go` 把 `permission.Gate.Policy` 设为
`defaultpolicy.Judge{Decl: RegistryState.ToolDecl, Env: ...}`，`Enforcer` 置 nil；
被委派面再套 `delegatedDenyAsk`（ask → deny，理由码原样保留）。用例全部经**真实
registry**（`NewRegistryState` + `Registry.Dispatch`），见
`backend/tool/registry/permission_judge_test.go`。

四模式实测（主代理面；`ask` 表示开了一张卡并被审批处理器拒绝）：

| 动作 | 变更前确认 | 自主编辑 | 计划模式 | 完全访问 |
|---|---|---|---|---|
| FSRead / Routine（根内） | allow | allow | allow | allow |
| FSWrite / Routine（根内） | ask | allow | deny | allow |
| FSWrite / Routine（根外） | deny | deny | deny | deny |
| Proc / Routine（目标不可知） | ask | ask | deny | allow |
| Proc / Dangerous（命令） | ask | ask | deny | allow |
| Desktop / Dangerous | deny | deny | deny | allow |
| Net / Irreversible（AlwaysAsk） | deny | deny | deny | **ask** |

与 §4.2 表格的差异（**实现事实**，不修订预期值）：

- **根外写一律 deny**：`ProjectScope` 仍是写工具的真实边界（解析失败即 `Escapes`），
  `full_access` 只放宽判定沙箱，不放宽项目作用域；
- **Desktop / Net 在非 full 模式默认是 deny**：`workspace_write` 的 Effect 表不含它们；
  「允许操作电脑」与「允许联网」已是会话级产品开关（均不是第五个模式，见 §1.3 语义表）：
  桌面开关只影响 `full` 档下的 Desktop 效果；联网开关默认关、只影响 `confirm/auto_high`
  的 `workspace_write`（`plan` 永不可联网、`full` 恒可联网，被委派面恒 false）；
- **Proc 的 Routine 行在自主编辑是 ask**：命令目标不可知（`Opaque`），自主编辑选的是
  "编辑自治、执行先问"，与设计表的 "allow" 不同；
- **危险命令（destructive）不再硬 deny**：它只把 Risk 抬到 Dangerous（弱沙箱），
  因此在 `confirm/auto_high` 是 ask、在 `full`/mandate 是 allow。旧的"任何档位硬拦"
  来自已退场的规则层（S3 删除）；`Escapes`（子壳 / 解释器 / 下载即执行）仍在**任何**
  模式 deny。这是 S2 的已知安全缺口，见 §6 的 D3/D8 复跑结论，需在 S3 决定是否把
  destructive 并入宿主 `Escapes`。

被委派面（sub / emp_* / 继承档）：`Sandbox=workspace_write`、`Approval=never`、
`Roots=worktree`；沙箱内读写执行放行，根外 / Desktop / Net / AlwaysAsk / 逃逸一律
`AccessRefusal`，批准卡数量恒为 0。`ctl` 类工具不再由**判定**拒绝（声明只剩
Effect/Risk），能力面收窄由 `tools.Policy` 的可见性投影承担。

## 5. 验证与保障（lint / 性能 / 并发 / 上游接入口 / 反孤立）

### 5.1 lint 与结构门禁

| 门禁 | 命令 | 通过标准 |
|---|---|---|
| 格式 | `gofmt -l .` | 只剩 `vendor/`、`tmp/`、`_scratch/`、`.tmp/` 等历史噪声；本批文件零输出 |
| 静态检查 | `go vet ./...` | 零输出 |
| 文件预算 | `go test ./contract/ -run TestBM001FileSizeBudget` | 新文件 ≤500 行；超额文件先拆 |
| 依赖边 | `go test ./contract/ -run 'TestBM00[234]'` | backend 不 import application、middle 不 import backend |
| 工具声明 | `go test ./test/ -run 'TestEveryRegisteredToolDeclaresGroups\|TestRegistrationScannerSeesEveryFamily'` | 全绿（v2 后从"测试期扫"升级为"启动期必失败 + 测试双保险"） |
| 前端端口核对 | `python scripts/check_gui_ports.py` | 零未对齐 |
| 前端单测 | `node --test gui/frontend/dist/*.test.mjs` | 全绿（含被改写的 profile/icon 用例） |

### 5.2 性能测试（Judge 是热路径）

判定发生在**每一次工具调用**上，必须是常数级、零分配。

| 基准 | 场景 | 目标 |
|---|---|---|
| `BenchmarkJudgeReadOnly` | `read` 组，无路径校验 | ≤1µs/op，0 alloc |
| `BenchmarkJudgeWriteWithRoots` | `write` 组 + 10 个可写根的前缀匹配 | ≤2µs/op，≤1 alloc |
| `BenchmarkJudgeExecCwdGate` | `exec` 组 + 文本兜底扫描（10 条逃逸/破坏 pattern） | ≤5µs/op，≤1 alloc |
| `BenchmarkJudgeParallel` | `RunParallel`，与 5.3 共用 | 吞吐随核数线性，无锁争用退化 |

读数落 `docs/devlog/`，基线写进报告；若超目标，先在报告里说明原因再继续。

### 5.3 锁竞争

- **设计约束**：`Judge` 是纯函数，**不允许持有任何锁**；Effect 允许表与模式预设表在装配期构建、之后只读。
- 结构断言：`TestJudgeHasNoMutex`——扫描 `judge.go` 与 `effects.go`，出现 `sync.Mutex` / `sync.RWMutex` 即失败。
- 并发行为：`TestJudgeConcurrentConsistency`——100 goroutine × 100 次，同一输入必须得到同一判定，结果集合只含一个值。
- 若将来必须缓存（例如路径规范化），只允许 `atomic.Value` + 不可变快照，并用 `BenchmarkJudgeParallel` 对照证明无退化。

### 5.4 数据竞争

| 项 | 做法 |
|---|---|
| 命令 | `go test -race ./backend/limit/policy/ ./backend/tool/registry/ ./backend/engine/assemble/ -count=1`；CI Linux 加 `GORACE=halt_on_error=1` |
| 竞态面 1 | `Mandate` 必须是**值对象**：派发时快照、按值传递；用例 `TestMandateIsCopiedNotShared`（派发方改自己的副本，子会话读到的不变） |
| 竞态面 2 | Effect 允许表与工具目录快照：构建后只读；用例 `TestEffectTableImmutableAfterAssembly` |
| 竞态面 3 | 派发 × 判定并发：`TestDispatchAndJudgeConcurrently`（100 次派发 × 每派发 10 次判定） |
| 说明 | Windows 本地 `CGO_ENABLED=0` 时**不得声称 race 已跑**（AGENTS.md §5），报告里如实标注 |

### 5.5 上游接入口（防"能力更新了但被孤立"）

这一节是本设计文档的**验收核心**：每一项新能力都必须有一条用例证明"它在链路里真的被消费"。

| 接入口 | 用例 | 断言（否则视为孤立） |
|---|---|---|
| 工具注册面 → 工具目录 | `TestToolCatalogIncludesDeclaredTools` | 每个注册工具都能在 `runtime.tool_permission_catalog` 里查到，且带着自己的 `Effect`/`Risk` |
| 目录 → 前端图标 | `tool-permission-icon.test.mjs` | 6 组都有图标；未知组回退不崩 |
| 模式写入 → 快照读回 | `bridge_policy_test.go` | `SetPermissionProfile` 后快照的 `runtime.permission_profile` 等于写入值；重启后读回一致 |
| 快照 → 前端芯片 | `permission-profile.test.mjs` | 芯片按后端下发的四模式渲染；不自己枚举 |
| 装配 → Middleware 真挂 Judge | `TestSessionAssemblyWiresJudge` | 构造真实装配，调用一个工具，**探针断言 Judge 被调用一次且其结果被使用**（Allow 才执行、Deny 不执行） |
| 配置 → 装配 | `test/permission_config_test.go` | `seele.yaml` 新键被读到并生效；旧键忽略且告警恰好一次 |
| 旧值迁移 | `TestPermissionTierMigrationApplied` | 旧 `manual/edit/auto/full` 会话设置被映射成新值并写回 |
| 委派面 → mandate | `TestDelegatedPlaneUsesMandate` | 子会话判定读的是派发时的 `Mandate`，不是宿主模式（改宿主模式不影响已派发的子会话） |
| 端到端 | `SEELEX_DOT_IM_DEMO=1 go test ./test/ -run TestDotIMWorkbenchDemo` | 切模式后同一命令行为变化（真机、真进程） |

### 5.6 反孤立门禁（结构性，长期有效）

- **正向台账**：为每个新词表项建"消费者台账"——5 个 Effect 位、4 个模式、3 个 Risk，每项必须在代码里有非测试消费者。用例 `TestEveryEffectHasConsumer`、`TestEveryProfileHasConsumer`、`TestEveryRiskHasConsumer`；缺消费者即失败（做法参考 `test/driver_ports_grade_test.go` 的台账模式）。
- **反向清零**：被删符号必须零引用。删除后用 `grep -rn` 复扫（`SubjectGrant`、`PermissionVectorCells`、`TierCells`、`GrantCoversGroup`、`DefaultPermissionSubjects` 等），剩余命中数写进报告，必须为 0。
- **接线守卫**：新桥方法进 `TestBridgeMethodsHaveWailsSafeArity`（≤2 返回值）；新前端元素进 elements 登记；新 RPC 进 `scripts/check_gui_ports.py`。

---

## 6. 红测复跑（验证缺陷真的消失）

§3.2 的十条缺陷在 S3 结束后必须逐条复跑。**判定标准：先前的红测转绿，且是"行为变正确"，不是"断言被放宽"**。

```bash
go test ./backend/limit/policy/ ./backend/tool/registry/ ./test/ \
  -run 'TestD[0-9]|TestPermission' -count=1 -v
```

| 缺陷 | 复跑用例 | 期望 | 若未转绿的处理 |
|---|---|---|---|
| D1 档位=向量 | `TestD1_TierAndVectorAreTheSameThing` | **绿**：概念消失，同一输入只有一个权威 | — |
| D2 两套权威互相覆盖 | `TestD2_TierSwitchIgnoredWhenRoleVectorExists` | **绿**：模式是唯一权威 | — |
| D3 高危可绕 | `TestD3_HighRiskBypassViaSubshell` | **绿**：子壳/解释器一律按越界拒绝 | 若 `strict` 未落地，仍需在 `cwd_gate` 下绿（文本兜底保留） |
| D4 组混合风险 | `TestD4_GroupConflatesRisk` | **绿**：组拆分后同类不再同判 | — |
| D5 未分封静默降级 | `TestD5_UndeclaredToolFailsOnlyInTests` | **绿**：改为启动期报错（用例改为断言启动失败） | 用例需从"运行期可启动"翻转为"启动即失败" |
| D6 提权页把人放回执行面 | `TestD6_RootOutOfPlaneStillPrompts` | **绿**：不再产生审批请求 | — |
| D7 面与判定两套 | `TestD7_FaceAndEnforceDisagree` | **绿**：面即判定（同一份 Decl） | — |
| D8 弱沙箱边界不成立 | `TestD8_CwdGateAllowsWriteOutsideRoot` | **部分绿**：判定层已正确（越界即拒），但物理边界需 `strict` provider | 标注"未完成：依赖沙箱 provider"，不冒充已解决 |
| D9 `rw_session` 夹缝 | `TestD9_SessionWriteGroupAmbiguity` | **绿**：会话写并入 `write` | — |
| D10 前端目录漂移 | `TestD10_FrontendGroupCatalogDrifts` | **绿**：目录由注册面生成，新工具自动出现 | — |

**复跑纪律**：
1. 每条都要贴 `-v` 输出的用例名与结果，不许只写"全绿"。
2. 未转绿的必须写"为什么 + 归到哪个里程碑"，不许改断言绕过。
3. 复跑结果表要进 `docs/2026-11-20-seelex-dot-im/record.md` 与本文件的"实施记录"追加段。


---

## 7. 2026-12-17 修订：委派点权限口径、提案链与审批卡可结案

本段是 U1–U4 验收补丁的实施记录（不改变前文模型，只收口四条现场缺陷）。

### 7.1 委派点权限口径（替代 §1.4 的"委派点 AlwaysAsk"）

- `backend/limit/policy/decls.go`：`session_spawn` / `job_send` 去掉 `AlwaysAsk: true`，
  保留 `Effect: FSWrite|Proc`、`Risk: Dangerous`；`policy.DelegationAskTools` 更名为
  `policy.DelegationTools`（`IsDelegationTool`），只做委派面识别，不参与判定。
- 行为：`full` → allow 零卡；`confirm`/`auto_high` → ask；`plan` → deny；
  被委派面父全权 → allow 零卡；父档 confirm/auto_high/plan → Judge ask 经
  `delegatedDenyAsk` 折成 deny（`AccessRefusal`，零卡，不上报）。
- 不放宽：`im_send`、`memory_delete`、`dot_*`、`dot_dispatch_workers`
  等仍带 `AlwaysAsk: true`，`full` 下仍开卡（`web_search` 已于 2026-12-18 裁决移出该清单）。
- 测试：`TestDelegationPointsFollowSessionProfile`、
  `TestAlwaysAskToolsStillAskUnderFullAccess`、`TestAlwaysAskCannotBeBypassedInFullMode`、
  `TestAlwaysAskDelegatedPlaneDenies`、`TestDelegatedPlaneParentCapClampsMandate`。

### 7.2 提案链（`ask_approve` 与投影）

- `ask_approve` 开卡前经 `BuildAskApproveProposal`（与权限门同一份
  `BuildPermissionProposal` 口径，不另写十字段）填提案并过 `ApprovalRequest.Validate()`；
  填不齐/校验失败 = 拒绝开卡（返回错误），不再出现"本卡没有提案"的裸卡。
  `readOnlyTools` 白名单补 `ask_approve`（只问一句、不改工作区）。
- 投影：`contract/hub.InteractionView` 的 `proposal|execution` → `driver/port.Interaction`
  → `driver/hubclient` 的 `snapshotOf` / `orphanApprovalsOf` → `gui.DriverView.driverInteractionCard`
  逐字搬运；缺席不补空十字段（如实显示"没有提案"）。
- 前端：`protocol.mergeInteractionCard` 是唯一合并判据——同一 id 的两份投影
  （整份快照薄投影 vs `interaction.opened` 线上视图）按字段互补，空值不覆盖已知
  事实；换 id / 结案不继承；`client-state` 整份刷新复用同一判据。
- 测试：`boot/sessiondapp/ask_approve_proposal_test.go`、
  `driver/hubclient/approval_proposal_projection_test.go`、`gui/driver_interaction_proposal_test.go`、
  `protocol.test.mjs`、`client-state.test.mjs`。

### 7.3 审批卡可结案（归属、多待批与前端活锁）

- `interaction.answer` 按**卡片归属会话**送：split 形态 `gui.DriverView.interactionOwners`
  从板侧快照回执记下每张卡的 `session_id`，`Resolve` 优先按它送、未知才回退视图会话、
  都没有则显式拒绝；本地形态 `InteractionApplication` 已有按 id 反查
  `PendingApprovalSession` 的分支。
- 同会话多笔待批：视图单格 = 队列头（`MirrorLocked` 按待批 ID 升序确定性投影，
  `Observe` 开单不顶掉已在等待的卡）；当前卡结案镜像出下一张时**补发
  `interaction.opened`**（否则事件驱动显示面永远看不到下一张、回合仍阻塞）；
  隐藏卡结案只发它自己 id 的 `interaction.closed`。
- 前端：`interaction.closed` 按信封 `request_id` 与当前卡 id 匹配才清空（隐藏卡
  结案不得抹掉可见卡）；`interactionResolvingID` 提交受理后有兜底解锁时钟
  （`INTERACTION_RESOLVE_SETTLE_MS`）；失败/失效原因以 `interactionNoticeHtml`
  就地写在卡面并进渲染签名；失效卡可 `data-interaction-dismiss` 关闭且不在下帧
  复弹；焦点只对首次出现的卡抢一次。
- 测试：`application/session/interaction_observer_test.go`、
  `gui/driver_interaction_proposal_test.go`（Resolve 归属）、
  `gui/frontend/dist/protocol.test.mjs`、`interaction-card.test.mjs`、
  `interaction-card-liveness.test.mjs`。
