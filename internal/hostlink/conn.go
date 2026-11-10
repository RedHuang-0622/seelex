package hostlink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// 本包是宿主/编排侧的板连接（JSONL over 命名管道）：握手、请求/回执关联、
// 上行命令的收件箱。
//
// 它只做传输与关联，不懂任何业务语义（回合、租约、会话都在各自的 owner 里）。
// 实现原在 boot/sessiondapp（hostsock.go），随 M2
// （docs/2026-11-10-gui-slimming/plan.md）下沉到此：编排面（boot/supervisorapp）
// 需要同一条 hello + call 链路，但不得为此链接 sessiond 的实现。

// ErrHubUnreachable 是"连不上板"的显式判据（与协议错误码同名的语义）。
var ErrHubUnreachable = errors.New("boot: 连不上 hub")

// ErrHubClosed 表示连接已被任一端关闭（读循环退出后一律返回它）。
var ErrHubClosed = errors.New("boot: hub 连接已关闭")

// ConnOptions 是一次板连接的输入。
type ConnOptions struct {
	PipePath    string
	StateDir    string
	DriverID    string
	DialTimeout time.Duration
	CallTimeout time.Duration
	Out         io.Writer
	// LogPrefix 是诊断日志的前缀（如 "sessiond" → "[sessiond] hello ok"）。
	// 空 = 不加前缀。
	LogPrefix string
}

// Conn 是一条已握手的板连接。
type Conn struct {
	conn io.ReadWriteCloser
	// extra 是拆双工复制出来的写句柄（Windows），连接结束时必须关掉。
	extra  io.Closer
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter

	mu      sync.Mutex // 保护 nextID 与 pending（写帧由 FrameWriter 自己的锁串行）
	nextID  uint64
	pending map[string]chan contracthub.Frame

	inbound chan contracthub.Frame // 板推来的命令帧（host.deliver / interrupt / drain / kill）
	done    chan struct{}
	err     error
	errMu   sync.Mutex

	callTimeout time.Duration
	out         io.Writer
	logPrefix   string

	// closeOnce 保证"关底层连接"只做一次（读循环退出与 drain/Kill 两条路都会走到）。
	closeOnce sync.Once
	// pipeHandle 是连接底下的管道句柄（非 Windows 为 0）：关闭时用它把挂起的读打断。
	pipeHandle uintptr

	// hello 是握手回执里我们关心的几格（P3 兼容矩阵的输入）。
	hello HelloInfo
}

// HelloInfo 是 hello 回执里"这两个进程能不能一起干活"所需的全部事实。
//
// 它是兼容矩阵的**唯一**输入：协议版本（能否对话）+ 构建标识（该升哪个产物）。
// 只加不改：老板子没有 build_id 时它为空，矩阵按"未知构建"处理，不当成不兼容。
type HelloInfo struct {
	ProtoVersion int
	BuildID      string
	Hub          contracthub.HubUPID
}

// Dial 连上板并完成 hello 握手。
//
// 握手必须**先发 hello 再发任何命令**：板对没有 hello 的连接一律按 HUB_MISMATCH
// 拒绝并断链（认错板子比连不上更危险）。
func Dial(opts ConnOptions) (*Conn, error) {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 10 * time.Second
	}
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), opts.DialTimeout)
	defer cancel()
	conn, err := hubwire.Dial(ctx, opts.PipePath, opts.DialTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w: pipe=%s: %v", ErrHubUnreachable, opts.PipePath, err)
	}
	// 句柄要在任何关闭发生之前取（见 hubwire：关闭时靠它取消挂起的读）。
	pipeHandle := hubwire.PipeHandleOf(conn)

	// 读写分用两份句柄：宿主是"边读下行命令、边写回执"，Windows 上同一句柄
	// 并发读写在 internal/poll 里会踩共享偏移（-race 能报出来）。
	readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("boot: 拆分连接句柄失败: %w", splitErr)
	}
	client := &Conn{
		conn: conn, extra: writeExtra, pipeHandle: pipeHandle,
		reader: contracthub.NewFrameReader(readSide), writer: contracthub.NewFrameWriter(writeSide),
		pending: make(map[string]chan contracthub.Frame), inbound: make(chan contracthub.Frame, 16),
		done: make(chan struct{}), callTimeout: opts.CallTimeout, out: opts.Out, logPrefix: opts.LogPrefix,
	}
	go client.readLoop()
	hello := struct {
		InstallID string `json:"install_id"`
		DriverID  string `json:"driver_id,omitempty"`
		Kind      string `json:"kind,omitempty"`
		PID       int    `json:"pid,omitempty"`
	}{
		InstallID: hubwire.InstallID(opts.StateDir),
		DriverID:  orDefault(opts.DriverID, "seelex-sessiond"),
		Kind:      "host",
		PID:       os.Getpid(),
	}
	var welcome struct {
		Hub     contracthub.HubUPID `json:"hub"`
		Proto   int                 `json:"proto_version"`
		Time    string              `json:"server_time"`
		Impl    []string            `json:"implemented"`
		Notice  map[string]string   `json:"features"`
		BuildID string              `json:"build_id,omitempty"`
	}
	if err := client.Call(contracthub.MethodHello, hello, &welcome); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("boot: hello 失败: %w", err)
	}
	client.hello = HelloInfo{ProtoVersion: welcome.Proto, BuildID: welcome.BuildID, Hub: welcome.Hub}
	if welcome.Proto != contracthub.ProtoVersion {
		_ = client.Close()
		return nil, fmt.Errorf("boot: 协议版本不符（板 v%d，本进程 v%d）",
			welcome.Proto, contracthub.ProtoVersion)
	}
	client.logf("hello ok: hub=%s proto=v%d build=%s install=%s",
		welcome.Hub.Key(), welcome.Proto, orDefault(welcome.BuildID, "unknown"), hubwire.InstallID(opts.StateDir))
	return client, nil
}

// readLoop 是唯一的读者：命令帧进 inbound，回执帧按 id 交给等待方。
func (c *Conn) readLoop() {
	defer c.closeWithErr(ErrHubClosed)
	for {
		frame, err := c.reader.ReadFrame()
		if err != nil {
			c.closeWithErr(fmt.Errorf("%w: %v", ErrHubClosed, err))
			return
		}
		if frame.IsRequest() {
			select {
			case c.inbound <- frame:
			case <-c.done:
				return
			}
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
			continue
		}
		c.logf("收到无法关联的回执帧（id=%q）：可能是它已经超时", frame.ID)
	}
}

// Call 发一条命令并等它的回执。
func (c *Conn) Call(method string, params any, out any) error {
	c.mu.Lock()
	c.nextID++
	id := fmt.Sprintf("h%d", c.nextID)
	waiter := make(chan contracthub.Frame, 1)
	c.pending[id] = waiter
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		return err
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		c.closeWithErr(fmt.Errorf("%w: 写 %s 失败: %v", ErrHubClosed, method, err))
		return fmt.Errorf("boot: 写 %s 失败: %w", method, err)
	}
	timeout := time.NewTimer(c.callTimeout)
	defer timeout.Stop()
	select {
	case reply := <-waiter:
		if reply.Error != nil {
			return reply.Error
		}
		if out == nil {
			return nil
		}
		return reply.DecodeResult(out)
	case <-timeout.C:
		return fmt.Errorf("boot: %s 等回执超时（%s）", method, c.callTimeout)
	case <-c.done:
		return c.closedErr()
	}
}

// Notify 发一条不需要回执关联的帧（同一 Call 路径，便于错误可见）。
func (c *Conn) Notify(method string, params any) error { return c.Call(method, params, nil) }

// Respond 回答一条板发来的请求（host.invoke 的回执）。
//
// 写帧与 Call 共用一条连接，所以拿 c.mu——两条 goroutine 同时写会把帧字节交错，
// 对端读到的就是半条 JSON。
func (c *Conn) Respond(id string, result any) error {
	frame, err := contracthub.NewResultFrame(id, result)
	if err != nil {
		return fmt.Errorf("hostlink: 回执编码失败: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writer.WriteFrame(frame)
}

// RespondError 用错误帧回答一条板发来的请求（拒绝时不编造成功结果）。
func (c *Conn) RespondError(id, code, message, remedy string) error {
	if id == "" {
		return fmt.Errorf("hostlink: 错误回执需要请求 id")
	}
	protocol := &contracthub.ProtocolError{Code: code, Message: message}
	if remedy != "" {
		protocol.Remedy = remedy
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writer.WriteFrame(contracthub.NewErrorFrame(id, protocol))
}

// Inbound 返回板推来的命令帧（host.deliver/interrupt/drain/kill）。
func (c *Conn) Inbound() <-chan contracthub.Frame { return c.inbound }

// Done 在连接结束时关闭。
func (c *Conn) Done() <-chan struct{} { return c.done }

// Hello 返回握手回执里捕获的兼容矩阵事实。
func (c *Conn) Hello() HelloInfo { return c.hello }

// Err 返回连接结束原因（有错误给错误，否则 ErrHubClosed）。
func (c *Conn) Err() error { return c.closedErr() }

// Close 关闭连接（幂等）。
func (c *Conn) Close() error {
	c.closeWithErr(ErrHubClosed)
	return nil
}

// closedErr 返回连接结束原因（有错误给错误，否则 ErrHubClosed）。
func (c *Conn) closedErr() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if c.err != nil {
		return c.err
	}
	return ErrHubClosed
}

func (c *Conn) closeWithErr(err error) {
	c.mu.Lock()
	select {
	case <-c.done:
	default:
		c.errMu.Lock()
		if c.err == nil {
			c.err = err
		}
		c.errMu.Unlock()
		close(c.done)
	}
	c.mu.Unlock()
	if c.extra != nil {
		_ = c.extra.Close()
	}
	// 关底层连接不能等对端说话（Windows 上会永久挂住）。
	c.closeOnce.Do(func() {
		hubwire.CloseConnection(c.conn, c.pipeHandle, c.logf)
	})
}

func (c *Conn) logf(format string, args ...any) {
	if c.out == nil {
		return
	}
	if c.logPrefix != "" {
		format = "[" + c.logPrefix + "] " + format
	}
	fmt.Fprintf(c.out, format+"\n", args...)
}

// ProtocolErrorOf 把错误拆成协议码与文案（诊断与分支用）。
func ProtocolErrorOf(err error) (code, message string, ok bool) {
	var protocol *contracthub.ProtocolError
	if errors.As(err, &protocol) {
		return protocol.Code, protocol.Message, true
	}
	return "", err.Error(), false
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
