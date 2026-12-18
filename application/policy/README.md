# application/policy

## 生态位

permission profile / allow-desktop / allow-net / effort / plugin 切换用例。主要调用方是
`application/assembly` 的兼容 Service、GUI Bridge 和会话装配路径。

本包不拥有配置事实：角色默认账号与 Runtime 账号路由由注入端口实现持有。

## 职责

- 在持久化失败时回滚 Runtime 角色账号。
- 为旧 Service 提供可逐方法迁移的窄应用组件。
- 固定 permission profile（四模式）与「允许操作电脑」「允许联网」两个会话级能力开关、
  Effort 与 Plugin 切换的应用顺序。
- 以 identity alias 暴露 Backend profile 的 `Deps/Gate`，供 core permission-profile
  host 装配。
- 以 identity alias/forwarder 暴露 Backend limits、Knobs 与 release-window 入口。

## 非职责

- 不缓存第二份角色账号。
- 不承载角色权限向量（权限 v2 S3c 已删除：判定唯一收敛到 `defaultpolicy.Judge`）。
- 不直接访问 SessionStore、Runtime、配置文件或 GUI。
- 不导入 `application/assembly`，也不持有完整 `Service`。

## 文件结构

- `application.go`：窄端口、`Deps`、`RoleApplication` 与 3 个角色账号用例。
- `switch.go`：`SwitchDeps`、`SwitchApplication` 与策略切换。
- `skill_activation.go`：`SkillActivationPort` 消费方契约。
- `profile_facade.go`：`ProfileDeps` / `ProfileGate` identity alias。
- `limits_facade.go`：Limits/Knobs/KnobsHost alias 与基座函数转发。

## 核心实现

`RoleApplication` 通过两个调用时访问器取得：

- `RoleDefaultsPort`：角色默认账号的读写；
- `contract.AccountRoleSelectionPort`：角色账号的 Runtime 热路由。

权限 v2 S3c（2026-11-22）删除了 `PermissionRegistryPort` / `PermissionLayerPort`
与 `RestoreRolePermissions` / 各权限向量方法：角色级权限向量不再有判定消费者。

Skill 激活判据仍由 `backend/engine/skill.Activator` 唯一实现；Application
只持有 `SkillActivationPort`，由 Wiring adapter 注入。
Profile facade 不实现模式解析或持久化；这些判据仍只在 `kernel/limit/profile`。
Limits facade 不复制默认表、Knobs 状态或窗口边界，所有语义仍只在 `kernel/limit`。

`SwitchApplication` 的权限面只做**编排**：

- `SetPermissionProfile` / `SetPermissionProfileFor` 接受四模式 id 与旧档位值；旧值经
  装配处注入的 `LegacyProfile`（唯一实现 `backend/limit/policy.ProfileForLegacyTier`）
  折算，未识别的值显式失败，绝不静默落到 `full`。返回 `(生效模式, 被折算的原值, error)`。
- `SetAllowDesktop` / `SetAllowDesktopFor` 写同一会话的独立收窄开关；它**不是第五个
  模式**，关掉时 Desktop 效果由执行门拒绝。
- `SetAllowNet` / `SetAllowNetFor` 写同一会话的「允许联网」开关（默认关）；它**不是第五个
  模式**，只决定 `workspace_write` 档的沙箱效果表是否含 `Net`（`plan` 永不可联网、`full`
  恒可联网，由上游效果表决定）。写盘失败原样上报。
- `SetFullAccess` 只写 profile（on → `full`、off → `confirm`），**不**自动打开
  AllowDesktop / AllowNet；写盘失败原样上报，不再压成 `false`。
- `EffectivePermissionProfile` 读会话生效模式（含进程默认回退）。

插件切换有两条路径（2026-12-19 缺陷 D5）：

- `SwitchPlugin`：用户 `#` 路径，要求全部会话空闲，重建历史并重置对话；
- `SwitchPluginInTurn`：模型侧 `switch_plugin` 工具体内调用，调用者正在回合里，
  **不清历史、不重置对话**；激活/停用插件后调 `BuildSystemPrompt` 重建 promptStack
  （identity + 新插件 base + instructions）并调 `ReapplySessionPrompt` 把本会话此刻
  该有的完整 system（含新插件技能目录）立即下发给引擎。工具 handler 不再直写
  plugin.md 原文（旧的 `ApplyPluginPrompt` 已删）。

## 数据流

```text
Service compat -> application/policy.RoleApplication -> injected ports
                                                        ├─ Session adapter
                                                        └─ Runtime account router
```

## 依赖方向

允许依赖 `contract`、`contract/dto`、`contract/protocol` 与
`application/session/viewstate` 的只读投影形状。禁止依赖 `application/assembly`、具体
`backend/**` 实现、`gui/**` 或 `tui/**`。

## 并发与错误

- 组件自身无共享可变状态，不新增锁。
- 端口由调用时解析，支持装配后替换和测试 fake。
- 端口缺失显式返回 `ErrRolePermissionsUnavailable`，不静默假装写入成功。

## 扩展方式

新增角色策略用例时扩展 `Deps` 中真实需要的端口和方法。若底层规则已存在于
`contract/dto` 或宿主端口，不得在包内复制。

## Review 指南

- 检查 Runtime 账号更新失败或落盘失败时是否保持旧路由。
- 检查本包未反向导入 core 或具体基础设施。
- 检查没有重新引入权限向量判据（判定只属于 `backend/limit/policy`）。

## 测试与验证

```text
go test ./application/policy/... -count=1
go test ./application/assembly -run Role -count=1
go test ./application/... -count=1
go test -race ./application/... -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### application.go

- `func NewRoleApplication(deps Deps) *RoleApplication` — NewRoleApplication constructs the role policy application.
- `func (application *RoleApplication) RoleAccount(sessionID, role string) (string, bool, error)` — RoleAccount reads a role's explicit default account.
- `func (application *RoleApplication) SetRoleAccount(sessionID, role, account string) error` — SetRoleAccount applies a role account to the runtime before persisting it
- `func (application *RoleApplication) RestoreRoleAccounts(sessionID string) error` — RestoreRoleAccounts applies all explicitly stored role accounts to the
- `func (application *RoleApplication) roleDefaults() RoleDefaultsPort`
- `func (application *RoleApplication) runtime() contract.AccountRoleSelectionPort`

### application_test.go

- `func TestRoleApplicationRoleAccountRoundTrip(t *testing.T)`
- `func TestRoleApplicationRollsBackRuntimeAccountOnPersistenceFailure(t *testing.T)`
- `func TestRoleApplicationFailsLoudlyWithoutRoleDefaults(t *testing.T)`
- `func (fake *roleDefaultsFake) RoleAccount(sessionID, role string) (string, bool, error)`
- `func (fake *roleDefaultsFake) SetRoleAccount(sessionID, role, account string) error`
- `func (fake *runtimeAccountFake) SetRoleAccount(role, account string) error`

### limits_facade.go

- `func Apply(l Limits)`
- `func Get() Limits`
- `func ValidateSessionReleaseWindow(window int) error`
- `func SetSessionReleaseWindow(window int)`
- `func ApplySessionReleaseWindow(window int) (int, error)` — ApplySessionReleaseWindow validates first, then changes the process limit.
- `func NewKnobs(host KnobsHost) *Knobs`

### limits_facade_test.go

- `func TestLimitsFacadeTypesAreBackendIdentity(t *testing.T)`
- `func TestApplySessionReleaseWindowValidatesBeforeMutation(t *testing.T)`

### skill_activation_boundary_test.go

- `func TestCoreDoesNotImportSkillActivator(t *testing.T)`
- `func policyRepositoryRoot(t *testing.T) string`

### switch.go

- `func NewSwitch(deps SwitchDeps) *SwitchApplication` — NewSwitch constructs the policy switching application.
- `func (application *SwitchApplication) ActivateSkill(name string) (model.SkillInfo, error)` — ActivateSkill activates one Skill.
- `func (application *SwitchApplication) SetReasoningEffort(effort string) error` — SetReasoningEffort changes the reasoning effort.
- `func (application *SwitchApplication) SetLoopLimit(limit int) error` — SetLoopLimit changes the loop limit.
- `func (application *SwitchApplication) SetSessionReleaseWindow(window int) (int, error)` — SetSessionReleaseWindow changes the session release window.
- `func (application *SwitchApplication) SessionReleaseWindow() int` — SessionReleaseWindow reads the session release window.
- `func (application *SwitchApplication) SetFullAccess(on bool) (bool, error)` — SetFullAccess maps full-access state to the permission profile: on → full,
- `func (application *SwitchApplication) SetPermissionProfile(value string) (string, string, error)` — SetPermissionProfile persists and applies one permission profile to the view
- `func (application *SwitchApplication) SetPermissionProfileFor(sessionID, value string) (string, string, error)` — SetPermissionProfileFor persists and applies one permission profile to an
- `func (application *SwitchApplication) SetAllowDesktop(on bool) (bool, error)` — SetAllowDesktop 切视图会话的「允许操作电脑」收窄开关并返回**真正生效**的值。
- `func (application *SwitchApplication) SetAllowDesktopFor(sessionID string, on bool) (bool, error)` — SetAllowDesktopFor 设置指定会话的「允许操作电脑」开关。
- `func (application *SwitchApplication) SetAllowNet(on bool) (bool, error)` — SetAllowNet 切视图会话的「允许联网」开关并返回**真正生效**的值。
- `func (application *SwitchApplication) SetAllowNetFor(sessionID string, on bool) (bool, error)` — SetAllowNetFor 设置指定会话的「允许联网」开关。
- `func (application *SwitchApplication) EffectivePermissionProfile(sessionID string) string` — EffectivePermissionProfile returns the effective session profile, including the
- `func (application *SwitchApplication) normalizeProfileInput(value string) (profile string, foldedFrom string, err error)` — normalizeProfileInput 把用户输入折成四模式 id。
- `func (application *SwitchApplication) effectiveAllowDesktop(sessionID string) bool` — effectiveAllowDesktop 读当前生效的桌面开关（快照发布用；读面缺失 = false）。
- `func (application *SwitchApplication) effectiveAllowNet(sessionID string) bool` — effectiveAllowNet 读当前生效的联网开关（快照发布用；读面缺失 = false）。
- `func (application *SwitchApplication) SwitchEffort(level string) error` — SwitchEffort applies a selected or cycled effort level.
- `func (application *SwitchApplication) SwitchPlugin(ctx context.Context, name string) error` — SwitchPlugin activates/deactivates one process plugin and rebuilds history.
- `func (application *SwitchApplication) SwitchPluginInTurn(ctx context.Context, sessionID, name string) error` — SwitchPluginInTurn 是主代理在回合内经 switch_plugin 工具切换插件的用例。
- `func (application *SwitchApplication) ReloadPlugins(ctx context.Context) error` — ReloadPlugins 重新扫描插件根并把差异事务式应用（GUI「插件 Skill」页刷新键，

### reload_plugins_test.go

- `func TestReloadPluginsRescansAndRepublishes(t *testing.T)` — TestReloadPluginsRescansAndRepublishes 钉住刷新键的**应用层判据**：
- `func TestReloadPluginsReportsFailureWithoutRepublishing(t *testing.T)`
- `func TestReloadPluginsWithoutPortIsAnHonestError(t *testing.T)`

### switch_external_test.go

- `func TestPolicyApplicationDelegatesPolicyOperations(t *testing.T)`
- `func TestPolicyApplicationFullAccessWritesProfileOnly(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileFullPath(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileFoldsLegacyValue(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileRejectsUnknown(t *testing.T)`
- `func TestPolicyApplicationEffectivePermissionProfileUsesSessionFallback(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileForExplicitSession(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileStopsOnPersistAndRuntimeErrors(t *testing.T)`
- `func TestPolicyApplicationSetPermissionProfileDoesNotResolveNonFull(t *testing.T)`
- `func TestPolicyApplicationSetAllowDesktopWritesIndependentSwitch(t *testing.T)`
- `func TestPolicyApplicationSetAllowNetWritesIndependentSwitch(t *testing.T)`
- `func TestPolicyApplicationSwitchEffortRunsFullPath(t *testing.T)`
- `func TestPolicyApplicationSwitchEffortStopsOnIdleCycleAndApplyErrors(t *testing.T)`
- `func TestPolicyApplicationSwitchPluginActivatesAndRebuilds(t *testing.T)`
- `func TestPolicyApplicationSwitchPluginOffAndErrors(t *testing.T)`
- `func boolWord(value bool) string`

### profile_facade_test.go

- `func TestProfileFacadeTypesAreBackendIdentity(t *testing.T)`
