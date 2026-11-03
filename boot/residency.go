package boot

// residency.go —— **常驻编排句柄**（P1）：本文件只管运输，判断在 `infra/supervisor`。
//
//\tEnsureHub       板子单例：发现文件 → 探测 → 没有就拉起来（有但探不通就显式失败）
//\tEnsureHost      会话宿主：转给编排面（已在跑吗 / 起不来怎么退 / 等多久），本文件只提供 startHost
//\tShutdownCascade 收尾：转给编排面（顺序固定 host → board、有界、超时才 kill、留痕）
//
// 为什么把序列判断提到 `infra/supervisor`：顺序与收尾实现只能有一处事实（主文档 §5.2 第 2 条）。
// 本文件留下的是“板子怎么发现与拉起”——它要读 endpoint、抢单实例锁、比对协议兼容矩阵，都是运输事实。
//
// 依赖纪律：**本文件不得 import `application/*`、`backend/*`、`store/*`**
// （`test/driver_imports_test.go` 的 `TestResidencyFilesStayOutOfOwnerLayers` 钉着）。
// 理由不是洁癖：启动器要能在没有 store、没有引擎的机器上把板子与前端拉起来；
// 它一旦认识 application，`seelex.exe` 就变成"又一个装着引擎的二进制"，
// "前端可随时死"这件事就永远说不清（引擎又回到前端进程里了）。
//
// 编排只做四件事（主文档 §3）：Ensure / Spawn / Supervise / Shutdown。**不做业务**：
// 不解释回合、不读事件、不碰 store——那些在各自的进程里。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/infra/supervisor"
)

// Topology 是启动编排的两种形态（`-topology`）。
type Topology string

const (
	// TopologyMono：前端进程自己承载引擎（历史形态）。
	//
	// 今天是 **gui / headless / backend 专用**：这三种前端的装配表右值还是进程内
	// owner（W8 第二步没动它们，见 `boot/frontend.go` 的 `monoFrontendRejection`）。
	// TUI **已不需要**它——TUI 的两条 mono 入口（进程内装配表 + `SEELEX_TUI_HUB`
	// 开关）在 wi-m5-w8-tui-legacy 里删除，其缺省形态是 split（`ResolveTopology`）。
	TopologyMono Topology = "mono"
	// TopologySplit：引擎在 hub + sessiond 里，前端只是驱动（目标形态）。
	//
	// TUI 已在此形态下真跑（`test/split_frontend_exit` 那条真进程判据）。
	TopologySplit Topology = "split"
)

// ParseTopology 解析 `-topology` 的**字面值**。缺省 mono：参数缺省值仍是安全侧
// （gui / headless / backend 只有 mono 能跑），而"TUI 的缺省形态是 split"这件事
// 由 `ResolveTopology` 按前端补上——不在这一步偷偷换掉字面值。
func ParseTopology(value string) (Topology, error) {
	switch Topology(strings.ToLower(strings.TrimSpace(value))) {
	case "", TopologyMono:
		return TopologyMono, nil
	case TopologySplit:
		return TopologySplit, nil
	default:
		return "", fmt.Errorf("拓扑形态 %q 不在词表内（只接受 mono|split）", value)
	}
}

// ResolveTopology 是 `-topology` 的**唯一解释点**：显式值优先，未显式给出时按
// 前端取缺省。
//
// 为什么要这一步（W8 第二步）：删掉 TUI 的 mono 入口之后，`-topology` 的字面缺省
// `mono` 对 TUI 来说已经不是能跑的形态。若不在这里补缺省，`seelex`（缺省前端
// 就是 tui）会直接撞上 `monoFrontendRejection` —— 等于把"缺省调用"变成"报错"，
// 而"忘了填 -topology"不该让人先读一遍拒绝文案。
//
// 只给 tui 改缺省，其余三种前端保持 mono：它们的驱动迁移还没做（`gui/bridge.go`
// 等），把它们的缺省也改成 split 只会把能跑的东西换成一句"尚未迁到驱动面"。
//
// explicit 来自"命令行上到底有没有这个 flag"（`startup.TopologyExplicit`）：
// 显式 `-topology=mono` 永远按 mono 解释，哪怕前端是 tui（那就该被点名拒绝，
// 而不是被悄悄改拓扑）。
func ResolveTopology(raw, frontend string, explicit bool) (Topology, error) {
	topology, err := ParseTopology(raw)
	if err != nil {
		return "", err
	}
	if explicit {
		return topology, nil
	}
	if strings.EqualFold(strings.TrimSpace(frontend), "tui") {
		return TopologySplit, nil
	}
	return topology, nil
}

// 编排面的显式失败（不猜、不降级）。
var (
	// ErrHubContended：锁被占着，但 hello 探不通——有板子却连不上。
	// 这时**不许**硬起第二个（第二个会覆盖 endpoint，把已经连着的驱动指向空气）。
	ErrHubContended = errors.New("boot: 本机已有另一个 hub（锁被占用但探不通）")
	// ErrHubNotReady：拉起来了但超时内没有可用 endpoint。
	ErrHubNotReady = errors.New("boot: 板子在超时内没有就绪")
	// ErrHostNotRegistered：宿主起来了但超时内没在板上注册。
	//
	// 它**不是**本包新造的一条：注册超时是编排面的判断（`infra/supervisor`），
	// 所以这里只是把那条错误接下来（同一个事实只有一处声明，`errors.Is` 两头都认）。
	ErrHostNotRegistered = supervisor.ErrHostNotRegistered
	// ErrNoHubBinary / ErrNoSessiondBinary：二进制找不到——显式说"缺哪个产物"。
	// ErrHubIncompatible：协议版本对不上（兼容矩阵拒绝）。错误里点名该升哪个产物。
	ErrHubIncompatible  = errors.New("boot: 板子与本进程的协议版本不兼容")
	ErrNoHubBinary      = errors.New("boot: 找不到 seelex-hub 可执行文件")
	ErrNoSessiondBinary = errors.New("boot: 找不到 seelex-sessiond 可执行文件")
)

// ShutdownMode 是收尾的两种口径（与线上 `board.shutdown` 的 mode 同词表）。
type ShutdownMode string

// 收尾口径。
const (
	// ShutdownDrain：先让宿主自己收尾（等在途回合落盘），超时才强杀。
	ShutdownDrain ShutdownMode = "drain"
	// ShutdownForce：直接强杀（人已经明确不等了）。
	ShutdownForce ShutdownMode = "force"
)

// DefaultCascadeTimeout 是级联收尾的有界预算（主文档 §8.6：默认 8s）。
const DefaultCascadeTimeout = 8 * time.Second

// SupervisorOptions 是一次常驻编排的输入。
type SupervisorOptions struct {
	// StateDir 是 hub 状态目录（endpoint / 锁文件）；空 = DefaultHubStateDir()。
	StateDir string
	// StorePath 是数据根里的 sessions 目录（与 `-store` 同口径）。
	StorePath string
	// PipePath 覆盖默认管道（测试/多安装联调用）；空 = 读 endpoint 或交给默认值。
	PipePath string
	// HubBinary / SessiondBinary 是可执行文件路径；空则按环境变量与同目录探测。
	HubBinary      string
	SessiondBinary string
	// SessionID 是本编排要保证承载的会话（split 形态下 EnsureHost 用它）。
	SessionID string
	// Environment 覆盖子进程环境（nil = 继承当前进程）。
	Environment []string
	// Out 是编排自己的读数去处（nil = os.Stderr）。
	Out io.Writer

	// HubStartTimeout / HostStartTimeout 是两个"起来并可用"的墙钟上限。
	HubStartTimeout  time.Duration
	HostStartTimeout time.Duration
	// ProbeTimeout 是一次 hello 探测的上限（探不通要快，不能把启动卡在这里）。
	ProbeTimeout time.Duration
	Now          func() time.Time
}

// Supervisor 是一次常驻编排的句柄。
//
// **它不持有引擎**：全部字段都是进程句柄与路径。这正是"前端可随时死、会话不受影响"
// 能被测试钉死的前提——编排面自己死掉，会话也还在 sessiond 里。
type Supervisor struct {
	opts SupervisorOptions
	out  io.Writer

	hub      *exec.Cmd
	hubOwned bool
	pipe     string

	host *exec.Cmd
}

// NewSupervisor 校验并装配编排面（不启动任何进程；启动由 Ensure* 负责）。
func NewSupervisor(opts SupervisorOptions) (*Supervisor, error) {
	if opts.Out == nil {
		opts.Out = os.Stderr
	}
	if opts.HubStartTimeout <= 0 {
		opts.HubStartTimeout = 10 * time.Second
	}
	if opts.HostStartTimeout <= 0 {
		opts.HostStartTimeout = 30 * time.Second
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = 2 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		opts.StateDir = DefaultHubStateDir()
	}
	return &Supervisor{opts: opts, out: opts.Out}, nil
}

// HubPipe 返回本编排认的那根管道（EnsureHub 成功后才有值）。
func (s *Supervisor) HubPipe() string { return s.pipe }

// HubOwned 报告这块板是不是**本编排拉起来的**。
//
// 复用的板子（owned=false）不归本编排关：另一个前端 / 另一个安装可能正连着它。
// 只有自己拉起来的才在收尾时负责到底。
func (s *Supervisor) HubOwned() bool { return s.hubOwned }

// Pids 返回本编排拉起的两个进程 pid（0 = 没拉起 / 复用的）。
func (s *Supervisor) Pids() (hubPID, hostPID int) {
	if s.hub != nil && s.hub.Process != nil {
		hubPID = s.hub.Process.Pid
	}
	if s.host != nil && s.host.Process != nil {
		hostPID = s.host.Process.Pid
	}
	return hubPID, hostPID
}

// EnsureHub 保证"有一块可用的板子"，并把它记下来。
//
// 三步，每步都有界：**发现 → 探测 → 拉起**（主文档 §8.1）。
//   - endpoint 在且 hello 通 → 复用（owned=false）；
//   - endpoint 在但 hello 不通，且锁被占 → ErrHubContended：有板子却连不上，
//     报出来，**不硬起第二个**（第二个会覆盖 endpoint，把已连着的驱动指向空气）；
//   - 否则拉起 `seelex-hub`，等 endpoint 出现并探通。
func (s *Supervisor) EnsureHub(ctx context.Context) error {
	if endpoint, err := ReadHubEndpoint(s.opts.StateDir); err == nil && endpoint.Validate() == nil {
		if probeErr := s.probeHello(ctx, endpoint.Pipe); probeErr == nil {
			s.pipe = endpoint.Pipe
			s.hubOwned = false
			s.logf("板子：复用已在跑的实例（pipe=%s pid=%d）", endpoint.Pipe, endpoint.PID)
			return nil
		} else if s.lockHeld() {
			return fmt.Errorf("%w：endpoint=%s 探不通（%v）",
				ErrHubContended, HubEndpointPath(s.opts.StateDir), probeErr)
		}
	}
	binary, err := s.resolveHubBinary()
	if err != nil {
		return err
	}
	args := []string{"--state-dir=" + s.opts.StateDir}
	if strings.TrimSpace(s.opts.StorePath) != "" {
		args = append(args, "--store-path="+s.opts.StorePath)
	}
	if strings.TrimSpace(s.opts.PipePath) != "" {
		args = append(args, "--pipe-path="+s.opts.PipePath)
	}
	// P2：板要能"收完自己退"，否则级联的最后一步永远缺（编排面只能强杀它）。
	args = append(args, "--exit-when-drained")
	command := exec.Command(binary, args...)
	command.Env = s.opts.Environment
	command.Stdout = s.out
	command.Stderr = s.out
	if err := command.Start(); err != nil {
		return fmt.Errorf("boot: 起板失败（%s）：%w", binary, err)
	}
	s.hub = command
	s.hubOwned = true
	s.logf("板子：已拉起 %s（pid=%d，state_dir=%s）", binary, command.Process.Pid, s.opts.StateDir)
	// 不 Wait：板子是常驻进程。这里只负责回收句柄，避免僵尸。
	go func() { _ = command.Wait() }()
	return s.waitHubEndpoint(ctx)
}

// waitHubEndpoint 等 endpoint 出现并探通（"等发现文件"，不是"等注册"）。
func (s *Supervisor) waitHubEndpoint(ctx context.Context) error {
	deadline := s.opts.Now().Add(s.opts.HubStartTimeout)
	for {
		if endpoint, err := ReadHubEndpoint(s.opts.StateDir); err == nil && endpoint.Validate() == nil {
			if probeErr := s.probeHello(ctx, endpoint.Pipe); probeErr == nil {
				s.pipe = endpoint.Pipe
				return nil
			}
		}
		if s.opts.Now().After(deadline) {
			return fmt.Errorf("%w（等了 %s，state_dir=%s）",
				ErrHubNotReady, s.opts.HubStartTimeout, s.opts.StateDir)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// EnsureHost 让 `SupervisorOptions.SessionID` 这个会话被承载（split 形态的入口）。
//
// 为什么由编排面拉、而不是让板子"按需唤醒"：唤醒是**板对已淘汰会话**的补救路径
// （`turn.on` 打到一个没有宿主的会话上）；编排面拉的是"这次启动就该在跑的那个"。
// 两条路径的入口不同，但都只走 `SessiondLauncher` 的同一份二进制探测
// （`resolveSessiondBinary`）——两代产物会被这里挡住。
//
// 判断（已经在跑吗 / 起不来怎么退 / 等多久）不在本文件：它落在 `infra/supervisor`
// 的 EnsureSession，本文件只提供"怎么起一个宿主进程"（startHost）。
func (s *Supervisor) EnsureHost(ctx context.Context) error {
	sessionID := strings.TrimSpace(s.opts.SessionID)
	if sessionID == "" {
		return errors.New("boot: EnsureHost 缺少 SessionID（split 形态必须指名一个会话）")
	}
	instance, err := s.orchestrator()
	if err != nil {
		return err
	}
	_, ensureErr := instance.EnsureSession(ctx, sessionID)
	return ensureErr
}

// startHost 起一个 `--role=session` 的会话宿主进程（只起，不等注册、不管幂等）。
func (s *Supervisor) startHost(sessionID string) (*exec.Cmd, error) {
	binary, err := resolveSessiondBinary(s.opts.SessiondBinary)
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrNoSessiondBinary, err)
	}
	args := []string{
		"--role=" + SessiondRoleSession,
		"--session-id=" + sessionID,
		"--state-dir=" + s.opts.StateDir,
	}
	if strings.TrimSpace(s.opts.StorePath) != "" {
		args = append(args, "-store="+s.opts.StorePath)
	}
	if pipe := s.hubPipeOrDefault(); pipe != "" {
		args = append(args, "--pipe-path="+pipe)
	}
	command := exec.Command(binary, args...)
	command.Env = s.opts.Environment
	command.Stdout = s.out
	command.Stderr = s.out
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("boot: 起会话宿主失败（%s）：%w", binary, err)
	}
	s.host = command
	s.logf("会话宿主：已拉起 %s（pid=%d，session=%s）", binary, command.Process.Pid, sessionID)
	go func() { _ = command.Wait() }()
	return command, nil
}

// HostPresence 读板上某会话的承载行（pid / phase / epoch）。ok=false 表示板上没有它。
//
// 它是编排面与运维共同的读面：一份回执就能答"这个会话现在由哪个 pid 承载、什么阶段"，
// 不必去翻进程表（进程可能活着但已经丢了写权——那不是"承载"）。
func (s *Supervisor) HostPresence(ctx context.Context, sessionID string) (contracthub.HostEntry, bool, error) {
	conn, err := dialHub(hostConnOptions{
		PipePath: s.hubPipeOrDefault(), StateDir: s.opts.StateDir,
		DriverID: "seelex-supervisor", DialTimeout: s.opts.ProbeTimeout,
		CallTimeout: s.opts.ProbeTimeout, Out: io.Discard,
	})
	if err != nil {
		return contracthub.HostEntry{}, false, err
	}
	defer func() { _ = conn.Close() }()
	var state struct {
		Hosts []contracthub.HostEntry `json:"hosts"`
	}
	if err := conn.call(contracthub.MethodBoardState, map[string]any{}, &state); err != nil {
		return contracthub.HostEntry{}, false, err
	}
	for _, entry := range state.Hosts {
		if entry.SessionID == sessionID {
			return entry, true, nil
		}
	}
	return contracthub.HostEntry{}, false, nil
}

// ShutdownCascade 是**唯一**的收尾实现调用点：顺序固定（宿主先、板子后）、
// 每步有界、超时才强杀、且留痕——全部在 `infra/supervisor` 的 Cascade 里。
//
// 顺序的理由（主文档 §8.6）：先让宿主自己把尾刷完（drain → drained → 进程退），
// 再收板子。反过来会得到“板子已经声明关了、宿主还在往它写”——那正是“退了一半”。
//
// 为什么本文件不再自己写一遍顺序：级联不向驱动侧分写（见 `boot/supervisor_ports.go` 的注释）。
// 这里只回答“板子是不是我拉起来的”（复用的板子不归本编排关）与“怎么强杀一个 pid”。
func (s *Supervisor) ShutdownCascade(ctx context.Context, mode ShutdownMode, timeout time.Duration) error {
	instance, err := s.orchestrator()
	if err != nil {
		return err
	}
	_, cascadeErr := instance.Cascade(ctx, string(mode), timeout)
	return cascadeErr
}

// probeHello 用一次 hello 往返判断"这块板子能不能用"，并顺手做**兼容矩阵**校验。
//
// 校验只有一条硬判据：协议版本必须逐字相等（板说 vN、我说 vM，N≠M 就不能对话）。
// 不相等时错误里必须点名**该升哪个产物**——"版本不兼容"这种话在现场等于没说，
// 人要知道是自己手上的启动壳旧了，还是机器上跑着的板子旧了。
func (s *Supervisor) probeHello(ctx context.Context, pipePath string) error {
	if strings.TrimSpace(pipePath) == "" {
		return errors.New("boot: probe: 管道为空")
	}
	conn, err := dialHub(hostConnOptions{
		PipePath: pipePath, StateDir: s.opts.StateDir,
		DriverID: "seelex-supervisor-probe", DialTimeout: s.opts.ProbeTimeout,
		CallTimeout: s.opts.ProbeTimeout, Out: io.Discard,
	})
	if err != nil {
		return err
	}
	info := conn.hello
	closeErr := conn.Close()
	if compatErr := checkHubCompat(info); compatErr != nil {
		return compatErr
	}
	return closeErr
}

// checkHubCompat 是**兼容矩阵**的唯一实现（启动壳 / 板 / 宿主三方共用一把尺）。
//
// 矩阵（只判能不能一起干活，不判"新不新"）：
//
//	板的 proto == 本进程 proto        → 兼容（build_id 不同只是"不同构建"，不是不兼容）
//	板的 proto  <  本进程 proto        → 板太旧：升 **seelex-hub**（本启动壳已经新了）
//	板的 proto  >  本进程 proto        → 启动壳太旧：升 **seelex.exe / 本产物**
//	板没报 proto（0，老握手）          → 视为不兼容，点名升 seelex-hub
//
// 为什么不做"向后兼容一个版本"：协议只加不删，但**语义**会变（v6→v7 加了板级收工；
// 老板子收到 board.shutdown 只会回 UNKNOWN_METHOD）。半懂状态比直接拒绝更难查。
func checkHubCompat(info hostHelloInfo) error {
	if info.ProtoVersion == contracthub.ProtoVersion {
		return nil
	}
	built := "unknown"
	if strings.TrimSpace(info.BuildID) != "" {
		built = info.BuildID
	}
	switch {
	case info.ProtoVersion == 0:
		return fmt.Errorf("%w：板子没有报协议版本（build=%s）；升 seelex-hub",
			ErrHubIncompatible, built)
	case info.ProtoVersion < contracthub.ProtoVersion:
		return fmt.Errorf("%w：板子 v%d（build=%s）< 本进程 v%d；**升 seelex-hub**",
			ErrHubIncompatible, info.ProtoVersion, built, contracthub.ProtoVersion)
	default:
		return fmt.Errorf("%w：板子 v%d（build=%s）> 本进程 v%d；**升本进程产物（seelex / seelex_tui / seelex_gui）**",
			ErrHubIncompatible, info.ProtoVersion, built, contracthub.ProtoVersion)
	}
}

// lockHeld 报告"这块 state_dir 上的单实例锁是不是被别人拿着"。
func (s *Supervisor) lockHeld() bool {
	lock, err := acquireInstanceLock(s.opts.StateDir, DeriveInstallID(s.opts.StateDir))
	if err != nil {
		return errors.Is(err, ErrHubAlreadyRunning)
	}
	_ = lock.Release()
	return false
}

// hubPipeOrDefault 返回这次要用的管道（已探测到的优先）。
func (s *Supervisor) hubPipeOrDefault() string {
	if s.pipe != "" {
		return s.pipe
	}
	if strings.TrimSpace(s.opts.PipePath) != "" {
		return s.opts.PipePath
	}
	if endpoint, err := ReadHubEndpoint(s.opts.StateDir); err == nil {
		return endpoint.Pipe
	}
	return ""
}

// resolveHubBinary 探测 seelex-hub（显式 → 环境变量 → 同目录 → PATH）。
func (s *Supervisor) resolveHubBinary() (string, error) {
	candidates := []string{strings.TrimSpace(s.opts.HubBinary)}
	if fromEnv := strings.TrimSpace(os.Getenv("SEELEX_HUB_BIN")); fromEnv != "" {
		candidates = append(candidates, fromEnv)
	}
	if self, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(self), "seelex-hub"+exeSuffix()))
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath("seelex-hub" + exeSuffix()); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("%w（试过 --hub-binary / SEELEX_HUB_BIN / 同目录；先 `bash scripts/build-dev.sh hub`）",
		ErrNoHubBinary)
}

// logf 打一行编排读数（nil 输出口 = 丢弃：编排面在测试里不该刷屏）。
func (s *Supervisor) logf(format string, args ...any) {
	if s == nil || s.out == nil {
		return
	}
	fmt.Fprintf(s.out, "[residency] "+format+"\n", args...)
}
