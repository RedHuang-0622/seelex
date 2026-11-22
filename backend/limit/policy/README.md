# backend/limit/policy

## 生态位

`policy` 是权限**词表与声明**的单一落点：工具属于哪一族（路由组表）、每一族要哪些位与
默认动作、某个工具该声明什么簇属（声明路径）、每个工具的权限**事实声明**
（`Effect` / `Risk` / `AlwaysAsk` / `PathArgs`，权限 v2 判定的唯一事实来源），以及
"执行壳是什么类别"这份词表——这几件事上一共只有**一份**实现。

它是 limit 板块里"表最多、状态最少"的一层：只有词表与纯函数，没有注册表、没有审批、
没有 IO。

**权限 v2 的判定输入**：`decls.go` 的 `defaultpolicy.Decl` 是判定的事实来源，
判据本体在上游 `tools/permission/defaultpolicy` 的 `Judge`（两旋钮：Sandbox × Approval）。
2026-11-22 的 S3a 已删除本包的主体层 / 位运算 / 向量层（主体授权表、主体类映射、
`GrantCoversGroup`、`vector.go`、组名单式 mandate），见
`docs/arch/permission-model-v2.md` §4.1 的 S3 分层删除。仍在的遗留面：

- 路由组表（`DefaultPermissionGroupList`）：工具 → 组的目录读面（前端图标 /
  `ToolPermissionGroups` / 执行分类）；S3b 随前端退场。
- 规则表（`PermissionRulesForShell`）与档位预设（`TierVector`）：框架 checker 的
  rule 层与旧持久化键的读面；判定 v2 不读它们，S3b 删除。

主要调用方：

- `backend/tool/registry`（执行门 `PermissionGate`：声明读面、`routeGroup`/簇属、
  被委派执行面的 Effect 允许集；判定走 `defaultpolicy.Judge`）；
- `boot/sessiondapp`（装配期的配置表、壳类别、委派点 ask 规则）；
- `application/*`、`internal/host`（工具声明的读面与档位目录转发）。

## 职责与非职责

- 做：持有权限事实声明表（`decls.go`，v2 判定输入）、路由组表与位常量（目录/分类的
  过渡读面）、按壳给规则表、档位目录转发与向量预设、把工具名路由到路由组、派生工具
  簇属、持有执行壳类别词表。
- 不做：不持有任何运行期状态（注册表、审批 broker、当前档位与配置快照都在
  `backend/tool/registry` 与消费方）；不做权限**判定**（判据是上游
  `defaultpolicy.Judge`，本包只提供声明与词表）；不做路径闸（`backend/limit/gate` 的
  ProjectScope）；不做 UI 词表（档位目录的唯一事实在 `contract/dto`，这里只转发）。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| [`decls.go`](decls.go) | 权限 v2 的**工具事实声明表**（判定的唯一事实来源）：按注册包聚合的 `defaultpolicy.Decl`（Effect/Risk/AlwaysAsk/PathArgs）、静态查表、动态工具保守声明、缺失声明错误文案。委派点（`fork_subagents` / `team_plan` / `team_dispatch`）带 `AlwaysAsk` |
| [`policy.go`](policy.go) | 路由组名与位常量、路由组表（LMRW）、规则表入口、按名字路由、glob 匹配 |
| [`policy_shell.go`](policy_shell.go) | 按壳折叠的规则表（bash allowlist / 危险命令 deny）、委派点 ask 名单与合并入口、默认配置装配（不含主体表） |
| [`tiers.go`](tiers.go) | 档位目录转发与向量预设（旧持久化键 → 模式映射的读面；不参与判定） |
| [`tool_meta.go`](tool_meta.go) | 工具簇属的声明路径（路由组表 → `Kind`/`Groups`/`Resource`），未命中不猜 |
| [`execution_class.go`](execution_class.go) | 工具/路由组的执行副作用分类（`dto.ExecutionClass`），供子代理并发分类读面 |
| [`shellkind.go`](shellkind.go) | 执行壳类别词表（`ShellKind` / `ShellBash` / `ShellPowerShell` / `ShellCmd`） |
| [`decls_test.go`](decls_test.go) | 钉住声明表结构、与路由组表同源、动态声明保守、查表返回副本 |
| [`policy_test.go`](policy_test.go) | 钉住组名/位/默认动作/顺序、危险命令 deny 在最末、档位目录单一来源 |
| [`execution_class_test.go`](execution_class_test.go) | 钉住组表与精确工具名都有分类、进程族分类、未知不猜 |

已删除（权限 v2 S3a，2026-11-22）：`vector.go`（`PermissionVectorCells` /
`CellsForVector` / `TagsForGroups` / `VectorForGroups` / `NormalizeVectorTag` /
`EmployeeGroupsForClass`）、`mandate.go` 与 `mandate_test.go`（组名单式 mandate：
`DelegatedMandateAllows` / `DelegatedMandateGroups`）、`policy.go` 里的主体层
（`SubjectClass` 四常量、`DefaultPermissionSubjects`、`SubjectForClass`、
`ClassForToolsPolicy`、`ClassForSceneScope`、`GrantCoversGroup`、`Resource*`）
与 `TierCells`。

## 核心实现

```text
DefaultPermissionGroupList()      → 8 个路由组（含内部 adm 与公开 bash/sched；LMRW）
DefaultPermissionRules()          → 规则表（写类 ask、bash 白名单 allow、危险命令 deny）
PermissionRulesForShell(kind)     → 同一张表按**实际壳**折叠 bash 白名单那一层
（内部）bashAllowListForShell     → 该壳的免打断模式（共享槽 + 方言槽）
RoutePermissionGroup(groups, name)→ 工具名 → 路由组（未命中 = 未分封）
DeclaredToolMeta(name)            → 工具名 → 簇属声明（从路由组表派生，不新增第二张表）
ToolKindForGroup(group)           → 组名 → 框架簇属类别
DefaultPermissionTiers()          → 档位目录（唯一事实在 contract/dto）
TierVector(tier)                   → 档位授予的公开权限组（旧键读面，不参与判定）
LookupToolDecl(name)               → 工具名 → defaultpolicy.Decl（静态表；未命中不猜）
AllToolDeclRows() / DeclaredToolNames() → 声明表深拷贝 / 全部静态工具名（诊断与用例读面）
DynamicToolDecl()                  → 运行时注册工具（MCP 等）的保守声明（Proc / Dangerous）
MissingDeclError(missing)          → 未声明工具 → 启动失败错误（点名工具）
ExecutionClassForTool(name)        → 工具名 → 执行副作用分类（组默认 → 工具级例外）
```

### 被委派执行面的 mandate（权限 v2）

S3a 起 mandate 不再是本包的组名单，而是**两旋钮**：`backend/tool/registry` 在派发时把
派工单写进 ctx（`WithDelegatedExecution`），沙箱档只有一档映射：

| ToolsPolicy | Sandbox | Approval | 效果 |
|---|---|---|---|
| `readonly` | `read_only` | `never` | 只允许 FSRead（不写盘、不执行命令） |
| `readwrite` | `workspace_write` | `never` | 沙箱内读/写/执行；可写根之外仍拒 |
| 空（继承）/ `full` | `workspace_write` | `never` | 同上，且工具面不按 Effect 裁剪 |

网络（Net）与共享桌面（Desktop）不在 mandate 里（`AllowNet=false`），由上游
`SandboxMode.Allows` 统一拒绝。危险命令的逃逸构造在任何模式都 deny（上游
`ClassifyExec`）；被委派面没有人类可问，所以 `Ask` 一律折成 `Deny`。

## 数据流

```text
config/seelex.yaml 的 permission 段 ──┐
                                      ├─→ DefaultPermission* / PermissionRulesForShell
执行壳解析结果（tools.ResolveShellFact）┘        │
                                                ├─→ backend/tool/registry 的 PermissionGate
档位（dto.PermissionTier*）──→ MigrateLegacyTier ─┘   （判定：defaultpolicy.Judge）
工具名 ──→ RoutePermissionGroup ──→ DeclaredToolMeta ──→ 注册表条目的簇属
工具名 ──→ LookupToolDecl / RegistryState.ToolDecl ──→ Judge 的 Decl（唯一判定输入）
```

## 依赖方向

允许：`stdlib`、`github.com/RedHuang-0622/Seele/tools`、
`Seele/tools/permission`、`Seele/tools/permission/defaultpolicy`（v2 词表）、`contract/dto`。

禁止：任何 `seelebridge/*`、`application/*`、`seelexctx*`、`backend/tool*` 依赖。

## 并发、存储、安全或错误语义

- **无状态**：本包没有可变包级变量；所有函数可并发调用（表是只读字面量，查表返回副本）。
  运行时动态工具的声明**叠加层不在本包**（在 `backend/tool/registry`，随注册表实例存活）。
- **安全语义**：本包持有的是"工具要什么能力"的**声明表**与目录表。改表就是改安全边界，
  因此 `decls_test.go` / `policy_test.go` 把结构、同源性、顺序钉住；任何改动都应伴随用例改动。
- **未知不猜**：`RoutePermissionGroup` 未命中 ⇒ 调用方按"未分封"处理；
  `LookupToolDecl` 未命中 ⇒ `Judge` fail-closed deny（启动期校验也会点名）；
  `DeclaredToolMeta` 未命中 ⇒ 返回零值簇属。未识别档位按 `manual` 处理。

## 扩展方式

- 新增工具：在 `decls.go` 的声明表里按注册包补一行 `defaultpolicy.Decl`，**并且**
  在 `DefaultPermissionGroupList` 的 `Match` 里分封（目录/执行分类仍读组表，S3b 前两处
  都不是可选的）。未声明工具会让装配完成时的启动门禁失败
  （`backend/tool/registry.ValidateToolDeclarations`）。
- 新增执行壳：在 `shellkind.go` 加常量，并在 `bashAllowPatterns` 补方言槽。
- 新增委派工具：加进 `DelegationAskTools`——规则表（经 `AppendDelegationAskRules`）
  读这一份名单；同时给声明表补 `AlwaysAsk: true`（判定 v2 的结构性标记）。
- 新增路由组：同步 `decls.go` 的声明、`execution_class.go` 的分类与
  `backend/tool/registry` 的目录读面；组不再承载"谁能用"（那层已删除）。

## Review 指南

- 最容易错的是"顺手多写一份表"：任何第二张"工具 → 组"、第二份档位目录或第二份
  "工具 → Effect" 都是缺陷。
- 声明表只写**事实**（Effect/Risk/AlwaysAsk/PathArgs），不写判定结论；在声明里表达
  "允许/拒绝"即越界。
- 路由组表是 LMRW：新组必须排在会匹配同名工具的宽组之后；`bash` 组必须最后。
- 危险命令的 deny 规则必须保持尾部连续块（`TestDenyRulesComeLast`）。
- 委派面 ask 的唯一名单是 `DelegationAskTools`；同时声明表的 `AlwaysAsk` 是结构性
  第二层，两处都必须有（缺一处会让"要不要派"在某个模式下被绕过）。
- 表里的中文注释是判据的一部分（解释"为什么这条在这里"），改判据时同步改注释。

## 测试与验证

```text
gofmt -l backend/limit/policy
go build ./...
go vet ./...
go test ./backend/limit/policy/ ./backend/tool/registry/ -count=1
go test ./test/ -run 'TestEveryRegisteredTool|TestToolMetaDeclaration' -count=1
```

判据层的消费侧用例在 `backend/tool/registry`（判定矩阵、被委派面零审批卡、声明读面），
它们经 `policy.*` 的导出面覆盖同一份声明表。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> S3a 删除的 `vector.go` / `mandate.go` 已从索引移除。

### decls.go

- `func DynamicToolDecl() defaultpolicy.Decl` — DynamicToolDecl 是**运行时注册工具**（MCP server 工具、由插件/第三方在装配后
- `func buildToolDeclIndex()`
- `func LookupToolDecl(name string) (defaultpolicy.Decl, bool)` — LookupToolDecl 返回某静态工具名的事实声明。
- `func AllToolDeclRows() []ToolDeclRow` — AllToolDeclRows 返回声明表的深拷贝（诊断 / 用例 / 交付清单读面）。
- `func DeclaredToolNames() []string` — DeclaredToolNames 返回声明表里的全部静态工具名（稳定排序的拷贝）。
- `func MissingDeclError(missing []string) error` — MissingDeclError 把"已注册但未声明"的工具名折成启动失败错误。
- `func cloneDecl(decl defaultpolicy.Decl) defaultpolicy.Decl`

### decls_test.go

- `func TestToolDeclTableIsWellFormed(t *testing.T)` — TestToolDeclTableIsWellFormed 钉住声明表本体（权限 v2 S1）：
- `func TestDeclaredToolsAreRouted(t *testing.T)` — TestDeclaredToolsAreRouted 钉住"声明表与路由组表同源"：
- `func TestEveryRoutedToolNameIsDeclared(t *testing.T)` — TestEveryRoutedToolNameIsDeclared 是上一条的反向：路由组表里的每个精确工具名
- `func TestDynamicToolDeclIsConservative(t *testing.T)` — TestDynamicToolDeclIsConservative 钉住动态工具的保守口径：
- `func TestLookupToolDeclReturnsCopy(t *testing.T)` — TestLookupToolDeclReturnsCopy 钉住读面不泄露表本体：调用方改 PathArgs

### execution_class.go

- `func ExecutionClassForTool(toolName string) dto.ExecutionClass` — ExecutionClassForTool 解析一个工具的执行副作用分类。
- `func ExecutionClassOfGroup(groupName string) dto.ExecutionClass` — ExecutionClassOfGroup 返回路由组的默认分类（未登记组返回 unknown，不猜）。

### execution_class_test.go

- `func TestExecutionClassCoversAllGroups(t *testing.T)` — TestExecutionClassCoversAllGroups 钉住：路由组表里每个组都有默认分类。
- `func TestExecutionClassCoversAllRoutedTools(t *testing.T)` — TestExecutionClassCoversAllRoutedTools 钉住：组表里每个**精确工具名**都能解析出
- `func TestExecutionClassProcessFamily(t *testing.T)` — TestExecutionClassProcessFamily 钉住：进程副作用族落在 process 类——
- `func TestExecutionClassStrictDenyUnknown(t *testing.T)` — TestExecutionClassStrictDenyUnknown 钉住：未分封的动态工具名（MCP/插件注入）
- `func containsStar(value string) bool`

### policy.go

- `func DefaultPermissionGroupList() []toolspermission.PermissionGroup` — DefaultPermissionGroupList 是默认路由组表：按工具名 glob 路由，组带对象 mode 与默认动作。
- `func DefaultPermissionRules() []toolspermission.PermissionRule` — DefaultPermissionRules 是默认的最细粒度覆盖层（args 级）：把"必须问人"和
- `func RoutePermissionGroup(groups []toolspermission.PermissionGroup, toolName string) (toolspermission.PermissionGroup, bool)` — RoutePermissionGroup 按名字 glob 路由到路由组（LMRW：最后匹配胜出）。
- `func matchToolGlob(pattern, name string) bool` — matchToolGlob 与框架 permission.matchGlob 同语义：只有 `*` 通配，整串匹配。

### policy_shell.go

- `func bashAllowListForShell(kind ShellKind) []string` — bashAllowListForShell 折出这一档壳的免打断模式（共享槽 + 方言槽）。
- `func DelegationAskTools() []string` — DelegationAskTools 返回委派面工具名单（稳定顺序的拷贝）。
- `func IsDelegationAskTool(name string) bool` — IsDelegationAskTool 报告某工具是否属于委派面（"要不要派"的那一步）。
- `func AppendDelegationAskRules(rules []toolspermission.PermissionRule) []toolspermission.PermissionRule` — AppendDelegationAskRules 把委派点 ask 并进一张规则表，并保持"尾部 deny 块"不变式：
- `func DelegationAskRules() []toolspermission.PermissionRule` — DelegationAskRules 把委派面名单折成规则表里的最细粒度覆盖（逐工具 ActionAsk）。
- `func PermissionRulesForShell(kind ShellKind) []toolspermission.PermissionRule` — PermissionRulesForShell 按**实际壳**给出同一张规则表。
- `func DefaultPermissionConfig() toolspermission.PermissionConfig` — DefaultPermissionConfig 是 manual 模式的默认权责配置：分组 + 缺位口径
- `func PermissionConfigForShell(kind ShellKind) toolspermission.PermissionConfig` — PermissionConfigForShell 按**装配期解析出的实际壳**装配默认权责配置（组合根用它）。

### policy_test.go

- `func TestGroupTableShape(t *testing.T)` — TestGroupTableShape 把**路由组表本体**钉住：组名、位、默认动作、顺序。
- `func TestDenyRulesComeLast(t *testing.T)` — TestDenyRulesFormTrailingBlock 钉住"危险命令 deny 在最末"这条顺序判据：
- `func TestTierCatalogHasSingleSource(t *testing.T)` — TestTierCatalogHasSingleSource 钉住"档位目录的唯一事实在 contract/dto"：
- `func TestDeclaredToolMetaNeverGuesses(t *testing.T)` — TestDeclaredToolMetaNeverGuesses 钉住"派生不出来就不猜"：

### tiers.go

- `func DefaultPermissionTiers() []dto.PermissionTierInfo` — DefaultPermissionTiers 返回档位目录（跨层词表的唯一事实在 dto）。
- `func TierVector(tier string) []string` — TierVector 返回档位的权限向量预设（= 该档授予的组）。

### tool_meta.go

- `func DeclaredToolMeta(name string) frameworktools.ToolMeta` — DeclaredToolMeta 返回某工具**声明的**簇属：按名字在默认路由组表里路由，
- `func ToolKindForGroup(name string) frameworktools.ToolKind` — ToolKindForGroup 把路由组翻译成框架的簇属类别。
