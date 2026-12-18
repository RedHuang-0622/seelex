# web_search 取消结构性 AlwaysAsk（2026-12-18）

状态：**设计已定案**（用户裁决 2026-12-18：「web_search 本质不用 ask」）；实现随本工作包落地。
裁决日期：2026-12-18
事实源：`backend/limit/policy/decls.go`（声明表，唯一事实来源）、
`backend/tool/registry/permission_judge.go`（判定接线）、
上游 `github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy`（`Judge` 判据，本包不重写）。

---

## 0 工程纪律

1. **契约先行**：本批只改**声明面**（`defaultpolicy.Decl.AlwaysAsk` 这个既有字段的取值），
   不新增 DTO / port / interface，不改上游词表，不改 `contract/`。声明表是判定的唯一输入，
   改它就是改契约语义，因此**先写红测再改表**。
2. **先红后绿**：§3 每条缺陷都配一枚会失败的用例；先跑出失败证据，再改实现，再跑绿。
   **不许改测试去迁就实现**（例如把 `web_search` 从期望清单里删掉却不新增"full 下 allow"断言）。
3. **单一实现**：本次**只删标记**，**不新增任何判据代码**。`AlwaysAsk` 的判定、broker 的
   自动放行豁免、`ResolveAllFor` 的跳过逻辑、桥接器的查表填充全部不动；
   `web_search` 的新行为由**同一张声明表**自然导出，不另写 if。
4. **最小改动面**：不碰前端（`gui/frontend/**` 由其它子代理独占）、不碰
   `backend/tool/registry/permission_judge.go` 的判定算法、不碰真实配置。
5. **破坏性语义更新的迁移义务**：这是**破坏性语义更新**（旧行为 → 新行为），
   迁移口径写在 §1.3 与 §4.3；release notes 口径见根 `CHANGELOG.md` 的 Unreleased 段。
6. **配置面**：旧配置 `permission.rules`（含 `config/seele.yaml` 里那条 `web_search`）
   **早已被忽略、不参与判定**（权限 v2 S3b 删除规则层，S5 起忽略并告警一次）。
   因此**不在配置里再加任何规则**，也不靠配置恢复旧行为——恢复旧行为没有产品入口。
7. **文档同步**：§6.4 列出的每份文档都必须反映**改完后的当前行为**，不写"规划"当既成事实。
8. **不越界**：本批不 commit / push / clean / release / rebuild-gui；不删改用户数据
   （`.seelex/`、`config/accounts.yaml`、`dist/` 内配置副本）。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源（谁这么做过、抄哪一条）

| 来源 | 机制 | 我们抄哪一条 |
|---|---|---|
| **Codex CLI** | `sandbox_mode=danger-full-access` + `approval_policy=never` 表示"全放"，出网只是沙箱能力之一，**没有"出网必问"这一档** | 出网能力**只由沙箱轴管**，不由审批轴再问一次 |
| **ZCode** | `alwaysAsk` 是给"对外投递 / 不可逆 / 资金"这类动作的结构性标记，**只读检索类动作不占这个名额** | AlwaysAsk 保留给真正不可逆 / 对外投递 / 本地控制面动作 |
| **Claude Code（WebSearch / WebFetch）** | 只读工具，默认不询问；只有"把内容发到外部"才升级为需确认 | "检索信息" 与 "把信息投递出去" 是两件事，后者才需要问人 |

**抄的那一条**：把 `AlwaysAsk` 的准入收紧到"**动作有对外或不可逆后果**"，
"读一眼公开信息"不算。

### 1.2 目标领域模型（愿景描述）

权限 v2 的声明表已经是"工具自带事实 → 两旋钮 → allow/ask/deny"的单事实源。
本批**不引入任何新概念**，只把一条声明从"事实写错了"改成"事实写对了"：

> `AlwaysAsk` 回答的是"**这一步有没有对外 / 不可逆的后果**"，
> 而不是"这一步有没有摸到网络"。

出网本身由**沙箱轴**（`Effect: Net` × `SandboxMode`）表达；审批轴只对
"后果严重"负责。于是三件事各归其位：

- **能不能出网** → 沙箱轴（`full_access` 含 `Net`；`workspace_write` 需显式 `AllowNet`，
  宿主当前无产品入口 → 恒 false；`read_only` 永不含 `Net`）。
- **要不要问人** → 审批轴（`Risk` + `AlwaysAsk`）。
- **不可逆 / 对外投递** → `AlwaysAsk`（`im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers`）。

### 1.3 需要达到的效果（可验收）

1. **full 档主代理面**：`web_search` → `allow`，**零审批卡**（不再出现"搜索一次问一次"）。
2. **非 full 档（`confirm` / `auto_high` / `plan`）**：`web_search` → `deny`，
   reason = `effect_not_allowed`（上游 `defaultpolicy` 的沙箱效果表），**不是 ask、不是开卡**。
   这是**沙箱轴**的既有行为，本批**不改**。
3. **被委派执行面（子代理 / 员工）**：`AllowNet` 恒 false 且沙箱上限 `workspace_write` →
   `web_search` → `deny`（`AccessRefusal`），**零审批卡**。行为不变。
4. **结构性 AlwaysAsk 保留清单收缩为**：`im_send`（对外投递）、`memory_delete`（删用户数据）、
   `dot_summon` / `dot_chat_create` / `dot_chat_invite` / `dot_chat_leave`（本地多 Agent 控制面）、
   `dot_dispatch_workers` / `dot_cancel_dispatch` / `dot_resume_worker`（本地控制面）。
   这四组**判定与卡片语义完全不变**。
5. **没有第二套判据**：新行为完全由 `backend/limit/policy/decls.go` 一张表导出。

### 1.4 伪代码（判定链的关键分支）

```go
// backend/limit/policy/decls.go —— 唯一改动的判据输入
{
    Package: "backend/tool/websearch",
    Tools:   []string{"web_search"},
    Decl: defaultpolicy.Decl{
        Effect: defaultpolicy.Net,     // 出网 = 沙箱轴
        Risk:   defaultpolicy.Routine, // 只读检索，不是不可逆动作
        // AlwaysAsk 不再声明（2026-12-18 用户裁决：出网搜索本质不用 ask）
    },
},

// 上游 defaultpolicy.Judge 的判定顺序（**不因本批改动**）：
if !env.Sandbox.Allows(decl.Effect, env.AllowNet) { return Deny }  // ← 沙箱轴先于审批轴
if decl.AlwaysAsk                            { return Ask  }        // ← 本批删掉这一行的输入
switch env.Approval {
case ApprovalNever: return Allow                                     // ← full 档走这里
case ApprovalHigh: /* Risk=Doutine 且 Opaque=false */ return Allow
case ApprovalAll:  /* Net 不 TouchesState */       return Allow
}
```

三种情境的展开：

| 情境 | Sandbox × Approval | AllowNet | 判定 | 开卡？ |
|---|---|---|---|---|
| full 档主代理面 | `full_access` × `never` | false | **allow** | **否** |
| confirm / auto_high / plan 主代理面 | `workspace_write` / `read_only` × … | false | **deny**（`effect_not_allowed`） | 否 |
| 被委派面（子代理 / 员工） | `workspace_write` × `never` | false | **deny**（`effect_not_allowed`） | 否 |

### 1.5 采用的设计模式（每条注明解决什么问题）

| 模式 | 用在哪 | 解决什么 |
|---|---|---|
| **声明式注册（表驱动）** | `backend/limit/policy/decls.go` | 语义变更只改表里的一行；判定、桥接填充、broker 豁免全部自动跟随，杜绝"三处名单各说一套" |
| **派生而非复制** | 桥接器 `policy.LookupToolDecl` → `ApprovalRequest.AlwaysAsk` | 审批卡侧不维护第二份 AlwaysAsk 名单 |
| **Fail-closed 默认** | 非 full 档的沙箱效果表 | `AllowNet` 无产品入口 → 恒 false → 非 full 档拒绝而非放行 |
| **值对象 + 封闭词表** | 上游 `defaultpolicy.Decl` | 声明只写事实，判定结论由 Judge 推导 |

### 1.6 需要改动的文件（分层清单，不含里程碑）

| 层 | 文件 | 动作 |
|---|---|---|
| 判定（声明面） | `backend/limit/policy/decls.go` | **删** `web_search` 行的 `AlwaysAsk: true`；改注释为准确描述（不再写"每次均需询问确认"） |
| 判定（接线） | `backend/tool/registry/permission_judge.go` | **不改**（本批只改声明表，不动判定算法） |
| 测试 | `backend/tool/registry/permission_judge_test.go` | 改写 `TestAlwaysAskToolsStillAskUnderFullAccess` 的期望清单；新增 `TestWebSearchNeedsNoApprovalUnderFullAccess` |
| 测试 | `boot/sessiondapp/permission_bridge_always_ask_test.go` | 把 AlwaysAsk 样本从 `web_search` 换成 `im_send`（声明表仍带 AlwaysAsk 的真样本）；新增 `web_search` 在 full 下**不开卡**的对照 |
| 测试 | `backend/limit/approval/broker_test.go` | 仅更新注释里的 AlwaysAsk 样本名单（用例本体手工构造 `AlwaysAsk: true`，语义不变） |
| 注释 | `backend/limit/approval/broker.go`、`boot/sessiondapp/permission.go` | 仅更新"AlwaysAsk 样本"注释（不新增判据） |
| 文档 | `docs/arch/permission-model-v2.md` | 更新 §1.4 的 AlwaysAsk 保留清单 + 裁决日期与理由 + "与 Codex 的刻意偏离"段 |
| 文档 | `backend/tool/registry/README.md`、`backend/limit/approval/README.md`、`backend/limit/policy/README.md`、`boot/sessiondapp/README.md` | 同步 AlwaysAsk 清单描述 |
| 文档 | `CHANGELOG.md`（根） | Unreleased 段记这条破坏性语义更新（含旧→新迁移口径） |
| 文档 | `docs/2026-12-18-web-search-no-approval/plan.md` | 本文件 |

**明确不动的**：前端（`gui/frontend/**`）、`config/*.yaml`（旧 `permission.rules` 早已忽略）、
上游 `tools/permission/defaultpolicy`（外部 module）、`contract/`。

---

## 2 调研依据与架构

### 2.1 外部条款摘要

- **Codex CLI**：`--sandbox danger-full-access` + `--ask-for-approval never` = 全放；出网只是
  沙箱能力之一，没有"出网必问"的独立档位。**我们抄**：出网能力归沙箱轴，不在审批轴再问一次。
- **ZCode**：`alwaysAsk` 是结构性标记，语义是"对外 / 资金 / 删除"这类不可逆动作；
  只读检索不占该名额。**我们抄**：AlwaysAsk 的准入收紧到"有对外或不可逆后果"。
- **Claude Code**：WebSearch / WebFetch 是只读工具，默认不询问；升级为需确认的是
  "把检索到的内容投递出去"的动作。**我们抄**：检索与投递是两件事。

### 2.2 目标架构（包级，标出依赖方向）

```mermaid
flowchart TB
    subgraph decl["声明面（唯一事实来源）"]
        DECLS["backend/limit/policy/decls.go<br/>web_search: Effect=Net, Risk=Routine, 无 AlwaysAsk"]
    end
    subgraph judge["判定接线（不改）"]
        PJ["backend/tool/registry/permission_judge.go<br/>judgePolicy / judgeEnv / knobsFor"]
        REG["backend/tool/registry/registry_state.go<br/>RegistryState.ToolDecl（静态优先 + 动态叠加）"]
    end
    subgraph upstream["上游判据（外部 module，不改）"]
        DP["tools/permission/defaultpolicy<br/>Judge / SandboxMode.Allows / Decl"]
    end
    subgraph bridge["审批面"]
        BR["boot/sessiondapp/permission.go<br/>NewPermissionBridge：查表填 AlwaysAsk"]
        BK["backend/limit/approval/broker.go<br/>Request / ResolveAllFor（AlwaysAsk 不被自动放行）"]
    end

    DECLS --> REG --> PJ
    PJ --> DP
    DECLS -. "policy.LookupToolDecl（派生，不复制名单）" .-> BR
    BR --> BK

    style DECLS fill:#ffe8cc
    style DP fill:#e8f0ff
```

**依赖方向**：声明 → 注册表 → 判定接线 → 上游 Judge（单向）。
审批面**反向读**声明表（`LookupToolDecl`）但**不参与判定**，也不复制工具名单。

### 2.3 数据流 / 时序（标出跨包边界与判定发生点）

```mermaid
sequenceDiagram
    participant M as 模型调用 web_search
    participant RS as RegistryState.Dispatch
    participant PG as PermissionGate.Middleware
    participant J as defaultpolicy.Judge
    participant BR as ApprovalBridge
    participant BK as ApprovalBroker

    M->>RS: Dispatch(web_search, args)
    RS->>PG: Middleware(tool, meta, handler)
    PG->>PG: judgeEnv：Sandbox/Approval 来自会话模式<br/>AllowNet=false；Decl 由声明表读出
    PG->>J: Decide(call)
    Note over J: ① 沙箱轴：Sandbox.Allows(Net, false)<br/>full_access → 通过；workspace_write/read_only → deny(effect_not_allowed)
    Note over J: ② 审批轴：AlwaysAsk 已被删除<br/>never → allow；high/all → Net 不 TouchesState → allow
    alt full 档（full_access × never）
        J-->>PG: allow
        PG->>RS: 执行工具（零审批卡）
    else 非 full 档 / 被委派面
        J-->>PG: deny(effect_not_allowed)
        PG-->>M: 拒绝（被委派面落成 AccessRefusal，零审批卡）
    end
    Note over BR,BK: 只有 ask 才会走到桥接器 → broker 开卡；<br/>AlwaysAsk=true 的请求在 full 档也不被自动放行
```

**判定发生点**：唯一判定点是上游 `Judge`；本包只提供声明与调用期事实。
`web_search` 的新行为由**沙箱轴 + 审批轴**共同导出，没有新增判定分支。

---

## 3 现状与缺陷

### 3.1 现状结构

- 声明表 `backend/limit/policy/decls.go` 里 `web_search` 一行声明
  `Effect: Net`、`Risk: Routine`、`AlwaysAsk: true`，注释写"每次均需询问确认，由用户/审查者把关搜索词"。
- 上游 `Judge` 的判定顺序：**沙箱轴 → 可写根 → 逃逸 → AlwaysAsk → 审批旋钮**。
  所以 `AlwaysAsk` 只在**沙箱已经放行**之后才生效——它在 full 档把 `web_search` 抬成 `ask`，
  在非 full 档则**根本轮不到**（先被 `effect_not_allowed` 拒掉）。
- 桥接器 `boot/sessiondapp/permission.go` 用 `policy.LookupToolDecl(req.ToolName)` 填
  `ApprovalRequest.AlwaysAsk`；broker 的 `Request` 对 `AlwaysAsk` 请求**不做** full 自动放行，
  `ResolveAllFor` 也**跳过** `AlwaysAsk` 待批。

### 3.2 缺陷表（编号；每条给出会红的用例名）

| # | 现象 | 根因（文件:行） | 会红的用例 |
|---|---|---|---|
| D1 | full 档下 `web_search` 仍开审批卡（"出网搜索本质不用 ask"被违反） | `backend/limit/policy/decls.go:239` 的 `AlwaysAsk: true` | `TestWebSearchNeedsNoApprovalUnderFullAccess`（新增）；改写后的 `TestAlwaysAskToolsStillAskUnderFullAccess` |
| D2 | 声明表把"只读检索"写成"对外投递级"的动作，AlwaysAsk 名单语义失真 | `backend/limit/policy/decls.go:233` 的注释"每次均需询问确认" | 同 D1（同一处声明，两条断言共用一个事实源） |
| D3 | 审批卡侧把 `web_search` 当 AlwaysAsk 样本，桥接器在 full 下会为它开卡 | `boot/sessiondapp/permission_bridge_always_ask_test.go:27`（样本选错） | `TestPermissionBridgeAlwaysAskStillOpensCardUnderFullAccess`（改写后仍绿）、新增 `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess` |
| D4 | 文档把 `web_search` 写进"full 下仍开卡"清单，与用户裁决矛盾 | `docs/arch/permission-model-v2.md:197-203`、`backend/tool/registry/README.md:87`、`backend/limit/approval/README.md:79`、`boot/sessiondapp/README.md:92`、根 `CHANGELOG.md:23` | 文档门禁（人工核对，见 §5.6 反孤立门禁） |

**缺陷与用例的对应关系**：D1/D2 共用声明表同一行，由 D1 的用例钉住；
D3 由桥接器用例钉住；D4 由 §5.6 的"文档无残留旧名单"人工核对钉住。

---

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M1 | 写红测：改写 `TestAlwaysAskToolsStillAskUnderFullAccess`（移除 `web_search`、新增"full 下 allow 且零卡"断言）；新增 `TestWebSearchNeedsNoApprovalUnderFullAccess`（full→allow 零卡 / confirm→deny 非 ask / 被委派面→deny 零卡）；改写桥接器用例（AlwaysAsk 样本换 `im_send` + `web_search` 在 full 下自动放行对照） | **红**：`go test ./backend/tool/registry/... ./boot/sessiondapp/... -run 'WebSearch|AlwaysAsk' -count=1` 必须失败，且失败原因是"web_search 仍开卡"（不是编译错、不是用例写错） |
| M2 | 改声明表：删 `web_search` 行的 `AlwaysAsk: true`，注释改成准确描述 | **绿**：M1 的命令转绿；`go build ./...` 通过 |
| M3 | 同步文档（§4.3 清单）与根 `CHANGELOG.md` | 文档里搜不到"web_search + AlwaysAsk"的旧名单；`git diff --check` 无空白错误 |
| M4 | 全量验证（§5） | §5.1 的四条命令全过；`gofmt -l .` 无新增输出 |

### 4.2 新增测试设置

| 用例 | 位置 | 断言 |
|---|---|---|
| `TestWebSearchNeedsNoApprovalUnderFullAccess` | `backend/tool/registry/permission_judge_test.go` | ① 声明：`web_search` 的 `AlwaysAsk == false`、`Effect == Net`、`Risk == Routine`；② full 档主代理面 → `allow` 且 **0 张卡**；③ confirm 档 → `deny`（**不是 ask**、0 张卡）；④ 被委派面 → `deny` + `AccessRefusal` + **0 张卡** |
| `TestAlwaysAskToolsStillAskUnderFullAccess`（改写） | 同上 | 期望清单移除 `web_search`；新增" `web_search` 不再是 AlwaysAsk 且 full 下直接放行"的对称断言 |
| `TestPermissionBridgeAlwaysAskStillOpensCardUnderFullAccess`（改写） | `boot/sessiondapp/permission_bridge_always_ask_test.go` | AlwaysAsk 样本换成 `im_send`（仍在声明表里带 AlwaysAsk）；full 自动放行下它**仍开卡** |
| `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess`（新增） | 同上 | `web_search` 在 full 自动放行下**直接 allow、不开卡**（桥接器查表填 false → broker 自动放行） |

**边界**：③ 用 `deny` 而不是 `ask` 是关键——非 full 档的拒绝来自**沙箱效果表**
（`effect_not_allowed`），**不是**审批轴，也不许开卡。

### 4.3 旧测试翻新清单（逐个文件：删 / 改写 / 保留）

| 文件 | 处置 | 说明 |
|---|---|---|
| `backend/tool/registry/permission_judge_test.go` | **改写** | `TestAlwaysAskToolsStillAskUnderFullAccess` 的 AlwaysAsk 期望清单移除 `web_search`（保留 `im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers`）；新增 `TestWebSearchNeedsNoApprovalUnderFullAccess` |
| `backend/tool/registry/permission_judge_test.go` | **保留** | `TestAlwaysAskCannotBeBypassedInFullMode`（`im_send` / `memory_delete`）、`TestAlwaysAskDelegatedPlaneDenies`、`TestDelegatedPlaneNeverOpensApprovalCard`（含 `web_search` 被委派面拒绝）、`TestJudgeMatrixMainPlane`：语义不变 |
| `boot/sessiondapp/permission_bridge_always_ask_test.go` | **改写 + 新增** | AlwaysAsk 样本 `web_search` → `im_send`；新增 `web_search` 在 full 下自动放行对照 |
| `backend/limit/approval/broker_test.go` | **保留**（仅注释） | `TestAlwaysAskPermissionRequestNeverAutoApproved` 手工构造 `AlwaysAsk: true`，与声明表无关，语义不变；只改注释里的样本名单 |
| `backend/limit/approval/alwaysask_card_proposal_test.go` | **保留** | 用 `im_send`，不涉及 `web_search` |
| `test/permission_config_test.go` | **保留** | `web_search` 在子代理面被拒（Net 默认关）——本次不变 |
| `test/tool_meta_declaration_test.go` | **保留** | 只断言注册点扫描能扫到 `web_search`，不涉及 AlwaysAsk |
| `backend/limit/policy/decls_test.go` | **保留** | 结构门禁（声明表合法、声明与路由同源），与 AlwaysAsk 取值无关 |

---

## 5 验证与保障

### 5.1 lint 与结构门禁清单

```text
gofmt -l .
go build ./...
go test ./backend/tool/registry/... ./backend/limit/... -count=1
go test ./boot/sessiondapp/... -count=1 -run 'PermissionBridge'
go test ./test/ -count=1 -run "Permission|ToolMeta"
git diff --check
python scripts/gen_core_readme_index.py --check --only backend/tool/registry
```

### 5.2 性能（热路径基准 + 目标值）

声明表是**启动期一次性查表**（`buildToolDeclIndex` 走 `sync.Once`），运行期判定
每���工具调用读一次 map。本次只删一个 bool 字段，**热路径零成本变化**
（无新增分支、无新增查表、无新增分配）。上游 `Judge` 的判定顺序不变。

### 5.3 锁竞争（结构断言 + 并发一致性）

- 声明表本体是**只读字面量** + `sync.Once` 建索引，无可变状态；删一个字段不引入锁。
- 并发一致性回归：`backend/tool/registry` 的 `TestDelegatedPlaneConcurrentJudgementsStayIndependent`
  保持绿（并发判定互不污染）。

### 5.4 数据竞争（`-race` 范围 + 竞态面）

本批不引入 goroutine、锁、共享可变状态，**竞态面为空**。Windows 本地 `CGO_ENABLED=0`，
**不声称 `-race` 已执行**（见根 AGENTS.md §5）；竞态面靠"无新增共享状态"的结构论证覆盖。

### 5.5 上游接入口（证明新能力被链路真正消费）

新行为不是孤立实现，它由**同一张声明表**驱动三条真实链路，各有一条用例：

| 链路 | 消费点 | 用例 |
|---|---|---|
| 判定链（是否开卡） | `RegistryState.ToolDecl` → `Judge` | `TestWebSearchNeedsNoApprovalUnderFullAccess` |
| 审批桥（full 自动放行） | `NewPermissionBridge` → `LookupToolDecl` → `ApprovalRequest.AlwaysAsk` → broker | `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess` |
| broker 豁免 | `Request` 的 `PermissionRequest && !AlwaysAsk` 自动放行分支 | `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess`（端到端经 broker） |

### 5.6 反孤立门禁（新词表项必须有消费者、被删符号必须零引用）

- **被删符号**：`web_search` 的 `AlwaysAsk: true` 标记。删除后**零引用**可验证：
  仓库里不再有任何"web_search 与 AlwaysAsk 并列"的清单（声明表、README、arch 文档、CHANGELOG）。
- **新增词表项**：无（本批不新增任何字段 / 常量 / 模式）。
- **消费门禁**：`web_search` 的新行为必须被上面 §5.5 的三条用例消费到，
  不允许"只改了表、没人验证"。

---

## 6 红测复跑

### 6.1 缺陷 → 红测 → 期望结果

| 缺陷 | 红测用例 | 期望结果（改完后的终态） | 未转绿时的归属 |
|---|---|---|---|
| D1 | `TestWebSearchNeedsNoApprovalUnderFullAccess` | full → allow 零卡；confirm → deny 非 ask；被委派面 → deny 零卡 | 声明表未改 / 判定接线错 |
| D1 / D2 | `TestAlwaysAskToolsStillAskUnderFullAccess`（改写后） | 剩余 AlwaysAsk 清单 full 下仍 ask；`web_search` 不在其中且 full 下 allow | 声明表未改 |
| D3 | `TestPermissionBridgeAlwaysAskStillOpensCardUnderFullAccess`（改写后） | `im_send` 在 full 自动放行下仍开卡 | 桥接器查表口径错 |
| D3 | `TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess`（新增） | `web_search` 在 full 自动放行下直接 allow、无待批 | 桥接器 / broker 豁免口径错 |
| D4 | 文档核对（§4.3 清单） | 全部文档反映新名单 | 文档漏改 |

### 6.2 复跑命令

```text
# 红（改实现前）
go test ./backend/tool/registry/ -count=1 -run 'TestWebSearchNeedsNoApprovalUnderFullAccess|TestAlwaysAskToolsStillAskUnderFullAccess'
go test ./boot/sessiondapp/ -count=1 -run 'TestPermissionBridgeAlwaysAskStillOpensCardUnderFullAccess|TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess'

# 绿（改实现后）
go build ./...
go test ./backend/tool/registry/... ./backend/limit/... -count=1
go test ./boot/sessiondapp/... -count=1
go test ./test/ -count=1 -run "Permission|ToolMeta"
```

### 6.3 判定标准

判定标准是"**行为变正确**"，不是"断言被放宽"：
- 红阶段必须看到"web_search 在 full 下仍然开卡 / 仍然被判 ask"这一**具体失败**；
- 若失败原因是编译错误、用例拼写错误或环境问题，**不算红**，先修用例。

### 6.4 旧 → 新行为迁移口径（破坏性语义更新）

| 情境 | 旧行为（2026-12-18 前） | 新行为（2026-12-18 后） |
|---|---|---|
| full 档主代理面 | `web_search` → **ask**（开卡等人点头，`reason=always_ask`） | `web_search` → **allow**（直接执行，零卡） |
| confirm / auto_high / plan 主代理面 | `deny`（`effect_not_allowed`，沙箱轴先于 AlwaysAsk） | **不变** |
| 被委派面（子代理 / 员工） | `deny`（`effect_not_allowed`，零卡） | **不变** |
| `im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers` | ask / deny（结构性） | **不变** |
| 旧配置 `permission.rules` 里的 `web_search` 条目 | 早已**被忽略**（规则层在权限 v2 S3b 删除） | **不变**（不再新增任何配置规则；配置键已废弃） |
| 用户"每次搜索都要点同意"的既有习惯 | 靠 AlwaysAsk 强制 | **不再强制**：full 档直接放行；非 full 档由沙箱拒绝（结构性边界，不是"问一次"） |

**受影响的下游**：

1. **broker 自动放行**：`web_search` 不再带 `AlwaysAsk` → 在 full 档命中
   `Request` 的 `PermissionRequest && !AlwaysAsk` 分支 → 自动放行（若它真的走到了审批通道，
   例如用户手动把模式切到 confirm 的那一瞬）。这是**期望行为**，不是绕过。
2. **卡片提案链**：`web_search` 不再产生 AlwaysAsk 卡；`im_send` / `memory_delete` / `dot_*`
   的卡片提案链（十字段 + 执行面）完全不变。
3. **full 与非 full 的差异**：full 档走**审批轴**（`never` → allow）；非 full 档走**沙箱轴**
   （`effect_not_allowed` → deny）。两条路都不会开卡，但拒绝理由不同——UI 展示需按
   `reason` 区分（`effect_not_allowed` ≠ `always_ask`）。
4. **旧配置**：`permission.rules` 已废弃且被忽略，**没有任何配置能让 `web_search` 恢复成
   "每次必问"**；若产品将来要恢复，需要新增**声明表**的 AlwaysAsk 标记，而不是加配置规则。
