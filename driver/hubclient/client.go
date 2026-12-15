// Package hubclient 是 `driver/port` 在 hub 协议（JSONL over 命名管道 / 域套接字）
// 上的实现：驱动只持有一条与板子的连接，全部数据来自帧，进程内不再有引擎。
//
// 依赖方向是这条包的全部意义：`driver/hubclient` 只 import 标准库 +
// `contract/hub` + `driver/port`。**禁止** import `application/*`、`store/*`、
// `backend/*`（包括 `application/hub/server` 那个 Dial）：传输与拆双工由装配层
// （`boot/`）做好，用 `Link` 交进来。判据见 `test/driver_imports_test.go`。
//
// 为什么拆双工不在本包做：那是 Windows 命名管道的句柄复制细节（同一 poll.FD
// 读写会踩共享偏移），属于装配层的平台知识，混进来就会把 `application/hub/server`
// 拖进驱动二进制。
package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// Link 是一条**已连上**的双工字节流。Read / Write 必须是各自独立的句柄
// （Windows 上由装配层拆双工），本包不做拆分也不做拨号。
type Link struct {
	Read  io.Reader
	Write io.Writer
	// Close 关闭整条连接（含拆双工时复制的写句柄）；幂等由调用方保证。
	Close func() error
}

// Options 是一次驱动连接的全部输入。
type Options struct {
	Link Link
	// InstallID 由数据/状态目录派生（装配层算好传进来）；板子用它认安装。
	InstallID string
	// DriverID / Kind 写进 hello：板子据此决定这个驱动能收哪些帧。
	DriverID string
	Kind     string
	// BuildID 是这个驱动二进制的构建标识（装配层传 internal/buildinfo.Version）。
	//
	// 它随 `observer.register` 报给板子（`build_id`，另带本进程 `pid`），喂
	// `board.state.frontends[]`：混跑两代产物时，"哪个窗口跑的是哪一次构建"是
	// 现场唯一的证据。空 = 老装配没给，如实留空（不编一个看起来像样的值）。
	BuildID string
	// ExpectedHub 非空时板子先比对自身身份，不符回 HUB_MISMATCH（认错板子比
	// 连不上更危险）。
	ExpectedHub *contracthub.HubUPID
	// CallTimeout 是一次命令等回执的上限（缺省 15s）。
	CallTimeout time.Duration
	// PushCap 是驱动侧推送队列容量（缺省 256）。满了丢最新并合成一条
	// `local.gap`，绝不阻塞读循环——读循环一堵，板子那边的连接就会因为写超时
	// 被判「对端不读」而摘订阅（P3 的背压判据）。
	PushCap int
	// Out 是诊断输出（缺省 io.Discard）。
	Out io.Writer
	// Dialer 是**重拨能力**（可选）：底层连接断了之后，由单个监督者重新拨一条
	// 并重放观察者注册（见 reconnect.go）。nil = 断链即终态（旧行为）。
	// 拨号路径属于装配层的平台知识，本包只持接口。
	Dialer Dialer
	// ReconnectBackoff 是首次重拨的退避（缺省 150ms，逐次翻倍到 2s）。
	// 只影响"多晚再试"，不影响任何判定。
	ReconnectBackoff time.Duration
}

// ErrClosed 表示连接已被任一端关闭。
var ErrClosed = errors.New("hubclient: 连接已关闭")

// ErrProtoMismatch 表示板子的协议版本与本二进制不同（D25：版本漂移显式失败）。
var ErrProtoMismatch = errors.New("hubclient: 协议版本不匹配")

// ErrObserverTaken 表示这条连接已经注册过观察者。
var ErrObserverTaken = errors.New("hubclient: 本连接已注册过观察者")

// Client 是一条驱动连接：命令面同步调用，推送面异步投递。
type Client struct {
	opts   Options
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	// 帧字节交错由 contract/hub.FrameWriter 自带的写锁串行化（每帧一行原子写出）。

	// connMu 保护 reader/writer/link 与连接状态机：重拨会整体换掉这三样，
	// 读循环按代际（linkGen）判断自己是否还活着（见 reconnect.go）。
	connMu    sync.Mutex
	link      Link
	linkGen   uint64
	linkState linkState
	closing   bool

	mu      sync.Mutex
	nextID  uint64
	pending map[string]chan callReply

	// observeMu 串行化同一连接上的观察者注册/注销生命周期：状态（observerID）
	// 与线上 register/unregister 必须是一段原子转换。否则注销在途时并发的
	// Observe 会看到空 observerID 抢先注册，随后主订阅的 Observe 撞上
	// ErrObserverTaken，界面退化为死流。
	observeMu sync.Mutex

	pushes chan port.Push
	done   chan struct{}

	errMu sync.Mutex
	err   error

	// seen 是 (session_id → 已见过的最大推送 seq)：驱动按 D15 自己去重，
	// 板子允许「至少一次」投递。重拨时它也充当每会话重放游标。
	seenMu  sync.Mutex
	seen    map[string]uint64
	dropped uint64

	// sendMu 保护「往 pushes 写」与「关 pushes」这对操作：两个 goroutine
	// （读循环、Close 的调用方）同时动会踩到 send on closed channel。
	sendMu     sync.Mutex
	pushClosed bool

	hub        contracthub.HubUPID
	observerID string
	// observerOptions 是注册成功时的原始选项：重拨后按同一份选项 + 每会话游标
	// 重放注册（字段表只有 observeParams 一处，不复制第二份）。
	observerOptions *port.ObservationOptions
	obsMu           sync.Mutex

	// redialMu 保证同一时刻只有一个重拨监督者（不许两个 readLoop/两次 hello）。
	redialMu   sync.Mutex
	supervisor bool
	// dialCtx 只用于重拨拨号：Close 取消它，让尊重 ctx 的 Dialer 立刻退出。
	dialCtx    context.Context
	dialCancel context.CancelFunc
}

// 编译期断言：这个实现就是驱动端口的实现，不是另一套形状。
var (
	_ port.Catalog      = (*Client)(nil)
	_ port.Turns        = (*Client)(nil)
	_ port.Observations = (*Client)(nil)
	_ port.Reads        = (*Client)(nil)
	_ port.EventReads   = (*Client)(nil)
	_ port.Attacher     = (*Client)(nil)
	_ port.Answers      = (*Client)(nil)
	_ port.Subagents    = (*Client)(nil)
	// v32：全量用户输入索引读面（session.input_index）。
	_ port.SessionInputIndexReader = (*Client)(nil)
	// v7 起：整台机器收工（board.shutdown）。Close 仍然只断连接、**不**级联。
	_ port.Residency = (*Client)(nil)
)

// Dial 在已连上的 Link 上完成 hello 握手，交回可用的驱动连接。
//
// 若 Options.Dialer 非 nil，底层连接断开后由单个监督者自动重拨并重放观察者
// （见 reconnect.go）；否则断链即终态（与旧行为一致）。
func Dial(opts Options) (*Client, error) {
	if opts.Link.Read == nil || opts.Link.Write == nil {
		return nil, errors.New("hubclient: Link 缺读或写侧（拆双工由装配层做）")
	}
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = 15 * time.Second
	}
	if opts.PushCap <= 0 {
		opts.PushCap = 256
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Kind == "" {
		opts.Kind = "tui"
	}
	dialCtx, dialCancel := context.WithCancel(context.Background())
	client := &Client{
		opts:       opts,
		reader:     contracthub.NewFrameReader(opts.Link.Read),
		writer:     contracthub.NewFrameWriter(opts.Link.Write),
		link:       opts.Link,
		linkGen:    1,
		linkState:  linkConnecting,
		pending:    make(map[string]chan callReply),
		pushes:     make(chan port.Push, opts.PushCap),
		done:       make(chan struct{}),
		seen:       make(map[string]uint64),
		dialCtx:    dialCtx,
		dialCancel: dialCancel,
	}
	go client.readLoop(1)
	if err := client.handshake(1); err != nil {
		// 初次握手失败不是"断链可自愈"：把连接收干净并把错误原样交给调用方。
		client.fail(err)
		dialCancel()
		if opts.Link.Close != nil {
			_ = opts.Link.Close()
		}
		return nil, err
	}
	client.connMu.Lock()
	up := client.linkGen == 1 && client.linkState == linkConnecting
	if up {
		client.linkState = linkUp
	}
	client.connMu.Unlock()
	if !up {
		// 握手回执刚拿到、连接就被对端收掉：不许把"已经断了"当成可用连接。
		err := fmt.Errorf("hubclient: 握手完成前连接已断开: %w", ErrLinkLost)
		client.fail(err)
		dialCancel()
		if opts.Link.Close != nil {
			_ = opts.Link.Close()
		}
		return nil, err
	}
	return client, nil
}

// handshake 发 hello：**先握手再发任何命令**（板子对没握过手的连接一律按坏帧
// 拒绝并断链）。
func (c *Client) handshake(gen uint64) error {
	params := struct {
		InstallID   string               `json:"install_id"`
		DriverID    string               `json:"driver_id,omitempty"`
		Kind        string               `json:"kind,omitempty"`
		PID         int                  `json:"pid,omitempty"`
		ExpectedHub *contracthub.HubUPID `json:"expected_hub,omitempty"`
	}{
		InstallID: c.opts.InstallID, DriverID: c.opts.DriverID, Kind: c.opts.Kind,
		PID: os.Getpid(), ExpectedHub: c.opts.ExpectedHub,
	}
	// 握手没有调用方 ctx（`Dial` 不收它）：这里等的是一次本进程发起的
	// hello，用 background，超时仍由 `Options.CallTimeout` 兜住。
	reply, err := c.callRaw(context.Background(), gen, contracthub.MethodHello, params, 0)
	if err != nil {
		return fmt.Errorf("hubclient: hello 失败: %w", err)
	}
	var welcome struct {
		Hub   contracthub.HubUPID `json:"hub"`
		Proto int                 `json:"proto_version"`
		Time  string              `json:"server_time"`
	}
	if err := reply.DecodeResult(&welcome); err != nil {
		return fmt.Errorf("hubclient: hello 回执无法解析: %w", err)
	}
	if welcome.Proto != contracthub.ProtoVersion {
		return fmt.Errorf("%w: 板子 proto=%d，本驱动 proto=%d",
			ErrProtoMismatch, welcome.Proto, contracthub.ProtoVersion)
	}
	c.connMu.Lock()
	c.hub = welcome.Hub
	c.connMu.Unlock()
	return nil
}

// Hub 返回握手时板子自报的身份。
func (c *Client) Hub() contracthub.HubUPID {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.hub
}

// Dropped 返回因本地队列满而丢掉的推送条数（0 = 流没有本地缺口）。
func (c *Client) Dropped() uint64 {
	c.seenMu.Lock()
	defer c.seenMu.Unlock()
	return c.dropped
}

// Err 返回当前连接级错误：断链/重拨期间是 ErrLinkLost 包装的现场原因，
// 重拨成功后清空（nil），被 Close/终态失败之后是非 nil 的终态错误。
func (c *Client) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *Client) setErr(err error) {
	c.errMu.Lock()
	c.err = err
	c.errMu.Unlock()
}

// call 发一帧并等回执。`ctx` 是**这次等待**的取消源（D23）：端口面上的 `ctx`
// 一路传到这里，`Dial` 之后的每一次往返都受它约束——没有它，`turn.off` 之类的
// 调用在用户已经放弃界面之后还会占着 pending 表直到 `CallTimeout` 到点。
//
// 两个上限取先到的那个：调用方 `ctx`（前端/驱动给的 deadline）与
// `Options.CallTimeout`（防"对端活着但不回"的兜底）。
func (c *Client) call(ctx context.Context, method string, params any) (contracthub.Frame, error) {
	return c.callWithTimeout(ctx, method, params, 0)
}

// callWithTimeout 是 call 的显式超时变体：timeout<=0 用 CallTimeout。
// 生命周期方法（resume/delete/archive）与可能触发唤醒的投递面（conversation.chat
// / turn.on）可能先"唤醒 sessiond 再执行"，板侧 waitBind 预算（20s）长于缺省
// CallTimeout（15s）——按缺省走必然在唤醒完成前超时（症状：休眠会话删不掉、
// resume 反复"未唤醒"、对休眠会话发消息 HOST_UNREACHABLE）。
func (c *Client) callWithTimeout(ctx context.Context, method string, params any, timeout time.Duration) (contracthub.Frame, error) {
	state, gen := c.currentLinkState()
	if state != linkUp {
		// 断链/重拨期间：快速失败并**明确可重试**（ErrLinkLost），不排队、不伪装成功。
		return contracthub.Frame{}, fmt.Errorf("%s: %w", method, ErrLinkLost)
	}
	return c.callRaw(ctx, gen, method, params, timeout)
}

// Respond 回答一条**对端发来的请求**（板 → 宿主的 `host.invoke`）。
//
// 为什么放在客户端：宿主在本协议里是客户端（它主动连板、发 host.register 等命令）。
// 板下发 invoke 时，宿主必须能在同一个连接上回一条 result/error 帧——协议帧本身支持
// （id + result/error），缺的只是客户端侧的写入口。
//
// 写入与 call 共用一条连接：FrameWriter 的写锁保证每帧一行原子写出，不会交错。
func (c *Client) Respond(id string, result any) error {
	if id == "" {
		return fmt.Errorf("hubclient: Respond 需要请求 id")
	}
	return c.writeResult(id, result)
}

// RespondError 用错误帧回答一条对端请求（拒绝时不编造成功结果）。
func (c *Client) RespondError(id string, protocol *contracthub.ProtocolError) error {
	if id == "" || protocol == nil {
		return fmt.Errorf("hubclient: RespondError 需要 id 与错误")
	}
	return c.writeFrame(contracthub.NewErrorFrame(id, protocol))
}

// currentWriter 取当前连接代际的写口；断链/关闭期间直接回哨兵错误。
func (c *Client) currentWriter() (*contracthub.FrameWriter, uint64, error) {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.closing {
		return nil, 0, ErrClosed
	}
	if c.linkState != linkUp {
		return nil, 0, ErrLinkLost
	}
	return c.writer, c.linkGen, nil
}

// writeFrame 在**当前连接代际**上写一帧（RespondError 的写口）。
//
// 与 callRaw 同一条判据：写失败（帧超限/编码失败除外）就是断链，交给 markLost 收尾；
// 断链期间直接回 ErrLinkLost，不往旧句柄上继续写。
func (c *Client) writeFrame(frame contracthub.Frame) error {
	writer, gen, err := c.currentWriter()
	if err != nil {
		return err
	}
	err = writer.WriteFrame(frame)
	if err == nil {
		return nil
	}
	if contracthub.IsEncodeError(err) {
		return fmt.Errorf("hubclient: 写回执失败: %w", err)
	}
	if errors.Is(err, contracthub.ErrFrameTooLarge) {
		return fmt.Errorf("hubclient: 写回执失败: %w", err)
	}
	c.markLost(gen, err)
	return fmt.Errorf("hubclient: 写回执失败: %w", err)
}

// writeResult 走直接编码路径写一条成功回执（不经 RawMessage 二次编码）。
func (c *Client) writeResult(id string, result any) error {
	writer, gen, err := c.currentWriter()
	if err != nil {
		return err
	}
	err = writer.WriteResultFrame(id, result)
	if err == nil {
		return nil
	}
	if contracthub.IsEncodeError(err) {
		return fmt.Errorf("hubclient: 回执编码失败: %w", err)
	}
	if errors.Is(err, contracthub.ErrFrameTooLarge) {
		return fmt.Errorf("hubclient: 写回执失败: %w", err)
	}
	c.markLost(gen, err)
	return fmt.Errorf("hubclient: 写回执失败: %w", err)
}
func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// readLoop 是**当前代际**的唯一读者：响应按 id 配对，其余帧一律当推送。
//
// gen 是这条读循环所属的连接代际：重拨后旧循环晚到的错误不得把新连接判死
// （markLost 会核对代际）。
func (c *Client) readLoop(gen uint64) {
	c.connMu.Lock()
	reader := c.reader
	c.connMu.Unlock()
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			c.markLost(gen, err)
			return
		}
		if frame.IsRequest() {
			c.deliverPush(frame)
			continue
		}
		c.mu.Lock()
		waiter := c.pending[frame.ID]
		delete(c.pending, frame.ID)
		c.mu.Unlock()
		if waiter != nil {
			select {
			case waiter <- callReply{frame: frame}:
			default:
			}
		}
	}
}

// fail 是**终态**收尾（Close / 无拨号能力的断链 / 协议不符）：关 done 与推送通道，
// 唤醒所有等待者。断链重拨期间不调用它——那时通道必须保持打开，上层继续消费。
//
// 关通道必须在 sendMu 里做：读循环可能正在 deliverPush 里往同一个通道写，
// 直接 close 会 panic（send on closed channel）。
func (c *Client) fail(err error) {
	c.setErr(err)
	c.sendMu.Lock()
	alreadyClosed := c.pushClosed
	if !alreadyClosed {
		c.pushClosed = true
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	if !alreadyClosed {
		close(c.pushes)
	}
	c.sendMu.Unlock()
}

// sendPush 在「通道还活着」的前提下投递一条推送（非阻塞）。
func (c *Client) sendPush(push port.Push) bool {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.pushClosed {
		return false
	}
	select {
	case c.pushes <- push:
		return true
	default:
		return false
	}
}

// deliverPush 把一条推送帧投进驱动队列：先去重（D15 至少一次），再按
// 「满则丢最新」处理——丢最旧会在流中间挖洞，而洞是驱动无法察觉的。
func (c *Client) deliverPush(frame contracthub.Frame) {
	// frame.Params 是 DecodeFrame 拷贝出的独立字节（不别名读缓冲，读循环随后丢弃
	// 该帧），直接交接给推送队列，不再多拷一份大 payload。
	push := port.Push{Method: frame.Method, Params: frame.Params}
	var meta struct {
		SessionID string `json:"session_id"`
		Seq       uint64 `json:"seq"`
	}
	if len(frame.Params) > 0 {
		_ = json.Unmarshal(frame.Params, &meta)
	}
	push.SessionID, push.Seq = meta.SessionID, meta.Seq

	if push.Seq > 0 && push.SessionID != "" {
		c.seenMu.Lock()
		if last, ok := c.seen[push.SessionID]; ok && push.Seq <= last {
			c.seenMu.Unlock()
			return
		}
		c.seen[push.SessionID] = push.Seq
		c.seenMu.Unlock()
	}

	if c.sendPush(push) {
		return
	}
	// 队满（或通道已关）：丢这条，塞一条本地缺口标记（尽力而为）。
	c.seenMu.Lock()
	c.dropped++
	dropped := c.dropped
	c.seenMu.Unlock()
	marker := port.Push{
		Method: port.PushLocalGap,
		Params: json.RawMessage(fmt.Sprintf(`{"dropped":%d,"lost_method":%q,"session_id":%q}`,
			dropped, push.Method, push.SessionID)),
	}
	c.sendPush(marker)
}

// ListSessions 读会话列表（`session.list`）。
func (c *Client) ListSessions(ctx context.Context) ([]port.SessionSummary, error) {
	reply, err := c.call(ctx, contracthub.MethodSessionList, struct{}{})
	if err != nil {
		return nil, err
	}
	var listed struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
		Count    int                        `json:"count"`
	}
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("session.list 回执无法解析: %w", err)
	}
	summaries := make([]port.SessionSummary, 0, len(listed.Sessions))
	for _, entry := range listed.Sessions {
		// 字段映射只有 summaryOf 一份；session.list 额外把 pin 理由并进 BusyReasons
		// （pin 回执不带这一格——那边的 UI 只用 Pinned 布尔，列表提示才需要理由）。
		summary := summaryOf(entry)
		for _, reason := range entry.PinReasons {
			summary.BusyReasons = append(summary.BusyReasons, string(reason))
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// StartTurn 投一条输入（`turn.on`）；回执只表示受理（D16）。
func (c *Client) StartTurn(ctx context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	// Input 形状用契约真身（v26 C-1）：Dot 渠道段随 HostInput 过界，这里不复制
	// 第二份字段表（形状漂移的惯犯就是这类逐字段手抄）。
	params := contracthub.TurnOnParams{
		SessionID:   request.SessionID,
		ClientMsgID: request.ClientMsgID,
		Input: contracthub.HostInput{
			Text:        request.Text,
			Attachments: request.Attachments,
			Dot:         request.Dot,
		},
	}
	// turn.on 可能触发"先唤醒 sessiond 再投递"（hostlink 对宿主不在的会话先 Wake）：
	// 板侧 waitBind 预算 20s > 缺省 CallTimeout 15s——按缺省走必然在唤醒完成前超时。
	// 走唤醒预算，理由与 session.resume / session.delete / session.archive 同一。
	reply, err := c.callWithTimeout(ctx, contracthub.MethodTurnOn, params, LifecycleWakeBudget)
	if err != nil {
		return port.TurnReceipt{}, err
	}
	var result contracthub.TurnOnResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.TurnReceipt{}, fmt.Errorf("turn.on 回执无法解析: %w", err)
	}
	return port.TurnReceipt{Accepted: result.Accepted, TurnID: result.TurnID, Seq: result.Seq}, nil
}

// StopTurn 中止一次回合（`turn.off`）；同样只表示受理。
func (c *Client) StopTurn(ctx context.Context, request port.StopRequest) (port.StopReceipt, error) {
	params := struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id,omitempty"`
		TurnID      string `json:"turn_id,omitempty"`
		Mode        string `json:"mode,omitempty"`
	}{SessionID: request.SessionID, ClientMsgID: request.ClientMsgID, TurnID: request.TurnID, Mode: request.Mode}
	reply, err := c.call(ctx, contracthub.MethodTurnOff, params)
	if err != nil {
		return port.StopReceipt{}, err
	}
	var result struct {
		Accepted bool   `json:"accepted"`
		Seq      uint64 `json:"seq"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		return port.StopReceipt{}, fmt.Errorf("turn.off 回执无法解析: %w", err)
	}
	return port.StopReceipt{Accepted: result.Accepted, Seq: result.Seq}, nil
}

// observerRegisterParams 是 `observer.register` 的**唯一字段表**：Observe 与
// 重拨后的观察者重放（reconnect.go）共用，避免两处手抄字段导致漂移。
type observerRegisterParams struct {
	ObserverID string `json:"observer_id"`
	DriverID   string `json:"driver_id"`
	Kind       string `json:"kind"`
	// Filter 是订阅范围的**唯一**落点（`observer.register` 的参数逐字段对应
	// `contracthub.Observation`，板侧只读 `filter.session_ids` /
	// `filter.project_root`）。
	Filter     contracthub.ObservationFilter `json:"filter,omitempty"`
	Kinds      []string                      `json:"kinds,omitempty"`
	QueueCap   int                           `json:"queue_cap,omitempty"`
	FromCursor uint64                        `json:"from_cursor,omitempty"`
	// Cursors 是每会话重放游标（重拨重放时用）：比重拨时的单一 FromCursor 精确。
	Cursors map[string]uint64 `json:"cursors,omitempty"`
	// PID / BuildID 是前端实例身份（P0）：只加两格，板子投影到
	// `board.state.frontends[]`。老板子忽略它们（向前兼容只允许加字段）。
	PID     int    `json:"pid,omitempty"`
	BuildID string `json:"build_id,omitempty"`
}

// observerRegisterParams 由选项 + 游标组装注册参数（字段表只在这里）。
func (c *Client) observerRegisterParams(
	options port.ObservationOptions,
	fromCursor uint64,
	cursors map[string]uint64,
) observerRegisterParams {
	params := observerRegisterParams{
		ObserverID: options.ObserverID, DriverID: options.DriverID, Kind: options.Kind,
		QueueCap: options.QueueCap, FromCursor: fromCursor, Cursors: cursors,
		PID: os.Getpid(), BuildID: c.buildID(),
	}
	if len(options.SessionIDs) > 0 {
		params.Filter.SessionIDs = append([]string(nil), options.SessionIDs...)
	}
	params.Filter.ProjectRoot = options.ProjectRoot
	return params
}

// Observe 注册观察者（`observer.register`）并交回推送通道。
//
// 注册成功的**第一帧**由板子推 `synced`（可能夹着 `replay`），驱动应先看到它
// 再认为流已就绪；本实现不替调用方吞掉这一帧。
func (c *Client) Observe(ctx context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if options.ObserverID == "" || options.DriverID == "" || options.Kind == "" {
		return nil, errors.New("hubclient: observer_id / driver_id / kind 都是必填（板子会拒绝空值）")
	}
	c.observeMu.Lock()
	defer c.observeMu.Unlock()
	c.obsMu.Lock()
	if c.observerID != "" {
		c.obsMu.Unlock()
		return nil, ErrObserverTaken
	}
	c.obsMu.Unlock()

	params := c.observerRegisterParams(options, options.FromCursor, nil)
	if _, err := c.call(ctx, contracthub.MethodObserverRegister, params); err != nil {
		return nil, err
	}
	stored := options
	stored.SessionIDs = append([]string(nil), options.SessionIDs...)
	c.obsMu.Lock()
	c.observerID = options.ObserverID
	c.observerOptions = &stored
	c.obsMu.Unlock()
	return c.pushes, nil
}

// Ack 回报已消费到的 cursor（`observer.ack`）。
func (c *Client) Ack(ctx context.Context, cursors map[string]uint64) error {
	c.obsMu.Lock()
	observerID := c.observerID
	c.obsMu.Unlock()
	if observerID == "" {
		return errors.New("hubclient: 还没注册观察者就 ack")
	}
	_, err := c.call(ctx, contracthub.MethodObserverAck, struct {
		ObserverID string            `json:"observer_id"`
		Cursors    map[string]uint64 `json:"cursors"`
	}{ObserverID: observerID, Cursors: cursors})
	return err
}

// Unobserve 注销当前观察者，为同一连接上的下一次 Observe 腾出位置。
//
// 协议规定一条连接同时只能有一个观察者，但 GUI 在切换视图会话时必须改变
// observer.register 的 filter。先注销再注册是唯一不换连接的合法做法；直接再次
// Observe 会被本地 ErrObserverTaken 拒绝，旧推送流随后关闭，界面就只能停在快照。
func (c *Client) Unobserve(ctx context.Context) error {
	c.observeMu.Lock()
	defer c.observeMu.Unlock()
	c.obsMu.Lock()
	observerID := c.observerID
	c.observerID = ""
	c.obsMu.Unlock()
	if observerID == "" {
		return nil
	}
	_, err := c.call(ctx, contracthub.MethodObserverUnreg, struct {
		ObserverID string `json:"observer_id"`
	}{ObserverID: observerID})
	if err != nil {
		// 注销失败时恢复本地身份，避免调用方误以为已经可以重新注册。
		c.obsMu.Lock()
		if c.observerID == "" {
			c.observerID = observerID
		}
		c.obsMu.Unlock()
	}
	return err
}

// Shutdown 请板子把整台机器收干净（`board.shutdown`，v7）。
//
// **回执不等收尾**：板受理即回 `{accepted, hosts[], mode}`，逐宿主的 drain/kill 与
// 板自退在板侧进行。所以这里不做任何循环、不自己算宿主全集，也不在失败时"重试
// 几次"——重试一条"整台机器收工"的命令只会把已受理的那次变成两套收尾。
func (c *Client) Shutdown(ctx context.Context, request port.ShutdownRequest) (port.ShutdownReceipt, error) {
	mode := request.Mode
	if mode == "" {
		mode = port.ShutdownDrain
	}
	params := struct {
		Mode      string `json:"mode,omitempty"`
		TimeoutMS int64  `json:"timeout_ms,omitempty"`
		Wait      bool   `json:"wait,omitempty"`
	}{Mode: string(mode), Wait: request.Wait}
	if request.Timeout > 0 {
		params.TimeoutMS = request.Timeout.Milliseconds()
	}
	reply, err := c.call(ctx, contracthub.MethodBoardShutdown, params)
	if err != nil {
		return port.ShutdownReceipt{}, err
	}
	var result struct {
		Accepted bool     `json:"accepted"`
		Hosts    []string `json:"hosts"`
		Mode     string   `json:"mode"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		return port.ShutdownReceipt{}, fmt.Errorf("board.shutdown 回执无法解析: %w", err)
	}
	return port.ShutdownReceipt{
		Accepted: result.Accepted, Hosts: result.Hosts, Mode: port.ShutdownMode(result.Mode),
	}, nil
}

// CloseFrontend requests hub-owned termination of this frontend only.
func (c *Client) CloseFrontend(ctx context.Context) (port.FrontendCloseReceipt, error) {
	reply, err := c.call(ctx, contracthub.MethodFrontendClose, contracthub.FrontendCloseParams{})
	if err != nil {
		return port.FrontendCloseReceipt{}, err
	}
	var result contracthub.FrontendCloseResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.FrontendCloseReceipt{}, fmt.Errorf("frontend.close 回执无法解析: %w", err)
	}
	return port.FrontendCloseReceipt{
		Accepted: result.Accepted, FrontendID: result.FrontendID, PID: result.PID,
	}, nil
}

// buildID 是报给板子的前端实例标识：`<kind>@<version>+proto<N>`。
//
// 三个成分缺一不可：kind 说"这是哪个前端"，version 说"哪一次构建"，
// proto 说"它按哪版协议说话"——混跑现场最常见的两个问题（该升哪个产物 /
// 协议对不上）都靠这一格分开。Options.BuildID 为空时只知道 kind 与 proto。
func (c *Client) buildID() string {
	kind := c.opts.Kind
	if kind == "" {
		kind = "driver"
	}
	version := c.opts.BuildID
	if version == "" {
		version = "unknown"
	}
	return fmt.Sprintf("%s@%s+proto%d", kind, version, contracthub.ProtoVersion)
}

// Close 注销观察者（尽力而为）并关闭连接；幂等。
//
// 这是**终态**：关掉 done 之后监督者停止重拨、推送通道关闭；与 ErrLinkLost
// 的暂时态严格分开。
func (c *Client) Close() error {
	// 注销是 Close 的收尾，没有调用方 ctx：用 background（尽力而为，失败丢掉）。
	_ = c.Unobserve(context.Background())
	c.connMu.Lock()
	if c.closing {
		c.connMu.Unlock()
		return nil
	}
	c.closing = true
	link := c.link
	c.connMu.Unlock()
	if c.dialCancel != nil {
		// 让卡在拨号里的监督者立刻退出（尊重 ctx 的 Dialer 会返回 ctx.Err）。
		c.dialCancel()
	}
	c.fail(ErrClosed)
	if link.Close != nil {
		return link.Close()
	}
	return nil
}

// LifecycleWakeBudget 是可能触发"先唤醒 sessiond 再执行"的方法
// （session.resume / session.delete / session.archive / conversation.chat / turn.on，
// 以及所有 board 上转发到 unit 的调用：session.snapshot / session.attach / policy.* /
// media.*）的回执预算：板侧 waitBind 上限 20s，缺省 CallTimeout（15s）必然在唤醒
// 完成前超时。
//
// 它修的是**误分类**，不是"把超时调大掩盖慢"：唤醒本身仍受板侧 20s 上限约束，
// 装配慢照旧慢；这条只保证"正在唤醒"不会被记成"RPC 失败 / 回执超时"。
const LifecycleWakeBudget = 35 * time.Second

// ModelCallBudget 是"这条 RPC 的实质是等一次模型调用"时的回执预算
// （prompt.optimize 一类）。
//
// 判据分两层：模型的真实超时由宿主/引擎决定（它们持有 provider 客户端与重试
// 策略），驱动只给一个比"唤醒 + 一次改写"更宽的外层上限。按缺省 15s 走，一次
// 正常的改写会被判成"prompt.optimize 等回执超时（15s）"——用户看到的是失败，
// 而模型其实正在出结果。它不改变任何耗时，只决定"多晚才放弃等"。
const ModelCallBudget = 3 * time.Minute
