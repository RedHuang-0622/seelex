# backend/limit/policy

## 生态位

`policy` 是权限**词表与声明**的单一落点：每个工具的权限**事实声明**
（`Effect` / `Risk` / `AlwaysAsk` / `PathArgs`，权限 v2 判定的唯一事实来源）、工具名
到路由组的目录表（前端图标 / `ToolPermissionGroups` / 执行分类的读面，**不参与判定**）、
旧档位到四模式的映射入口，以及"执行壳是什么类别"这份词表——这几件事上一共只有
**一份**实现。

它是 limit 板块里"表最多、状态最少"的一层：只有词表与纯函数，没有注册表、没有审批、
没有 IO。

**权限 v2 的判定输入**：`decls.go` 的 `defaultpolicy.Decl` 是判定的事实来源，
判据本体在上游 `tools/permission/defaultpolicy` 的 `Judge`（两旋钮：Sandbox × Approval）。
主体层 / 位运算 / 权限向量 / 规则表层 / `TierVector` 已在 S3a/S3b 删除，见
[`docs/arch/permission-model-v2.md`](../../../docs/arch/permission-model-v2.md) §4.1 的
S3 分层删除。仍在的遗留面：

- 路由组表（`DefaultPermissionGroupList`）：工具 → 组的**目录**读面（前端图标 /
  `ToolPermissionGroups` / 执行分类）；它是工具面的分类来源，不是允许/拒绝判据。
- 旧档位映射（`profile_migrate.go`，legacy: 仅读时映射）：`permission_tier` 等历史
  持久化键 → 四模式的唯一映射实现；写入一律只写 profile。

主要调用方：

- `backend/tool/registry`（执行门 `PermissionGate`：声明读面、`routeGroup`/簇属、
  被委派执行面的 Effect 允许集；判定走 `defaultpolicy.Judge`）；
- `boot/sessiondapp`（装配期的配置表、壳类别、委派面声明）；
- `application/*`、`internal/host`（工具声明的读面与目录转发）；
- 装配处把 `ProfileForLegacyTier` 注入 `kernel/limit/profile` 的 `MapLegacy` 与
  `backend/engine/schedule` 的旧记录归一。

## 职责与非职责

- 做：持有权限事实声明表（`decls.go`，v2 判定输入）、路由组目录表与位常量（目录/分类
  读面，不参与判定）、旧档位映射（`profile_migrate.go`）、把工具名路由到路由组、派生
  工具簇属、持有执行壳类别词表。
- 不做：不持有任何运行期状态（注册表、审批 broker、当前模式与配置快照都在
  `backend/tool/registry` 与消费方）；不做权限**判定**（判据是上游
  `defaultpolicy.Judge`，本包只提供声明与词表）；不做路径闸（`backend/limit/gate` 的
  ProjectScope）；不做 UI 词表（四模式目录的唯一事实在 `contract/dto`，本包只做旧值映射）。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| [`decls.go`](decls.go) | 权限 v2 的**工具事实声明表**（判定的唯一事实来源）：按注册包聚合的 `defaultpolicy.Decl`（Effect/Risk/AlwaysAsk/PathArgs）、静态查表、动态工具保守声明、缺失声明错误文案。`job_list` / `job_output` 按只读观测面声明为 `FSRead/Routine`，`job_kill` / `job_close` 按控制面声明为 `Proc/Routine`。委派点（`session_spawn` / `job_send`）的声明为 `FSWrite|Proc + Dangerous`、**不带** `AlwaysAsk`（跟着会话权限档走）；只读检索 `web_search` 声明为 `Net/Routine`、**不带** `AlwaysAsk`（2026-12-18 裁决：出网搜索本质不用 ask）；`AlwaysAsk` 只给真正对外/不可逆/本地控制面动作（`im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers` 等） |
| [`policy.go`](policy.go) | 路由组名与位常量（dto alias）、路由组目录表（LMRW）、按名字路由、glob 匹配；表只服务目录/分类，不是判据 |
| [`policy_shell.go`](policy_shell.go) | 委派面识别名单（`DelegationTools`）与默认配置装配（规则表层已随 S3b 删除） |
| [`profile_migrate.go`](profile_migrate.go) | 旧档位 → 四模式的**唯一映射**（`ProfileForLegacyTier` / `ProfileForLegacyTierMode` / `ProfileValueMode` / `ResolveProfileValue`；未知值 fail-closed 到 confirm） |
| [`tool_meta.go`](tool_meta.go) | 工具簇属的声明路径（路由组表 → `Kind`/`Groups`/`Resource`），未命中不猜 |
| [`execution_class.go`](execution_class.go) | 工具/路由组的执行副作用分类（`dto.ExecutionClass`），供子代理并发分类读面 |
| [`shellkind.go`](shellkind.go) | 执行壳类别词表（`ShellKind` / `ShellBash` / `ShellPowerShell` / `ShellCmd`） |
| [`decls_test.go`](decls_test.go) | 钉住声明表结构、与路由组表同源、动态声明保守、查表返回副本 |
| [`policy_test.go`](policy_test.go) | 钉住组名/位/默认动作/顺序、旧档位映射单一来源、簇属不猜 |
| [`execution_class_test.go`](execution_class_test.go) | 钉住组表与精确工具名都有分类、进程族分类、未知不猜 |

已删除（权限 v2 S3a，2026-11-22）：`vector.go`（`PermissionVectorCells` /
`CellsForVector` / `TagsForGroups` / `VectorForGroups` / `NormalizeVectorTag` /
`EmployeeGroupsForClass`）、`mandate.go` 与 `mandate_test.go`（组名单式 mandate：
`DelegatedMandateAllows` / `DelegatedMandateGroups`）、`policy.go` 里的主体层
（`SubjectClass` 四常量、`DefaultPermissionSubjects`、`SubjectForClass`、
`ClassForToolsPolicy`、`ClassForSceneScope`、`GrantCoversGroup`、`Resource*`）
与 `TierCells`。S3b（2026-11-22）再删规则表层：`DefaultPermissionRules` /
`PermissionRulesForShell` / `DelegationAskRules` / `AppendDelegationAskRules`、
按壳折叠的 bash allowlist（`bashAllowPatterns` / `bashAllowListForShell`）与
已删除的 `TierVector` 读面。

## 核心实现

```text
DefaultPermissionGroupList()      → 8 个路由组（含内部 adm 与公开 bash/sched；LMRW；仅目录/分类）
RoutePermissionGroup(groups, name)→ 工具名 → 路由组（未命中 = 未分封）
DeclaredToolMeta(name)            → 工具名 → 簇属声明（从路由组表派生 Kind/Groups/Resource；仅 read_file/grep_search/glob 额外声明 IsConcurrencySafe）
ToolKindForGroup(group)           → 组名 → 框架簇属类别
ProfileForLegacyTier(tier)        → 旧档位 → 四模式（ok=false = 空/未知，唯一映射）
ProfileForLegacyTierMode(tier)    → 旧档位 → 上游 Mode（未知 fail-closed 到 confirm）
ProfileValueMode(value)           → 存储值（四模式或旧档位）→ 上游 Mode
ResolveProfileValue(raw)          → 持久化值/用户输入 → 四模式 id（空 → confirm）
DelegationTools()                 → 委派面工具名单（纯识别名单；判定读声明表 Effect/Risk 随权限档走）
DefaultPermissionConfig()         → manual 基线（Mode + 路由组 + 缺位口径；Rules 为空）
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

网络（Net）与共享桌面（Desktop）不在 mandate 里（被委派面 `AllowNet` 恒 `false`），由上游
`SandboxMode.Allows` 统一拒绝；主代理面的会话级「允许联网」开关只由
`backend/tool/registry` 读会话开关送入上游 `Env.AllowNet`，不改变 mandate 语义，也不在本包
复制"哪些档能出网"的效果表。危险命令的逃逸构造在任何模式都 deny（上游
`ClassifyExec`）；被委派面没有人类可问，所以 `Ask` 一律折成 `Deny`。

## 数据流

```text
config/seelex.yaml 的 permission.mode ──→ MergePermissionConfig ──┐
旧持久化值（permission_tier，legacy: 仅读时映射）──→ ResolveProfileValue ──┴─→ backend/tool/registry 的 PermissionGate
                                                                       （只读 Mode；判定：defaultpolicy.Judge）
工具名 ──→ RoutePermissionGroup ──→ DeclaredToolMeta ──→ 注册表条目的簇属（仅目录/分类）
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
  `DeclaredToolMeta` 未命中 ⇒ 返回零值簇属。旧档位/未知值经
  `ResolveProfileValue` / `ProfileValueMode` 时，空值 → `confirm`、未知值由调用方显式
  报错（`ProfileValueMode` fail-closed 到 `confirm`）。
- **路由组表不是判据**：它只回答"这个工具归哪一族"，供图标、目录与并发分类；
  allow/deny 只由 `defaultpolicy.Judge` + 工具声明决定。

## 扩展方式

- 新增工具：在 `decls.go` 的声明表里按注册包补一行 `defaultpolicy.Decl`，**并且**
  在 `DefaultPermissionGroupList` 的 `Match` 里分封（目录/执行分类仍读组表，S4 前
  两处都不是可选的）。未声明工具会让装配完成时的启动门禁失败
  （`backend/tool/registry.ValidateToolDeclarations`）。
- 新增执行壳：在 `shellkind.go` 加常量，并在执行层方言表
  （`backend/tool/registry/shell_fact.go` 的 `shellCommandArgs`）补 argv 口径；
  权限白名单已随 S3b 删除，不需要再补规则表。
- 新增委派工具：加进 `DelegationTools` **并且**在声明表补 `FSWrite|Proc + Dangerous`
  （**不带** `AlwaysAsk`：`full` 放行不开卡、`confirm/auto_high` 问人一次、`plan`
  沙箱拒绝、被委派面 ask→deny 零卡）；真正对外/不可逆/本地控制面工具才带 `AlwaysAsk: true`。
- 新增只读检索类工具（如 `web_search`）：**不带** `AlwaysAsk`——检索公开信息不是对外投递，
  出网能力只由沙箱轴表达（2026-12-18 裁决）。
- 新增路由组：同步 `decls.go` 的声明、`execution_class.go` 的分类与
  `backend/tool/registry` 的目录读面；组不再承载"谁能用"（那层已删除）。
- 新增/调整旧档位映射：只改 `profile_migrate.go`（唯一实现），不要在应用层、调度器或
  前端再写一份 `switch`；四模式词表本身属于 `contract/dto`。

## Review 指南

- 最容易错的是"顺手多写一份表"：任何第二张"工具 → 组"、第二份四模式目录或第二份
  "工具 → Effect" 都是缺陷。
- 声明表只写**事实**（Effect/Risk/AlwaysAsk/PathArgs），不写判定结论；在声明里表达
  "允许/拒绝"即越界。
- 路由组表是 LMRW：新组必须排在会匹配同名工具的宽组之后；`bash` 组必须最后。
- 路由组表只服务目录/图标/执行分类；任何"按组 Allow/Deny"的新代码都是把第二份判据
  带回来（判定只能走 `defaultpolicy.Judge` + 声明表）。
- 委派面**识别**名单是 `DelegationTools`；委派点的判定不再靠 `AlwaysAsk`，而是声明表
  的 Effect/Risk 随权限档判定（2026-12-17 裁决：委派跟着权限档走）。`AlwaysAsk` 只给
  真正对外/不可逆动作，不能拿来替代委派档位。
- 表里的中文注释是判据的一部分（解释"为什么这条在这里"），改判据时同步改注释。

## 测试与验证

```text
gofmt -l backend/limit/policy
go build ./...
go vet ./...
go test ./backend/limit/policy/ ./backend/tool/registry/ -count=1
go test ./test/ -run 'TestEveryRegisteredToolIsRouted|TestEveryRegisteredToolHasDecl' -count=1
```

判据层的消费侧用例在 `backend/tool/registry`（判定矩阵、被委派面零审批卡、声明读面），
它们经 `policy.*` 的导出面覆盖同一份声明表。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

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
- `func TestJobToolsDeclSplitObservationVsControl(t *testing.T)` — TestJobToolsDeclSplitObservationVsControl 钉住 job_* 声明按副作用拆成两行：
- `func TestJobToolsApprovalBehaviorByMode(t *testing.T)` — TestJobToolsApprovalBehaviorByMode 用上游 Judge + 本包声明表钉住拆分后的审批行为：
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
- `func RoutePermissionGroup(groups []toolspermission.PermissionGroup, toolName string) (toolspermission.PermissionGroup, bool)` — RoutePermissionGroup 按名字 glob 路由到路由组（LMRW：最后匹配胜出）。
- `func matchToolGlob(pattern, name string) bool` — matchToolGlob 与框架 permission.matchGlob 同语义：只有 `*` 通配，整串匹配。

### policy_shell.go

- `func DelegationTools() []string` — DelegationTools 返回委派面工具名单（稳定顺序的拷贝）。
- `func IsDelegationTool(name string) bool` — IsDelegationTool 报告某工具是否属于委派面（"要不要派"的那一步）。
- `func DefaultPermissionConfig() toolspermission.PermissionConfig` — DefaultPermissionConfig 是 manual 模式的默认权责配置：路由组表 + 缺位口径。

### policy_test.go

- `func TestGroupTableShape(t *testing.T)` — TestGroupTableShape 把**路由组表本体**钉住：组名、位、默认动作、顺序。
- `func TestLegacyTierMappingIsSingleSource(t *testing.T)` — TestLegacyTierMappingIsSingleSource 钉住"旧档位→四模式的映射只有一份"：
- `func TestDeclaredToolMetaNeverGuesses(t *testing.T)` — TestDeclaredToolMetaNeverGuesses 钉住"派生不出来就不猜"：

### profile_migrate.go

- `func ProfileForLegacyTier(tier string) (string, bool)` — ProfileForLegacyTier 把旧档位名折成四模式 id。ok=false 表示空值/未知值。
- `func ProfileForLegacyTierMode(tier string) defaultpolicy.Mode` — ProfileForLegacyTierMode 把旧档位名折成上游 Mode（判定层直接用它构造 Preset）。
- `func ProfileValueMode(value string) defaultpolicy.Mode` — ProfileValueMode 把**存储值**（四模式 id 或旧档位名）折成上游 Mode：
- `func ResolveProfileValue(raw string) (profile string, ok bool)` — ResolveProfileValue 把一个持久化/用户输入值折成四模式 id：

### tool_meta.go

- `func DeclaredToolMeta(name string) frameworktools.ToolMeta` — DeclaredToolMeta 返回某工具**声明的**簇属：按名字在默认路由组表里路由，
- `func ToolKindForGroup(name string) frameworktools.ToolKind` — ToolKindForGroup 把路由组翻译成框架的簇属类别。
