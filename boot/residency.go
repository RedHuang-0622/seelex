package boot

// residency.go —— **常驻编排**（P1）：把"谁该活着"收敛成三件事。
//
//	EnsureHub       板子单例：发现文件 → 探测 → 没有就拉起来（有但探不通就显式失败）
//	EnsureHost      会话宿主：拉起一个 `--role=session` 的 sessiond 并等它注册
//	ShutdownCascade 收尾：顺序固定 host → hub，每步有界，超时才 kill，且留痕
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
)

// Topology 是启动编排的两种形态（`-topology`）。
type Topology string

const (
	// TopologyMono：前端进程自己承载引擎（历史形态）。P0–P2 的回滚点，P3 才删。
	TopologyMono Topology = "mono"
	// TopologySplit：引擎在 hub + sessiond 里，前端只是驱动（目标形态）。
	TopologySplit Topology = "split"
)

// ParseTopology 解析 `-topology`。缺省 mono：**默认值必须是回滚点**，
// 想让会话脱离前端得显式点名（形态切换是行为面，不该由"忘了填"触发）。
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

// 编排面的显式失败（不猜、不降级）。
var (
	// ErrHubContended：锁被占着，但 hello 探不通——有板子却连不上。
	// 这时**不许**硬起第二个（第二个会覆盖 endpoint，把已经连着的驱动指向空气）。
	ErrHubContended = errors.New("boot: 本机已有另一个 hub（锁被占用但探不通）")
	// ErrHubNotReady：拉起来了但超时内没有可用 endpoint。
	ErrHubNotReady = errors.New("boot: 板子在超时内没有就绪")
	// ErrHostNotRegistered：宿主起来了但超时内没在板上注册。
	ErrHostNotRegistered = errors.New("boot: 会话宿主没有在超时内注册")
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

// splitNotWired 是"拓扑切了、但前端还没迁完"的**唯一**说法。
//
// 为什么不静默按 mono 跑：人会据此相信"关掉前端不影响会话"，而实际上引擎还在
// 前端进程里——那是本阶段最危险的一种"看起来对"。缺的那一块只有一个名字：
// 各前端的驱动迁移（方法体从 `application.Service` 换成 `DriverPorts`）。
func splitNotWired(frontend string) error {
	return fmt.Errorf("拓扑 split 尚未接线：%s 前端仍持有进程内引擎（已落地：Supervisor / "+
		"DialDriver / DriverPorts；缺：%s 的驱动迁移）。要回到可回滚形态请用 -topology=mono",
		frontend, frontend)
}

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

// EnsureHost 拉起一个 `--role=session` 的会话宿主，并等它在板上注册。
//
// 为什么由编排面拉、而不是让板子"按需唤醒"：唤醒是**板对已淘汰会话**的补救路径
// （`turn.on` 打到一个没有宿主的会话上）；编排面拉的是"这次启动就该在跑的那个"。
// 两条路径的入口不同，但都只走 `SessiondLauncher` 的同一份二进制探测
// （`resolveSessiondBinary`）——两代产物会被这里挡住。
func (s *Supervisor) EnsureHost(ctx context.Context) error {
	sessionID := strings.TrimSpace(s.opts.SessionID)
	if sessionID == "" {
		return errors.New("boot: EnsureHost 缺少 SessionID（split 形态必须指名一个会话）")
	}
	if s.host != nil {
		return nil
	}
	binary, err := resolveSessiondBinary(s.opts.SessiondBinary)
	if err != nil {
		return fmt.Errorf("%w：%v", ErrNoSessiondBinary, err)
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
		return fmt.Errorf("boot: 起会话宿主失败（%s）：%w", binary, err)
	}
	s.host = command
	s.logf("会话宿主：已拉起 %s（pid=%d，session=%s）", binary, command.Process.Pid, sessionID)
	go func() { _ = command.Wait() }()
	if err := s.waitHostRegistered(ctx, sessionID); err != nil {
		return err
	}
	s.logf("会话宿主：session=%s 已在板上注册", sessionID)
	return nil
}

// waitHostRegistered 等板上的 `hosts[]` 出现这个会话（判据与运维读面同源）。
func (s *Supervisor) waitHostRegistered(ctx context.Context, sessionID string) error {
	deadline := s.opts.Now().Add(s.opts.HostStartTimeout)
	for {
		if hosted, err := s.hostPresenceOf(ctx, sessionID); err == nil && hosted {
			return nil
		}
		if s.opts.Now().After(deadline) {
			return fmt.Errorf("%w（等了 %s，session=%s）", ErrHostNotRegistered, s.opts.HostStartTimeout, sessionID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// hostPresenceOf 读一次 board.state 的 hosts[]（编排面的"它真的在跑吗"）。
//
// 走的是**只读回执**，不是"看进程还在不在"：进程活着但写权丢了（被接管）与
// "这个会话真的有人承载"是两件事，编排面要的是后者。
func (s *Supervisor) hostPresenceOf(ctx context.Context, sessionID string) (bool, error) {
	_, hosted, err := s.HostPresence(ctx, sessionID)
	return hosted, err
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

// ShutdownCascade 是**唯一**的收尾实现：顺序固定，每步有界，超时才强杀，且留痕。
//
// 顺序的理由（主文档 §8.6）：先让宿主自己把尾刷完（drain → drained → 进程退），
// 再收板子。反过来会得到"板子已经声明关了，宿主还在往它写"——那正是"退了一半"。
//
// P2 起收尾走**正路**：先请板子 `board.shutdown(mode)`（板逐宿主 drain/kill，超时兜底
// 并留痕），再等板子自己退（它带着 `--exit-when-drained` 启动）。超时才由编排面强杀，
// 且这一条会写进留痕——"被兜底杀掉"必须可查。
func (s *Supervisor) ShutdownCascade(ctx context.Context, mode ShutdownMode, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = DefaultCascadeTimeout
	}
	if mode != ShutdownDrain && mode != ShutdownForce {
		return fmt.Errorf("boot: 未知收尾口径 %q（只接受 drain|force）", mode)
	}
	var failures []error
	failures = append(failures, s.drainHost(ctx, mode, timeout))
	failures = append(failures, s.stopHub(timeout))
	return errors.Join(failures...)
}

// drainHost 让宿主收尾；到点还没退就强杀，并**留痕**。
func (s *Supervisor) drainHost(ctx context.Context, mode ShutdownMode, timeout time.Duration) error {
	// 板子不在（没拉起也没复用）时没有可收的宿主：直接看自己的子进程。
	// 先请板子收（一条命令表达"整台机器收工"）：mode=force 时板直接 kill 宿主，
	// drain 时板逐宿主 drain 并在超时后兜底 kill。失败不算致命——宿主可能已经不在了，
	// 后面的"等进程退出"会如实给出结论。
	if err := s.requestBoardShutdown(ctx, mode, timeout); err != nil {
		s.logf("收尾：board.shutdown(mode=%s) 没能发出（%v）；继续等进程退出", mode, err)
	}
	if s.host == nil || s.host.Process == nil {
		return nil
	}
	if !s.waitProcessExit(s.host.Process.Pid, timeout) {
		s.logf("收尾：会话宿主 pid=%d 在 %s 内没有退出 → 强杀（这一条是兜底证据）", s.host.Process.Pid, timeout)
		if killErr := s.host.Process.Kill(); killErr != nil {
			return fmt.Errorf("boot: 强杀会话宿主 pid=%d 失败: %w", s.host.Process.Pid, killErr)
		}
		_ = s.waitProcessExit(s.host.Process.Pid, 2*time.Second)
	}
	s.logf("收尾：会话宿主已退出（pid=%d）", s.host.Process.Pid)
	return nil
}

// requestBoardShutdown 请**板子**把整台机器收干净（`board.shutdown`，v7）。
//
// 为什么由板做而不是编排面自己逐个宿主发 host.drain：`host.drain` 是**板 → 宿主**
// 的命令，编排面不是它的合法发送方（板要先 fence 写权再下发）；而且"板上有哪些
// 宿主"的全集 owner 是板（它的路由表 + lease），编排面不该自己算一份。
// 板收到之后逐宿主 drain（或 force 时直接 kill），超时由它兜底 kill 并留痕。
func (s *Supervisor) requestBoardShutdown(ctx context.Context, mode ShutdownMode, timeout time.Duration) error {
	conn, err := dialHub(hostConnOptions{
		PipePath: s.hubPipeOrDefault(), StateDir: s.opts.StateDir,
		DriverID: "seelex-supervisor", DialTimeout: s.opts.ProbeTimeout,
		CallTimeout: timeout, Out: io.Discard,
	})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return conn.call(contracthub.MethodBoardShutdown, contracthub.BoardShutdownParams{
		Mode: string(mode), TimeoutMS: int(timeout.Milliseconds()),
	}, nil)
}

// stopHub 收掉**自己拉起来的**板子（复用的板子不归本编排关）。
func (s *Supervisor) stopHub(timeout time.Duration) error {
	if s.hub == nil || s.hub.Process == nil || !s.hubOwned {
		return nil
	}
	pid := s.hub.Process.Pid
	if s.waitProcessExit(pid, timeout) {
		s.logf("收尾：板子已自行退出（pid=%d）", pid)
		return nil
	}
	s.logf("收尾：板子 pid=%d 在 %s 内没有退出 → 强杀（board.shutdown 之后本不该走到这里：它是兜底证据）", pid, timeout)
	if err := s.hub.Process.Kill(); err != nil {
		return fmt.Errorf("boot: 强杀板子 pid=%d 失败: %w", pid, err)
	}
	_ = s.waitProcessExit(pid, 2*time.Second)
	return nil
}

// waitProcessExit 有界地等一个 pid 消失（不看"进程表里有没有这行"，看内核判活）。
func (s *Supervisor) waitProcessExit(pid int, timeout time.Duration) bool {
	if pid <= 0 {
		return true
	}
	deadline := s.opts.Now().Add(timeout)
	for {
		if !processAlive(pid) {
			return true
		}
		if s.opts.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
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
