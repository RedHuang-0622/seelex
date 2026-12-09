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
	// writeMu 让 call 与 Respond 不会把两帧的字节交错。
	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  uint64
	pending map[string]chan contracthub.Frame

	pushes chan port.Push
	done   chan struct{}

	errMu sync.Mutex
	err   error

	// seen 是 (session_id → 已见过的最大推送 seq)：驱动按 D15 自己去重，
	// 板子允许「至少一次」投递。
	seenMu  sync.Mutex
	seen    map[string]uint64
	dropped uint64

	// sendMu 保护「往 pushes 写」与「关 pushes」这对操作：两个 goroutine
	// （读循环、Close 的调用方）同时动会踩到 send on closed channel。
	sendMu     sync.Mutex
	pushClosed bool

	hub        contracthub.HubUPID
	observerID string
	obsMu      sync.Mutex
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
	// v25 起：子代理/后台作业详情读面（execution.subagent_detail，隧道到归属宿主）。
	_ port.SubagentDetailReader = (*Client)(nil)
	// v7 起：整台机器收工（board.shutdown）。Close 仍然只断连接、**不**级联。
	_ port.Residency = (*Client)(nil)
)

// Dial 在已连上的 Link 上完成 hello 握手，交回可用的驱动连接。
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
	client := &Client{
		opts:    opts,
		reader:  contracthub.NewFrameReader(opts.Link.Read),
		writer:  contracthub.NewFrameWriter(opts.Link.Write),
		pending: make(map[string]chan contracthub.Frame),
		pushes:  make(chan port.Push, opts.PushCap),
		done:    make(chan struct{}),
		seen:    make(map[string]uint64),
	}
	go client.readLoop()
	if err := client.handshake(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

// handshake 发 hello：**先握手再发任何命令**（板子对没握过手的连接一律按坏帧
// 拒绝并断链）。
func (c *Client) handshake() error {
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
	reply, err := c.call(context.Background(), contracthub.MethodHello, params)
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
	c.hub = welcome.Hub
	return nil
}

// Hub 返回握手时板子自报的身份。
func (c *Client) Hub() contracthub.HubUPID { return c.hub }

// Dropped 返回因本地队列满而丢掉的推送条数（0 = 流没有本地缺口）。
func (c *Client) Dropped() uint64 {
	c.seenMu.Lock()
	defer c.seenMu.Unlock()
	return c.dropped
}

// Err 返回连接级错误（读循环退出后一律非空）。
func (c *Client) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *Client) setErr(err error) {
	c.errMu.Lock()
	if c.err == nil {
		c.err = err
	}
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
	if ctx == nil {
		// nil 不是"永不取消"：本地内部调用（握手、注销）不传 ctx，用 Background。
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = c.opts.CallTimeout
	}
	c.mu.Lock()
	c.nextID++
	id := fmt.Sprintf("d%d", c.nextID)
	waiter := make(chan contracthub.Frame, 1)
	c.pending[id] = waiter
	c.mu.Unlock()

	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		c.forget(id)
		return contracthub.Frame{}, err
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		c.forget(id)
		return contracthub.Frame{}, fmt.Errorf("写 %s 失败: %w", method, err)
	}
	select {
	case reply := <-waiter:
		if reply.Error != nil {
			return reply, reply.Error
		}
		return reply, nil
	case <-c.done:
		return contracthub.Frame{}, ErrClosed
	case <-ctx.Done():
		// 先摘掉 pending 再走：留着的话回执照样会投进一个没人收的 channel，
		// 而 `forget` 之后迟到的回执由 readLoop 丢弃——两种都不会泄漏。
		c.forget(id)
		return contracthub.Frame{}, fmt.Errorf("%s 等回执被取消: %w", method, ctx.Err())
	case <-time.After(timeout):
		c.forget(id)
		return contracthub.Frame{}, fmt.Errorf("%s 等回执超时（%s）", method, timeout)
	}
}

// Respond 回答一条**对端发来的请求**（板 → 宿主的 `host.invoke`）。
//
// 为什么放在客户端：宿主在本协议里是客户端（它主动连板、发 host.register 等命令）。
// 板下发 invoke 时，宿主必须能在同一个连接上回一条 result/error 帧——协议帧本身支持
// （id + result/error），缺的只是客户端侧的写入口。
//
// 写入与 call 共用一条连接，因此要拿写锁：两条 goroutine 同时写会把帧字节交错，
// 对端读到的就是半条 JSON。
func (c *Client) Respond(id string, result any) error {
	if id == "" {
		return fmt.Errorf("hubclient: Respond 需要请求 id")
	}
	frame, err := contracthub.NewResultFrame(id, result)
	if err != nil {
		return fmt.Errorf("hubclient: 回执编码失败: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.writer.WriteFrame(frame); err != nil {
		return fmt.Errorf("hubclient: 写回执失败: %w", err)
	}
	return nil
}

// RespondError 用错误帧回答一条对端请求（拒绝时不编造成功结果）。
func (c *Client) RespondError(id string, protocol *contracthub.ProtocolError) error {
	if id == "" || protocol == nil {
		return fmt.Errorf("hubclient: RespondError 需要 id 与错误")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.writer.WriteFrame(contracthub.NewErrorFrame(id, protocol)); err != nil {
		return fmt.Errorf("hubclient: 写错误回执失败: %w", err)
	}
	return nil
}
func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// readLoop 是唯一的读者：响应按 id 配对，其余帧一律当推送。
func (c *Client) readLoop() {
	for {
		frame, err := c.reader.ReadFrame()
		if err != nil {
			c.fail(err)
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
			case waiter <- frame:
			default:
			}
		}
	}
}

// fail 收尾：关 done 与推送通道，唤醒所有等待者。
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
	push := port.Push{Method: frame.Method, Params: append(json.RawMessage(nil), frame.Params...)}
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
		busy := make([]string, 0, len(entry.BusyReasons)+len(entry.PinReasons))
		for _, reason := range entry.BusyReasons {
			busy = append(busy, string(reason))
		}
		for _, reason := range entry.PinReasons {
			busy = append(busy, string(reason))
		}
		summaries = append(summaries, port.SessionSummary{
			SessionID:    entry.SessionID,
			Title:        entry.Title,
			State:        string(entry.State),
			LastSeq:      entry.LastSeq,
			UpdatedAt:    entry.UpdatedAt,
			LastActiveAt: entry.LastActiveAt,
			BusyReasons:  busy,
		})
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

// Observe 注册观察者（`observer.register`）并交回推送通道。
//
// 注册成功的**第一帧**由板子推 `synced`（可能夹着 `replay`），驱动应先看到它
// 再认为流已就绪；本实现不替调用方吞掉这一帧。
func (c *Client) Observe(ctx context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if options.ObserverID == "" || options.DriverID == "" || options.Kind == "" {
		return nil, errors.New("hubclient: observer_id / driver_id / kind 都是必填（板子会拒绝空值）")
	}
	c.obsMu.Lock()
	if c.observerID != "" {
		c.obsMu.Unlock()
		return nil, ErrObserverTaken
	}
	c.obsMu.Unlock()

	params := struct {
		ObserverID string `json:"observer_id"`
		DriverID   string `json:"driver_id"`
		Kind       string `json:"kind"`
		// Filter 是订阅范围的**唯一**落点（`observer.register` 的参数逐字段对应
		// `contracthub.Observation`，板侧只读 `filter.session_ids` /
		// `filter.project_root`）。
		//
		// W9 修的正是这里：此前这两个值发在**顶层**，板子解不到（它没有顶层
		// session_ids 字段），于是两件事一起坏了——`board.state.frontends[].session_ids`
		// 恒空（运维看不到"这个窗口订了哪些会话"），且驱动侧的会话过滤**从未生效**
		// （板子按空 filter 判"全部会话"，什么帧都推）。
		Filter     contracthub.ObservationFilter `json:"filter,omitempty"`
		Kinds      []string                      `json:"kinds,omitempty"`
		QueueCap   int                           `json:"queue_cap,omitempty"`
		FromCursor uint64                        `json:"from_cursor,omitempty"`
		// PID / BuildID 是前端实例身份（P0）：只加两格，板子投影到
		// `board.state.frontends[]`。老板子忽略它们（向前兼容只允许加字段）。
		PID     int    `json:"pid,omitempty"`
		BuildID string `json:"build_id,omitempty"`
	}{
		ObserverID: options.ObserverID, DriverID: options.DriverID, Kind: options.Kind,
		QueueCap: options.QueueCap, FromCursor: options.FromCursor,
		PID: os.Getpid(), BuildID: c.buildID(),
	}
	if len(options.SessionIDs) > 0 {
		params.Filter.SessionIDs = append([]string(nil), options.SessionIDs...)
	}
	params.Filter.ProjectRoot = options.ProjectRoot
	if _, err := c.call(ctx, contracthub.MethodObserverRegister, params); err != nil {
		return nil, err
	}
	c.obsMu.Lock()
	c.observerID = options.ObserverID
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
func (c *Client) Close() error {
	// 注销是 Close 的收尾，没有调用方 ctx：用 background（尽力而为，失败丢掉）。
	_ = c.Unobserve(context.Background())
	c.fail(ErrClosed)
	if c.opts.Link.Close != nil {
		return c.opts.Link.Close()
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
