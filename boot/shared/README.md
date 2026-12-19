# boot/shared

## 生态位

`boot/shared` 是各运行节点组合根共用、但无业务状态的窄能力：健康读数、拓扑词表、
sessiond 角色词表与跨节点错误哨兵。

## 职责与非职责

职责：共享纯策略和线上稳定词表。非职责：不持有 Store、Application、Backend、
Runtime、连接或任何运行状态。

## 文件结构

| 文件 | 职责 |
|---|---|
| `health.go` | Health、NewHealth、WriteVersion。 |
| `topology.go` | mono/split 拓扑解析。 |
| `sessiond.go` | sessiond role/kind/policy 词表。 |
| `role_assembly.go` | 角色装配表 `RoleAssembly`：四张表（session / subsession / worker / dot-session）+ 查表 + 调用面协议方法并集。内核只读字段、不读角色名（AGENTS.md §8.5）。`worker` 是 Dot 派工 Worker 的顶层执行角色（无父、TeammateSpec、TeammateTurnFace、被委派执行面）。 |
| `errors.go` | 跨组合根错误哨兵。 |

## 核心实现与数据流

函数只做值转换或格式化；调用方在装配期读取结果，运行期不依赖全局可变状态。

### 角色装配面（B9 后）

| 字段 | session | subsession | dot-session |
|---|---|---|---|
| `RegisterBuiltinTools` / `RegisterProductTools` | true | true | false（纯管家白名单） |
| `RegisterChildSessionTools`（`session_spawn` / `job_send` / `goal_milestone`） | true | false（嵌套闸门） | true（派工账本） |
| `InstallDispatchPort` / `AssembleTeamwork` / `SubsessionProgressReporter` / `InstallSubsessionSpawner` | false（B9） | true | false |
| `AttachSubSessionStore` | false（B9） | true | false |

`session` 角色只暴露作业契约工具面（`session_spawn` / `job_*` / `goal_milestone`）；
旧 `subagents_*`、`subagent_*` 与 `goal_plan` / `goal_work` / `goal_item` / `goal_join` /
`goal_close` / `team_*` 不再注册。`subsession` 的旧执行面随 B10 整批删除。
`worker` 角色（2026-12-20）是 Dot 派工 Worker 的顶层执行角色：`RejectsParent=true`（不建
父子拓扑）、`TeammateSpec=true`（`--role=worker --spec` 接 Agent Profile）、
`TeammateTurnFace=true`（每回合走被委派执行面：零审批卡、按插件 include 收窄工具）。

## 依赖方向

只允许标准库与 `contract/hub`。禁止依赖任何组合根、Application、Backend、Store 或前端。

## 并发、存储与安全语义

无后台 goroutine、无持久化、无秘密读取。错误与词表保持只读。

## 扩展方式与 Review 指南

仅当两个以上运行节点确实共用同一语义时新增内容；禁止把状态机或装配流程放进本包。

角色差异只以**数据**形式新增：加角色 = 加一张 `RoleAssembly` 表（登记进 `roleAssemblyOrder`）；
加能力面 = 加字段并让真正需要的角色登记它。`e2e` 的 `TestRoleAssemblyFieldsAreAllUsed`
会钉住「每个字段至少被一张表非零使用」，`TestHostInvocationsMatchRoleAssemblyTable`
会钉住「表里的方法名与 `application/hub` 的 `UnitMethod*` 常量逐字相同」。
表里的方法名是**字符串**（本包不 import `application/hub`），漂移由 e2e 门禁负责。

## 测试与验证

```text
go test ./boot/shared ./boot/hubapp ./boot/sessiondapp ./boot/frontendapp ./boot/supervisorapp -count=1
```

## 文件与函数索引

### health.go

- `func NewHealth(binary, version string, ready bool, notes ...string) Health`
- `func (h Health) WriteJSON(w io.Writer) error`
- `func WriteVersion(w io.Writer, version string) error`

### topology.go

- `func ParseTopology(value string) (Topology, error)`
- `func ResolveTopology(raw, frontend string, explicit bool) (Topology, error)`

### role_assembly.go

- `type RoleAssembly struct{ ... }` —— 身份与校验面 / 生命周期面 / 装配面 / 调用面四组字段。
- `func DefaultRoleAssembly() RoleAssembly`
- `func RoleAssemblyFor(role string) (RoleAssembly, bool)`
- `func RoleAssemblyRoles() []string`
- `func ProtocolInvokeMethods() []string`
- `const SubsessionChildRole` —— spawn 侧写进子进程 argv 的角色名（派工契约，不是角色分支）。
