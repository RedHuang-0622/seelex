# 实施记录：工具运行沙箱与权限体系改造（M1–M6）

> 日期：2026-11-20（当晚至次日凌晨）
> 方案事实源：[plan.md](plan.md)（拟议方案）
> 状态：**M1–M6 已实施**（本文档是实施记录，不是长期事实来源；当前实现以代码与
> 模块 README 为准）。plan.md 中未实施的步骤（7 句柄级 containment、8 隔离桌面、
> 10 远端 provider）见文末「登记的后续里程碑」。

## 交付总览

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M1 契约与判据 | `contract/dto/sandbox.go`（Mode/Spec/Command/Exit/Capabilities/ExecutionClass/ExecutionSummary/两类结构化错误）+ `backend/limit/policy/execution_class.go`（组默认 + 工具例外的单一分类判据） | 完成 |
| M2 沙箱域包 | 新包 `backend/limit/sandbox`：Provider/Instance 形状、env 清洗判据下沉（唯一实现）、BuildSpec/PolicyHash、Manager（选择 + strict 裁决 + fail-closed）、native / windows_restricted / bwrap / seatbelt 四 provider（各带平台桩） | 完成 |
| M3 执行网关 | `backend/tool/registry/execution_gateway.go`：消费方端口 SandboxRunner/SandboxProcess + ExecutionGateway；同步 bash 与 bash_bg（后台作业表存 SandboxProcess 不再存裸 exec.Cmd / 自建接口）接入 | 完成 |
| M4 诚实迁移 | bash 回执 `execution` 摘要（provider/isolation/network/env_scrubbed/degraded/policy_hash）；bash_bg 取回回执透出同一摘要；strict 不可用 → 结构化 CapabilityError；删除旧 `security.CommandSandbox`（gate/sandbox.go 退役）；schedule 改用 `sandbox.ScrubEnvironment` | 完成 |
| M5 审批卡执行面 | `PlannedExecutionMiddleware`（权限判定前写 ctx）→ 审批桥（boot/sessiondapp）读出 → 卡面执行面行 + `contract.ApprovalRequest.Execution` → `model.Interaction.Execution` → `contract/hub.InteractionView.Execution`（RawMessage 透传，JSON 向后兼容） | 完成 |
| M6 配置落地 | `kernel/limit.SandboxLimits`（`limits.sandbox.mode/provider`，零值 = cwd_gate）+ 出厂 `config/seelex.yaml` 显式 `sandbox: {mode: cwd_gate, provider: auto}` + 装配接线（NewManager 平台 provider 全登记 + Deps 注入） | 完成 |

## 领域归属（与 plan.md §领域归属对照）

| 内容 | 实际落点 |
|---|---|
| 跨层 DTO / 词表 / 结构化错误 | `contract/dto/sandbox.go` |
| ExecutionClass 判据 | `backend/limit/policy/execution_class.go`（组默认表 + 少量工具例外，每条例外带理由） |
| provider / launcher / probe / fail-closed | `backend/limit/sandbox`（新域包） |
| 消费方端口 SandboxRunner / SandboxProcess | `backend/tool/registry/execution_gateway.go`（结构满足经 `sandboxRunnerBridge` 一次跨接口赋值 + 编译期钉子） |
| provider/policy 装配 | `backend/engine/assemble/runtime_build.go`（`NewManager` + `NewSandboxRunnerPort` + Deps 注入） |
| 审批卡执行面 | `registry.PlannedExecutionMiddleware` → `boot/sessiondapp/permission.go` 桥 → contract/protocol/hub 三层可选字段 |

刻意不放进：Router（无平台判断）、contract/dto（无 os/exec）、sandbox（不反向依赖
工具域）、GUI（不做最终安全判断）。

## 唯一实现 / 删除清单（AGENTS §8 证据）

删除的重复实现（文件:行 → 新唯一位置）：

1. `backend/limit/gate/sandbox.go`（旧 `CommandSandbox` 端口 + nativeProjectCWD +
   旧 `SandboxCapabilities` + `commandShell`/`commandShellArgs`）→ **整文件退役**。
   - `commandShell`/`commandShellArgs` 是 shell_fact 判据的第二份 → 判据唯一在
     `backend/tool/registry/shell_fact.go`。
   - `ScrubEnvironment`/`isSensitiveEnvName` → `backend/limit/sandbox/env.go`
     （schedule 的调用点同步改）。
   - `FileExists`/`IsWSLBash`（非沙箱判据）→ `backend/limit/gate/fsutil.go` 留守。
2. `backend/engine/assemble/runtime.go` 的 `sandbox security.CommandSandbox` 死字段
   （"装配和保存、没人调用"）→ 删除；替换为 `sandboxRunner toolreg.SandboxRunner`
   真实注入。
3. `backend/tool/registry/router.go` 的 `newProcessTreeCommand`/`startWithProcessTree`/
   `newExecProcessTree`（进程树装配）→ `backend/limit/sandbox/native.go`
   `nativeProvider.Start`（唯一生产点 + 测试注入缝 `NewProcessTreeFactory`）。
4. `backend/tool/registry/async_exec.go` 的本地 `processTree` 最小接口 →
   `SandboxProcess` 消费方端口（同形状，作业表存统一执行体）。
5. `async_run.go` 的 `asyncWaitDelay` → `sandbox/native.go` `nativeWaitDelay`
   （装配的家在这里，兜底值只写一份）。

结构门禁（编译器/扫描钉住"只剩一份"）：

- `sandbox/primitive_single_caller_test.go`：进程树原语（security.NewProcessTree /
  ConfigureProcessTree）只许出现在 native.go + restricted_windows.go；注入缝恰一处；
  **registry 的 router.go/async_run.go 禁止出现 `exec.CommandContext(`，必须 `r.gateway.`**。
- `registry/execution_gateway.go`：`var _ SandboxProcess = sandbox.Instance(nil)` +
  bridge 编译期断言（实现侧形状漂移先红）。
- `policy/execution_class_test.go`：组表精确名全覆盖（新增工具没分类即红）。

## 语义变更（与 plan.md 一致）

- `full` 档仍受沙箱约束（沙箱在权限放行之后的执行链上，full 只免审批）。
- strict 档：Provider 实施不了声明的边界 → 进程拒绝启动（`*dto.CapabilityError`）。
  Windows v1 restricted 无文件/网络边界 → **Windows 上 strict 显式拒绝执行**（可见
  缺口，等待 v2 AppContainer/WFP），出厂档 cwd_gate 行为不变。
- cwd_gate 档的 bash 回执如实标 `degraded=true` + 原因——不再把"cwd 对了"说成"隔离了"。
- 审批卡（进程类）追加执行面行（档位/provider/网络策略/policy_hash）+ 结构化
  `Execution` 字段；计划面与执行面共用 `sandbox.BuildSpec` + `PolicyHash` 同锚。
- wire：`Interaction.Execution` / `InteractionView.Execution` 均为可选字段
  （旧前端/旧数据缺省不渲染，不拒绝）。

## 过程中的真实红→绿（不止"测试绿了"）

1. **Degraded 判据被 Close 污染**（M3 迁移时红）：
   `TestSyncChainStaysSilentWhenTreeIsHealthy` + `TestScopedBashPublishesDiagnosticStages`
   在健康机器上红——网关在 `Wait()` 之后读 `Degraded()`，而 Wait 内部已 Close（job
   句柄归零 → `job==0` 判据翻转）。根因修复在判据 owner（`gate/process_tree_windows.go`）：
   `Degraded()` 以**挂载事实**为准（新增 `attachSucceeded` 锚），Close 后读数稳定；
   回归钉 `TestDegradedStableAcrossClose`（含退化形态对照）。
2. **装配漏登记平台 provider**（M6 时红）：`NewManager` 生产调用点最初只传 native，
   strict 档在"有真实 provider 的平台"上也会错误 fail closed。修：assemble 全量登记
   `NewRestricted/NewBwrap/NewSeatbelt`（各平台桩自动 Probe 失败被跳过）。
3. **网关对 provider 契约违约的守卫**：Start 成功却返回 nil 执行体 → 显式错误而不是
   Wait 处 panic（测试 `TestBashStrictFailClosed` 最初经此暴露）。
4. **结构预算与判据误用的收尾修复**（终验时红）：
   - `TestBM001DependencyBudgetIsFrozen`：登记 4 条新依赖边（assemble/schedule/
     registry/sandbox 各自的合法新边，均带理由入 `backendEdgeBudget`）。
   - `TestBM001FileSizeBudget`：schedule.go（951>949）按"要长大先拆"把命令执行体
     `runCommand` 拆到新文件 `backend/engine/schedule/exec.go`（行为零变化）；
     registry_state.go（687>678）把计划面档位解析收进 `execution_intent.go` 的
     `PlannedExecutionStage`、`asMetaMiddleware` 归位同域（670 ≤ 678）。
   - `TestEnsureConfigFileSeedsDefaultThenReadsIt`：出厂档新增 sandbox 块后，
     `internal/bootseed/assets/config/seelex.yaml` 内嵌种子经
     `scripts/sync-bootseed-defaults.ps1` 同步（逐字节一致钉回绿）。
   - `TestSubsessionJobCloseKillsChildWithoutKill`：该测试曾把 `tree.Degraded()==true`
     当"句柄已关"的探针——那是**判据误用**（Degraded 语义 = 只配按 PID 杀；本次修复
     后 Close 不再翻转读数）。删除探针断言，OS 级验收回归它本来就该用的
     "KILL_ON_JOB_CLOSE ⇒ 子进程从进程表消失"（父死子亡实测保留）。

## 验证

```text
gofmt -l .                              # 干净（.tmp 缓存除外）
go build ./...                          # PASS
CGO_ENABLED=0 GOOS=linux go build ./... # PASS（bwrap provider 真实编译；本机无 linux cgo 工具链，CGO 关闭口径）
GOOS=darwin go build ./backend/...      # PASS
go test ./backend/... ./kernel/... ./contract/... -count=1   # 全绿（唯一红 = 既有
# TestAssemblyChainRealPartitionReceiptMatchesShippedPartition：工作树未提交的
# plugins/curated.yaml onlyoffice 改动与测试期望不匹配，与本改造无关）
go test ./boot/sessiondapp/ -run TestPermissionBridge -count=1  # 全绿
go vet ./...                            # 零告警
CGO_ENABLED=0 GOOS=linux go build ./... # 全仓（见上）
```

终验遗留（与本改造无关，工作树既有）：`TestAssemblyChainRealPartitionReceiptMatchesShippedPartition`
与 `TestShippedCuratedCatalogMatchesInstalledPlugins`——未提交的 `plugins/curated.yaml`
onlyoffice 注册领先于两处测试期望清单（提交 onlyoffice 插件时需同步这两份 want 列表）。

关键验收用例：`execution_gateway_test.go`（回执诚实标注 / strict fail-closed /
unknown 拒绝 / 计划面-执行面同锚）、`permission_bridge_execution_test.go`（卡带执行
面 / 阴性对照不编卡）、`limits_test.go TestSandboxShippedConfigCWDGate`（出厂档钉）。

## 第二批（2026-11-21）：登记里程碑的落地

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M-A desktop strict 门禁 | 网关 requireRunnable：strict 档对 desktop 类拒绝（strict:desktop-no-isolation）；隔离桌面 provider 仍登记待做 | 完成 |
| M-B 文件面加固 | **真实缺陷修复**：Windows junction（mount point reparse）在 `os.Lstat` 里既不是目录也无 ModeSymlink、`EvalSymlinks` 不解析——写路径"最近存在祖先 = junction 本身"原样通过 withinRoot，**工具可经 junction 写越界文件**（红测 `project_scope_junction_test.go` 抓到）。修复：`checkNoReparseSegments` 逐段检测（Lstat/Stat 形态不一致 = reparse point，判据唯一落点 gate），读/写共用；fs actor 写前终件守卫（POSIX `O_NOFOLLOW` 内核级排除 + Windows 形态复检收窄 TOCTOU 窗口） | 完成 |
| M-C 工作区 revision 绑定 | `ProjectScope.RevisionFor`（BindFor/rebind 自增，Unbind 不清零）→ `SandboxSpec.WorkspaceRevision` → 执行审计摘要；**刻意不进 PolicyHash**（审批卡在权限中间件生成拿不到 scope；逐调用内联使 ctx 在批准与执行间不可变，revision 是审计锚不是批准条件——取舍注记见 dto） | 完成 |
| M-E Windows v2 AppContainer | 新 provider `windows_appcontainer`：CreateAppContainerProfile（无 internet capability = 网络全断）→ 工作区追加 ACE（SDDL 插入 + 收尾恢复原 DACL）→ SECURITY_CAPABILITIES 属性链启动（caps 指针钉在执行体防 GC，见文件头注）→ Job 整树终止 → profile 删除。Probe = 全链真实冒烟（profile→ACE→启动→退出）；**文件/网络/特权三项真实隔离**。合同注记：TEMP/HOME 指进工作区（AppContainer 对用户目录无访问）；stdio 只接 *os.File | 完成 |
| M-D GUI 执行面徽标 | `interaction-card.js` 新增 `executionSectionHtml`/`executionCardLines`：档位/provider/网络/policy_hash 徽标行 + **degraded 显眼警告**（cwd_gate 卡明确说"命令自身仍可访问越界文件与网络"）；缺席不编。app.js 接线 + node 测试 3 例（全量 1261 绿） | 完成 |
| M-F 远端 microVM provider | plan 步骤 10（可选项） | **不做**：需要云端基础设施；空壳 provider 违反 fail-closed 诚实原则，等真实需求立项 |

新增依赖边与预算：`backend/limit/sandbox` 原语允许清单加 appcontainer_windows.go（结构门禁自动抓到第三家 provider）。

验证（Windows 实机）：AppContainer probe 全链通过；junction 逃逸写红→绿；GUI 1261 全绿。

### TUI 实机冒烟（2026-11-21，真产物三进程 split 栈）

构建 `bash scripts/build-dev.sh launcher tui services`（seelex.exe=6.8MB TUI 产物 +
seelex-hub + seelex-sessiond），以 scratch store（`-store $TEMP/seelex-tui-smoke`）真机跑通：

1. **全栈拉通**：TUI→hub→sessiond 三进程起板；GUI 连同一块板建首会话（多前端同板顺带验证）；TUI 接管该会话并回放历史。
2. **bash 回执 execution 字段全链命中**：模型原样引出 `{"provider":"native","isolation":"cwd_gate","network_policy":…}`（cwd_gate 档诚实标注）——TUI→hub→sessiond→网关→provider→回执→模型→界面，审计链在生产栈上贯通。
3. **审批卡执行面行命中**：白名单外命令（tasklist）弹卡，卡面呈现"**执行面：bash (进程) · 沙箱档位 cwd_gate · provider auto · 网络…**"（M5 的 PlannedExecutionQuestionLine），放行后命令照常执行、回执 execution 与前一条同锚（policy_hash 同锚验证）。

冒烟顺带发现两个 **TUI 既有交互问题**（与本改造无关，登记）：
- `tui/tui.go handleEnter` 的 50ms 防抖会吞掉"最后一个字符后立刻按的回车"（快速打字者/IME 提交/自动化命中）；
- **空 store 上 TUI 没有创建第一条会话的路径**（submit 报"板上没有会话"，只能先经 GUI 建会话；mono 退役后 TUI 是唯一终端产物，此缺口建议补一个 `/new` 或首条消息自动建会话）。

### 仍然登记（第三批候选）

1. **network=allowlist**：`dto.SandboxCapabilities.NetworkAllowlist` 词表已进契约、Manager 裁决已钉（无 provider 实施即拒绝），真实实施待 bwrap nft 过滤 / WFP / 代理模式立项。
2. **隔离桌面**（plan 步骤 8 全量）：strict 下 desktop 已拒绝；隔离桌面 provider（独立桌面会话 / RDP 式隔离）待立项。
3. **TOCTOU 全窗消除**：Windows handle 级 `FILE_FLAG_OPEN_REPARSE_POINT` 写链路（POSIX 已由 O_NOFOLLOW 在内核边界闭合）。
4. **workspace_revision 进审批卡**：卡在权限中间件生成（拿不到 ProjectScope），把 revision 送进卡面需要 ProjectScope 读面注入权限门——逐调用内联下语义等价，等 remember 规则跨调用时再立项。
