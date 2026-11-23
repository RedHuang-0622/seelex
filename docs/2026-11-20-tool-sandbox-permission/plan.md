# 工具运行沙箱与权限体系改造方案

> 状态：已批准方案；**M1–M6 已实施**（契约/判据/沙箱域包/执行网关/诚实迁移/审批卡执行面/配置——见 [implementation-record.md](implementation-record.md)；步骤 7/8/10 与 Windows v2 为登记的后续里程碑）
> 日期：2026-11-20
> 目标：把“审批是否放行”和“放行后能碰到什么”拆成两条独立但串联的安全边界。

## 设计目标

用一句话说：

> 权限系统决定这次操作“要不要问人、让不让做”；沙箱系统决定“即使已经允许做，也只能碰到哪些文件、网络和资源”。

改造后的基本规则：

1. `full` 只表示免人工审批，不表示跳出沙箱。
2. 所有具有宿主副作用的工具都经过同一个执行入口，至少包括 `bash`、`bash_bg`、
   插件/MCP 子进程和 `computer_*`。
3. 请求严格沙箱但当前平台无法提供时，直接失败；不得静默退化成普通
   `exec.Command`。
4. 一次审批只绑定一次确定的调用、工作区版本和沙箱策略，不能换个命令继续复用。
5. 子代理、角色会话和定时任务不能自行提权；后台执行沿用派发时的同一份策略。
6. GUI、TUI 和模型只能提交请求，不能决定“实际隔离级别”。

## 当前问题

现状不是“沙箱实现得不够强”，而是三种边界被混在了一起：

- `ProjectScope`：应用层路径解析，保护普通文件工具；
- Permission/Approval：判断是否允许调用以及是否要问人；
- Process management：超时、Job Object/进程组回收。

真正的 `bash` 仍然由 `exec.CommandContext` 直接启动，`CommandSandbox` 端口只被装配和保存，
没有进入执行链。因此当前准确名称应是“项目作用域 + 权限审批”，不是“OS 级 Agent 沙箱”。

## 领域归属与不变式

### 领域归属

| 内容 | 归属 |
|---|---|
| 跨层稳定的沙箱请求、能力、错误和 UI 摘要 | `contract/dto` |
| 工具能力分类、档位向量、allow/ask/deny 纯规则 | `backend/limit/policy` |
| 人工审批请求、等待、裁决和过期 | `backend/limit/approval` |
| 沙箱 provider、平台 launcher、能力探测和进程生命周期 | 新领域包 `backend/limit/sandbox` |
| 工具调用进入安全门和选择 sandbox provider 的消费方端口 | `backend/tool/registry` |
| provider、policy、approval 的最终装配 | `backend/engine/assemble` |
| 给 GUI/TUI 的审批摘要、实际隔离能力和降级状态 | `application` → `middle/protocol` |

刻意不放进：

- 不把平台判断、ACL、WFP、bubblewrap 参数塞进 `Router`；
- 不让 `contract/dto` 依赖 `os/exec` 或任何平台实现；
- 不让 `backend/limit/sandbox` 反向依赖 `backend/tool/registry`；
- 不在 GUI 里做最终安全判断。

### 聚合与不变式

聚合根是“一次工具调用”（`ToolInvocation`），从策略解析开始到进程销毁结束。

必须始终成立：

1. hard deny 先于审批，任何档位都不能覆盖。
2. strict 模式下，能力探测失败或所需能力缺失时，任何进程都不得启动。
3. 档案位、网络、路径、资源和实际 provider 能力是一个整体，不能由不同层各算一份。
4. 审批结果绑定 `session + tool + normalized_args + workspace_revision + policy_hash`。
5. 子代理权限不超过父会话；定时任务使用创建时保存的显式能力快照，不把“无人审批”
   解释成 `full`。
6. 同一个调用的同步、后台和会话销毁路径必须使用同一份 sandbox instance。

## 设计模式选择

| 模式 | Go 实现 | 应用位置 | 理由 |
|---|---|---|---|
| Strategy | Consumer 定义 interface，构造期注入 | 本地、Linux、macOS、远端 provider | 同一权限策略可切换隔离后端 |
| Factory + DI | `NewSandboxManager(config, providers...)` | 组合根 `backend/engine/assemble` | 平台差异只在装配表出现 |
| Adapter | provider 结构满足消费方接口 | Windows/bwrap/Seatbelt/VM | 不把第三方 CLI/Token/ACL 类型泄漏进工具域 |
| Chain of Responsibility | Tool middleware | classify → path → permission → sandbox → execute | 顺序即安全语义 |
| Strategy/Table | 路由表附带 `ExecutionClass` | `backend/limit/policy` | 避免再建第二张“工具 → 权限”表 |

## 方案对比

| 维度 | 方案 A：只修 bash | 方案 B：统一执行网关（推荐） | 方案 C：全部迁到远端 VM |
|---|---|---|---|
| 核心做法 | 把 `CommandSandbox` 接回 `scopedBash`，其余路径不动 | 所有副作用工具进入一个 Execution Broker，内部按 class 选 provider | 本地只留 UI，全部命令和文件操作进云端 sandbox |
| 安全覆盖 | 低，后台任务、插件、桌面工具仍可旁路 | 高，策略和审计有唯一入口 | 最高，但桌面和本地仓库体验变化大 |
| 内聚性 | 中，安全判断继续散在 handler | 高，执行与判定边界清晰 | 高，但产品形态被重写 |
| 改动面 | 小 | 中到大 | 很大 |
| 可测试性 | 中，只能逐工具补洞 | 高，可跑统一逃逸测试矩阵 | 高，但需要远端测试基础设施 |
| 可回滚性 | 高 | 高，provider 和 mode 可配置切换 | 低，涉及部署与数据迁移 |
| 用户体验 | 基本不变 | 基本不变，严格模式下增加少量网络/外部路径审批 | 冷启动、上传、网络延迟明显 |

推荐 **方案 B + 可选方案 C**：

- 主路径保留本地执行体验；
- 本地由平台 OS sandbox 强制边界；
- 高风险任务或宿主机无法安全隔离时，再选择远端 microVM provider；
- 不把云端沙箱作为所有普通编码任务的默认路径。

最大风险：Windows 本地强隔离需要 ACL、受限 Token、网络过滤和首次配置 helper，
兼容成本明显高于普通子进程。必须以红测和渐进 provider 落地，不能一次替换全部路径。

## 目标架构

```text
模型/前端提交 ToolInvocation
          │
          ▼
Tool Metadata: ExecutionClass
          │
          ▼
Policy Resolver ── hard deny ──► 拒绝
          │
          ├─ allow ─────────────┐
          └─ ask → Approval ────┤
                                ▼
                         SandboxSpec
                                │
                         Provider Probe
                                │
                能力不足 + strict ──► fail closed
                                │
                                ▼
                       SandboxInstance
                    Exec / Files / Stream
                         Stop / Cleanup
                                │
                                ▼
                     结果 + 实际能力审计
```

### 工具分类

`ExecutionClass` 放在现有工具路由表中，不新增平行表：

| class | 例子 | 默认执行方式 |
|---|---|---|
| `pure` | 内存查询、格式化 | 进程内，无沙箱 |
| `workspace_read` | `read_file`、`glob` | 沙箱文件面或句柄级只读根 |
| `workspace_write` | `write_file`、`edit_file` | 沙箱文件面或句柄级可写根 |
| `process` | `bash`、`bash_bg` | 强制 process provider |
| `network` | 下载、联网检索、包安装 | process provider + network policy |
| `desktop` | `computer_*` | 只能进隔离桌面；strict 下无隔离桌面则拒绝 |
| `remote` | SSH | 远端 capability + host allowlist，不按本地根冒充隔离 |
| `unknown` | 未分类 MCP/插件 | strict 下默认拒绝 |

### split 模式下的消息边界

消息传递必须遵守现有 split 拓扑，不允许为了沙箱改造增加一条“前端直接调用
sessiond 内部对象”的旁路。现状依据见
[`session-split-implementation-spec.md`](../../arch/session-split-implementation-spec.md)
与 [`2026-11-07-split-only-transport/plan.md`](../../2026-11-07-split-only-transport/plan.md)。

节点职责固定为：

| 节点 | 拥有的东西 | 明确不拥有 |
|---|---|---|
| Frontend（GUI/TUI/headless） | 展示 snapshot/event、提交 `turn.on` / `turn.off`、回答 `interaction.answer` | 不解析命令正文，不生成 `SandboxSpec`，不直接启动或停止 sandbox |
| Hub/控制板 | 路由、租约、事件落盘顺序、观察者扇出、审批 relay、断线 replay | 不执行工具，不判断路径，不选择 OS sandbox |
| Sessiond/session host | 一次工具调用的权限解析、审批请求、sandbox provider、进程生命周期、工具事实上报 | 不直接写前端状态，不跨会话复用宿主 |
| Sessiond/subsession | 继承父会话边界的更窄执行 | 不能自行扩大权限或使用不同 provider |
| Sandbox helper/provider（新增） | 受限 Token/ACL/WFP、bubblewrap、Seatbelt 或远端执行面 | 不认识业务工具，不决定是否要问人 |
| Remote executor（可选） | 远端 workspace、进程和网络隔离 | 不绕过本地 permission proposal，也不伪造本地 capability |

标准消息流：

```text
Frontend
  └─ turn.on{client_msg_id}
       └─ Hub
            └─ host.deliver
                 └─ Sessiond
                      ├─ classify + permission
                      ├─ 需要审批
                      │    ├─ host.approval.open{decision_id, interaction, sandbox}
                      │    │       └─ Hub → event/snapshot → Frontend
                      │    └─ interaction.answer
                      │            └─ Hub → host.resolve
                      ├─ Probe/Start sandbox
                      ├─ host.append{tool.started, execution}
                      ├─ host.append{tool.completed/interrupted, execution}
                      └─ 进程/approval 事实先落盘，再进入 Hub 推送
```

跨进程语义必须明确：

1. **工具执行控制面只认按会话路由的 host 方法**。前端不能持有
   `SandboxProcess`、channel、函数回调或 `*exec.Cmd`。
2. 审批 open/closed 是可恢复事实，必须沿用 `host.approval.open/closed` 并先落盘；
   卡片里带 `decision_id`、权限摘要、`SandboxSpec`、能力缺口和过期时间。
3. 工具结果、输出增量、sandbox 实际能力使用既有 `host.append` 语义事件上报；
   Hub 只排序和扇出，不解释文件/网络策略。
4. 前端断线不会停止 sessiond 或 sandbox；重连从 cursor 走 `replay → synced`，
   按 `(session_id, seq)` 去重，不能因为重复投递产生第二次审批或第二次执行。
5. Hub 背压时遵守 `queue full → gap → replay → synced`，前端必须显示“可能缺帧，
   正在补齐”，不能把缺帧当成执行失败。
6. 同一会话多前端同时观察时，任意一个前端只能提交一次 answer；其余前端通过
   `approval.closed` 关闭卡片。权限裁决仍由 sessiond 的 approval owner 产生。
7. Hub/sessiond 重启后，从已落盘的 approval、tool 和 sandbox 事实重建显示；
   不得依赖某个前端仍然在线。

### split wire 契约

沿用 JSONL v1 帧和 `host.invoke` 隧道，不新增前端直连沙箱的方法。建议只做
可选字段扩展，并提升一次 `ProtoVersion`：

- `InteractionView`：追加 `sandbox` 摘要和 `approval_binding`；
- `ApprovalEventPayload`：追加同一份 `sandbox` 摘要，保证 Hub 重启后卡片可重建；
- 工具 started/completed 事件的 payload：追加 `execution`，包含
  `provider`、`isolation`、`network_policy`、`degraded` 和 `policy_hash`；
- `session.snapshot`：从已落盘事件恢复当前待批卡和最近一次执行能力；
- 所有新字段向后兼容为可选，但 strict 模式缺少关键字段时拒绝执行；
- 禁止把密钥、完整命令环境或 provider 私有句柄写入事件和审计。

### 权限与沙箱分开建模

建议把一次调用的安全结果分为两组：

```text
PermissionDecision
  Action: allow | ask | deny
  Capabilities: read/write/exec/network/desktop/remote
  Scope: session/project/workspace/global
  Reason
  ApprovalBinding

SandboxSpec
  Mode: off | cwd_gate | strict
  ReadRoots / WriteRoots / DenyPaths
  Network: none | allowlist | all
  EnvAllowlist / SecretHandles
  CPU / Memory / PIDs / Disk / Time
  Desktop: none | isolated
```

`PermissionDecision` 回答“敢不敢让它做”；`SandboxSpec` 回答“它最多能碰什么”。
两者都由同一次 `ToolInvocation` 派生，但分别测试。

### 档位新语义

| 档位 | 人工审批 | 强制边界 |
|---|---|---|
| `manual` | 写、命令、网络、桌面逐项询问 | 仍然总是进入 strict sandbox |
| `edit` | 工作区内改文件免问 | 仍然不能访问工作区外或任意网络 |
| `auto` | 沙箱内命令免问 | 不因此获得宿主机权限；越界能力仍询问或拒绝 |
| `full` | 自动免问 | **不等于跳过 sandbox** |
| `unsafe_host`（新，显式单独开启） | 允许宿主执行 | 明确标记“不进沙箱”，默认关闭，不能由普通档位隐式开启 |

为兼容现有持久化，可先保留 `full` 名称，但必须在 UI 和文档中明确它只控制审批。
后续再引入独立的 `host_execution` 开关，避免破坏旧配置。

### 权限强化点

1. `hard deny` 始终先执行，任何档位不能覆盖。
2. 审批卡显示命令、读写根、网络策略、沙箱模式和风险；用户批准的是完整组合。
3. 审批 token 绑定调用摘要与工作区 revision；参数或目标变化后必须重新审批。
4. 子代理和员工会话采用父权限与自身权限的交集。
5. 定时任务在创建时记录显式 capability grant；触发时不得因“无人审批”自动变成全权。
6. 插件/MCP 必须在 manifest 中声明 `ExecutionClass`；未声明者在 strict 下不可执行。
7. 所有审批和实际隔离能力进入同一条审计记录，避免 UI 说已隔离但执行层没有隔离。

## 核心接口

跨层 DTO 放在 `contract/dto`，不包含 OS 行为：

```go
type SandboxMode string

const (
	SandboxOff     SandboxMode = "off"
	SandboxCWDGate SandboxMode = "cwd_gate"
	SandboxStrict  SandboxMode = "strict"
)

type SandboxSpec struct {
	SessionID        string
	ProjectID        string
	WorkspaceRoot    string
	Workdir          string
	ReadRoots        []string
	WriteRoots       []string
	DenyPaths        []string
	Network          NetworkPolicy
	EnvAllowlist     []string
	Resources        ResourceLimits
	Mode             SandboxMode
	Desktop          string
}

type SandboxCapabilities struct {
	Isolation      SandboxMode
	Filesystem     bool
	Network        bool
	ResourceLimits bool
	Desktop        bool
	Degraded       bool
	Reason         string
}
```

Consumption-side port 放在 `backend/tool/registry`；实现不能反向依赖工具域：

```go
// 由 backend/tool/registry 定义，backend/limit/sandbox 通过结构满足。
type SandboxRunner interface {
	Probe(context.Context, dto.SandboxSpec) (dto.SandboxCapabilities, error)
	Start(context.Context, dto.SandboxSpec, dto.SandboxCommand) (SandboxProcess, error)
}

type SandboxProcess interface {
	Stdout() io.Reader
	Stderr() io.Reader
	Wait(context.Context) (dto.SandboxExit, error)
	Stop(context.Context) error
	Close() error
}
```

后台作业保存的是 `SandboxProcess` 和 sandbox 句柄，而不是裸 `*exec.Cmd`。
这样本地进程、Windows Token session、bubblewrap 和远端 VM 才能共用同一生命周期。

## 实现步骤

| # | 步骤 | 主要文件 | 设计模式 |
|---|---|---|---|
| 0 | 写红灯：证明当前 bash 能看到宿主环境、越界文件、任意网络；增加“router 必须调用 sandbox”的结构门禁 | `backend/tool/registry/*_test.go`、`backend/limit/gate/*_test.go` | Test Double |
| 1 | 在现有路由表追加 `ExecutionClass`、默认 sandbox 要求和 capability，不建第二张表 | `backend/limit/policy/policy.go`、`contract/dto` | Table/Strategy |
| 2 | 建立最小 `ExecutionBroker`，先覆盖同步 `bash`，统一处理 probe、fail-closed、challenge/report | `backend/tool/registry/execution_gateway.go` | Chain + Strategy |
| 3 | 完成“诚实迁移”：真实 `cmd.Env` 清洗；回执、UI 和诊断显示实际 `isolation`；strict 不可用直接拒绝 | `router.go`、sandbox DTO、application DTO | Adapter |
| 4 | split 协议接线：sessiond 上报 approval/tool execution 事实，Hub 只落盘与扇出，前端从事件恢复 UI | `contract/hub`、`boot/sessiondapp`、`application/hub`、`driver/hubclient` | Message + Adapter |
| 5 | 新包实现 Windows v1：受限 Token + 工作区 ACL + Job Object + WFP；后台命令保存 sandbox process | `backend/limit/sandbox/windows*`、`async_run.go`、`job_tools.go` | Factory + Adapter |
| 6 | 权限 v2：`PermissionDecision + SandboxSpec` 一次生成；审批 token 绑定调用摘要和工作区 revision | `backend/limit/approval`、`contract/approval.go` | Chain + Value Object |
| 7 | 文件工具改走句柄级 containment 或 sandbox 文件 API；补 symlink、junction、TOCTOU | `backend/tool/registry/router.go`、`backend/tool/io/fs` | Adapter |
| 8 | 覆盖 `computer_*`、插件/MCP：要么进入隔离桌面/进程，要么在 strict 下明确拒绝 | `backend/tool/computer`、装配与 manifest | Strategy + fail closed |
| 9 | Linux/WSL2 接 bubblewrap + namespace + seccomp；macOS 接 Seatbelt | `backend/limit/sandbox/linux*`、`darwin*` | Adapter |
| 10 | 可选远端 provider：OCI、gVisor 或 microVM，复用同一 `SandboxSpec` 和生命周期 | `backend/limit/sandbox/remote*` | Strategy |

### Windows 落地顺序

1. v1 使用受限 Token、工作区 ACL、Job Object 和 WFP。它已经能挡住大多数普通文件、
   网络和进程逃逸，同时比 AppContainer 更容易兼容本地工具链。
2. v2 再增加 AppContainer/package identity 档位，用于更严格的任务。
3. 首次严格模式配置允许有显式 setup helper；能力未准备好时 fail closed。
4. 不把“`cmd.Dir` 正确”当作 Windows 沙箱完成。

## 下游影响矩阵

| 生产者/消费者 | 变化 |
|---|---|
| Policy 表 | 工具声明新增 class、capability、默认 sandbox；仍是唯一路由表 |
| Approval | Request 增加 sandbox 摘要和 binding；旧 Proposal 字段保持兼容 |
| `bash` / `bash_bg` | 不再直接创建 `exec.Cmd`；作业表保存统一 process handle |
| File tools | 路径结果从普通 string 逐步迁移到受限 handle 或 sandbox FS |
| Computer use | strict 下要求隔离桌面，否则不注册或返回明确拒绝 |
| MCP/Plugin | manifest 必须声明副作用类别；unknown 在 strict 下拒绝 |
| Application/GUI | 展示 actual isolation、network policy、degraded/fail reason |
| Scheduler/Subagent | 只能收紧权限；不能从无人审批推导 full |
| Storage/Wire | 新增 DTO 字段保持 JSON 向后兼容；旧记录缺省为 `cwd_gate` |
| Hub 协议 | `InteractionView`、approval 事件和 tool 事件增加可选 execution 投影；提升 `ProtoVersion` |
| Sessiond Host | 负责生成权限决定、审批事实和 sandbox 能力；不得把执行控制藏在前端回调里 |
| Hub/Driver | 只路由、落盘和 replay；断线重连不得重复审批或重复执行 |

## 测试策略

### 多节点联调门禁

沙箱和权限改造不能只用同进程 unit test 证明完成。必须使用真实产物联调：

```text
frontend（GUI/TUI/headless）
        ↕ pipe JSONL
hub / control board
        ↕ host link
sessiond / session host
        ↕ provider boundary
sandbox helper（Windows Token/ACL/WFP 或 bwrap/Seatbelt）
        ↕ optional
remote executor
```

联调矩阵至少覆盖：

| # | 节点组合/故障 | 必须证明 |
|---|---|---|
| N1 | Frontend + Hub + 1 个 Sessiond + Sandbox helper | `turn.on → 审批 open → answer → host.resolve → tool.started/completed → 前端收齐` 全链路可达 |
| N2 | 两个 Frontend 观察同一会话 | 两边看到同一 `(session_id,seq)` 时间线；一端回答审批，另一端收 `approval.closed`；只有一次执行 |
| N3 | 2–4 个 Sessiond 并行处理不同会话 | lease/epoch 不串会话；sandbox 根、审批和文件写不互相污染 |
| N4 | 父会话 + subsession | 子会话继承或收窄父权限；不能选择更宽的 provider；父会话退出时子进程和 sandbox 可回收 |
| N5 | 审批等待期间 Frontend 断开再重连 | 从 cursor 收到 replay/synced；卡片和 `decision_id` 不丢失；不重复执行 |
| N6 | 审批等待期间 Hub 重启 | 从落盘 approval 事实重建卡片；回答仍能通过当前 host 生效，孤儿卡有明确处置 |
| N7 | Sessiond 被杀或 Sessiond 崩溃 | epoch 接管；旧 sandbox 进程被清理；未完成 item 标 interrupted；不伪造成功 |
| N8 | Frontend 关闭但后台 `bash_bg` 在跑 | Hub/sessiond 继续持有作业；重新附着后能取回输出和终态；不产生第二个 job |
| N9 | 慢 Frontend / 队满 | `gap` 后能 replay 补齐；慢客户端不拖垮 Hub，不影响其他前端 |
| N10 | strict provider 不可用 | sessiond 在启动进程前返回结构化 capability error，经 Hub/前端明确展示，不降级执行 |
| N11 | 可选的远端 executor | 同一 `SandboxSpec`、审批绑定和事件语义成立；本地 provider 与远端 provider 不出现两套安全判据 |

验收必须保留可追踪证据：

- 每个场景记录 `session_id`、`decision_id`、`epoch`、落盘 seq、推送 seq；
- 对照日志证明事件先落盘再推送；
- 重连前后使用同一 cursor，断言无空洞、无重复副作用；
- 使用真实 `hub`、`sessiond` 和 sandbox helper 进程，不接受只用 in-memory fake 的结论；
- Windows 至少跑一次 Job Object/进程树回收；远端模式至少跑一次网络/文件逃逸；
- 进程级测试建议以 `SEELEX_PROCESS_TEST=1` 和仓库 `test/` 套件为入口，具体命令在实施时随真实产物更新。

### 结构门禁

- 本机进程创建只能经过统一 gateway 和 provider；远端传输可以拥有独立网络客户端，
  但不得在工具 handler 里私自启动本机副作用进程。
- 每个注册工具必须有 `ExecutionClass`；未分类者在 strict 下拒绝。
- `Runtime.sandbox` 不得再次成为写出后没人读的字段。
- 同步、后台、重试、Docker 自动恢复必须走同一个 process factory。
- Frontend 不得 import `backend/limit/sandbox`；Hub 不得 import sandbox provider；
  sandbox provider 不得认识 GUI、driver 或 TUI。
- sessiond 的审批和工具执行事实只能通过现有 split host 方法上报；禁止新增
  前端到 sessiond 的进程内回调。

### 安全用例

- 项目内读写成功，项目外、用户 home、`.seelex` 配置和会话目录失败。
- `cd /`、绝对路径、Python/Node/PowerShell、子进程、符号链接、junction 均不能逃逸。
- 网络默认 `none`；allowlist 下只允许规定 domain/IP/port。
- `OPENAI_API_KEY`、`AWS_SECRET_ACCESS_KEY` 等不出现在子进程环境。
- CPU、内存、PID、输出、超时超限可观察，停止能回收整棵进程树。
- 后台命令退出、会话归档、应用关闭后不遗留进程或 sandbox。

### 权限用例

- `full` 仍然受 strict sandbox 约束。
- 审批后篡改 command、workdir、network 或 workspace revision 必须重新审批。
- A 会话审批不能给 B 会话使用。
- 子代理不能超过父会话；角色会话不能借宿主面板获得更宽权限。
- 定时任务不能在触发时把空权限解释成 full。
- 未声明副作用的 MCP/Plugin 在 strict 下不可执行。

### 跨平台矩阵

Windows、Linux/WSL2、macOS 各跑同一组文件、网络、环境、资源、子进程和逃逸用例。
Windows 的 Job Object 退化路径、bubblewrap 缺失、Seatbelt 不支持项都必须有明确结果，
不得出现“测试绿了但实际退化成普通进程”。

## 兼容与回滚方案

- 配置保留 `sandbox.mode = off | cwd_gate | strict`；
- `strict` 是目标默认；迁移期 `cwd_gate` 只能作为显式、可见的兼容模式；
- provider 由组合根按 `auto | windows_restricted | bwrap | seatbelt | remote` 选择；
- 回滚是切换 provider/mode，不是让各工具 handler 恢复各自拼 `exec.Command`；
- 旧 `CommandSandbox` 接口在统一 gateway 接管后删除，避免第二份沙箱抽象；
- 旧 DTO 字段保留读取兼容，但新执行面只读新 `SandboxSpec`；
- 在 provider 稳定前保留当前执行路径作为单一 gateway 内的 `cwd_gate` strategy，
  完成逃逸测试后再删除。

## 完成标准

改造完成不是“某个工具测试通过”，而是：

1. 所有副作用工具都经过同一执行网关；
2. 权限决定和实际隔离能力同时出现在审批与审计中；
3. `full` 不会绕过沙箱；
4. strict 不支持时 fail closed；
5. 同步、后台、子代理、定时任务和桌面工具都没有未登记的旁路；
6. 审批、工具进度和 sandbox 能力在 split 消息中可恢复、可去重、可 replay；
7. 多节点联调矩阵通过，且日志能证明“先落盘、后推送”和“重连不重复执行”；
8. 三平台同一套逃逸测试通过，且能明确列出仍不支持的能力。
