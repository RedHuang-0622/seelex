package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// 本文件是 `seelex-sessiond` 的宿主主循环（wi-p2-host）：
// 起进程 → 连板 → host.register（带 upid + epoch）→ heartbeat（10s，兼续租）
// → 收 host.deliver 跑既有 EnginePort 回合、事件经 host.event.publish 上行
// → 退出时 host.drained + host.deregister。
//
// 三个不变式（验收判据直接测它们）：
//  1. **先落盘后推**由板侧保证（宿主只负责把事件交给 append，并在失败时停写）；
//  2. **写权只认 store**：任何 EPOCH_STALE / lease_revoked 一律立刻停写（不做"我猜我还行"）；
//  3. **退出顺序**：drained（不再接新活 + 尾刷盘）→ deregister（交还写权）→ 关连接。

// ErrHostStopped 表示宿主被要求退出（kill / drain 完成 / 板断链）。
var ErrHostStopped = errors.New("boot: 宿主已停止")

// ErrLeaseRevoked 表示写权被更高 epoch 拿走（旧宿主必须停写并重新注册）。
var ErrLeaseRevoked = errors.New("boot: 写权已被撤销")

// TurnRunner 是"跑一个回合"的端口。
//
// 生产实现是 EnginePort（见 sessiond_assembly.go）；测试实现是脚本引擎。
// emit 由宿主注入：回合内的每条事实都经它 append 上行（宿主不直接写盘、不直接推）。
//
// 提交身份（WP-1：前端生成的 client_msg_id）经 ctx 透传（`WithTurnClientMsgIDs` /
// `TurnClientMsgIDsFromContext`）而不是接口增参：这一层的每个**装饰层**（记录、teammate
// 装配、场景标记）与每个测试替身都伏在这份签名上，ctx 与同层的场景标记
// （`subagentsession.WithSceneToolEvents`）是同一机制——透传零改写、缺席零空编。
type TurnRunner interface {
	RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error
}

// turnIdentityKey 是 ctx 上的提交身份键（包私有，写读各一处）。
type turnIdentityKey struct{}

// WithTurnClientMsgIDs 把这一次回合的提交身份放进 ctx。空 id 不放（缺席语义：
// 宿主不自起回合的身份，也不空编——EngineTurnRunner 侧读不到 = Request 不带）。
func WithTurnClientMsgIDs(ctx context.Context, clientMsgID string) context.Context {
	id := strings.TrimSpace(clientMsgID)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, turnIdentityKey{}, []string{id})
}

// TurnClientMsgIDsFromContext 读回回合的提交身份（没有 = nil = 缺席）。
func TurnClientMsgIDsFromContext(ctx context.Context) []string {
	ids, _ := ctx.Value(turnIdentityKey{}).([]string)
	return ids
}

// turnImagesKey carries the resolved composer images from the host delivery
// boundary to EngineTurnRunner. The TurnRunner signature stays focused on the
// text stream; the Application request and its persisted user row receive the
// same image metadata through this context value.
type turnImagesKey struct{}

func withTurnImages(ctx context.Context, images []dto.ComposerImage) context.Context {
	if len(images) == 0 {
		return ctx
	}
	return context.WithValue(ctx, turnImagesKey{}, append([]dto.ComposerImage(nil), images...))
}

func turnImagesFromContext(ctx context.Context) []dto.ComposerImage {
	images, _ := ctx.Value(turnImagesKey{}).([]dto.ComposerImage)
	return images
}

// InflightStore 记录"有一个回合正在跑"（供 wi-p2-recover 判定未完成项）。
//
// 崩溃恢复读它：进程被杀时 marker 还在 ⇒ 那一轮要标 interrupted，
// 而不是"回到最后一个 completed"（后者会把半截输出当成完整回合发布）。
type InflightStore interface {
	// RecordStart 在回合真正开始前落盘标记。
	RecordStart(ctx context.Context, mark InflightMark) error
	// Read returns the surviving marker from a previous host incarnation.
	Read(ctx context.Context, sessionID string) (InflightMark, bool, error)
	// Clear 在回合终止事件落盘后删掉标记。
	Clear(ctx context.Context, sessionID, turnID string) error
}

// InflightMark 是一条在途回合标记。
type InflightMark struct {
	SessionID string    `json:"session_id"`
	TurnID    string    `json:"turn_id"`
	Epoch     uint64    `json:"epoch"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	At        time.Time `json:"at"`
}

// HostOptions 是一次宿主装配的输入。
type HostOptions struct {
	// PipePath 是板的管道（空则用 hubwire.DefaultPipePath）。
	PipePath string
	// StateDir 是 install_id 的派生根（必须与 hub 同一个，否则 hello 会被拒）。
	StateDir string
	// SessionID 是本进程承载的会话（一会话一进程）。
	SessionID string
	// ProjectID is the durable project binding for project-scoped settings.
	ProjectID string
	// Pinned 是宿主自我钉住（v26 C-3）：Dot master 宿主从 spec 读到自己是谁的
	// 那一刻就注定不进 LRU 候选。register 时随 HostRegisterParams.Pinned 上报，
	// 板侧复用 user_pinned 记账。
	Pinned bool
	// DataRoot 是 in-flight 标记的落点（`<dataRoot>/sessiond/inflight/`）。
	DataRoot string
	// Turn 是回合执行器（必填）。
	Turn TurnRunner
	// ResolveImages resolves turn.on attachment refs in the target session's
	// media partition. Attachments must never degrade into text-only delivery:
	// a missing resolver or a bad ref fails the turn before the model runs.
	ResolveImages func(context.Context, string, []string) ([]dto.ComposerImage, error)
	// FirstEvent 是**注册成功后立刻上行**的一条事件（会话首个事件）。
	//
	// 存在的唯一理由：`--spec` 读完即删（D21），删掉之后"这次到底装了什么"的
	// 可核对事实只剩 `spec_hash`——它必须落在会话时间线的第一格里（写进 argv 不行、
	// 写日志也不行：日志不是会话事实，replay 时看不到）。
	FirstEvent map[string]any
	// Inflight 记录在途回合；nil 表示不落标记（仅测试/自检）。
	// Invocations 是宿主的 unit 方法注册表：板只能调到这里认领过的方法（host.invoke）。
	// 未注册 → METHOD_NOT_IMPLEMENTED——隧道不等于任意透传。
	Invocations map[string]InvokeHandler
	Inflight    InflightStore
	// Persist appends one sessiond-owned durable fact before live publication
	// and returns the store-assigned durable seq. nil keeps lightweight
	// in-memory tests and does not create a hub journal.
	Persist func(event contracthub.HostEvent) (uint64, error)
	// ResolveApproval applies one user decision to the host-owned approval
	// broker. nil means this host cannot resolve interactions.
	ResolveApproval func(decisionID, optionID string) error
	// BusyReasons 提供"宿主侧现在不可淘汰的理由"（心跳随心跳上报，wi-p3-lru）。
	//
	// 只有宿主知道这些事实：例如后台作业（bash_bg）还没收口。返回 nil = 没有。
	// 板子把它当**最新快照**（每次心跳覆盖），所以实现方必须给"当前全集"，
	// 不要做增量——丢一次心跳就会永远忙。
	BusyReasons func() []string
	// AfterRegister 在注册成功、首事件上报之后调用一次（装配面扩展点）。
	//
	// 用途：把"进程启动前就存在的事实"补报给板——已在等待的审批决策点、已在跑的
	// 子会话。这些事实只有宿主能报（host.approval.open / host.subsession.spawned
	// 是宿主面方法），板子无法从 store 推出它们。
	AfterRegister func(host *SessiondHost) error
	// BeforeTurn 在每一条被受理的回合真正开跑前调用一次（plan §4.8 改动 5 /
	// §5.3："每回合开始对账一次"）。错误只记日志、不拦回合——对账是只读的发现，
	// 失败时作业表保持上一份名册，而不是让用户这一轮跑不起来。
	BeforeTurn func(ctx context.Context)
	// HeartbeatInterval 缺省取 hub 一侧的常量（HeartbeatInterval = TTL/3 = 10s）。
	HeartbeatInterval time.Duration
	// DrainDeadline 是优雅退出等待在途回合的上限（缺省 30s）。
	DrainDeadline time.Duration
	// StartedAt 是**进程启动时刻**（冷启动读数的起点）；零值表示从现在算。
	StartedAt time.Time
	// PID 可注入（测试用）；0 表示 os.Getpid()。
	PID    int
	Out    io.Writer
	ErrOut io.Writer
	Now    func() time.Time
	// Subsession 是本进程承载的子会话身份（**非空 = 本进程是父会话派生出来的子进程**）。
	//
	// 它随 `host.register` 的 `parent` 块上报：hub 用这一块把本连接挂到父会话名下的
	// 归属链上（`application/hub/server/hostlink.go` 的 bindSubsessionHost）。缺了这一块，
	// 本进程推进去的进度帧会被当成"给一个不存在的摘要"丢弃——生产者发了帧、板上 0 帧。
	//
	// 形状与父宿主 `host.subsession.spawned` 报出去的 `SubsessionIdentity` **同一份**：
	// 两端对同一个子进程说的必须是同一句话（sub_id / role / kind / parent_upid）。
	Subsession *contracthub.SubsessionIdentity
	// StopTurn 是宿主的**停回合应用面**（急停两阶段 + 暂停位）。
	//
	// 返回 true = 这次停止把会话留在了暂停态（队列被 hold/丢弃，或本轮被停）。
	// nil = 未装配（测试替身）：interrupt 只取消当前回合，不动队列。
	//
	// 为什么宿主要调应用层而不是自己判队列：队列的唯一 owner 是 sessiond 里的
	// SessionUnit，两阶段判据（hold / drop）只允许有一份实现；宿主只负责
	// "先写暂停位、再打断本轮"这个顺序（顺序反了，轮边界会把 pending 提升成下一轮）。
	StopTurn func(sessionID string, clearQueue bool) bool
}

// SessiondHost 是一个已注册的会话宿主。
type SessiondHost struct {
	opts   HostOptions
	client *hostConn
	upid   contracthub.UPID
	lease  contracthub.Lease

	mu       sync.Mutex
	running  string
	cancel   context.CancelFunc
	draining bool
	stopped  bool
	stale    bool
	// paused 是本宿主的**暂停事实**（急停后置位；新回合受理时清位）。
	//
	// 它不能从"没有回合在跑"推断：暂停的宿主要继续活着、保留上下文与进程，
	// 只是不再推进工作。宿主把它当可读事实暴露（Paused），也给收尾面用——
	// 暂停不等于 draining，两者不能混。
	paused          bool
	ackedSeq        uint64
	settingsVersion uint64
	settings        json.RawMessage

	// subsessions 是**子进程面**（nil = 本进程不委派）：由 Serve 按装配开关接上
	// （见 attachSubsessions）。它是"谁还没收尸"的唯一登记簿——Shutdown 路径靠它
	// 先 Kill 再等（绝不留孤儿）。
	subsessions *SubsessionSpawner

	hbStop chan struct{}
	hbDone chan struct{}

	// turnWG tracks in-flight runTurn goroutines so drainLocked waits for
	// terminal event publication and inflight cleanup even after h.running is
	// cleared right before publishLive(terminal).
	turnWG sync.WaitGroup

	// wsWriteMu/wsWriteCh serialize workspace.write mutations on a dedicated
	// FIFO worker off the Serve() frame loop so workspace I/O and audit
	// host.event.publish callbacks never block host.deliver or deadlock
	// hostlink.Conn.readLoop when inbound fills.
	wsWriteMu sync.Mutex
	wsWriteCh chan contracthub.Frame

	shutdownOnce sync.Once
	shutdownErr  error
}

// RunHost 装配宿主并完成注册（返回即已拿到写权）。
func RunHost(opts HostOptions) (*SessiondHost, error) {
	if opts.Turn == nil {
		return nil, errors.New("boot: 宿主缺少 TurnRunner（回合执行器）")
	}
	if strings.TrimSpace(opts.SessionID) == "" {
		return nil, errors.New("boot: 宿主缺少 SessionID")
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.StartedAt.IsZero() {
		opts.StartedAt = opts.Now()
	}
	if opts.PID <= 0 {
		opts.PID = os.Getpid()
	}
	if opts.HeartbeatInterval <= 0 {
		// 心跳与租约的常量只有一处声明（contract/hub），宿主不抄一份。
		opts.HeartbeatInterval = contracthub.HeartbeatInterval
	}
	if opts.DrainDeadline <= 0 {
		opts.DrainDeadline = contracthub.LeaseTTL
	}
	pipePath := opts.PipePath
	if pipePath == "" {
		pipePath = hubwire.DefaultPipePath()
	}
	client, err := dialHub(hostConnOptions{
		PipePath: pipePath, StateDir: opts.StateDir,
		DriverID: "seelex-sessiond:" + opts.SessionID, Out: opts.ErrOut,
	})
	if err != nil {
		return nil, err
	}
	host := &SessiondHost{
		opts: opts, client: client,
		upid: contracthub.UPID{
			SessionID: opts.SessionID, Epoch: 0, PID: opts.PID,
			StartedAt: opts.StartedAt.UTC(),
		}.Normalize(),
		hbStop: make(chan struct{}), hbDone: make(chan struct{}),
	}
	registerStart := opts.Now()
	lease, reply, err := host.register()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	host.lease = lease
	host.upid = lease.UPID.Normalize()
	host.settingsVersion = reply.SettingsVersion
	host.settings = append(json.RawMessage(nil), reply.Settings...)
	_, _ = fmt.Fprintf(opts.Out, "sessiond 已注册：session=%s epoch=%d pid=%d\n",
		host.upid.SessionID, host.upid.Epoch, host.upid.PID)
	// 接管读数是判据 1 的证据：两个 epoch 值由宿主自己打出来，运维不必去翻板子的日志。
	if reply.Takeover {
		_, _ = fmt.Fprintf(opts.Out, "接管：session=%s epoch %d → %d（上一任已失联，租约到期后被接管）；上一轮未完成回合=%v\n",
			host.upid.SessionID, reply.PreviousEpoch, host.upid.Epoch, reply.InterruptedTurns)
	}
	// 冷启动读数：进程启动 → host.register 已发出并拿到租约。
	// 判据 2 要的是"到 register 发出"，这里取回执返回时刻（略宽），不让读数好看。
	_, _ = fmt.Fprintf(opts.Out, "冷启动：进程启动 → host.register 完成 %dms（register RTT %dms）\n",
		time.Since(opts.StartedAt).Milliseconds(),
		opts.Now().Sub(registerStart).Milliseconds())
	// The new writer closes the previous incarnation's unfinished turn before
	// any fresh event can appear. The marker lives under the sessiond data root,
	// so the hub never has to scan a second event store to discover it.
	if err := host.recoverInflightAfterRegister(reply); err != nil {
		// Recovery is a write barrier: a host that cannot close the previous
		// turn must not start heartbeats, run new turns, or claim it is usable.
		_ = host.client.Call(contracthub.MethodHostDeregister, contracthub.HostDeregisterParams{
			UPID: host.upid, Reason: "in-flight recovery failed",
		}, nil)
		_ = client.Close()
		return nil, fmt.Errorf("boot: 恢复上一任未完成回合失败: %w", err)
	}
	// 会话首个事件：装配回执（含 --spec 的 spec_hash）。失败不阻断启动，但要出声：
	// 首事件是审计面的起点，静默丢掉等于"这次装配没有凭证"。
	if len(opts.FirstEvent) > 0 {
		if err := host.emit(contracthub.HostEventNotice, opts.FirstEvent); err != nil {
			_, _ = fmt.Fprintf(opts.ErrOut, "[sessiond] 装配回执（会话首事件）写入失败: %v\n", err)
		}
	}
	if opts.AfterRegister != nil {
		if err := opts.AfterRegister(host); err != nil {
			_, _ = fmt.Fprintf(opts.ErrOut, "[sessiond] 注册后的补报失败（板子的 busy 判定会缺这一格）: %v\n", err)
		}
	}
	go host.heartbeatLoop()
	return host, nil
}

func (h *SessiondHost) recoverInflightAfterRegister(reply contracthub.HostRegisterResult) error {
	if h == nil || h.opts.Inflight == nil {
		return nil
	}
	mark, exists, err := h.opts.Inflight.Read(context.Background(), h.opts.SessionID)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if strings.TrimSpace(mark.TurnID) != "" {
		if err := h.emit(contracthub.HostEventTurnInterrupted, contracthub.TurnInterruptedPayload{
			TurnID:           mark.TurnID,
			Epoch:            mark.Epoch,
			Reason:           contracthub.TurnInterruptedReasonHostCrashed,
			PreviousEpoch:    reply.PreviousEpoch,
			RecoveredByEpoch: h.Upid().Epoch,
			RecoveredAt:      h.opts.Now().UTC(),
		}); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h.opts.Out, "sessiond 恢复未完成回合：session=%s turn=%s epoch %d → %d\n",
			h.opts.SessionID, mark.TurnID, mark.Epoch, h.Upid().Epoch)
	}
	return h.opts.Inflight.Clear(context.Background(), h.opts.SessionID, mark.TurnID)
}

// Upid 返回本宿主的身份（拿到 epoch 之后的值；心跳会更新 epoch，故加锁）。
func (h *SessiondHost) Upid() contracthub.UPID {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.upid
}

// Settings returns the hub-provided materialized settings snapshot.
func (h *SessiondHost) Settings() (uint64, json.RawMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.settingsVersion, append(json.RawMessage(nil), h.settings...)
}

// Lease 返回当前租约（诊断用；心跳续租会更新它，故加锁）。
func (h *SessiondHost) Lease() contracthub.Lease {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lease
}

// register 申请写权（epoch=0 = 让 store 分配）。
func (h *SessiondHost) register() (contracthub.Lease, contracthub.HostRegisterResult, error) {
	var result contracthub.HostRegisterResult
	params := contracthub.HostRegisterParams{
		UPID: h.upid, ProjectID: h.opts.ProjectID,
		// v26 C-3：宿主自我钉住（Dot master；spec.dot 非空 ⇒ pinned）。判据在板侧
		// 复用 applyUserPinned 记账，这里只如实申报身份。
		Pinned: h.opts.Pinned,
	}
	// **子进程要报 parent 块**（wi-m2-progress-producer）：hub 只认这一块来把"这条
	// 连接"挂到父会话名下的归属链上。没有它，hub 会把本连接当成一个**独立的父会话**
	// （`hostOrigin` 走 `return hostSessionID` 那一支），于是本进程推进去的每一帧
	// `host.subsession.progress` 都会按"找不到对应摘要"被丢弃——子进程真的跑完了
	// 工具步，板上 0 帧。
	if parent := h.opts.Subsession; parent != nil && !parent.IsZero() {
		identity := *parent
		if identity.PID <= 0 {
			identity.PID = h.opts.PID
		}
		params.Parent = &identity
	}
	if err := h.client.Call(contracthub.MethodHostRegister, params, &result); err != nil {
		return contracthub.Lease{}, result, fmt.Errorf("boot: host.register 失败: %w", err)
	}
	if !result.Registered {
		return contracthub.Lease{}, result, errors.New("boot: host.register 未授予写权（registered=false）")
	}
	return result.Lease, result, nil
}

// heartbeatLoop 每 10s 续租一次（兼报活）。
//
// 停心跳 = 放弃写权（30s 后租约过期，新宿主 epoch+1 接管）；这是**唯一的**崩溃判据，
// 不看 PID、不看连接是否还在（见 D10）。
func (h *SessiondHost) heartbeatLoop() {
	defer close(h.hbDone)
	ticker := time.NewTicker(h.opts.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-h.hbStop:
			return
		case <-h.client.Done():
			return
		case <-ticker.C:
			if err := h.heartbeat(); err != nil {
				_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] 心跳失败（停心跳＝放弃写权）: %v\n", err)
				h.markStale()
				return
			}
		}
	}
}

// heartbeat 续租一次，并顺带上报宿主侧的 busy 快照（wi-p3-lru）。
func (h *SessiondHost) heartbeat() error {
	params := contracthub.HostHeartbeatParams{UPID: h.upid, Phase: h.currentPhase()}
	if h.opts.BusyReasons != nil {
		if reasons := h.opts.BusyReasons(); len(reasons) > 0 {
			params.BusyReasons = reasons
		}
	}
	// 承载阶段（P0）：只加一格载荷，**不新增方法名**（升版是 P2 的事）。
	// 板子把它投影到 board.state 的 hosts[].phase：人只读一份回执就能回答
	// "这个会话现在到底在干什么、能不能安全退出"。
	var result contracthub.HostHeartbeatResult
	if err := h.client.Call(contracthub.MethodHostHeartbeat, params, &result); err != nil {
		return err
	}
	h.mu.Lock()
	h.lease = result.Lease
	h.upid = result.Lease.UPID.Normalize()
	h.mu.Unlock()
	return nil
}

// currentPhase 是本宿主此刻的自报阶段（`idle|busy|draining|drained`）。
//
// 三条判定顺序刻意如此：
//   - 已停（stopped）→ drained：收尾已经落定，任何在途回合都不再属于它；
//   - 正在收尾（draining）→ draining：这一态必须能在板上看见，否则"卡在退出里"
//     与人看到的"还在 idle"无法区分；
//   - 有在途回合或宿主声明的 busy 理由（后台作业等只在进程内可见的忙）→ busy；
//   - 其余 → idle。
func (h *SessiondHost) currentPhase() string {
	h.mu.Lock()
	draining, stopped, running := h.draining, h.stopped, h.running
	h.mu.Unlock()
	switch {
	case stopped:
		return contracthub.HostPhaseDrained
	case draining:
		return contracthub.HostPhaseDraining
	case running != "":
		return contracthub.HostPhaseBusy
	}
	if h.opts.BusyReasons != nil && len(h.opts.BusyReasons()) > 0 {
		return contracthub.HostPhaseBusy
	}
	return contracthub.HostPhaseIdle
}

// Serve 是宿主的收件循环：处理板推来的四条下行命令，直到被停止或断链。
func (h *SessiondHost) Serve() error {
	for {
		select {
		case <-h.client.Done():
			return h.client.Err()
		case frame := <-h.client.Inbound():
			if err := h.handleInbound(frame); err != nil {
				return err
			}
		}
	}
}

// handleInbound 分发一条下行命令。返回非 nil 表示宿主应当退出。
func (h *SessiondHost) handleInbound(frame contracthub.Frame) error {
	switch frame.Method {
	case contracthub.MethodHostDeliver:
		var params contracthub.HostDeliverParams
		if err := frame.DecodeParams(&params); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.deliver 参数无法解析: %v\n", err)
			return nil
		}
		h.startTurn(params)
		return nil
	case contracthub.MethodHostInterrupt:
		var params contracthub.HostInterruptParams
		if err := frame.DecodeParams(&params); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.interrupt 参数无法解析: %v\n", err)
			return nil
		}
		// clear_queue 是**显式**的"连队列一起扔"（interrupt_and_clear）。缺省
		// （turn.off 只发 interrupt）走两阶段自动判定：第一次 hold、第二次丢弃。
		h.interrupt(params.TurnID, params.ClearQueue)
		return nil
	case contracthub.MethodHostResolve:
		var params contracthub.HostResolveParams
		if err := frame.DecodeParams(&params); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.resolve 参数无法解析: %v\n", err)
			return nil
		}
		if err := params.Validate(); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.resolve 参数非法: %v\n", err)
			return nil
		}
		if h.opts.ResolveApproval == nil {
			_, _ = fmt.Fprintln(h.opts.ErrOut, "[sessiond] host.resolve：本宿主未装配审批裁决面")
			return nil
		}
		if err := h.opts.ResolveApproval(params.DecisionID, params.OptionID); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut,
				"[sessiond] host.resolve 失败（decision=%s option=%s client_msg=%s）：%v\n",
				params.DecisionID, params.OptionID, params.ClientMsgID, err)
		}
		return nil
	case contracthub.MethodHostDrain:
		var params contracthub.HostDrainParams
		_ = frame.DecodeParams(&params)
		deadline := h.opts.DrainDeadline
		if params.DeadlineMS > 0 {
			deadline = time.Duration(params.DeadlineMS) * time.Millisecond
		}
		if err := h.drain(deadline, "hub 要求 drain"); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] drain: %v\n", err)
		}
		return ErrHostStopped
	case contracthub.MethodHostKill:
		var params contracthub.HostKillParams
		_ = frame.DecodeParams(&params)
		reason := params.Reason
		if reason == "" {
			reason = "hub 要求 kill"
		}
		// kill 语义是"立刻死"：不 drained、不 deregister（租约交给 TTL 过期）。
		// 这里走 Kill 而不是 Shutdown，否则等于把"最后手段"做成一次优雅退出。
		_ = h.Kill(reason)
		return ErrHostStopped
	case contracthub.MethodHostSubsessionSpawnCmd:
		// 板 → 宿主：起一个 subsession 进程（§4.1）。与 `host.subsession.spawned`
		// 只差一个字母、方向相反——那个是本宿主上报的事实，这个是要本宿主干的事。
		var params contracthub.HostSubsessionSpawnParams
		if err := frame.DecodeParams(&params); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.subsession.spawn 参数无法解析: %v\n", err)
			return nil
		}
		h.spawnSubsession(params)
		return nil
	case contracthub.MethodHostInvoke:
		// 板 → 宿主：一条单元调用（v8 的传输隧道，见 contract/hub/invoke.go）。
		// 认不认这个方法由**宿主侧注册表**决定：没注册就明确回 METHOD_NOT_IMPLEMENTED，
		// 绝不猜语义、也绝不回一个空结果假装成功。
		// workspace.read 的 git 扫描/日志/改动是百毫秒到秒级：脱离帧循环执行，
		// 否则一次扫描会把 host.deliver 与下一次会话切换一起堵在后面
		// （2026-11-14 切换变慢现场）。回执按 frame.ID 配对，异步不改变协议语义。
		if h.dispatchAsyncInvoke(frame) {
			return nil
		}
		h.handleInvoke(frame, true)
		return nil
	case contracthub.MethodHostLeaseRevoked:
		// 写权已被更高 epoch 拿走：立刻停写（再写一定 EPOCH_STALE，且会污染别人的时间线）。
		h.markStale()
		_, _ = fmt.Fprintln(h.opts.ErrOut, "[sessiond] 写权被撤销：停止写入并退出（重新注册是新进程的事）")
		return ErrLeaseRevoked
	default:
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] 未知下行方法 %q（显式忽略，不猜语义）\n", frame.Method)
		return nil
	}
}

// startTurn 起一个回合（同一时刻只跑一个；忙则显式拒绝，不排队假装受理）。
func (h *SessiondHost) startTurn(params contracthub.HostDeliverParams) {
	_, _ = h.beginTurn(params)
}

// beginTurn 是 startTurn 的**本体**：受理则交回一个"这一轮结束时收到结论"的通道。
//
// 拆出这一层只为一件新事实（阶段 4 子侧，wi-m4-delegate）：**不是板推来的那一轮**也要能
// 跑——`RunDeliveredTurn` 用它跑 spec 带下来的活，并且**等这一轮真的结束**（子进程要跑完
// 才写终态、才退出）。两条入口共用同一套受理判据（draining/busy 的显式拒绝、running
// 登记、在途标记、事件序列），所以不存在"板推的回合"与"自起的回合"两套语义。
//
// 返回值：done 里是这一轮的结论（`runTurn` 的返回值），false = 没受理（已如实上报一帧）。
func (h *SessiondHost) beginTurn(params contracthub.HostDeliverParams) (<-chan error, bool) {
	h.mu.Lock()
	if h.draining || h.stopped {
		h.mu.Unlock()
		_ = h.emit(contracthub.HostEventNotice, map[string]any{
			"reason": "draining", "turn_id": params.TurnID,
			"message": "宿主正在收尾，不再接新回合",
		})
		return nil, false
	}
	if h.running != "" {
		running := h.running
		h.mu.Unlock()
		_ = h.emit(contracthub.HostEventNotice, map[string]any{
			"reason": "busy", "turn_id": params.TurnID, "running_turn": running,
		})
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.running = params.TurnID
	h.cancel = cancel
	// 新回合被受理 = 用户的显式动作触发了恢复：暂停位在这里清（唯一清位点之一，
	// 另一处是应用层的显式提交）。暂停后的自动续跑因此永远不会自己"回来"。
	h.paused = false
	h.mu.Unlock()

	done := make(chan error, 1)
	h.turnWG.Add(1)
	go func() {
		defer h.turnWG.Done()
		defer cancel()
		done <- h.runTurn(ctx, params)
	}()
	return done, true
}

// RunDeliveredTurn 跑**一条不是板推来的**回合并等它结束。
//
// 用途只有一个：子进程把 spec 带下来的那一轮**当场跑掉**（阶段 4「子侧开跑即执行」）。
// 它与 `host.deliver` 那条路走同一个受理面（`beginTurn` → `runTurn`），因此时间线、
// 在途标记、busy 判据、终止事件都只有一份实现——另写一套就是第二个"回合"。
//
// 为什么要等：子进程要在"这一轮结束且记录已落盘"之后才写终态、才退出（跑完即退）。
// 等不到（ctx 结束）就先 `interrupt` 再等——只取消不等会把"收口"做成"半截记录"。
func (h *SessiondHost) RunDeliveredTurn(ctx context.Context, turnID, input string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	params := contracthub.HostDeliverParams{
		UPID:   h.Upid(),
		TurnID: strings.TrimSpace(turnID),
		Input:  contracthub.HostInput{Text: input},
	}
	done, accepted := h.beginTurn(params)
	if !accepted {
		return fmt.Errorf("boot: 子进程这一轮没有被受理（turn=%s：宿主正在收尾或已有回合在跑）", params.TurnID)
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// 子进程自己的 ctx 结束（父不在/收尾）：只停这一轮，不碰队列。
		h.interrupt(params.TurnID, false)
		err := <-done
		if err == nil {
			err = ctx.Err()
		}
		return err
	}
}

// runTurn 跑一个回合并把结局变成终止事件（不假装成功）。
//
// 返回这一轮的结论（回合错误原样上抛）：`host.deliver` 那条路不看它（结局已由终止事件
// 落盘），子进程自起的那一轮（`RunDeliveredTurn`）要拿它决定自己的**退出码**。
func (h *SessiondHost) runTurn(ctx context.Context, params contracthub.HostDeliverParams) error {
	turnID := params.TurnID
	if h.opts.BeforeTurn != nil {
		h.opts.BeforeTurn(ctx)
	}
	if h.opts.Inflight != nil {
		mark := InflightMark{
			SessionID: h.upid.SessionID, TurnID: turnID, Epoch: h.upid.Epoch,
			PID: h.opts.PID, StartedAt: h.opts.StartedAt.UTC(), At: h.opts.Now(),
		}
		if err := h.opts.Inflight.RecordStart(context.Background(), mark); err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] in-flight 标记落盘失败（继续跑，但崩溃后无法判定这一轮）: %v\n", err)
		}
	}
	// 起跑时把**期号**打进 turn.started：崩溃接管靠它区分"上一任留下的没结局回合"
	// 与"接管方自己刚起的回合"（见 contract/hub.OpenTurns）。
	var liveErr error
	if err := h.publishLive(contracthub.HostEventTurnStarted, contracthub.TurnStartedPayload{
		TurnID: turnID, Epoch: h.Upid().Epoch, Input: params.Input.Text,
	}, 0); err != nil {
		liveErr = err
	}
	// 提交身份与附件解析都从同一条 host.deliver 边界进入回合；解析失败时
	// 不调用 TurnRunner，回合以 turn.failed 收尾，绝不降级成纯文本假成功。
	turnCtx, err := h.turnContext(ctx, params)
	if err == nil {
		err = h.opts.Turn.RunTurn(turnCtx,
			h.upid.SessionID, turnID, params.Input.Text,
			func(event contracthub.HostEvent) {
				if event.At.IsZero() {
					event.At = h.opts.Now()
				}
				if publishErr := h.publishLive(event.Kind, json.RawMessage(event.Payload), 0); publishErr != nil && liveErr == nil {
					liveErr = publishErr
				}
			})
	}
	if err == nil {
		err = liveErr
	}
	// Release h.running before publishing the terminal event so that a client
	// sending the next turn.on immediately upon observing turn.completed/failed/
	// interrupted is never rejected with a spurious notice{reason:"busy"}.
	// drainLocked still waits on h.turnWG before sendDrained.
	h.mu.Lock()
	if h.running == turnID {
		h.running = ""
		h.cancel = nil
	}
	h.mu.Unlock()
	switch {
	case h.isStale():
		_ = h.publishLive(contracthub.HostEventTurnInterrupted, contracthub.TurnInterruptedPayload{
			TurnID: turnID, Epoch: h.Upid().Epoch,
			Reason: contracthub.TurnInterruptedReasonLeaseRevoked,
		}, 0)
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		_ = h.publishLive(contracthub.HostEventTurnInterrupted, contracthub.TurnInterruptedPayload{
			TurnID: turnID, Epoch: h.Upid().Epoch,
			Reason: contracthub.TurnInterruptedReasonInterrupted,
		}, 0)
	case err != nil:
		_ = h.publishLive(contracthub.HostEventTurnFailed, map[string]any{
			"turn_id": turnID, "error": err.Error(),
		}, 0)
	default:
		_ = h.publishLive(contracthub.HostEventTurnCompleted, map[string]any{"turn_id": turnID}, 0)
	}
	if h.opts.Inflight != nil {
		if clearErr := h.opts.Inflight.Clear(context.Background(), h.upid.SessionID, turnID); clearErr != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] in-flight 标记清理失败: %v\n", clearErr)
		}
	}
	return err
}

func (h *SessiondHost) turnContext(ctx context.Context, params contracthub.HostDeliverParams) (context.Context, error) {
	// 提交身份透传（WP-1）：板上按 client_msg_id 幂等收下的这一个 id 原样交给
	// 回合执行器（自起回合没有 id——缺席语义，宿主侧不空编）。
	turnCtx := WithTurnClientMsgIDs(ctx, params.ClientMsgID)
	// v30 M2 尾巴（A1 窄口）：Dot 渠道上下文（DotID/Mentions/WakeDots/SenderName/
	// ChatSessionID）随 host.deliver 进 ctx——宿主 persona 层据此切人设、串行接力，
	// 应用层据此落用户行归属。与提交身份同一透传机制：装饰层零改写、缺席零注入。
	turnCtx = contracthub.WithTurnDotContext(turnCtx, params.Input.Dot)
	if len(params.Input.Attachments) == 0 {
		return turnCtx, nil
	}
	if h.opts.ResolveImages == nil {
		return turnCtx, errors.New("turn.on 带附件，但宿主没有媒体解析面")
	}
	images, err := h.opts.ResolveImages(ctx, h.upid.SessionID, params.Input.Attachments)
	if err != nil {
		return turnCtx, fmt.Errorf("turn.on 附件解析失败: %w", err)
	}
	return withTurnImages(turnCtx, images), nil
}

// ReportApprovalOpen 上报"有一个决策点在等人"（host.approval.open）。
//
// 板子据此把会话钉成 awaiting_approval：淘汰会让这个决策点从界面上消失，
// 而人根本不知道自己错过了一个要拍板的事。
func (h *SessiondHost) ReportApprovalOpen(decisionID string) error {
	if err := h.emit(contracthub.HostEventApprovalOpened, contracthub.ApprovalEventPayload{
		DecisionID: decisionID, Epoch: h.Upid().Epoch, HostUPID: &h.upid,
	}); err != nil {
		return err
	}
	return h.client.Call(contracthub.MethodHostApprovalOpen,
		map[string]any{"upid": h.upid, "decision_id": decisionID, "durable": true}, nil)
}

// ReportApprovalOpenWithPrompt 上报决策点**并带上它的可读投影**
// （question / options / risk / tool / preview / timeout）。
//
// 为什么必须带：板子只记 decision_id 时，驱动只能显示"等你审批"四个字，
// 人要么盲批要么去翻日志——这两种都不是"最小成本掌控最全面信息"。
// 带投影后 `session.snapshot` 就能直接渲染成一张可拍板的卡，
// `interaction.answer` 也有了合法选项表可校验。
func (h *SessiondHost) ReportApprovalOpenWithPrompt(decisionID string, prompt *contracthub.InteractionView) error {
	if err := h.emit(contracthub.HostEventApprovalOpened, contracthub.ApprovalEventPayload{
		DecisionID: decisionID, Epoch: h.Upid().Epoch, Interaction: prompt, HostUPID: &h.upid,
	}); err != nil {
		return err
	}
	params := map[string]any{"upid": h.upid, "decision_id": decisionID}
	if prompt != nil {
		params["interaction"] = prompt
	}
	params["durable"] = true
	return h.client.Call(contracthub.MethodHostApprovalOpen, params, nil)
}

// ReportApprovalClosed 上报决策点结案（host.approval.closed）。
func (h *SessiondHost) ReportApprovalClosed(decisionID, optionID string) error {
	if err := h.emit(contracthub.HostEventApprovalClosed, contracthub.ApprovalEventPayload{
		DecisionID: decisionID, OptionID: optionID, Epoch: h.Upid().Epoch,
	}); err != nil {
		return err
	}
	return h.client.Call(contracthub.MethodHostApprovalClosed,
		map[string]any{
			"upid": h.upid, "decision_id": decisionID, "option_id": optionID, "durable": true,
		}, nil)
}

// ReportSubsessionSpawned 上报"我名下起了一个子会话"（host.subsession.spawned），
// 载荷带**子进程身份**（pid / role / kind / parent_upid / work_item_id）。
//
// 为什么载荷用契约里的 `HostSubsessionParams` 而不是自由 map：这个形状在宿主与板子
// 两端各写一遍，就是字段最典型的漂移源（docs/2026-11-09-subsession-dataflow §3.1）。
// 现在 encode 只有这一处，decode 只有 hub 那一处，同一个 Go 类型。
func (h *SessiondHost) ReportSubsessionSpawned(identity contracthub.SubsessionIdentity) error {
	return h.reportSubsession(contracthub.MethodHostSubsessionSpawn, identity)
}

// ReportSubsessionExited 上报子会话退出（host.subsession.exited）。
//
// 也带身份（§3.4："exited 不带身份也合法，但新宿主该带"）：hub 按 sub_id 对账移除
// 索引里那条投影，pid/role/kind 让运维读面在同一行就能认出是谁退了，不必回头翻
// 那次 spawned。身份缺失（老宿主）仍然合法——那一侧的口径不变。
func (h *SessiondHost) ReportSubsessionExited(identity contracthub.SubsessionIdentity) error {
	return h.reportSubsession(contracthub.MethodHostSubsessionExit, identity)
}

// ReportSubsessionProgress 上报一帧子进程进度（`host.subsession.progress`，单向 push）。
//
// 与 `spawned` / `exited` 同族（本方法就紧挨着它们），但**三处不同**：
//  1. 不进 `host.append`：进度是高频小事件，落点是板子索引行里的可选摘要（§6.3），
//     走时间线会把事件库撑爆；
//  2. 载荷就是契约里的 `SubsessionProgress` 本身（hub 侧 decode 同一个类型、同一个
//     `Validate`），不再有第二份形状；
//  3. **没有业务回执**：帧级 result 只为"收到了/真改了/是重投"三件事，发送方不需要它。
//
// 错误原样交回给调用方（`SubsessionProgressReporter`）：它把失败记成一行可 grep 的日志
// 并继续跑。本方法**不改写也不吞**错误——"吞掉"就等于让失败不可观测，"就地 panic/退出"
// 就等于让一次推送失败拖垮整个子进程回合。
func (h *SessiondHost) ReportSubsessionProgress(progress contracthub.SubsessionProgress) error {
	if h == nil || h.client == nil {
		return ErrHostStopped
	}
	if err := progress.Validate(); err != nil {
		return err
	}
	return h.client.Call(contracthub.MethodHostSubsessionProgress, progress, nil)
}

// reportSubsession 是两个上报点的**唯一 encode 处**（方法名不同，载荷同一份）。
//
// 身份段形状非法时**不让整条事实消失**：降级成"未上报身份"照旧发（hub 侧对同一情形
// 也是这个取向，§3.2），但必须留一行——身份是我们自己拼的，拼错了得看得见。
// 反过来（就地报错不发）会把会话级计数一起丢掉，比丢几格身份更坏。
func (h *SessiondHost) reportSubsession(method string, identity contracthub.SubsessionIdentity) error {
	params := contracthub.HostSubsessionParams{UPID: h.upid, Sub: identity}
	if err := params.Validate(); err != nil {
		_, _ = fmt.Fprintf(h.opts.ErrOut,
			"[sessiond] %s 身份段形状非法，按未上报身份发送（计数照旧，身份段丢弃）：%v\n",
			method, err)
		params.Sub = contracthub.SubsessionIdentity{}
	}
	return h.client.Call(method, params, nil)
}

// attachSubsessions 把**子进程面**接到宿主（nil = 不接 = 本进程不委派）。
//
// 接的是两件事，一起接是因为它们同源：
//   - 父身份：子进程 argv 的 `--parent-upid` 要用本宿主**注册之后**的完整 UPID
//     （epoch 是 register 才拿到的），所以只能在 RunHost 返回之后接；
//   - 上报口：`host.subsession.spawned|exited`（本宿主的两个方法，同一个点）。
func (h *SessiondHost) attachSubsessions(spawner *SubsessionSpawner) {
	if h == nil || spawner == nil {
		return
	}
	h.mu.Lock()
	h.subsessions = spawner
	h.mu.Unlock()
	spawner.attach(h.Upid(), h)
}

// subsessionSpawner 取当前接上的子进程面（nil = 不委派）。
func (h *SessiondHost) subsessionSpawner() *SubsessionSpawner {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.subsessions
}

// spawnSubsession 处理一条 `host.subsession.spawn` 命令。
//
// 判据三条：
//  1. 本进程没接子进程面（M2 起跨进程强制开启，spawner==nil 只出现在未装配 Runtime 时）：**显式记一行**，不假装受理；
//  2. `session_id` 必须是本进程承载的那个会话（一会话一进程：别人的活不许在这个进程里起）；
//  3. 起进程失败 = 如实记原文（板子的 SUBSESSION_LIMIT 只是预算，"起不来"是另一回事）。
//
// 进程起来之后就交给句柄自己收尸：SpawnCommand 在后台 Wait，`exited` 由 Wait 里的
// 同一个上报点发出（§2.3 的唯一触发点）。
func (h *SessiondHost) spawnSubsession(params contracthub.HostSubsessionSpawnParams) {
	subID := params.SubSessionID
	spawner := h.subsessionSpawner()
	if spawner == nil {
		_, _ = fmt.Fprintf(h.opts.ErrOut,
			"[sessiond] host.subsession.spawn(sub=%s) 未受理：本进程没有接子进程面（%s 缺省为开，此处为未装配或已显式关闭）\n",
			subID, subsessionProcessEnv)
		return
	}
	if sessionID := params.SessionID; sessionID != "" && sessionID != h.opts.SessionID {
		_, _ = fmt.Fprintf(h.opts.ErrOut,
			"[sessiond] host.subsession.spawn(sub=%s) 指向会话 %s，本进程承载的是 %s：拒绝（一会话一进程）\n",
			subID, sessionID, h.opts.SessionID)
		return
	}
	result, err := spawner.SpawnCommand(context.Background(), params)
	if err != nil {
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.subsession.spawn(sub=%s) 失败: %v\n", subID, err)
		return
	}
	_, _ = fmt.Fprintf(h.opts.Out, "[sessiond] host.subsession.spawn：sub=%s pid=%d\n", result.SubSessionID, result.PID)
}

// reapSubsessions 是父 Shutdown 路径上的**收尸**：先 Kill 全部子进程，再等它们回来。
//
// 为什么先 Kill：一个正在跑的回合可能就卡在子进程的 `Wait()` 上（委派分支），
// 不先 Kill 就得等一个永远不会结束的东西——那正是"父退出留孤儿"的前半段。
// 等不到也只是如实返回一行失败，不假装收干净了。
func (h *SessiondHost) reapSubsessions(reason string, deadline time.Duration) error {
	spawner := h.subsessionSpawner()
	if spawner == nil {
		return nil
	}
	if err := spawner.Shutdown(reason, deadline); err != nil {
		return fmt.Errorf("boot: 子进程收尸未完成: %w", err)
	}
	return nil
}

// ReportJobStarted 上报一个后台作业起跑（`job.started`，sessiond 本地落盘后实时发布）。
//
// 为什么走事件而不走心跳的 busy_reasons：心跳是 10 秒一次的快照，短于一个心跳周期的
// 作业在控制板上**完全看不见**；而且它只是"忙/不忙"一个位，说不清是哪个作业。
// 本地先落盘再走 live lane 还有两个附带好处：事实不会只存在于一次推送里，
// 并且板重启后能从时间线把"没收口的作业"折回来。
func (h *SessiondHost) ReportJobStarted(handle, kind, title string) error {
	return h.emit(contracthub.HostEventJobStarted, contracthub.JobEventPayload{
		Handle: handle, Kind: kind, Title: title, Epoch: h.Upid().Epoch,
	})
}

// ReportJobFinished 上报一个后台作业收口（`job.finished`）。
//
// 只报**执行体判定的终态**（finish 之后），不按墙钟猜：报早了等于把还在跑的作业
// 从板上抹掉，板子随后就会把它当空闲淘汰——而作业的进程还活着。
func (h *SessiondHost) ReportJobFinished(handle string) error {
	return h.ReportJobFinishedDetail(handle, "", "", "", 0, "")
}

// ReportJobFinishedDetail 上报带终态摘要的后台作业收口（`job.finished`）。
func (h *SessiondHost) ReportJobFinishedDetail(handle, kind, title, state string, exitCode int, summary string) error {
	return h.emit(contracthub.HostEventJobFinished, contracthub.JobEventPayload{
		Handle:      handle,
		Kind:        kind,
		Title:       title,
		Epoch:       h.Upid().Epoch,
		State:       state,
		ExitCode:    exitCode,
		TailSummary: summary,
	})
}

// interrupt 中断当前回合（急停语义：**先**写暂停位/队列两阶段，**再**取消主回合）。
//
// 2026-12-03 急停语义重构：子代理**只暂停、不杀**。
//   - 本进程不再 KillAll 子进程：那会把"停一下"做成"全部处死"，上下文与进程都没了；
//   - 跨进程子宿主由**板级**级联 host.interrupt（板持有父→子的连接表，
//     `InterruptHost` 先停子、再停主），本进程只看得到自己的回合；
//   - 进程内委派的子会话由应用层停止面逐个暂停（StopTurn 端口）。
//
// 顺序是语义：暂停位/队列 hold 必须**先于**取消本轮落定。反过来，本轮收尾时
// PromoteLocked 已经把 pending 提升成下一轮——用户看到的就是"停了又跑"。
//
// 背景作业（bash_bg）刻意不在这里杀：它们是用户在打点表上看得到的独立工作项，
// 默认只随用户显式 `job_*(kill)` 结束；要连它们一起停，属于 StopReceipt 的
// `include_jobs` 议题（docs/2026-12-03-emergency-stop/plan.md M4）。
func (h *SessiondHost) interrupt(turnID string, clearQueue bool) {
	h.mu.Lock()
	running, cancel := h.running, h.cancel
	h.mu.Unlock()
	if running != "" && turnID != "" && turnID != running {
		// 指名中断别的回合：显式忽略（不猜"是不是想停当前这个"）。
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.interrupt 指向 turn_id=%s，当前是 %s：忽略\n", turnID, running)
		return
	}
	// 先写暂停位与队列两阶段（应用层唯一判据），再打断本轮。
	paused := running != ""
	if h.opts.StopTurn != nil {
		if stopped := h.opts.StopTurn(h.opts.SessionID, clearQueue); stopped {
			paused = true
		}
	}
	if paused {
		h.setPaused(true)
	}
	if cancel != nil {
		cancel()
	}
}

// Paused 报告本宿主是否处于暂停态（急停后置位；新回合受理时清位）。
//
// 它是**可读事实**而不是推断：暂停的宿主仍然活着、保留上下文；调用方（LRU/运维
// 读面）不得用"没有回合在跑"来猜它该被淘汰。
func (h *SessiondHost) Paused() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paused
}

// setPaused 写暂停位（唯一写点：interrupt 置位、beginTurn 清位）。
func (h *SessiondHost) setPaused(on bool) {
	h.mu.Lock()
	h.paused = on
	h.mu.Unlock()
}

// emit persists a sessiond-owned fact, then publishes it through the live lane.
// The hub is never asked to persist the fact.
func (h *SessiondHost) emit(kind string, payload any) error {
	_, err := h.emitFact(kind, payload)
	return err
}

// emitFact is the durable-first form used by callers that need the assigned
// source seq (approval recovery, workspace audit).
func (h *SessiondHost) emitFact(kind string, payload any) (uint64, error) {
	if h.isStale() {
		return 0, ErrLeaseRevoked
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var sourceSeq uint64
	if h.opts.Persist != nil {
		sourceSeq, err = h.opts.Persist(contracthub.HostEvent{
			Kind: kind, At: h.opts.Now(), Payload: raw,
		})
		if err != nil {
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] persist(%s) 失败: %v\n", kind, err)
			return 0, err
		}
	}
	if err := h.publishLive(kind, json.RawMessage(raw), sourceSeq); err != nil {
		return sourceSeq, err
	}
	return sourceSeq, nil
}

// publishLive sends a volatile event through the hub session lane. The hub
// assigns delivery_seq; sourceSeq remains the durable transcript coordinate.
func (h *SessiondHost) publishLive(kind string, payload any, sourceSeq uint64) error {
	if h.isStale() {
		return ErrLeaseRevoked
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	event := contracthub.HostLiveEvent{
		Kind: kind, At: h.opts.Now(), SourceSeq: sourceSeq, Payload: raw,
	}
	var result contracthub.HostEventPublishResult
	if err := h.client.Call(contracthub.MethodHostEventPublish,
		contracthub.HostEventPublishParams{UPID: h.upid, Events: []contracthub.HostLiveEvent{event}},
		&result); err != nil {
		if isProtocolCode(err, contracthub.ErrCodeEpochStale) || isProtocolCode(err, contracthub.ErrCodeLeaseHeld) {
			h.markStale()
			return ErrLeaseRevoked
		}
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.event.publish(%s) 失败: %v\n", kind, err)
		return err
	}
	if len(result.DeliverySeq) > 0 {
		h.mu.Lock()
		h.ackedSeq = result.DeliverySeq[len(result.DeliverySeq)-1]
		h.mu.Unlock()
	}
	return nil
}

// drain 优雅收尾：不再接新活 → 等在途回合（或到点中断）→ drained → deregister。
//
// 退出顺序是**行为面**：drained 先于 deregister。反过来的话，板会在写权已交还之后
// 才收到"我收完了"，那段时间里接管者已经可能开始写——尾就没刷完。
func (h *SessiondHost) drain(deadline time.Duration, reason string) error {
	h.shutdownOnce.Do(func() {
		h.shutdownErr = h.drainLocked(deadline, reason)
	})
	return h.shutdownErr
}

func (h *SessiondHost) drainLocked(deadline time.Duration, reason string) error {
	// 收尾开始先报一帧 draining（P0 可观测）：drain 第一件事就是停心跳（下面
	// close(hbStop)），不发这一帧，板上永远看不到"正在收尾"这个中间态——
	// 人只会看到它从 busy 直接消失，然后怀疑"它是不是被谁杀了"。
	h.mu.Lock()
	h.draining = true
	h.mu.Unlock()
	if err := h.heartbeat(); err != nil {
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] draining 心跳上报失败（板上这一态会缺失）: %v\n", err)
	}
	close(h.hbStop)
	<-h.hbDone
	var failures []error
	// **先收子进程，再等在途回合**：一个回合可能正卡在子进程的 Wait 上（委派分支），
	// 不先 Kill 就得等一个永远不会结束的东西。收尸是有限的（deadline 内没回来就如实记一行）。
	failures = append(failures, h.reapSubsessions(reason, deadline))
	h.mu.Lock()
	h.draining = true
	running, cancel := h.running, h.cancel
	h.mu.Unlock()
	if running != "" {
		waitUntil := time.Now().Add(deadline)
		for time.Now().Before(waitUntil) {
			h.mu.Lock()
			still := h.running
			h.mu.Unlock()
			if still == "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		h.mu.Lock()
		still := h.running
		h.mu.Unlock()
		if still != "" && cancel != nil {
			// 到点还在跑：中断并如实上报（不假装"已收尾"）。
			cancel()
			_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] drain 到点（%s），已中断在途回合 %s\n", deadline, still)
		}
	}
	turnFinished := make(chan struct{})
	go func() {
		h.turnWG.Wait()
		close(turnFinished)
	}()
	select {
	case <-turnFinished:
	case <-time.After(deadline):
	}
	failures = append(failures, h.sendDrained(reason))
	if err := h.client.Call(contracthub.MethodHostDeregister,
		contracthub.HostDeregisterParams{UPID: h.upid, Reason: reason}, nil); err != nil &&
		!errors.Is(err, ErrHubClosed) {
		failures = append(failures, fmt.Errorf("boot: host.deregister 失败: %w", err))
	}
	h.mu.Lock()
	h.stopped = true
	h.mu.Unlock()
	failures = append(failures, h.client.Close())
	return errors.Join(failures...)
}

// sendDrained 上报 drained（**必须先于 deregister**）。
func (h *SessiondHost) sendDrained(reason string) error {
	h.mu.Lock()
	acked := h.ackedSeq
	h.mu.Unlock()
	if err := h.client.Call(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
		UPID: h.upid, AckedSeq: acked, Reason: reason,
	}, nil); err != nil && !errors.Is(err, ErrHubClosed) {
		return fmt.Errorf("boot: host.drained 失败: %w", err)
	}
	return nil
}

// Shutdown 是宿主的优雅退出入口（信号 / drain 完成 / 正常退出都走它，幂等）。
func (h *SessiondHost) Shutdown(reason string) error {
	return h.drain(h.opts.DrainDeadline, reason)
}

// Kill 是最后手段：立刻停（不 drained、不 deregister），租约靠 TTL 过期。
func (h *SessiondHost) Kill(reason string) error {
	h.shutdownOnce.Do(func() {
		h.mu.Lock()
		h.stopped = true
		cancel := h.cancel
		subsessions := h.subsessions
		h.mu.Unlock()
		// 先杀子进程：父立刻死，子进程没有别的收尸人（留孤儿是这条路径上最坏的后果）。
		// 不收尸等待（Wait 在后台继续），但也绝不把进程继续留着。
		if subsessions != nil {
			subsessions.KillAll(reason)
		}
		if cancel != nil {
			cancel()
		}
		close(h.hbStop)
		_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] kill：%s（租约将由 TTL 过期释放）\n", reason)
		h.shutdownErr = h.client.Close()
	})
	return h.shutdownErr
}

func (h *SessiondHost) isStale() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stale
}

func (h *SessiondHost) markStale() {
	h.mu.Lock()
	h.stale = true
	cancel := h.cancel
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// InvokeHandler 是宿主侧认领一个 unit 方法的实现。
//
// 参数与结果都是原始 JSON：形状属于该 unit，协议不为它背书（见 contract/hub/invoke.go）。
// 返回 error 表示"这个方法认领了但这次失败"——会回成错误帧，不会被当成空结果。
type InvokeHandler func(ctx context.Context, params json.RawMessage) (any, error)

// asyncInvokeMethod 报告某条 host.invoke 是否应脱离帧循环执行。
// 目前只放 workspace.read：它的 ops 都是只读（tree/file/repos/git_log/changes/
// commit/diff/catalog），但会起 git 子进程；一次扫描（GitRepos 是 20k 目录预算
// 的 BFS）足以把 host.deliver 与下一次会话切换堵在帧循环后面。
func asyncInvokeMethod(method string) bool {
	return method == apphub.UnitMethodWorkspaceRead
}

// dispatchAsyncInvoke 判断并投递一条异步/离线 invoke：为 goroutine 复制 params
// （帧缓冲可能被读循环复用），返回 true 表示已投递、调用方不得再同步执行。
//
// 三类派发口径：
//   - workspace.read：只读 IO/git 扫描，并发脱离帧循环；
//   - workspace.write 的只读 op（tree/file_count/file）：纯只读磁盘遍历，同样脱离帧循环；
//   - workspace.write 的写 op（create/bind/unbind/write_file/create_batch）：投递到
//     宿主专属单工 FIFO 队列，既严格保持写序，又避免 Serve() 被写盘/git/audit 的
//     host.event.publish 回调堵住（防止阻塞 host.deliver 或在 inbound 满时与 readLoop 死锁）。
func (h *SessiondHost) dispatchAsyncInvoke(frame contracthub.Frame) bool {
	var params contracthub.HostInvokeParams
	if err := frame.DecodeParams(&params); err != nil {
		return false
	}
	async := contracthub.Frame{
		V: frame.V, ID: frame.ID, Method: frame.Method,
		Params: append(json.RawMessage(nil), frame.Params...),
	}
	if asyncInvokeMethod(params.Method) {
		go h.handleInvoke(async, false)
		return true
	}
	if params.Method == apphub.UnitMethodWorkspaceWrite {
		if workspaceWriteIsReadOnlyOp(params.Params) {
			go h.handleInvoke(async, false)
			return true
		}
		h.enqueueWorkspaceWrite(async)
		return true
	}
	return false
}

func workspaceWriteIsReadOnlyOp(raw json.RawMessage) bool {
	var params struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return false
	}
	switch strings.TrimSpace(params.Op) {
	case contracthub.WorkspaceWriteOpTree, contracthub.WorkspaceWriteOpCount, contracthub.WorkspaceWriteOpFile:
		return true
	default:
		return false
	}
}

func (h *SessiondHost) enqueueWorkspaceWrite(frame contracthub.Frame) {
	h.wsWriteMu.Lock()
	ch := h.wsWriteCh
	if ch == nil {
		ch = make(chan contracthub.Frame, 64)
		h.wsWriteCh = ch
		var done <-chan struct{}
		if h.client != nil {
			done = h.client.Done()
		}
		go func(queue <-chan contracthub.Frame, stop <-chan struct{}) {
			for {
				select {
				case item := <-queue:
					h.handleInvoke(item, false)
				case <-stop:
					return
				}
			}
		}(ch, done)
	}
	h.wsWriteMu.Unlock()
	var done <-chan struct{}
	if h.client != nil {
		done = h.client.Done()
	}
	select {
	case ch <- frame:
	case <-done:
	}
}

// host.invoke 执行预算（**唯一一张表**，不许在 handler 里再散落魔数）。
//
// 位置理由：预算属于"宿主收件循环等一个 handler 多久"，属于 host 的职责，
// 不属于任何 unit 方法。读面 2s（快照/历史/看板读的行数与组装都在这个量级），
// 写面 5s（要落盘）。锁等待的 2s 不在这张表里：它由 filelock.DefaultAcquireBudget
// 持有（store 不能反向 import boot；判据仍只有那一份，这里只留对应关系）。
//
// 两类例外也写在表里，而不是散在 handler：
//   - invokeLongMethods：已知会超过写面预算、但当前仍在收件循环上执行的用户动作
//     （prompt.optimize 走模型补全，hub 给它 60s）。按调用方预算等，不再二次收紧。
//   - 已脱离收件循环的派发（async goroutine / workspace.write 单工队列）：
//     不会堵住主循环，预算跟随调用方（hub 的 host.invoke 超时），不按读/写表切。
const (
	invokeReadBudget  = 2 * time.Second
	invokeWriteBudget = 5 * time.Second
	// invokeLongBudget 是"已知长任务"在调用方没给预算时的兜底（略短于 hub 的
	// host.invoke 缺省 15s 之上的 60s 特例，避免我们自己先于板子判死）。
	invokeLongBudget = 55 * time.Second
)

// invokeReadMethods 是预算表分类里的"读面"（表里没有的方法按写面算——
// 未知方法宁可多给预算，也不在不确定的写路径上提前切断）。
var invokeReadMethods = map[string]struct{}{
	apphub.UnitMethodSessionSnapshot:      {},
	apphub.UnitMethodSessionHistory:       {},
	apphub.UnitMethodSessionInputIndex:    {},
	apphub.UnitMethodSessionEvents:        {},
	apphub.UnitMethodSubagentDetail:       {},
	apphub.UnitMethodToolRecordBoard:      {},
	apphub.UnitMethodReferenceResult:      {},
	apphub.UnitMethodRoleSessionRead:      {},
	apphub.UnitMethodAccountList:          {},
	apphub.UnitMethodAccountBalance:       {},
	apphub.UnitMethodAccountDetails:       {},
	apphub.UnitMethodAccountWindow:        {},
	apphub.UnitMethodWorkspaceRead:        {},
	apphub.UnitMethodHistorySearch:        {},
	apphub.UnitMethodConversationView:     {},
	apphub.UnitMethodPolicyRead:           {},
	apphub.UnitMethodWorkItemBoard:        {},
	apphub.UnitMethodScheduleList:         {},
	apphub.UnitMethodSettingsSnapshot:     {},
	apphub.UnitMethodSessionMeta:          {},
	apphub.UnitMethodMediaResolve:         {},
	apphub.UnitMethodMediaRead:            {},
	apphub.UnitMethodMediaResolveDocument: {},
	apphub.UnitMethodMediaReadDocument:    {},
}

// invokeLongMethods 是已知会超过读/写预算的方法（见表头注释）。
var invokeLongMethods = map[string]struct{}{
	apphub.UnitMethodPromptOptimize: {},
}

// invokeBudgetFor 返回一个 unit 方法在收件循环上的执行预算。
func invokeBudgetFor(method string) time.Duration {
	if _, ok := invokeLongMethods[method]; ok {
		return invokeLongBudget
	}
	if _, ok := invokeReadMethods[method]; ok {
		return invokeReadBudget
	}
	return invokeWriteBudget
}

// effectiveInvokeBudget 是预算判定的唯一入口。
//
// onReceiveLoop = false 表示这条 invoke 已脱离 Serve 循环（async goroutine 或
// workspace.write 单工队列）：预算只跟随调用方，缺省用 invokeLongBudget。
// 板子显式预算只能收紧，不能把收件循环放回"无限等"。
func effectiveInvokeBudget(method string, onReceiveLoop bool, callerTimeoutMS int64) time.Duration {
	caller := time.Duration(callerTimeoutMS) * time.Millisecond
	budget := invokeBudgetFor(method)
	if !onReceiveLoop {
		if caller > 0 {
			return caller
		}
		return invokeLongBudget
	}
	if caller > 0 && caller < budget {
		return caller
	}
	return budget
}

// invokeReply 是 watchdog 唯一使用的回执口（生产实现是 hostConn；测试可替身——
// 超时判定不依赖真实管道，仍只有这一份实现）。
type invokeReply struct {
	// Done 返回连接关闭信号（nil = 不可取消）。
	Done func() <-chan struct{}
	// Result 写成功回执。
	Result func(result any) error
	// Error 写错误回执（沿用既有 code/message/remedy 四元形状）。
	Error func(code, message, remedy string) error
}

type invokeOutcome struct {
	result any
	err    error
}

// runInvokeWithWatchdog 是 host.invoke 的执行体：handler 在自己的 goroutine 里跑，
// 收件循环 select「结果 / ctx 预算到期 / 连接关闭」。
//
// 不变式：
//   - 预算到期立刻回 HOST_TIMEOUT 并返回，收件循环不被一个慢 handler 堵住；
//   - handler 的 ctx 随预算取消（handler 若尊重 ctx 就能收工）；
//   - 结果通道带 1 格缓冲：超时之后 handler 再返回也不会写进已超时的响应，
//     goroutine 也不会卡在发送上泄漏（handler 本身返回即退出）。
func runInvokeWithWatchdog(
	ctx context.Context,
	method string,
	budget time.Duration,
	handler InvokeHandler,
	raw json.RawMessage,
	reply invokeReply,
) {
	if budget <= 0 {
		budget = invokeBudgetFor(method)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	done := make(chan invokeOutcome, 1)
	go func() {
		result, err := handler(ctx, raw)
		done <- invokeOutcome{result: result, err: err}
	}()

	var closed <-chan struct{}
	if reply.Done != nil {
		closed = reply.Done()
	}

	select {
	case outcome := <-done:
		writeInvokeOutcome(method, outcome, reply)
	case <-ctx.Done():
		// 先看结果是否已就绪：handler 恰好在预算边界返回时按成功处理，
		// 不把"已经算完的结果"误报成超时。
		select {
		case outcome := <-done:
			writeInvokeOutcome(method, outcome, reply)
		default:
			if reply.Error != nil {
				_ = reply.Error("HOST_TIMEOUT",
					fmt.Sprintf("方法 %q 超过执行预算 %s 仍未返回，已停止等待（handler 随 ctx 取消）", method, budget),
					"这是宿主收件循环的保护性超时，不是协议错误；板子可按 HOST_TIMEOUT 重试，慢盘/锁竞争下重试通常即可")
			}
		}
	case <-closed:
		// 连接已断：没有可写的回执，放弃这次调用。
	}
}

func writeInvokeOutcome(method string, outcome invokeOutcome, reply invokeReply) {
	if outcome.err != nil {
		if reply.Error != nil {
			_ = reply.Error("INVOKE_FAILED",
				fmt.Sprintf("方法 %q 执行失败: %v", method, outcome.err),
				"看宿主 stderr 的原因，按那个原因处理；这不是协议错误")
		}
		return
	}
	if reply.Result != nil {
		if err := reply.Result(outcome.result); err != nil {
			// 回执写失败与 handler 成败无关；调用方拿到的是连接错误。
			_ = err
		}
	}
}

// handleInvoke 处理一条 host.invoke：查注册表 → 执行（看门狗）→ 回执。
//
// onReceiveLoop 表示这条调用是否仍占着 Serve 的收件循环：true 时按预算表收紧；
// false 表示已脱离（async goroutine / 写队列），预算跟随调用方，避免把合法的
// 秒级 workspace 扫描或写盘按读/写表误切。
func (h *SessiondHost) handleInvoke(frame contracthub.Frame, onReceiveLoop bool) {
	var params contracthub.HostInvokeParams
	if err := frame.DecodeParams(&params); err != nil {
		_ = h.client.RespondError(frame.ID, "BAD_FRAME", "host.invoke 参数无法解析: "+err.Error(),
			"检查板侧的 params 编码；形状不对是调用方 bug")
		return
	}
	handler, ok := h.opts.Invocations[params.Method]
	if !ok {
		_ = h.client.RespondError(frame.ID, "METHOD_NOT_IMPLEMENTED",
			fmt.Sprintf("宿主没有注册方法 %q", params.Method),
			"板只该转它自己方法表里有的方法；新增 unit 方法要先在宿主侧注册")
		return
	}
	// handler 现在在独立 goroutine 里跑：params.Params 可能指向读循环复用的帧
	// 缓冲，必须在交出去之前复制（异步派发分支早已这么做，这里补齐）。
	raw := append(json.RawMessage(nil), params.Params...)
	ctx := withInvocationActor(context.Background(), params.Actor)
	budget := effectiveInvokeBudget(params.Method, onReceiveLoop, params.TimeoutMS)
	runInvokeWithWatchdog(ctx, params.Method, budget, handler, raw, invokeReply{
		Done: h.client.Done,
		Result: func(result any) error {
			if err := h.client.Respond(frame.ID, result); err != nil {
				_, _ = fmt.Fprintf(h.opts.ErrOut, "[sessiond] host.invoke %q 回执写失败: %v\n", params.Method, err)
				return err
			}
			return nil
		},
		Error: func(code, message, remedy string) error {
			return h.client.RespondError(frame.ID, code, message, remedy)
		},
	})
}
