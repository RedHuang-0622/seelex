package server

// host_invoke.go —— 板 → 宿主的**单元调用隧道**（`host.invoke`，v8）。
//
// ## 为什么板需要这条通道
//
// 板今天没有执行面：`application/hub` 只有在册/租约/推送/收尾。105 个前端方法里有 89 个
// 要落到 owner，而 owner 在 sessiond 进程里。没有这条通道，就只能把 26–30 条方法表先铺开、
// 得到一批恒回 METHOD_NOT_IMPLEMENTED 的 handler（见 w1-contract-census §11 的实测）。
//
// ## 形状：请求 / 回执配对，不是单向投递
//
// 板对宿主原有的命令（deliver/interrupt/drain/kill）都是**单向**：写完就走，结果靠推送面
// 回来。invoke 不行——调用方要拿返回值。所以这里补一张 pending 表：
//
//	板 ──frame{id, method:"host.invoke", params:{method, params}}──▶ 宿主
//	板 ◀──────────────frame{id, result|error}──────────────────── 宿主
//
// 纪律：
//   - 只有**宿主连接**上的回执帧会被这里接走（`serveConn` 里先判 `hostOrigin`），
//     驱动连接上收到回执仍然按老规矩拒绝——两种连接的语义不混。
//   - 等不到回执就超时并删登记：宁可让调用方拿到"宿主没回答"，也不留一张永远等着的表。
//   - 回执里的 error 原样上抛，不翻译成空结果。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// DefaultHostInvokeTimeout 是一次 host.invoke 的默认等待上限。
//
// 取 15s：宿主侧 unit 方法多为读面/轻写面；超过这个时间还没回答，通常是宿主卡住或
// 连接半死，继续等只会把调用方的上下文一起拖住。
const DefaultHostInvokeTimeout = 15 * time.Second

// ErrHostNoReply 表示 host.invoke 已经发出，但宿主没有回执（超时）。
//
// 单独一个 sentinel 而不是一句拼出来的字符串：调用方（例如读面 `readFailure`）
// 要能把"宿主没回"与"宿主说它失败了"分成两种事实映射——前者可重试且指向宿主
// 进程，后者是宿主自己的结论，板子只转述。
var ErrHostNoReply = errors.New("hub: 宿主没有回答 host.invoke")

// hostCall 是一次"板已发出、等宿主回答"的登记。
type hostCall struct {
	reply chan contracthub.Frame
}

// registerHostCall 登记一次等待，返回取消函数。
func (s *Server) registerHostCall(id string) *hostCall {
	call := &hostCall{reply: make(chan contracthub.Frame, 1)}
	s.hostCallsMu.Lock()
	if s.hostCalls == nil {
		s.hostCalls = make(map[string]*hostCall)
	}
	s.hostCalls[id] = call
	s.hostCallsMu.Unlock()
	return call
}

// forgetHostCall 删掉登记（成功、失败、超时都要删，否则表会随调用次数增长）。
func (s *Server) forgetHostCall(id string) {
	s.hostCallsMu.Lock()
	delete(s.hostCalls, id)
	s.hostCallsMu.Unlock()
}

// resolveHostCall 把一条回执帧交给等它的调用方；没有对应登记返回 false。
func (s *Server) resolveHostCall(frame contracthub.Frame) bool {
	s.hostCallsMu.Lock()
	call := s.hostCalls[frame.ID]
	s.hostCallsMu.Unlock()
	if call == nil {
		return false
	}
	select {
	case call.reply <- frame:
	default:
		// 缓冲已有一帧（重复回执）：忽略后来的，别把调用方卡住。
	}
	return true
}

// InvokeHost 让宿主执行一个 unit 方法并取回结果。
//
// 未绑定宿主 → `ErrHostNotBound`；宿主没注册该方法 → 宿主回的 METHOD_NOT_IMPLEMENTED
// 原样上抛；超时 → 明确说"宿主没回答"而不是返回零值。
func (s *Server) InvokeHost(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	return s.invokeHost(ctx, sessionID, method, params, nil)
}

func (s *Server) invokeHost(
	ctx context.Context,
	sessionID, method string,
	params any,
	actor *contracthub.HostInvokeActor,
) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.ensureHostForInvoke(ctx, sessionID, method); err != nil {
		return nil, err
	}
	conn, _, ok := s.hostConn(sessionID)
	if !ok || conn == nil || conn.writer == nil {
		return nil, apphub.ErrHostNotBound
	}
	raw, err := encodeInvokeParams(params)
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("h%d", atomic.AddUint64(&s.hostCallSeq, 1))
	call := s.registerHostCall(id)
	defer s.forgetHostCall(id)

	timeout := s.opts.HostInvokeTimeout
	if timeout <= 0 {
		timeout = DefaultHostInvokeTimeout
		if method == apphub.UnitMethodPromptOptimize {
			timeout = 60 * time.Second
		}
	}
	hostTimeout := timeout - 500*time.Millisecond
	if hostTimeout <= 0 {
		hostTimeout = timeout
	}
	frame, err := contracthub.NewRequestFrame(id, contracthub.MethodHostInvoke,
		contracthub.HostInvokeParams{
			Method: method, Params: raw, Actor: actor, TimeoutMS: hostTimeout.Milliseconds(),
		})
	if err != nil {
		return nil, err
	}
	// FrameWriter 内部自带写锁（contract/hub/frame.go），多 goroutine 写同一连接是安全的。
	writeErr := conn.writer.WriteFrame(frame)
	if writeErr != nil {
		s.dropHost(conn)
		return nil, fmt.Errorf("hub: 往会话 %q 的宿主写 host.invoke(%s) 失败: %w", sessionID, method, writeErr)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case reply := <-call.reply:
		if reply.Error != nil {
			return nil, reply.Error
		}
		// 结果帧的 result 就是 handler 返回值的 JSON，直接透传（见 contract/hub/invoke.go）。
		return json.RawMessage(reply.Result), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("%w（%s 等会话 %q 的回执超时 %s）", ErrHostNoReply, method, sessionID, timeout)
	}
}

// ensureHostForInvoke is the single activation gate for driver-facing owner
// calls. Reads, chat admission and hot loads all pass here before touching the
// host connection: an indexed session is not assumed to have a live sessiond.
//
// 判据顺序与 Wake 一致：先问索引（"有没有这个会话"），再看能不能拉起
// （"宿主不可达"）。这里不提前用 Launcher 判空短路——那会把"会话 ID 写错"
// 报成"宿主不可达"，把排查引向进程方向。已绑定 Dot 的 master 允许在索引
// 缺行时由 Wake 按绑定补建派生行（见 healBoundDotMasterIndex）。
func (s *Server) ensureHostForInvoke(ctx context.Context, sessionID, method string) error {
	if _, _, bound := s.hostConn(sessionID); bound {
		return nil
	}
	if strings.TrimSpace(sessionID) == "" {
		return apphub.ErrHostNotBound
	}
	_, err := s.Wake(ctx, sessionID, "host.invoke:"+method)
	return err
}

func hostUnavailableError(err error) bool {
	return errors.Is(err, apphub.ErrHostNotBound) ||
		errors.Is(err, ErrNoLauncher) ||
		errors.Is(err, ErrLaunchFailed) ||
		errors.Is(err, ErrWakeTimeout) ||
		errors.Is(err, ErrHostNoReply)
}

// encodeInvokeParams 把调用方给的字面参数编成一段 JSON；nil 表示无参。
func encodeInvokeParams(params any) ([]byte, error) {
	if params == nil {
		var noParams []byte // nil 表示无参
		return noParams, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("hub: host.invoke 参数编码失败: %w", err)
	}
	return raw, nil
}
