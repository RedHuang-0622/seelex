# kernel/limit/profile

## 生态位

`kernel/limit/profile` 是「主会话权限模式」的落点：**会话级持久化**、**生效模式解析**，以及
**执行门 / 审批面 / 视图快照**三处的同步口径。

权限 v2 M3（2026-11-22）把「档位（tier，manual/edit/auto/full）」整体替换为上游四模式
（profile，confirm/auto_high/plan/full）；包名随语义从 `kernel/limit/tier` 改为
`kernel/limit/profile`。四模式与 `AllowDesktop` / `AllowNet` 两个会话级能力开关是**主代理面**的词表；被委派面
（subagent / teammate / worker）不经过本包：执行门按 mandate `workspace_write × never`
立项、零审批卡、越界以 `AccessRefusal` 回给被委派者。路由组表也不在这里，且不参与判定
（见 `backend/limit/policy`）。

旧档位只是**读取时**的映射：`MapLegacy` 由装配处注入唯一实现
（`backend/limit/policy.ProfileForLegacyTier`），本包不复制 switch；`Read` 只读不写盘，
一次性写回只发生在 `RestoreFor`（见「数据流」）。

主要调用方：

- `application/assembly`（门面：`SetPermissionProfile` / `SetFullAccess` 用例，以及切换路径）——
  经 `application/policy.ProfileDeps/ProfileGate` identity alias 装配宿主面后调用本包；
  门面侧只留一行转发与宿主适配；
- 已删除的 `kernel/limit/tier` 包时代，这些判据曾散在 legacy 文件 `application/assembly/{session_permission_tier.go,session_scope.go,service_interaction.go}`（已改名）；2026-10-16 随 M5-R-limitc **接收者转移**到此处（plan §2.8）。

## 职责与非职责

**做**：

1. 解析某会话的**生效模式**（会话槽优先，未选择回退进程默认；旧档位值经**注入的映射函数**
   折成四模式；未知值 fail-closed 到 `confirm`）；
2. 会话级设置的**读写**（`Persist` / `Read` / `PersistAllowDesktop` / `ReadAllowDesktop` /
   `PersistAllowNet` / `ReadAllowNet`，含"未装配端口 = 内存态降级"）；
3. 把模式与两个能力开关（「允许操作电脑」「允许联网」）**落地**到会话槽 + 执行门 + 审批
   自动放行（`ApplyProfile`），并在会话切换恢复时把视图快照重算成该会话的值
   （`SyncViewLocked`）。

**不做**：不持有状态、不加锁；不定义四模式词表（在 `contract/dto`：
`PermissionProfile*` / `ValidPermissionProfile` / `NormalizePermissionProfile`）；不实现旧档位→
模式的映射表（唯一实现在 `backend/limit/policy.ProfileForLegacyTier`，由装配处经 `MapLegacy`
注入——本包只 import 契约，不得反向依赖 backend）；不实现执行门
（`backend/tool/registry` 的 `PermissionGate`）与审批 broker（`backend/limit/approval`）——它只
调用它们。**「允许操作电脑」与「允许联网」都不是第五个模式**：它们是作用在模式之上的
会话级能力开关，默认关；Desktop 的拒绝发生在执行门（宿主策略包装），Net 只把开关值送进
上游 `defaultpolicy.Env.AllowNet`（效果表仍只有上游一份），均不在本包自行判定。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `profile.go` | `Deps`（宿主面）+ `SettingStore` / `Units` / `View` / `Gate` 端口 + 全部判据与落地动作 |
| `profile_test.go` | 端口契约用例（生效模式解析与回退、旧档位经注入映射折算、未知值 fail-closed、脏值落成 confirm、桌面/联网开关默认 false 与持久化、未装配端口的降级、非视图会话不写快照） |
| `profile_writeback_test.go` | 一次性写回用例（只有 legacy 值恢复时写回一次、已是四模式不写、未知值不覆盖用户数据） |

## 核心实现

- `Deps` 是**值语义**的宿主面集合：`Settings`（会话级设置，nil = 内存态降级）、`Units`（会话槽，
  Unit 自带锁）、`Approval`（`contract.ApprovalBroker`，nil = 无审批面）、`View`（视图会话 ID 与
  锁内写快照）、`Gate`（写执行门，带模式与桌面/联网两个能力开关）、`DefaultProfile`
  （进程默认模式）、`MapLegacy`（旧档位→模式，装配处注入）。
- 加锁纪律：`Deps` 自己不加锁。`SnapshotSessionID` / `WriteProfile` 由**已持宿主视图锁**的调用方
  使用；`ViewSessionID` 由实现方自行持锁、只该在锁外调用。
- 一次切换要保的不变量：**快照里的模式 == 当前视图会话真正生效的模式**（两个能力开关同理）。漏掉
  一次，用户看到的就是上一个会话的值——"以为免审其实要问人"只是别扭，"以为要问人其实免审"
  是安全问题。

## 数据流

```text
用户切模式（门面 SetPermissionProfile）
  词表归一（contract/dto）→ Persist（先落盘）→ ApplyProfile（槽 + 门 + 审批面）
  → 门面写快照并发布 runtime.changed

会话切换 / 冷加载恢复
  Read（旧档位经 MapLegacy 折成模式；读不到按"未选择"；只读不写盘）
  → ApplyStored（未知值 fail-closed 到 confirm 并落槽；空值不写模式槽，但桌面开关与快照仍落地）
  → SyncViewLocked
  → RestoreFor：只有"由 legacy 折来"的值才 Persist 写回一次（store 同一次写入清空
     legacy 字段，下次启动不再走这条分支；写失败不阻断恢复，下次启动重试）
```

## 依赖方向

允许：标准库、`contract`（含 `contract/dto` 词表）、`contract.ApprovalBroker`。
禁止：`application/*`、`session`（会话域由宿主经 `Units` / `Settings` 端口代劳）、`store`、
`backend/*`（旧档位映射由装配处注入，不反向依赖判据包）。

## 并发、存储与错误语义

- 本包**无状态**：`Deps` 每次调用由宿主装配一次，方法本身不持锁、可并发调用（宿主端口各自持锁）。
- `Read` **含磁盘读、不写盘**：调用方不得持有宿主视图锁（否则与切换路径互锁）；一次性
  写回只由 `RestoreFor` 在读完并落地后触发。
- 存储语义：模式落"会话级用户设置"（项目级会话元数据 blob，键 `permission_profile` /
  `permission_allow_desktop` / `permission_allow_net`），不是 `SessionRecord`——后者在当前存储布局下写不进去也读不回来
  （理由逐字记在门面文件头）。旧键 `permission_tier` 是 legacy: 仅读时映射，不写回。
- 错误语义：写盘失败**显式报错并保持原模式**；读失败按"未选择"处理（模式是增强项，不该阻断切换）。

## 扩展方式

- 新增一种"模式来源"：只改 `EffectiveProfile` 的优先级链（一处判据），不要在调用方再写一份解析。
- 新增一个落地面（比如另一种门）：在 `ApplyProfile` 里加一格、宿主面加一个端口；不要把落地顺序复制到调用方。

## Review 指南

- `EffectiveProfile` 的优先级是否被改动？未知值是否仍 **fail-closed 到 confirm**？
- 旧档位映射是否仍只有一份（`backend/limit/policy.ProfileForLegacyTier`）？本包是否又抄了 switch？
- 快照重算是否仍在"同一次临界区"里发生（会话切换路径）？非视图会话是否仍不写视图快照？
- 有没有第二份"生效模式"解析或第二份"落地动作"出现在调用方？
- `Deps` 是否被塞进状态/锁（破坏"无状态、宿主持锁"的口径）？

## 测试与验证

```text
go test ./kernel/limit/profile/ -count=1
go test ./application/assembly/ -run 'PermissionProfile|Permission' -count=1   # 门面级集成（切模式、切会话镜像、脏值）
go test ./backend/limit/approval/ -count=1                              # 审批面按会话归属
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### profile.go

- `func (d Deps) EffectiveProfile(sessionID string) string` — EffectiveProfile 返回指定会话生效的权限模式（G4：会话槽优先；未选择回退进程默认）。
- `func (d Deps) EffectiveAllowDesktop(sessionID string) bool` — EffectiveAllowDesktop 返回指定会话的「允许操作电脑」开关（默认 false）。
- `func (d Deps) EffectiveAllowNet(sessionID string) bool` — EffectiveAllowNet 返回指定会话的「允许联网」开关（默认 false）。
- `func (d Deps) FullAccessFor(sessionID string) bool` — FullAccessFor 是模式的**兼容派生读面**：full 模式 ⇔ 旧的全权开启。
- `func (d Deps) Persist(sessionID, profile string) error` — Persist 把模式写进会话级设置（"" = 清除该会话的选择）。
- `func (d Deps) PersistAllowDesktop(sessionID string, allow bool) error` — PersistAllowDesktop 把「允许操作电脑」开关写进会话级设置。
- `func (d Deps) PersistAllowNet(sessionID string, allow bool) error` — PersistAllowNet 把「允许联网」开关写进会话级设置。
- `func (d Deps) Read(sessionID string) string` — Read 读取该会话持久化的权限模式（"" = 从未选择 / 未装配设置端口 / 读失败）。
- `func (d Deps) ReadAllowDesktop(sessionID string) bool` — ReadAllowDesktop 读取该会话的「允许操作电脑」开关（未装配/读失败 = false）。
- `func (d Deps) ReadAllowNet(sessionID string) bool` — ReadAllowNet 读取该会话的「允许联网」开关（未装配/读失败 = false）。
- `func (d Deps) ApplyStored(sessionID, storedProfile string, allowDesktop, allowNet bool)` — ApplyStored 把持久化模式与两个能力开关落到该会话的内存槽 + 执行门 + 审批自动放行，并把**视图会话**的生效模式重算进进程快照。
- `func (d Deps) ApplyProfile(sessionID, profile string, allowDesktop, allowNet bool)` — ApplyProfile 把**已校验**的模式与两个能力开关落到会话槽 + 执行门 + 审批面（不改视图快照；快照由调用方按自己的发布口径写）。
- `func (d Deps) RestoreFor(sessionID string)` — RestoreFor 读回并落地该会话的模式与两个能力开关（非锁内衔接场合的便捷入口）。
- `func (d Deps) SyncViewLocked(sessionID string)` — SyncViewLocked 把 sessionID 的**生效模式**重算进进程快照。
- `func (d Deps) SyncGateFor(sessionID string)` — SyncGateFor 按会话模式同步执行门（G4：chat 起点调用，保证每个会话都按自己的选择运行）。

### profile_test.go

- `func (units *fakeUnits) UnitPermissionProfile(sessionID string) (string, bool)`
- `func (units *fakeUnits) SetUnitPermissionProfile(sessionID, profile string)`
- `func (units *fakeUnits) UnitPermissionAllowDesktop(sessionID string) (bool, bool)`
- `func (units *fakeUnits) SetUnitPermissionAllowDesktop(sessionID string, allow bool)`
- `func (units *fakeUnits) UnitPermissionAllowNet(sessionID string) (bool, bool)`
- `func (units *fakeUnits) SetUnitPermissionAllowNet(sessionID string, allow bool)`
- `func (view *fakeView) ViewSessionID() string`
- `func (view *fakeView) SnapshotSessionID() string`
- `func (view *fakeView) WriteProfile(sessionID, profile string, allowDesktop, allowNet bool)`
- `func (settings *fakeSettings) SessionPermissionProfile(sessionID string) (string, error)`
- `func (settings *fakeSettings) SessionPermissionAllowDesktop(sessionID string) (bool, error)`
- `func (settings *fakeSettings) SessionPermissionAllowNet(sessionID string) (bool, error)`
- `func (settings *fakeSettings) SetSessionPermissionProfile(sessionID, profile string) error`
- `func (settings *fakeSettings) SetSessionPermissionAllowDesktop(sessionID string, allow bool) error`
- `func (settings *fakeSettings) SetSessionPermissionAllowNet(sessionID string, allow bool) error`
- `func (approval *fakeApproval) SetPermissionAutoApprovalFor(sessionID string, on bool)`
- `func legacyMap(raw string) (string, bool)` — legacyMap 模拟装配处注入的唯一映射实现（生产是
- `func TestEffectiveProfilePrefersSlotThenDefault(t *testing.T)` — TestEffectiveProfilePrefersSlotThenDefault：会话槽优先；未选择回退进程默认；
- `func TestEffectiveProfileFoldsLegacySlotValue(t *testing.T)` — TestEffectiveProfileFoldsLegacySlotValue：会话槽里若是旧档位值，经注入映射折成
- `func TestApplyProfileTouchesSlotGateAndApproval(t *testing.T)` — TestApplyProfileTouchesSlotGateAndApproval：一次落地写三处（槽 / 门 / 审批面），
- `func TestApplyStoredFoldsDirtyValueAndMirrorsView(t *testing.T)` — TestApplyStoredFoldsDirtyValueAndMirrorsView：存储脏值 fail-closed 到 confirm 并
- `func TestSyncViewLockedOnlyForViewSession(t *testing.T)` — TestSyncViewLockedOnlyForViewSession：只有当前视图会话会被写；空 ID 不写。
- `func TestAllowDesktopDefaultsOffAndPersists(t *testing.T)` — TestAllowDesktopDefaultsOffAndPersists：「允许操作电脑」默认 false；持久化后读回。
- `func TestAllowNetDefaultsOffAndPersists(t *testing.T)` — TestAllowNetDefaultsOffAndPersists：「允许联网」默认 false；持久化后读回；
- `func TestPersistAndReadDegradeWithoutSettings(t *testing.T)` — TestPersistAndReadDegradeWithoutSettings：未装配端口 = 内存态降级（不报错、读回空）。
- `func TestReadMapsLegacyTier(t *testing.T)` — TestReadMapsLegacyTier 覆盖"旧持久化只有 tier 时读出正确 profile"的端到端读面：

### profile_writeback_test.go

- `func (s *writeBackStore) SessionPermissionProfile(string) (string, error)`
- `func (s *writeBackStore) SessionPermissionAllowDesktop(string) (bool, error)`
- `func (s *writeBackStore) SessionPermissionAllowNet(string) (bool, error)`
- `func (s *writeBackStore) SetSessionPermissionProfile(_, value string) error`
- `func (s *writeBackStore) SetSessionPermissionAllowDesktop(string, bool) error`
- `func (s *writeBackStore) SetSessionPermissionAllowNet(string, bool) error`
- `func testLegacyMap(raw string) (string, bool)` — testLegacyMap 是测试替身：生产环境注入的是 policy.ProfileForLegacyTier
- `func TestRestoreForWritesBackLegacyTierOnce(t *testing.T)`
- `func TestRestoreForDoesNotWriteBackValidProfile(t *testing.T)`
- `func TestRestoreForDoesNotWriteBackUnknownValue(t *testing.T)`
