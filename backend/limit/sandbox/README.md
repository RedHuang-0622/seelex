# Sandbox

## 生态位

`backend/limit/sandbox` 是**进程沙箱域**：回答"即使权限已经放行，这次执行最多能碰到
什么"。它持有 provider（按平台实施隔离边界）、能力探测（Probe）、fail-closed 裁决
（Manager）与 SandboxSpec 的构造/哈希判据。

主要调用方：

- `backend/tool/registry`：执行网关（`ExecutionGateway`）经消费方端口
  `SandboxRunner`/`SandboxProcess` 消费本包——进程类工具（bash/bash_bg）的同步链与
  后台链都必经它，**不存在绕开网关直接起进程的旁路**（结构门禁
  `primitive_single_caller_test.go` 钉住）。
- `backend/engine/assemble`：组合根构造 `Manager`（读 seele.yaml `limits.sandbox`），
  经 `toolreg.NewSandboxRunnerPort` 注入。
- `backend/engine/schedule`：定时任务白名单命令复用本包的
  `ScrubEnvironment`（环境清洗判据的唯一实现）。

方案事实源：`docs/2026-11-20-tool-sandbox-permission/plan.md`。

## 职责与非职责

职责：

- SandboxSpec 的唯一构造入口（`BuildSpec`）与策略哈希（`PolicyHash`）——审批卡
  （计划面）与执行审计（实际面）用同一份哈希核对"批准组合 = 执行组合"。
- 环境变量契约（`env.go`）：基础变量透传 + 凭据清洗（`ScrubEnvironment`）/
  显式白名单（`EnvironmentForAllowlist`）。
- provider 选择与能力裁决（`manager.go`）：strict 档要求的能力缺失时**拒绝启动**
  （`dto.CapabilityError`，fail closed）；cwd_gate 档恒走 native（行为不变的兼容档）。
- 平台 provider：native（cwd_gate 策略）、windows_restricted（v1 特权剥离 + Job
  Object）、bwrap（Linux bubblewrap）、seatbelt（macOS sandbox-exec）。

刻意不做：

- 不做权限判定（要不要问人）——那在 `backend/limit/policy` + `backend/tool/registry`
  的 PermissionGate；本包只管"放行之后的执行边界"。
- 不认识业务工具——provider 只吃 `SandboxCommand`（argv 已定）与 `SandboxSpec`。
- 不反向依赖 `backend/tool/registry`（端口由消费方声明，本包经结构满足它）。
- 不谎报能力——`SandboxCapabilities` 只报**实际实施**的事实；native 恒报
  `Degraded=true`（cwd 门禁不是 OS 隔离），restricted v1 恒报 `Filesystem=false`。

## 目录结构

| 文件 | 职责 |
|---|---|
| `provider.go` | Provider / Instance 域内形状（实现侧；消费方端口在 registry） |
| `env.go` | 环境清洗判据（唯一实现）+ 白名单模式 |
| `spec.go` | BuildSpec（唯一构造入口）+ PolicyHash（计划面/实际面同锚） |
| `native.go` | cwd_gate provider；**进程树装配的唯一生产点**（含注入缝 `NewProcessTreeFactory`） |
| `manager.go` | provider 选择 + strict 能力裁决 + fail-closed |
| `restricted_windows.go` / `restricted_other.go` | Windows 受限令牌 provider（v1：特权剥离 + Job）/ 非 Windows 桩 |
| `appcontainer_windows.go` / `appcontainer_other.go` | Windows v2 AppContainer provider（真实 FS/网络隔离）/ 非 Windows 桩 |
| `bwrap_linux.go` / `bwrap_other.go` | bubblewrap provider / 非 Linux 桩 |
| `seatbelt_darwin.go` / `seatbelt_other.go` | Seatbelt provider / 非 macOS 桩 |

## 核心实现

- `Manager.Start(ctx, spec, command) (Instance, SandboxCapabilities, error)`：
  resolve → Probe →（strict）`missingCapabilities` 裁决 → provider.Start。
  workdir 与命令目录不一致时直接拒绝（"cmd.Dir 正确"不等于沙箱，但"cmd.Dir 错了"
  一定不是沙箱）。
- `nativeProvider.Start`：进程树装配（`security.NewProcessTree` + `ConfigureProcessTree`
  + `cmd.Cancel = tree.Terminate` + `WaitDelay` + `Args[0]` 对齐）——同步链与后台链
  经网关共享这一份；ctx 取消/超时由 provider 折算成 `SandboxExit.TimedOut/Canceled`。
- `restrictedProvider`（Windows v1）：`CreateRestrictedToken(DISABLE_MAX_PRIVILEGE)` +
  `CreateProcessAsUser`（CREATE_SUSPENDED → 挂 Job → Resume）。**启动前提**是
  SeAssignPrimaryTokenPrivilege + SeIncreaseQuotaPrivilege（Probe 探测，缺了就是
  不可用，不是降级）。v1 不加 restricted SID、不含 WFP——文件/网络边界如实报
  false（v2 已补上，见下）。
- `appContainerProvider`（Windows v2）：AppContainer 令牌 + 工作区 ACE 追加
  （收尾恢复原 DACL）+ SECURITY_CAPABILITIES 属性链启动 + 无 internet capability
  ⇒ **文件/网络边界真实生效**。Probe = 全链真实冒烟；caps 结构体被属性链按指针
  持有、必须钉在执行体上存活到 Close（Review 必查的生命周期点）。strict + auto
  的裁决序：AppContainer 优先于 restricted（native 恒在末位，永不冒充 strict）。
- bwrap/seatbelt：CLI 包装器。Probe 是**真实冒烟**（跑一条最小命令），不是
  `--version` 存在性检查——内核策略禁用 user namespace 时必须探出来。

## 数据流

```text
权限判定（registry middleware）→ allow/ask
        ▼
ExecutionGateway.Start/Run（registry）
  ├─ Spec = sandbox.BuildSpec（SessionID/Root/Network/Mode）
  ├─ Manager.Start：resolve → Probe → strict 裁决（缺能力 → CapabilityError）
  ├─ provider.Start → Instance（Wait/Stop/Close/Degraded）
  └─ Summary = 实际能力 + PolicyHash → 回执 execution 字段 / 审计
```

审批卡（计划面）：registry 的 `PlannedExecutionMiddleware` 在权限判定前生成
`PlannedExecution`（同一 BuildSpec/PolicyHash），随 ctx 到审批桥 → 卡面执行面行 +
`Interaction.Execution`（wire 可选字段，向后兼容）。

## 依赖方向

允许：`contract/dto`、`backend/limit/gate`（ProcessTree 机制）、`internal/winhide`、
`golang.org/x/sys/windows`（restricted provider）。

禁止：反向 import `backend/tool/registry` / `backend/engine/*` / 前端；provider
内不做业务判定。

## 并发与错误语义

- Provider 实现必须并发安全（一个 Manager 被并行会话共享）；native/受限令牌每次
  Start 建独立执行体，无共享可变状态。
- `Instance.Wait` 恰好收敛一次（正常退出 / 超时 / 取消三条路都落到 `SandboxExit`）；
  `Close` 是唯一确定回收点（Windows KILL_ON_JOB_CLOSE）。
- strict 档能力缺失只走 `*dto.CapabilityError`（调用方按 `errors.As` 归类）；
  provider 不可用（Probe 失败）同样拒绝启动——**没有静默降级**。
- 配置值（mode/provider）解析错误 fail fast（`*dto.SandboxConfigError`）。

## 扩展方式

新增 provider：实现 `Provider`（Name/Probe/Start）→ 新建带 build-tag 的文件与对应
平台桩 → 在 `assemble` 的 `NewManager` 登记处追加 → 补 `dto.SandboxProvider*` 词表
与 `primitive_single_caller_test.go` 的允许文件清单（若它起进程树）。**不要**新增
第二份"工具 → 沙箱"路由——class 判据在 `backend/limit/policy`，端口在
`backend/tool/registry`。

## Review 指南

- strict 裁决只发生在 Manager 一处（`missingCapabilities`）：provider 自己的 Probe
  只报事实、不替 Manager 决定；两处各算一份即是缺陷。
- `missingCapabilities` 的网络三态判据：all 不要求边界、none 要 caps.Network、
  allowlist 要 caps.NetworkAllowlist（v1 无 provider 实施 = strict 拒绝，不把
  "全断网"冒充"按名单放行"）。
- `PolicyHash` 的字段集是显式视图：新增安全字段必须同步进哈希视图，否则"改了判据
  但哈希不变"会静默漂移。
- native 的 `Degraded=true` 是**诚实标注**（cwd_gate 非 OS 隔离），不是缺陷；
  任何把它"修成 false"的改动都是谎报。
- 进程树原语（`security.NewProcessTree`/`ConfigureProcessTree`）只许出现在
  native.go 与 restricted_windows.go（结构门禁钉住）。

## 测试与验证

```text
go test ./backend/limit/sandbox/ -count=1
go test ./backend/tool/registry/ -run "TestBashReceipt|TestBashStrict|TestGatewayUnknown|TestPlannedExecution" -count=1
```

关键用例：`sandbox_test.go`（Manager 裁决矩阵：strict fail-closed / auto 选能者 /
cwd_gate 恒 native / 显式偏好未登记报错 / workdir 不一致拒绝）、`sandbox_test.go`
的 `TestNativeStartRunsCommand`（真实命令 + 清洗生效）、`native_assembly_test.go`
（装配行为：启动/整树终止/ctx 取消/退化诚实）、`primitive_single_caller_test.go`
（机械门禁：原语只在 provider 内、registry 无 exec.CommandContext 旁路）。
