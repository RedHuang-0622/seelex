package hubclient

// reconnect.go —— 驱动侧**断链自愈**（W1 A）。
//
// 现场形状：板子先拆掉这条连接（回执写失败 / 帧超限 / 推送写超时 / 进程收尾），
// 驱动的下一次写才报 ERROR_NO_DATA（Win32 232，"The pipe is being closed"）。
// 旧实现一条进程一条连接、读循环失败只 fail() 不重拨，于是板子拆过一次之后，
// 界面此后每个动作都撞同一句"写失败"，**永不自愈**，只能重启 GUI。
//
// 本文件补齐三件事，且每件只有一处实现：
//  1. 可区分错误：底层 Link 读/写失败 → 在途调用得到 ErrLinkLost（不是 ErrClosed，
//     让上层能判断"可重试"）；连接从未断过时行为不变。
//  2. 单监督者重拨：同一时刻只允许一个 supervise 循环；重拨期间新调用快速失败
//     并明确可重试（ErrLinkLost），不排队、不并发拨号、不出现第二个 readLoop。
//  3. 观察者重放：重拨成功后重新 hello（协议版本不符照旧显式失败），再按原
//     observer 选项 + 每会话游标重放一次 observer.register，板侧回 replay/synced，
//     丢帧由 gap 帧表达。旧推送通道**不关**——上层继续从同一条 <-chan 收。
//
// 拨号能力由组合根以 Dialer 注入（本包不认管道路径、不 import boot/gui）；没有
// Dialer 的装配（旧测试/一次性客户端）保持"断链即终止"的原行为。

import (
	"context"
	"errors"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// Dialer 重拨一条**已连上**的双工字节流（拆双工仍由装配层做，见 Link 注释）。
//
// 由组合根提供（gui/driver_deps.go / boot/frontendapp 的拨号点）；hubclient
// 只持有接口，不写死管道路径，也不 import 装配层。
type Dialer interface {
	Dial(ctx context.Context) (Link, error)
}

// DialerFunc 让"一个函数"满足 Dialer（测试与轻量装配用）。
type DialerFunc func(ctx context.Context) (Link, error)

// Dial implements Dialer.
func (f DialerFunc) Dial(ctx context.Context) (Link, error) { return f(ctx) }

// ErrLinkLost 表示底层连接已断（对端拆连接 / 管道关闭 / 读写出错），**可重试**。
//
// 与 ErrClosed 的分界：ErrClosed 是调用方主动 Close（终态）；ErrLinkLost 是
// 传输层断了、客户端正在或将要重拨（暂时态）。上层据此前者放弃、后者重试。
var ErrLinkLost = errors.New("hubclient: 连接已断开（可重拨）")

// callReply 是一次命令等待的回执或错误：断链时在途调用要靠它拿到 ErrLinkLost，
// 而不是伪装成成功/空数据。
type callReply struct {
	frame contracthub.Frame
	err   error
}

// linkState 是连接状态机（connMu 保护）。
type linkState int

const (
	// linkDown：没有可用连接（断链后、重拨前）。
	linkDown linkState = iota
	// linkConnecting：新连接已装上，但 hello / 观察者重放还没完成。
	linkConnecting
	// linkUp：握手完成，命令面可用。
	linkUp
)

// currentLinkState 返回状态与当前代际（测试与调用面共用的唯一读口）。
func (c *Client) currentLinkState() (linkState, uint64) {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.linkState, c.linkGen
}

// linkIsUp 报告命令面是否可用。
func (c *Client) linkIsUp() bool {
	state, _ := c.currentLinkState()
	return state == linkUp
}

// failPending 把全部在途调用以 cause 唤醒（断链收尾）。
func (c *Client) failPending(cause error) {
	c.mu.Lock()
	pending := c.pending
	c.pending = make(map[string]chan callReply, len(pending))
	c.mu.Unlock()
	for _, waiter := range pending {
		select {
		case waiter <- callReply{err: cause}:
		default:
		}
	}
}

// markLost 把当前代际标记为断开：唤醒在途调用、关旧连接、起（至多一个）监督者。
//
// gen 是"发起这次读/写的连接代际"：旧读循环在新连接装上之后才报错时，它的
// gen 已过期，不许把新连接一起判死。
func (c *Client) markLost(gen uint64, cause error) {
	c.connMu.Lock()
	if c.closing || gen != c.linkGen || c.linkState == linkDown {
		c.connMu.Unlock()
		return
	}
	wasUp := c.linkState == linkUp
	c.linkState = linkDown
	link := c.link
	c.connMu.Unlock()

	lost := fmt.Errorf("%w: %v", ErrLinkLost, cause)
	c.setErr(lost)
	c.failPending(lost)
	// 关旧连接：写侧可能正卡在系统调用里，关句柄是唯一能立刻打断它的动作。
	if link.Close != nil {
		_ = link.Close()
	}
	if !wasUp {
		// 握手/重放期间断开：当前 supervise 循环会从 installLink 的错误里继续重试。
		return
	}
	if c.opts.Dialer == nil {
		// 没有拨号能力：断链就是终态，与旧行为一致（不假装还能恢复）。
		c.fail(lost)
		return
	}
	c.startSupervisor()
}

// startSupervisor 保证同一时刻只有一个重拨循环。
func (c *Client) startSupervisor() {
	c.redialMu.Lock()
	// done 是终态信号（Close 关闭它），与 closing 同源且无锁竞争。
	if c.isClosed() || c.supervisor {
		c.redialMu.Unlock()
		return
	}
	c.supervisor = true
	c.redialMu.Unlock()
	go c.supervise()
}

// finishSupervisor 清掉"正在重拨"标记（成功或终态）。
func (c *Client) finishSupervisor() {
	c.redialMu.Lock()
	c.supervisor = false
	c.redialMu.Unlock()
}

// supervise 是唯一的重拨循环：拨号 → 装上新连接 → hello → 观察者重放。
//
// 失败退避（默认 150ms，翻倍到 2s）。Close 会关 done，循环立刻退出；协议版本
// 不符是终态显式失败（D25），不无限重拨掩盖版本漂移。
func (c *Client) supervise() {
	defer c.finishSupervisor()
	backoff := c.opts.ReconnectBackoff
	if backoff <= 0 {
		backoff = 150 * time.Millisecond
	}
	const maxBackoff = 2 * time.Second
	for {
		select {
		case <-c.done:
			return
		case <-time.After(backoff):
		}
		if c.isClosed() {
			return
		}
		link, err := c.opts.Dialer.Dial(c.dialCtx)
		if err != nil {
			backoff = nextBackoff(backoff, maxBackoff)
			continue
		}
		err = c.installLink(link)
		if err == nil {
			return
		}
		if errors.Is(err, ErrProtoMismatch) || errors.Is(err, ErrClosed) {
			// 版本漂移/已关闭：重拨只会把同一个错误刷屏。显式失败并收尾。
			c.fail(err)
			return
		}
		backoff = nextBackoff(backoff, maxBackoff)
	}
}

// nextBackoff 是指数退避的唯一实现。
func nextBackoff(current, max time.Duration) time.Duration {
	next := current * 2
	if next > max {
		next = max
	}
	return next
}

// installLink 装上新连接并完成 hello + 观察者重放；全部成功后才把状态置 up。
//
// 顺序是承诺：hello 之前任何命令都会被板子按坏帧拒绝并断链，所以重放必须
// 在 hello 之后；观察者重放完成前也不许放行普通调用（否则新调用会抢在
// hello 前面写到新连接上）。
func (c *Client) installLink(link Link) error {
	if link.Read == nil || link.Write == nil {
		if link.Close != nil {
			_ = link.Close()
		}
		return errors.New("hubclient: 重拨得到的 Link 缺读或写侧（拆双工由装配层做）")
	}
	c.connMu.Lock()
	if c.closing {
		c.connMu.Unlock()
		if link.Close != nil {
			_ = link.Close()
		}
		return ErrClosed
	}
	c.link = link
	c.linkGen++
	gen := c.linkGen
	c.reader = contracthub.NewFrameReader(link.Read)
	c.writer = contracthub.NewFrameWriter(link.Write)
	c.linkState = linkConnecting
	c.connMu.Unlock()

	go c.readLoop(gen)
	if err := c.handshake(gen); err != nil {
		c.markLost(gen, err)
		return err
	}
	if err := c.replayObserver(gen); err != nil {
		c.markLost(gen, err)
		return err
	}

	c.connMu.Lock()
	if gen == c.linkGen && c.linkState == linkConnecting {
		c.linkState = linkUp
		c.errMu.Lock()
		c.err = nil
		c.errMu.Unlock()
	}
	up := c.linkState == linkUp
	c.connMu.Unlock()
	if !up {
		return fmt.Errorf("%w: 重拨握手期间连接再次断开", ErrLinkLost)
	}
	return nil
}

// replayObserver 在重拨后重放已注册的观察者（唯一的重放点）。
//
// 游标用**每会话已见最大 seq**（c.seen）：板子按 synced/replay 补齐；补不回来
// 时回 gap，驱动侧 pump 照旧把它翻成 resync.required。没有注册过观察者的客户端
// （纯命令客户端）不做任何事。
func (c *Client) replayObserver(gen uint64) error {
	c.obsMu.Lock()
	observerID := c.observerID
	options := port.ObservationOptions{}
	if c.observerOptions != nil {
		options = *c.observerOptions
	}
	c.obsMu.Unlock()
	if observerID == "" {
		return nil
	}
	params := c.observerRegisterParams(options, 0, c.cursorSnapshot(options))
	params.ObserverID = observerID
	if _, err := c.callRaw(context.Background(), gen, contracthub.MethodObserverRegister,
		params, c.opts.CallTimeout); err != nil {
		return err
	}
	return nil
}

// cursorSnapshot 是重放注册的每会话游标（至少是注册时声明的 FromCursor）。
func (c *Client) cursorSnapshot(options port.ObservationOptions) map[string]uint64 {
	cursors := make(map[string]uint64)
	c.seenMu.Lock()
	for sessionID, seq := range c.seen {
		cursors[sessionID] = seq
	}
	c.seenMu.Unlock()
	if options.FromCursor > 0 {
		for _, sessionID := range options.SessionIDs {
			if cursors[sessionID] < options.FromCursor {
				cursors[sessionID] = options.FromCursor
			}
		}
	}
	if len(cursors) == 0 {
		return nil
	}
	return cursors
}

// callRaw 在指定代际的连接上发一帧并等回执；不做"必须 up"的检查（握手/重放用）。
func (c *Client) callRaw(
	ctx context.Context,
	gen uint64,
	method string,
	params any,
	timeout time.Duration,
) (contracthub.Frame, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = c.opts.CallTimeout
	}
	c.connMu.Lock()
	if c.closing {
		c.connMu.Unlock()
		return contracthub.Frame{}, ErrClosed
	}
	if gen != c.linkGen || c.linkState == linkDown {
		c.connMu.Unlock()
		return contracthub.Frame{}, fmt.Errorf("%w: 连接已换代", ErrLinkLost)
	}
	writer := c.writer
	c.connMu.Unlock()

	c.mu.Lock()
	c.nextID++
	id := fmt.Sprintf("d%d", c.nextID)
	waiter := make(chan callReply, 1)
	c.pending[id] = waiter
	c.mu.Unlock()

	// 直接编码请求帧（params/result 不经 RawMessage 二次编码）；编码阶段的
	// 错误（未知方法/参数不可序列化）不是连接问题，原样返回、不触发重拨。
	if err := writer.WriteRequestFrame(id, method, params); err != nil {
		c.forget(id)
		if contracthub.IsEncodeError(err) {
			return contracthub.Frame{}, err
		}
		if errors.Is(err, contracthub.ErrFrameTooLarge) {
			// 帧自己编不出来：不是连接问题，不触发重拨。
			return contracthub.Frame{}, fmt.Errorf("写 %s 失败: %w", method, err)
		}
		c.markLost(gen, err)
		return contracthub.Frame{}, fmt.Errorf("写 %s 失败: %w", method, fmt.Errorf("%w: %v", ErrLinkLost, err))
	}
	select {
	case reply := <-waiter:
		if reply.err != nil {
			return contracthub.Frame{}, reply.err
		}
		if reply.frame.Error != nil {
			return reply.frame, reply.frame.Error
		}
		return reply.frame, nil
	case <-c.done:
		return contracthub.Frame{}, ErrClosed
	case <-ctx.Done():
		c.forget(id)
		return contracthub.Frame{}, fmt.Errorf("%s 等回执被取消: %w", method, ctx.Err())
	case <-time.After(timeout):
		c.forget(id)
		return contracthub.Frame{}, fmt.Errorf("%s 等回执超时（%s）", method, timeout)
	}
}

// isClosed 报告客户端是否已被 Close（与 done 同源，避免额外状态）。
func (c *Client) isClosed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}
