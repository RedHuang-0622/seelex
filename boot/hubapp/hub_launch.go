package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/boot/hostspec"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/internal/winhide"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 P3（`wi-p3-lru`）的**唤醒执行方**：把 `seelex-sessiond` 作为真进程拉起来。
//
// 为什么放在 boot 而不是 server 包里：application/hub/server 只认端口
// （apphub.HostLauncher），它不该知道"sessiond 二进制在哪、参数怎么拼"。真进程的
// 位置与参数属于装配层——放错地方会让 application 层长出一条到 os/exec 的依赖。

// SessiondLauncherOptions 是一次启动器装配的输入（全部由 hub 入口给）。
type SessiondLauncherOptions struct {
	// Binary 是 seelex-sessiond 的可执行文件路径（空则按环境变量/默认名字探测）。
	Binary string
	// DotBinary 是 seelex-dot-sessiond 的可执行文件路径（空则按 SEELEX_DOT_SESSIOND_BIN / 同目录探测）。
	DotBinary string
	// StorePath 是数据根下的 sessions 目录（与 hub 的 --store-path 同一口径）。
	StorePath string
	// StateDir 是 install_id 派生根（必须与 hub 的 --state-dir 一致）。
	StateDir string
	// PipePath 覆盖默认管道（空则交给 sessiond 自己解析默认值）。
	PipePath string
	// Env 覆盖子进程环境（nil = 继承当前进程）。
	Env []string
	// Out / ErrOut 是子进程 stdout/stderr 的去处（nil = 丢弃）。生产装配指向
	// sessiondLaunchLog（数据根下按天滚动的启动日志，hub 是唯一写者）：宿主的
	// 装配回显、分段探针行（`[probe] …`）与"冷启动：进程启动 → host.register"读数
	// 都靠它落盘，GUI 分发路径才有现场可查。
	Out    io.Writer
	ErrOut io.Writer
	// Dots 是 Dot 注册表端口（v26）：Launch 时按 master 会话反查 Dot 身份，
	// 生成一份 master spec（--spec）。nil = 本板不承载 Dot master（唤醒行为
	// 与 v25 逐字一致）。
	Dots apphub.DotRegistry
	// ChatSessions 是聊天会话只读查找口（v30 D8）：命中直聊/群聊/a2a 会话时，
	// 按 OwnerDotID 装配 --spec 并分流到 seelex-dot-sessiond --role=dot-session。
	ChatSessions apphub.ChatSessionLookup
	// PluginsDir 是身份包（plugin）根（空 = startup.PluginRoots 责任链）。
	// master spec 的 system_prompt 从 plugin.md 正文读——身份包缺失时 Launch
	// 显式失败（一个"自称 atlas 却没有人格"的 master 比起不来更难查）。
	PluginsDir string
	// WorkspaceBinder 是「会话 → 工作区归属」的只读兜底（M3）：当 LaunchRequest
	// 未显式携带 WorkspaceID 时从绑定表读取，并经 --workspace / spec 传入 sessiond。
	WorkspaceBinder apphub.SessionWorkspaceBinder
}

// SessiondLauncher 是 apphub.HostLauncher 的真进程实现。
type SessiondLauncher struct {
	opts SessiondLauncherOptions
}

var _ apphub.HostLauncher = (*SessiondLauncher)(nil)

// NewSessiondLauncher 装配启动器。Binary 为空时按 SEELEX_SESSIOND_BIN 环境变量、
// 再按"同目录下的 seelex-sessiond(.exe)"探测；两条都不成立就显式失败——
// 一个永远拉不起宿主的启动器，比"没有启动器"更难查。
func NewSessiondLauncher(opts SessiondLauncherOptions) (*SessiondLauncher, error) {
	// 探测只有一份（internal/startup.resolveSiblingBinary）：板唤醒的宿主与
	// 宿主起的子进程必须指向同一个二进制，两份探测迟早指向两代产物。
	binary, err := startup.ResolveSessiondBinary(opts.Binary)
	if err != nil {
		return nil, err
	}
	opts.Binary = binary
	if strings.TrimSpace(opts.DotBinary) != "" {
		dotBin, dotErr := startup.ResolveDotSessiondBinary(opts.DotBinary)
		if dotErr != nil {
			return nil, dotErr
		}
		opts.DotBinary = dotBin
	} else if dotBin, dotErr := startup.ResolveDotSessiondBinary(""); dotErr == nil {
		opts.DotBinary = dotBin
	} else {
		candidate := filepath.Join(filepath.Dir(binary), "seelex-dot-sessiond"+startup.ExeSuffix())
		if _, statErr := os.Stat(candidate); statErr == nil {
			opts.DotBinary = candidate
		}
	}
	// 传给子进程的 --store 必须是绝对路径：sessiond 运行在独立进程里，不能再
	// 按自己的 CWD 解析相对值（否则不同目录启动会落到不同数据根）。
	if strings.TrimSpace(opts.StorePath) != "" {
		if storeRoot, storeErr := startup.ResolveSessionStorageRoot(opts.StorePath); storeErr == nil {
			opts.StorePath = storeRoot.StorePath
		} else {
			return nil, storeErr
		}
	}
	return &SessiondLauncher{opts: opts}, nil
}

// resolveDotSession 是双宿主分流的唯一会话身份判据：
// 命中 ChatSessions.Get 或 Dots.BySession → 返回对应 Owner DotView + true；
// 否则为普通工程/Worker 会话 → false。
func (l *SessiondLauncher) resolveDotSession(ctx context.Context, sessionID string) (dto.DotView, bool, error) {
	if l.opts.ChatSessions != nil {
		cs, found, err := l.opts.ChatSessions.Get(ctx, sessionID)
		if err != nil {
			return dto.DotView{}, false, fmt.Errorf("读聊天会话索引: %w", err)
		}
		if found {
			ownerID := strings.TrimSpace(cs.OwnerDotID)
			if ownerID != "" && l.opts.Dots != nil {
				views, listErr := l.opts.Dots.List(ctx)
				if listErr != nil {
					return dto.DotView{}, false, fmt.Errorf("读 Dot 注册表: %w", listErr)
				}
				for _, view := range views {
					if view.ID == ownerID {
						return view, true, nil
					}
				}
			}
			if l.opts.Dots != nil {
				if view, ok, byErr := l.opts.Dots.BySession(ctx, sessionID); byErr == nil && ok {
					return view, true, nil
				}
			}
			// 聊天会话已建档但 owner Dot 未在注册表查到：以 ownerID 兜底构造最小 DotView。
			return dto.DotView{ID: ownerID, Name: ownerID}, true, nil
		}
	}
	if l.opts.Dots != nil {
		view, ok, err := l.opts.Dots.BySession(ctx, sessionID)
		if err != nil {
			return dto.DotView{}, false, fmt.Errorf("读 Dot 注册表: %w", err)
		}
		if ok {
			return view, true, nil
		}
	}
	return dto.DotView{}, false, nil
}

// buildLaunchCommand 决定一次 Launch 的目标二进制与启动参数（唯一分流点）。
func (l *SessiondLauncher) buildLaunchCommand(ctx context.Context, request apphub.LaunchRequest) (string, []string, error) {
	sessionID := strings.TrimSpace(request.SessionID)
	if sessionID == "" {
		return "", nil, errors.New("boot: Launch 缺少 session_id")
	}
	workspaceID := strings.TrimSpace(request.WorkspaceID)
	if workspaceID == "" && l.opts.WorkspaceBinder != nil {
		workspaceID, _ = l.opts.WorkspaceBinder.SessionWorkspace(ctx, sessionID)
	}
	dotView, isDot, err := l.resolveDotSession(ctx, sessionID)
	if err != nil {
		return "", nil, fmt.Errorf("boot: 判定会话身份失败（session=%s）: %w", sessionID, err)
	}
	binary := l.opts.Binary
	role := shared.SessiondRoleSession
	if request.IsSubsession {
		return l.buildChildLaunchCommand(request, binary, workspaceID)
	}
	if strings.TrimSpace(request.WorkerRole) != "" {
		return l.buildWorkerLaunchCommand(request, binary, workspaceID)
	}
	if isDot {
		role = shared.SessiondRoleDotSession
		binary = l.opts.DotBinary
		if strings.TrimSpace(binary) == "" {
			resolved, resolveErr := startup.ResolveDotSessiondBinary("")
			if resolveErr != nil {
				return "", nil, fmt.Errorf("boot: 启动 Dot 会话宿主失败（session=%s）: %w", sessionID, resolveErr)
			}
			binary = resolved
		}
	}
	args := []string{
		"--role=" + role,
		"--session-id=" + sessionID,
	}
	if workspaceID != "" {
		args = append(args, "--workspace="+workspaceID)
	}
	if l.opts.StorePath != "" {
		args = append(args, "--store="+l.opts.StorePath)
	}
	if l.opts.StateDir != "" {
		args = append(args, "--state-dir="+l.opts.StateDir)
	}
	if l.opts.PipePath != "" {
		args = append(args, "--pipe-path="+l.opts.PipePath)
	}
	if isDot && l.opts.StorePath != "" {
		specPath, specErr := l.writeMasterSpecForDot(dotView, sessionID, workspaceID)
		if specErr != nil {
			return "", nil, fmt.Errorf("boot: master spec 生成失败（session=%s）: %w", sessionID, specErr)
		}
		if specPath != "" {
			args = append(args, "--spec="+specPath)
		}
	}
	return binary, args, nil
}

// buildWorkerLaunchCommand 拉起 Dot 派工 Worker：顶层会话（无父、无持久化档），
// 以 worker 角色 + Agent Profile spec 装配；不写父子拓扑/派工关系（关系只在账本）。
func (l *SessiondLauncher) buildWorkerLaunchCommand(request apphub.LaunchRequest, binary, workspaceID string) (string, []string, error) {
	sessionID := strings.TrimSpace(request.SessionID)
	args := []string{
		"--role=" + shared.SessiondRoleWorker,
		"--session-id=" + sessionID,
	}
	if workspaceID != "" {
		args = append(args, "--workspace="+workspaceID)
	}
	if l.opts.StorePath != "" {
		args = append(args, "--store="+l.opts.StorePath)
	}
	if l.opts.StateDir != "" {
		args = append(args, "--state-dir="+l.opts.StateDir)
	}
	if l.opts.PipePath != "" {
		args = append(args, "--pipe-path="+l.opts.PipePath)
	}
	specPath, err := l.writeWorkerSpec(request, workspaceID)
	if err != nil {
		return "", nil, fmt.Errorf("boot: worker spec 生成失败（session=%s）: %w", sessionID, err)
	}
	if specPath != "" {
		args = append(args, "--spec="+specPath)
	}
	return binary, args, nil
}

// buildChildLaunchCommand 按档案拉起一个下级会话（B3）：角色取 subsession，
// 父身份取主上级宿主的 UPID，启动 spec 带上档案里的 kind / profile / tools_policy。
//
// 显式失败面：没有父 UPID、档案里的 Agent Profile 不存在或不可派发，都直接失败——
// 一个"起了但没有身份"的下级比起不来更难查。
func (l *SessiondLauncher) buildChildLaunchCommand(request apphub.LaunchRequest, binary, workspaceID string) (string, []string, error) {
	sessionID := strings.TrimSpace(request.SessionID)
	parentUPID := strings.TrimSpace(request.ParentUPID)
	if parentUPID == "" {
		return "", nil, fmt.Errorf("boot: 拉起下级会话缺少父 UPID（session=%s）", sessionID)
	}
	kind := shared.SessiondKindSubagent
	if request.ChildLaunch != nil && strings.TrimSpace(request.ChildLaunch.Kind) != "" {
		kind = strings.TrimSpace(request.ChildLaunch.Kind)
	}
	persistence := string(dto.SubagentPersistenceBound)
	if request.ChildLaunch != nil && strings.TrimSpace(string(request.ChildLaunch.Persistence)) != "" {
		persistence = strings.TrimSpace(string(request.ChildLaunch.Persistence))
	}
	args := []string{
		"--role=" + shared.SessiondRoleSubsession,
		"--kind=" + kind,
		"--persistence=" + persistence,
		"--session-id=" + sessionID,
		"--parent-upid=" + parentUPID,
	}
	if parents := strings.Join(request.Parents, ","); parents != "" {
		args = append(args, "--parents="+parents)
	}
	if workspaceID != "" {
		args = append(args, "--workspace="+workspaceID)
	}
	if l.opts.StorePath != "" {
		args = append(args, "--store="+l.opts.StorePath)
	}
	if l.opts.StateDir != "" {
		args = append(args, "--state-dir="+l.opts.StateDir)
	}
	if l.opts.PipePath != "" {
		args = append(args, "--pipe-path="+l.opts.PipePath)
	}
	specPath, err := l.writeChildSpec(request, workspaceID)
	if err != nil {
		return "", nil, err
	}
	if specPath != "" {
		args = append(args, "--spec="+specPath)
	}
	return binary, args, nil
}

// writeChildSpec 生成下级会话的启动 spec（沿用 hostspec.Spec，Task 留空）。
// profile 的解析复用 backend/engine/agentprofile.ResolveDispatchInput：不存在或不可派发
// 都显式失败。没有 profile 时只写执行面（kind / tools_policy），角色名留空。
//
// 写进 spec 的 role_name 是 **Agent Profile id**（如 `backend-coding`），不是显示名
// （用户裁决 2026-12）：这一格随后会原样流进子进程的装配面——溯源 Launch.Profile、
// register 报的 SubsessionIdentity.Role 与会话首事件的 role_name。三处都必须是 id，
// 因为前端拿它当 identicon seed（写显示名会让 hub 重启/reindex 后头像换人），
// 而「后端编码 / Backend Coding」这种名字只由前端按 id 查表渲染。
func (l *SessiondLauncher) writeChildSpec(request apphub.LaunchRequest, workspaceID string) (string, error) {
	launch := request.ChildLaunch
	if launch == nil {
		return "", nil
	}
	member, err := l.resolveProfileMember(strings.TrimSpace(launch.Profile), strings.TrimSpace(launch.ToolsPolicy))
	if err != nil {
		return "", err
	}
	spec := hostspec.Spec{
		TeamMember: member,
		Execution: hostspec.Execution{
			Surface:           "hub",
			SessionID:         strings.TrimSpace(request.SessionID),
			ParentUPID:        strings.TrimSpace(request.ParentUPID),
			ParentWorkspaceID: strings.TrimSpace(workspaceID),
			// 父子封顶：父档在派发那一刻才拿得到，只能随 spec 交给子进程（本层不解读）。
			ParentCap: strings.TrimSpace(launch.ParentCap),
		},
	}
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return "", err
	}
	path := masterSpecPath(filepath.Dir(l.opts.StorePath), request.SessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := storeroot.WriteAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// resolveProfileMember 把 Agent Profile id 解析成 spec 的 TeamMember 装配面；
// 空 profile 时只保留显式 toolsPolicy（旧 child 档案无 profile 的兼容路径）。
// 所有 profile 解析只走这一份（child 与 worker 共用，禁止第二份目录读取逻辑）。
func (l *SessiondLauncher) resolveProfileMember(profileID, toolsPolicy string) (dto.TeamMember, error) {
	member := dto.TeamMember{ToolsPolicy: strings.TrimSpace(toolsPolicy)}
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return member, nil
	}
	profiles, err := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), filepath.Join(filepath.Dir(l.opts.StorePath), "agents"), "")
	if err != nil {
		return dto.TeamMember{}, fmt.Errorf("boot: 打开 Agent Profile 注册表失败（profile=%s）: %w", profileID, err)
	}
	// ResolveDispatchInput 也认「老档案里存的显示名」（历史兼容，不改数据）：
	// 认回同一个 profile 后，写进 spec 的仍是它的 id。
	resolved, err := profiles.ResolveDispatchInput(profileID)
	if err != nil {
		return dto.TeamMember{}, fmt.Errorf("boot: 档案里的 Agent Profile 不可派发（profile=%s）: %w", profileID, err)
	}
	member.RoleName = resolved.ID
	member.SystemPrompt = resolved.SystemPrompt
	member.Plugins = resolved.Plugins
	if member.ToolsPolicy == "" {
		member.ToolsPolicy = resolved.ToolsPolicy
	}
	member.ModelPolicy = resolved.ModelPolicy
	return member, nil
}

// writeWorkerSpec 生成 Dot 派工 Worker 的顶层启动 spec：TeamMember 来自账本 role_id
// 对应的 Agent Profile；执行面是 hub 顶层会话（surface=hub、无 parent_upid、无 Dot
// 身份、无 task/lease）。Worker 的生效插件以 request.WorkerPlugin 为权威（空→default），
// 覆盖 Agent Profile 的 plugins（profile 继续提供 role_name/system_prompt/tools_policy/
// model_policy）；TeamMember.Plugins 恒为单元素 [plugin]，worker_plugin 一并搬运。
// spec 读完即删（与 child/master spec 同一纪律）。
func (l *SessiondLauncher) writeWorkerSpec(request apphub.LaunchRequest, workspaceID string) (string, error) {
	profileID := strings.TrimSpace(request.WorkerRole)
	if profileID == "" {
		return "", errors.New("worker 启动缺少 Agent Profile id（WorkerRole 为空）")
	}
	member, err := l.resolveProfileMember(profileID, "")
	if err != nil {
		return "", err
	}
	effectivePlugin := dto.EffectiveWorkerPlugin(request.WorkerPlugin)
	member.Plugins = []string{effectivePlugin}
	spec := hostspec.Spec{
		TeamMember:   member,
		WorkerPlugin: effectivePlugin,
		Execution: hostspec.Execution{
			Surface:           "hub",
			SessionID:         strings.TrimSpace(request.SessionID),
			ParentWorkspaceID: strings.TrimSpace(workspaceID),
		},
	}
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return "", err
	}
	path := workerSpecPath(filepath.Dir(l.opts.StorePath), request.SessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := storeroot.WriteAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// workerSpecPath 是 Worker spec 的物理位置：`<数据根>/worker/specs/<sessionID>.json`。
func workerSpecPath(dataRoot, sessionID string) string {
	return filepath.Join(dataRoot, "worker", "specs", sessionID+".json")
}

// Launch 起一个会话宿主进程并**立刻返回**（不等注册：注册是宿主的事，
// 板子据路由表判断"真的活了吗"，见 HubApp/server.Wake）。
//
// v26：master 会话（Dot 绑定的 sessionID）会先生成一份 master spec（--spec）——
// 身份包（plugin 人设/技能）与 Dot 身份（C-5）都写进 spec，宿主读完即删。
func (l *SessiondLauncher) buildLaunchArgs(ctx context.Context, request apphub.LaunchRequest) ([]string, error) {
	_, args, err := l.buildLaunchCommand(ctx, request)
	return args, err
}

func (l *SessiondLauncher) Launch(ctx context.Context, request apphub.LaunchRequest) error {
	sessionID := strings.TrimSpace(request.SessionID)
	binary, args, err := l.buildLaunchCommand(ctx, request)
	if err != nil {
		return err
	}
	command := exec.Command(binary, args...)
	winhide.Apply(command)
	if l.opts.Env != nil {
		command.Env = l.opts.Env
	}
	// 启动观测（最小实现）：每次 Launch 在日志里落一行，把"这一段冷启动读数
	// 属于哪个会话"钉在时间线上。只观测，不参与控制流。
	if l.opts.ErrOut != nil {
		fmt.Fprintf(l.opts.ErrOut, "[probe] launch ts=%s session=%s binary=%s\n",
			time.Now().Format(time.RFC3339Nano), sessionID, binary)
	}
	if l.opts.Out != nil {
		command.Stdout = l.opts.Out
	}
	if l.opts.ErrOut != nil {
		command.Stderr = l.opts.ErrOut
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("boot: 启动会话宿主失败（session=%s）: %w", sessionID, err)
	}
	// 不 Wait：宿主是常驻进程，hub 只负责把它交给操作系统（孤儿治理随 P6 的
	// Job Object）。这里必须 Reap 掉句柄，否则每个被淘汰的宿主都会留一个僵尸句柄。
	go func() { _ = command.Wait() }()
	return nil
}

// HubHostLauncher 是 hub 入口用的便捷装配：按 hub 的装配参数造一个启动器。
//
// 返回 nil 不报错：hub 可以"只能被驱动用、不能自己拉宿主"（例如手工起了宿主
// 的排障场景），此时唤醒会显式回 HOST_UNREACHABLE 而不是默默什么都不做。
func HubHostLauncher(opts HubOptions) apphub.HostLauncher {
	// 数据根在**入口最早处**绝对化并回显：这是真实进程启动的第一行（RunHub
	// 看到 launcher 已装配就不再重复打印），也是传给 sessiond 的权威值。
	if strings.TrimSpace(opts.StorePath) != "" {
		if storeRoot, err := startup.ResolveSessionStorageRoot(opts.StorePath); err == nil {
			opts.StorePath = storeRoot.StorePath
			fmt.Fprintf(orStdout(opts.Out), "session storage root=%s\n", storeRoot.StorePath)
			for _, line := range storeRoot.Warnings() {
				fmt.Fprintln(orStdout(opts.Out), line)
			}
		}
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		// 与 RunHub 的默认值同源：sessiond 必须拿到同一个 state-dir 才能比对
		// session-root 标记。
		opts.StateDir = DefaultHubStateDir()
	}
	// 宿主输出落盘（冷启动观测）：数据根 = StorePath 的父目录，与 LedgerRoot
	// 的取法同一口径。拿不到数据根（hub 没带 --store-path）就维持旧行为（丢弃），
	// 日志建不了也只降级——观测面坏了不能把唤醒路堵死。
	var sessiondOut io.Writer
	logRoot := ""
	if strings.TrimSpace(opts.StorePath) != "" {
		logRoot = filepath.Dir(opts.StorePath)
		launchLog := newSessiondLaunchLog(logRoot)
		if err := launchLog.open(); err != nil {
			fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%v（子进程输出继续丢弃，冷启动读数只进 hub 控制台）\n", err)
		} else {
			sessiondOut = launchLog
		}
	}
	// v26：Dot 注册表与启动器共享数据根（同一份 <数据根>/dot 注册表）——
	// 注册表实例是廉价的（路径锁按文件），读侧一致由原子替换保证。
	var dots apphub.DotRegistry
	var chatSessions apphub.ChatSessionLookup
	if opts.Dots != nil {
		dots = opts.Dots
	} else if strings.TrimSpace(opts.StorePath) != "" {
		dots = newHubDotRegistry(filepath.Dir(opts.StorePath), 0)
	}
	if strings.TrimSpace(opts.StorePath) != "" {
		chatSessions = newHubChatPort(filepath.Dir(opts.StorePath))
	}
	workspaceBinder, _ := newHubWorkspaceBinder(opts.StorePath)
	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:          opts.SessiondBinary,
		DotBinary:       opts.DotSessiondBinary,
		StorePath:       opts.StorePath,
		StateDir:        opts.StateDir,
		PipePath:        opts.PipePath,
		Out:             sessiondOut,
		ErrOut:          sessiondOut,
		Dots:            dots,
		ChatSessions:    chatSessions,
		PluginsDir:      opts.PluginsDir,
		WorkspaceBinder: workspaceBinder,
	})
	if err != nil {
		fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%v（本板不能唤醒已淘汰会话，turn.on 会显式回 HOST_UNREACHABLE）\n", err)
		return nil
	}
	if sessiondOut != nil {
		fmt.Fprintf(sessiondOut, "[probe] hub-launcher ts=%s binary=%s log_root=%s\n",
			time.Now().Format(time.RFC3339Nano), launcher.opts.Binary, logRoot)
		fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%s（唤醒走真进程，drain 后等待 host.register；输出日志 <数据根>/logs/sessiond-launch-<日>.log）\n",
			launcher.opts.Binary)
		return launcher
	}
	fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%s（唤醒走真进程，drain 后等待 host.register）\n",
		launcher.opts.Binary)
	return launcher
}

// orStdout 是"没有输出口就用 stdout"的小工具（与 RunHub 的取向一致）。
func orStdout(out interface{ Write([]byte) (int, error) }) interface{ Write([]byte) (int, error) } {
	if out == nil {
		return os.Stdout
	}
	return out
}

// masterSpecPath 是 master spec 的物理位置（v26）：`<数据根>/dot/specs/<sessionID>.json`。
// spec 读完即删（sessiond 的 D21 纪律）；同会话重启动时整份覆盖（崩溃残留无害）。
func masterSpecPath(dataRoot, sessionID string) string {
	return filepath.Join(dataRoot, "dot", "specs", sessionID+".json")
}

// writeMasterSpec 生成一份 Dot master 的装配 spec：身份包（plugin 人设 + 技能）
// + Dot 身份（C-5）。返回 spec 路径；sessionID 不是任何 Dot 的 master 时返回
// 空串（普通会话，不带 --spec——唤醒行为与 v25 逐字一致）。
//
// 显式失败面：Dot 声明了身份包但插件根里找不到 → Launch 失败（一个"自称 atlas
// 却没有人格"的 master 比起不来更难查）。
func (l *SessiondLauncher) writeMasterSpec(ctx context.Context, sessionID, workspaceID string) (string, error) {
	view, ok, err := l.resolveDotSession(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	return l.writeMasterSpecForDot(view, sessionID, workspaceID)
}

// lookupInstalledPlugin 是身份包解析的**唯一事实入口**（AGENTS.md §8）：
// SessiondLauncher 生成 master spec 与 hubDotRegistry 写前校验共用同一份实现。
func lookupInstalledPlugin(pluginsDir, name string) (plugin.Plugin, []string, bool, error) {
	loader := plugin.NewLoader(startup.PluginRoots(pluginsDir)...)
	loaded, err := loader.LoadAll()
	if err != nil {
		return plugin.Plugin{}, nil, false, err
	}
	names := pluginNamesFrom(loaded)
	target := strings.TrimSpace(name)
	if target == "" {
		return plugin.Plugin{}, names, false, nil
	}
	for _, item := range loaded {
		if item.Name == target {
			return item, names, true, nil
		}
	}
	return plugin.Plugin{}, names, false, nil
}

func (l *SessiondLauncher) writeMasterSpecForDot(view dto.DotView, sessionID, workspaceID string) (string, error) {
	prompt := ""
	plugins := []string{}
	if name := strings.TrimSpace(view.Plugin); name != "" {
		item, names, found, loadErr := lookupInstalledPlugin(l.opts.PluginsDir, name)
		if loadErr != nil {
			return "", fmt.Errorf("读身份包（plugin=%s）: %w", name, loadErr)
		}
		if !found {
			return "", fmt.Errorf("身份包 %q 未定义（已装 %v）", name, names)
		}
		prompt = item.Prompt
		plugins = []string{name}
	}
	routingSummary := dto.FormatDotRoutingSummary(view.MergedRoutingSummary, view.ProjectMap)
	spec := hostspec.Spec{
		TeamMember: dto.TeamMember{
			RoleName:     view.Name,
			Plugins:      plugins,
			SystemPrompt: prompt,
		},
		Execution: hostspec.Execution{
			Surface:           "hub",
			SessionID:         sessionID,
			ParentWorkspaceID: strings.TrimSpace(workspaceID),
		},
		Dot: hostspec.DotIdentity{
			ID: view.ID, Name: view.Name,
			CustomPrompt:   view.CustomPrompt,
			RoutingSummary: routingSummary,
		},
	}
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return "", err
	}
	path := masterSpecPath(filepath.Dir(l.opts.StorePath), sessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := storeroot.WriteAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	if l.opts.ErrOut != nil {
		fmt.Fprintf(l.opts.ErrOut, "[probe] master-spec ts=%s session=%s dot=%s plugin=%s prompt_bytes=%d\n",
			time.Now().Format(time.RFC3339Nano), sessionID, view.ID, view.Plugin, len(prompt))
	}
	return path, nil
}

// pluginNamesFrom 把已加载身份包折成一行（拒绝文案要点名"这边有什么"）。
func pluginNamesFrom(loaded []plugin.Plugin) []string {
	names := make([]string, 0, len(loaded))
	for _, item := range loaded {
		names = append(names, item.Name)
	}
	return names
}
