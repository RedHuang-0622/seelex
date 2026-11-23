# Security

## 生态位

`backend/limit/gate` 承载项目作用域、路径门禁与命令执行隔离的安全边界：

- `project_scope.go`：`ProjectScope` 项目根 containment（fail-closed，无 fallback root）。
  **逐段 reparse 检测**（2026-11-21 junction 修复）：Windows junction 在 `os.Lstat`
  里既不是目录也无 `ModeSymlink`、`filepath.EvalSymlinks` 不解析它——只靠
  EvalSymlinks 的旧判据放行了"经 junction 写越界文件"（红测
  `project_scope_junction_test.go` 抓到）。判据唯一落点 `checkNoReparseSegments`：
  逐段比较 Lstat（不跟随）与 Stat（跟随）的**形态一致性**，不一致 = 逃逸面；
  读/写两条解析共用。TOCTOU 余项（handle 级 O_NOFOLLOW 链路）登记在
  docs/2026-11-20-tool-sandbox-permission/implementation-record.md。
  根按**会话键**分格：`BindFor(sessionKey, root)` / `Resolve*For(sessionKey, …)`
  让每个会话用自己的项目根（多项目并行/后台会话不借用视图会话的根）；空键
  （`DefaultScopeKey`）是进程默认根（当前视图会话），未绑定会话键回退默认根。
- `fsutil.go`：`FileExists`（shell/工具链探测复用）与 `IsWSLBash`（WSL 启动器识别）。
  **`sandbox.go`（`CommandSandbox` 端口与 `ScrubEnvironment`）已于 2026-11-20 退役**：
  该端口"只被装配保存、从未进入执行链"，执行隔离改由 `backend/limit/sandbox`
  域包的 provider + `backend/tool/registry` 执行网关承担（见
  `docs/2026-11-20-tool-sandbox-permission/plan.md`）；环境清洗判据下沉到
  `sandbox.ScrubEnvironment`（schedule 直接复用），壳探测判据收拢到
  `backend/tool/registry/shell_fact.go`。
**`command_class.go` 已删除（2026-10-15）**：它是 `bash_read` 的服务端只读判定
（`ClassifyCommand` / 可解释的 `ExplainCommand`）。`bash_read` 整体删除后它没有第二个
消费者，按"不留死代码"退役。要点留在这里备查：判定的**口径**是"单条 POSIX 命令 + 首词
白名单 + `git`/`go`/`dotnet` 子命令白名单 + 参数级写形态"，语法标记（`&& || ; | > < $`
反引号换行）整串拒绝；现场 479 次调用 34.4% 折在这条判定上，成因分布是复合语法 102 /
PowerShell 命令面 38 / 白名单外子命令 18 / 其它 7。删除它换来的是"只读面只有一处事实"
：命令面只剩 `bash`（rw）+ `bash_bg`，免打断的读命令由 `backend/tool/registry` 的
`bash` 模式白名单承担。
- `command_windows.go`/`command_other.go`：`ConfigureHiddenCommand`（平台构建标签）——**合并写入** `SysProcAttr` 而不是整体赋值：`internal/winhide` 也往同一处写 `CREATE_NO_WINDOW`，谁赋值谁就把对方抹掉。
- `process_tree_windows.go`/`process_tree_other.go`：`ProcessTree`（Windows = Job Object + `KILL_ON_JOB_CLOSE`；POSIX = 进程组 + `kill(-pgid)`）与 `ConfigureProcessTree`。**`taskkill /T` 不够**：MSYS2/Git Bash 的 fork 子 shell 不一定挂在直接父 PID 下，实测杀不掉；Job Object 不看父子关系，关句柄即整树回收。Job 建不出来时退化为按 PID 杀，由 `Degraded()` 如实报出（此时不得主张"整棵进程树已终止"）。

被根包 `scoped_tools` / `runtime` / `scheduler` / `docker` / `worktree_manager` 与
`backend/limit/sandbox`（ProcessTree 机制的复用方）消费；不反向依赖任何实现域。

**2026-11-20 沙箱改造**：`ProcessTree`（Job Object / 进程组）成为沙箱 provider 的
终止机制——native provider 与 Windows restricted provider 都经 `NewProcessTree`/
`ConfigureProcessTree` 装配整树终止域；`Degraded()` 判据改为以**挂载事实**为准
（`attachSucceeded`），Close 收走句柄后读数不再翻转（同步链在 Wait 之后读数，
异步探针在终态后投影，判据必须稳定）。

## 架构图

```mermaid
flowchart TB
    subgraph SCOPE["ProjectScope：物理边界（fail-closed）"]
        BIND["BindFor(sessionKey, root)<br/>根按会话键分格"]
        RESOLVE["ResolveRead / ResolveWriteFor<br/>canonical path 校验仍在 root 内"]
        DEFAULT["DefaultScopeKey：进程默认根<br/>未绑定会话键回退"]
    end

    subgraph TREE["ProcessTree：整树终止域"]
        JOB["Windows：Job Object + KILL_ON_JOB_CLOSE"]
        PGID["POSIX：进程组 + kill(-pgid)"]
        DEG["Degraded()：挂载事实判据（Close 后不翻转）"]
    end

    TOOL["sandbox provider（backend/limit/sandbox）"] --> TREE
    SCHED["scheduler / docker / worktree"] --> SCOPE
    ROOT["工具域 / 装配层"] --> SCOPE
    REG["shell_fact / docker 探测"] --> FSUTIL["fsutil.go：FileExists / IsWSLBash"]
```

本模块给的是**物理边界**：`ProjectScope` 决定「能不能逃出项目目录」，`ProcessTree`
决定「命令整棵树能不能被终止」。进程的执行环境与隔离边界在 `backend/limit/sandbox`
（provider + probe + fail-closed），工具侧的统一入口在 `backend/tool/registry` 的执行
网关；环境清洗判据在 `sandbox.ScrubEnvironment`（schedule 复用同一份）。项目内
「哪些操作仍需审批」是**策略边界**，由 `seele.yaml` 权限段经 Seele 的 permission gate
判定——它不在本模块，也不与 `ProjectScope` 互相替代。`PathGate`（曾在此文件里）自
2026-10-01 起作为**无调用点的死代码**退场（见
`docs/devlog/2026-10-01-m4-deadcode-round1.md`）。

## 验证

```text
go test ./backend/limit/gate -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### command_other.go

- `func ConfigureHiddenCommand(_ *exec.Cmd)` — ConfigureHiddenCommand is a no-op on non-Windows platforms.

### command_windows.go

- `func ConfigureHiddenCommand(cmd *exec.Cmd)` — ConfigureHiddenCommand prevents a GUI build from flashing a console window

### command_windows_test.go

- `func TestConfigureHiddenCommandHidesWindowsShell(t *testing.T)`

### process_tree_attach_test.go

- `func TestAttachFailureMarksTreeDegraded(t *testing.T)`
- `func TestAttachSuccessKeepsTreeHealthy(t *testing.T)` — TestAttachSuccessKeepsTreeHealthy 是阴性对照：**挂得上就不许报退化**——否则这条读数变成噪声，

### process_tree_other.go

- `func ConfigureProcessTree(cmd *exec.Cmd)` — ConfigureProcessTree 让子进程自成进程组（Setpgid）——负 PID 终止的前提。
- `func NewProcessTree() *ProcessTree` — NewProcessTree 无需系统资源，只是记下稍后绑定的进程组号。
- `func (t *ProcessTree) Degraded() bool` — Degraded 在 POSIX 上恒为 false：Setpgid + kill(-pgid) 覆盖整棵树，没有"挂不上"这一形态
- `func (t *ProcessTree) Attach(pid int) error` — Attach 绑定进程组号（= 首进程 PID，因为 Setpgid）。
- `func (t *ProcessTree) Terminate() error` — Terminate 对整个进程组发 SIGKILL。ESRCH（组已经没了）算良性。
- `func (t *ProcessTree) Close()` — Close 没有系统资源要释放，保持与 Windows 变体同生命周期形状。

### process_tree_windows.go

- `func ConfigureProcessTree(cmd *exec.Cmd)` — ConfigureProcessTree 让子进程自成进程组。与 Job 无关，作用是别让控制台的
- `func NewProcessTree() *ProcessTree` — NewProcessTree 建 Job 并设 KILL_ON_JOB_CLOSE：句柄一旦关闭，Job 里剩下的进程全部
- `func (t *ProcessTree) Degraded() bool` — Degraded 报告这棵树是否只能按 PID 杀。true 时不得对外主张"整棵进程树已终止"。
- `func (t *ProcessTree) markAttachFailed()` — markAttachFailed 记下"这个进程没进 Job"。只有真的调用失败才置位：参数非法一类由
- `func (t *ProcessTree) Attach(pid int) error` — Attach 把已启动的进程纳入 Job。失败不致命：退化成按 PID 杀，但**要记进退化判据**
- `func (t *ProcessTree) Terminate() error` — Terminate 结束整棵树。返回错误 = 没能确认终止，调用方不得谎报已杀。
- `func (t *ProcessTree) Close()` — Close 释放 Job 句柄；KILL_ON_JOB_CLOSE 会顺手带走任何还在里面的进程。
- `func killByPIDTree(pid int) error` — killByPIDTree 是退化路径：taskkill /T 只按 Windows 父 PID 枚举（杀不到 MSYS 的

### process_tree_windows_test.go

- `func TestSysProcAttrWritersMerge(t *testing.T)` — 生产顺序就是 scopedBash / startAsync 的顺序（winhide.Apply 后 ConfigureHiddenCommand）。
- `func TestProcessTreeFlagsSurviveRepeatedConfigure(t *testing.T)`
- `func TestNewProcessTreeNotDegraded(t *testing.T)` — 本机必须能建出 Job：否则 bg_manage(op=kill) 只剩"杀直接子进程"的退化能力，

### project_scope.go

- `func NewProjectScope() *ProjectScope`
- `func (scope *ProjectScope) Bind(rootPath string) error`
- `func (scope *ProjectScope) BindFor(sessionKey, rootPath string) error` — BindFor 绑定指定会话键的项目根；sessionKey 为空 = 进程默认根。同键重绑
- `func (scope *ProjectScope) Unbind()`
- `func (scope *ProjectScope) UnbindFor(sessionKey string)` — UnbindFor 清空指定会话键的项目根（会话解绑工作区/归档时调用；其它会话的
- `func (scope *ProjectScope) Root() string`
- `func (scope *ProjectScope) RootFor(sessionKey string) string` — RootFor 返回指定会话键的项目根；该键未绑定时回退进程默认根（未绑定同样
- `func (scope *ProjectScope) ResolveRead(path string) (string, error)`
- `func (scope *ProjectScope) ResolveReadFor(sessionKey, path string) (string, error)` — ResolveReadFor 在指定会话键的项目根内解析读路径。
- `func (scope *ProjectScope) ResolveWrite(path string) (string, error)` — ResolveWrite permits a new path only when its nearest existing ancestor is
- `func (scope *ProjectScope) ResolveWriteFor(sessionKey, path string) (string, error)` — ResolveWriteFor 在指定会话键的项目根内解析写路径（语义同 ResolveWrite）。
- `func (scope *ProjectScope) ResolveWorkdir(path string) (string, error)`
- `func (scope *ProjectScope) ResolveWorkdirFor(sessionKey, path string) (string, error)` — ResolveWorkdirFor 解析指定会话键下的工作目录（bash 的 cwd）。
- `func (scope *ProjectScope) rootsFor(sessionKey string) (string, string, error)` — rootsFor 返回会话键对应的根：该键已绑定用该键，否则回退进程默认根（旧会话
- `func resolveInside(root, rawPath string) (string, error)`
- `func withinRoot(root, candidate string) bool`
- `func (scope *ProjectScope) Relative(path string) (string, error)` — Relative 返回 path 相对项目根的显示路径；path 在根内时返回相对形式。
- `func (scope *ProjectScope) RelativeFor(sessionKey, path string) (string, error)` — RelativeFor 返回指定会话键下 path 相对其项目根的显示路径。
- `func ResolveInside(root, rawPath string) (string, error)` — ResolveInside 解析任意路径到根内绝对路径（供根包 scoped_tools 复用）。

### project_scope_session_test.go

- `func TestProjectScopeKeepsPerSessionRoots(t *testing.T)` — TestProjectScopeKeepsPerSessionRoots 钉住"项目根按会话分格"：视图会话的默认根

### project_scope_test.go

- `func TestProjectScopeResolvesOnlyInsideBoundRoot(t *testing.T)`
- `func TestProjectScopeRejectsSymlinkEscape(t *testing.T)`

### fsutil.go

- `func IsWSLBash(path string) bool` — IsWSLBash 报告路径是否为 WSL bash 启动器（System32/Sysnative/WindowsApps
- `func FileExists(path string) bool` — FileExists 报告路径是否存在（供 shell 探测/工具链查找复用）。

（原 `sandbox.go` / `sandbox_test.go` 的函数索引随端口退役一并删除：清洗判据在
`backend/limit/sandbox/env.go`，壳探测判据在 `backend/tool/registry/shell_fact.go`。）
