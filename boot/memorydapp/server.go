package memorydapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// 本地错误码（与 hub 线协议 ProtocolError 结构对齐）。
const (
	LocalCodeBadFrame      = "BAD_FRAME"
	LocalCodeInternalError = "INTERNAL_ERROR"
)

// Server 是 seelex-memoryd 的核心服务对象：
//   - 同时提供进程内直调方法（供 boot/hubapp 与单测直接消费）与
//     基于 contract/hub JSONL 帧协议的 net.Listener RPC 传输面；
//   - RPC 分发扁平直接，不引入多余中间转发层。
type Server struct {
	dataRoot        string
	ledger          consolidate.LedgerPort
	queues          *consolidate.QueueManager
	l2Queue         *consolidate.GlobalFIFOQueue
	consolidator    *consolidate.Consolidator
	dotConsolidator *consolidate.DotConsolidator
	jurisdiction    consolidate.JurisdictionChecker

	mu           sync.Mutex
	listener     net.Listener
	conns        map[net.Conn]struct{}
	connWG       sync.WaitGroup
	started      bool
	closed       bool
	shutdownOnce sync.Once
}

// Start 启动后台 L2 FIFO 消费协程（幂等；Serve 也会自动调用）。
func (s *Server) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started || s.closed {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	if s.l2Queue != nil {
		s.l2Queue.Start(ctx)
	}
}

// Addr 返回当前监听地址；未调用 Serve 时返回 nil。
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	ln := s.listener
	s.mu.Unlock()
	if ln == nil {
		return nil
	}
	return ln.Addr()
}

// DrainL2 等待 L2 Global FIFO 队列排空当前所有已入队升格候选。
func (s *Server) DrainL2(ctx context.Context) error {
	if s.l2Queue == nil {
		return nil
	}
	return s.l2Queue.Drain(ctx)
}

// Enqueue 将异步记忆收敛任务路由至对应分区优先队列：
//   - project 作用域 → project:<pid> 队列（提交后自动并行扇出 L2 ∥ Dot）；
//   - dot 作用域 → dot:<dot_id> 队列（支持 dot_chat 与 managed_worker 双源串行收敛）。
func (s *Server) Enqueue(_ context.Context, req hub.MemoryEnqueueRequest) (hub.MemoryEnqueueResponse, error) {
	if err := req.Validate(); err != nil {
		return hub.MemoryEnqueueResponse{}, err
	}
	scope, err := memory.NormalizeScope(req.Scope)
	if err != nil {
		return hub.MemoryEnqueueResponse{}, err
	}

	baseDir := strings.TrimSpace(req.BaseDir)
	switch scope {
	case memory.ScopeProject:
		if strings.TrimSpace(req.ProjectID) == "" {
			return hub.MemoryEnqueueResponse{}, errors.New("memorydapp: memory.enqueue for project scope requires project_id")
		}
	case memory.ScopeDot:
		if strings.TrimSpace(req.DotID) == "" {
			return hub.MemoryEnqueueResponse{}, errors.New("memorydapp: memory.enqueue for dot scope requires dot_id")
		}
		if baseDir == "" && s.dataRoot != "" {
			baseDir = memory.DotBaseDir(s.dataRoot, req.DotID)
		}
	case memory.ScopeGlobal:
		return hub.MemoryEnqueueResponse{}, errors.New("memorydapp: global scope is fed automatically via L1 promotion fan-out")
	}

	task := consolidate.ConsolidationTask{
		ProjectID:        strings.TrimSpace(req.ProjectID),
		BaseDir:          baseDir,
		Scope:            scope,
		DotID:            strings.TrimSpace(req.DotID),
		SessionID:        strings.TrimSpace(req.SessionID),
		RightLine:        req.RightLine,
		TokenEstimate:    req.TokenEstimate,
		ExpireAt:         req.ExpireAt,
		DeltaText:        req.DeltaText,
		ReplaySnapshot:   req.ReplaySnapshot,
		SourceKind:       req.SourceKind,
		WorkerDeliveries: req.WorkerDeliveries,
	}

	queueKey, coalesced, depth := s.queues.Enqueue(task)
	return hub.MemoryEnqueueResponse{
		Accepted:   true,
		Coalesced:  coalesced,
		QueueKey:   queueKey,
		QueueDepth: depth,
	}, nil
}

// Status 返回当前队列深度、并发槽占用、暂停域与 L2 MinHash 去重统计；支持按域/项目/Dot 过滤。
func (s *Server) Status(_ context.Context, req hub.MemoryStatusRequest) (hub.MemoryStatusResponse, error) {
	st := s.queues.Status()

	filterKey, hasFilter := statusFilterKey(req)
	if hasFilter {
		filteredQueues := make([]dto.MemoryQueueDepth, 0, len(st.Queues))
		for _, q := range st.Queues {
			if matchesScopeFilter(q.QueueKey, filterKey) {
				filteredQueues = append(filteredQueues, q)
			}
		}
		filteredPaused := make([]string, 0, len(st.PausedScopes))
		for _, p := range st.PausedScopes {
			if matchesScopeFilter(p, filterKey) {
				filteredPaused = append(filteredPaused, p)
			}
		}
		st.Queues = filteredQueues
		st.PausedScopes = filteredPaused
	}

	return hub.MemoryStatusResponse{Status: st}, nil
}

// Rollback 按 consolidation_id 整批回滚指定作用域账本，并返回恢复/移除计数与渲染件字节数。
func (s *Server) Rollback(ctx context.Context, req hub.MemoryRollbackRequest) (hub.MemoryRollbackResponse, error) {
	if err := req.Validate(); err != nil {
		return hub.MemoryRollbackResponse{}, err
	}
	scope, err := memory.NormalizeScope(req.Scope)
	if err != nil {
		return hub.MemoryRollbackResponse{}, err
	}
	baseDir, err := s.resolveBaseDir(scope, req.BaseDir, req.DotID)
	if err != nil {
		return hub.MemoryRollbackResponse{}, err
	}

	receipt, err := s.ledger.RollbackConsolidation(ctx, baseDir, scope, req.ConsolidationID)
	if err != nil {
		return hub.MemoryRollbackResponse{}, err
	}

	restored, removed := 0, 0
	if len(receipt.RolledBackIDs) > 0 {
		state, _, loadErr := s.ledger.LoadWithIndex(baseDir, scope)
		if loadErr == nil {
			present := make(map[string]struct{}, len(state.Entries))
			for _, e := range state.Entries {
				present[e.ID] = struct{}{}
			}
			for _, id := range receipt.RolledBackIDs {
				if _, ok := present[id]; ok {
					restored++
				} else {
					removed++
				}
			}
		} else {
			restored = len(receipt.RolledBackIDs)
		}
	}

	return hub.MemoryRollbackResponse{
		ConsolidationID: receipt.ConsolidationID,
		Scope:           receipt.Scope,
		Restored:        restored,
		Removed:         removed,
		MarkdownBytes:   receipt.Bytes,
	}, nil
}

// Pause 暂停指定分区队列的出队调度（队内允许继续缓冲入队）。
func (s *Server) Pause(_ context.Context, req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error) {
	scopeKey, err := validatePauseScopeKey(req)
	if err != nil {
		return hub.MemoryPauseResponse{}, err
	}
	s.queues.Pause(scopeKey)
	return hub.MemoryPauseResponse{
		ScopeKey: scopeKey,
		Paused:   true,
	}, nil
}

// Resume 恢复指定分区队列的出队调度。
func (s *Server) Resume(_ context.Context, req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error) {
	scopeKey, err := validatePauseScopeKey(req)
	if err != nil {
		return hub.MemoryPauseResponse{}, err
	}
	s.queues.Resume(scopeKey)
	return hub.MemoryPauseResponse{
		ScopeKey: scopeKey,
		Paused:   false,
	}, nil
}

// Serve 在给定 net.Listener 上接受连接并处理 contract/hub JSONL 帧 RPC 请求。
func (s *Server) Serve(ln net.Listener) error {
	if ln == nil {
		return errors.New("memorydapp: listener must not be nil")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.listener = ln
	s.mu.Unlock()

	s.Start(context.Background())

	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.isClosed() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("memorydapp: accept: %w", err)
		}

		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return nil
		}
		s.conns[conn] = struct{}{}
		s.connWG.Add(1)
		s.mu.Unlock()

		go s.serveConn(conn)
	}
}

// Shutdown 优雅关闭服务：停止接受新连接、关闭活跃连接、排空并关闭分区队列与 L2 FIFO 队列。
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}

	var firstErr error
	s.shutdownOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		ln := s.listener
		s.listener = nil
		conns := make([]net.Conn, 0, len(s.conns))
		for c := range s.conns {
			conns = append(conns, c)
		}
		s.mu.Unlock()

		if ln != nil {
			if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) && firstErr == nil {
				firstErr = err
			}
		}
		for _, c := range conns {
			_ = c.Close()
		}

		connDone := make(chan struct{})
		go func() {
			s.connWG.Wait()
			close(connDone)
		}()
		select {
		case <-connDone:
		case <-ctx.Done():
			if firstErr == nil {
				firstErr = fmt.Errorf("memorydapp: wait connections: %w", ctx.Err())
			}
		}

		if s.queues != nil {
			if err := s.queues.Shutdown(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if s.l2Queue != nil {
			if err := s.l2Queue.Drain(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
			if err := s.l2Queue.Stop(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	})
	return firstErr
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *Server) serveConn(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
		s.connWG.Done()
	}()

	reader := hub.NewFrameReader(conn)
	writer := hub.NewFrameWriter(conn)

	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || s.isClosed() {
				return
			}
			var uerr *hub.UnknownMethodError
			switch {
			case errors.As(err, &uerr):
				_ = writer.WriteFrame(hub.NewErrorFrame("", uerr.ProtocolError()))
			case errors.Is(err, hub.ErrVersionMismatch):
				_ = writer.WriteFrame(hub.NewErrorFrame("", hub.NewProtocolError(hub.ErrCodeVersionUnsupported, err.Error())))
			default:
				_ = writer.WriteFrame(hub.NewErrorFrame("", &hub.ProtocolError{
					Code:    LocalCodeBadFrame,
					Message: err.Error(),
				}))
			}
			continue
		}

		respFrame := s.dispatchFrame(context.Background(), frame)
		if err := writer.WriteFrame(respFrame); err != nil {
			return
		}
	}
}

func (s *Server) dispatchFrame(ctx context.Context, frame hub.Frame) hub.Frame {
	var (
		result any
		err    error
	)

	switch frame.Method {
	case hub.MethodMemoryEnqueue:
		var req hub.MemoryEnqueueRequest
		if decErr := frame.DecodeParams(&req); decErr != nil {
			return badFrameError(frame.ID, decErr)
		}
		result, err = s.Enqueue(ctx, req)

	case hub.MethodMemoryStatus:
		var req hub.MemoryStatusRequest
		if len(frame.Params) > 0 {
			if decErr := frame.DecodeParams(&req); decErr != nil && !errors.Is(decErr, hub.ErrNilParams) {
				return badFrameError(frame.ID, decErr)
			}
		}
		result, err = s.Status(ctx, req)

	case hub.MethodMemoryRollback:
		var req hub.MemoryRollbackRequest
		if decErr := frame.DecodeParams(&req); decErr != nil {
			return badFrameError(frame.ID, decErr)
		}
		result, err = s.Rollback(ctx, req)

	case hub.MethodMemoryPause:
		var req hub.MemoryPauseRequest
		if decErr := frame.DecodeParams(&req); decErr != nil {
			return badFrameError(frame.ID, decErr)
		}
		result, err = s.Pause(ctx, req)

	case hub.MethodMemoryResume:
		var req hub.MemoryPauseRequest
		if decErr := frame.DecodeParams(&req); decErr != nil {
			return badFrameError(frame.ID, decErr)
		}
		result, err = s.Resume(ctx, req)

	default:
		return hub.NewErrorFrame(frame.ID, hub.NewUnknownMethodError(frame.Method))
	}

	if err != nil {
		return hub.NewErrorFrame(frame.ID, &hub.ProtocolError{
			Code:    LocalCodeInternalError,
			Message: err.Error(),
		})
	}
	out, encErr := hub.NewResultFrame(frame.ID, result)
	if encErr != nil {
		return hub.NewErrorFrame(frame.ID, &hub.ProtocolError{
			Code:    LocalCodeInternalError,
			Message: encErr.Error(),
		})
	}
	return out
}

func badFrameError(id string, err error) hub.Frame {
	return hub.NewErrorFrame(id, &hub.ProtocolError{
		Code:    LocalCodeBadFrame,
		Message: err.Error(),
	})
}

func (s *Server) resolveBaseDir(scope, reqBaseDir, dotID string) (string, error) {
	if base := strings.TrimSpace(reqBaseDir); base != "" {
		return base, nil
	}
	switch scope {
	case memory.ScopeGlobal:
		if s.dataRoot != "" {
			return s.dataRoot, nil
		}
	case memory.ScopeDot:
		if s.dataRoot != "" && strings.TrimSpace(dotID) != "" {
			return memory.DotBaseDir(s.dataRoot, dotID), nil
		}
	}
	return "", fmt.Errorf("memorydapp: base_dir is required for scope %q", scope)
}

func validatePauseScopeKey(req hub.MemoryPauseRequest) (string, error) {
	if err := req.Validate(); err != nil {
		return "", err
	}
	scope, err := memory.NormalizeScope(req.Scope)
	if err != nil {
		return "", err
	}
	switch scope {
	case memory.ScopeProject:
		if strings.TrimSpace(req.ProjectID) == "" {
			return "", errors.New("memorydapp: project_id is required for project scope pause/resume")
		}
	case memory.ScopeDot:
		if strings.TrimSpace(req.DotID) == "" {
			return "", errors.New("memorydapp: dot_id is required for dot scope pause/resume")
		}
	}
	return consolidate.QueueKey(scope, req.ProjectID, req.DotID), nil
}

func statusFilterKey(req hub.MemoryStatusRequest) (string, bool) {
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	pid := strings.TrimSpace(req.ProjectID)
	did := strings.TrimSpace(req.DotID)
	if scope == "" && pid == "" && did == "" {
		return "", false
	}
	switch {
	case scope == memory.ScopeDot && did != "":
		return "dot:" + did, true
	case scope == memory.ScopeProject && pid != "":
		return "project:" + pid, true
	case scope == memory.ScopeDot:
		return "dot:", true
	case scope == memory.ScopeProject:
		return "project:", true
	case scope == memory.ScopeGlobal:
		return "global", true
	case pid != "":
		return "project:" + pid, true
	case did != "":
		return "dot:" + did, true
	default:
		return "", false
	}
}

func matchesScopeFilter(queueKey, filter string) bool {
	if strings.HasSuffix(filter, ":") {
		return strings.HasPrefix(queueKey, filter)
	}
	return queueKey == filter
}

// Client 是与 seelex-memoryd 通信的轻量 JSONL 帧 RPC 客户端（供 hub 与端到端测试使用）。
type Client struct {
	mu     sync.Mutex
	conn   net.Conn
	reader *hub.FrameReader
	writer *hub.FrameWriter
	nextID uint64
}

// Dial 连接运行中的 seelex-memoryd（支持环回 TCP 或 unix:// 路径）。
func Dial(addr string) (*Client, error) {
	network, target := parseNetworkAddr(addr)
	conn, err := net.DialTimeout(network, target, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("memorydapp: dial %s: %w", addr, err)
	}
	return &Client{
		conn:   conn,
		reader: hub.NewFrameReader(conn),
		writer: hub.NewFrameWriter(conn),
	}, nil
}

// Close 关闭底层连接。
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Enqueue 调用 memory.enqueue RPC。
func (c *Client) Enqueue(req hub.MemoryEnqueueRequest) (hub.MemoryEnqueueResponse, error) {
	var resp hub.MemoryEnqueueResponse
	err := c.call(hub.MethodMemoryEnqueue, req, &resp)
	return resp, err
}

// Status 调用 memory.status RPC。
func (c *Client) Status(req hub.MemoryStatusRequest) (hub.MemoryStatusResponse, error) {
	var resp hub.MemoryStatusResponse
	err := c.call(hub.MethodMemoryStatus, req, &resp)
	return resp, err
}

// Rollback 调用 memory.rollback RPC。
func (c *Client) Rollback(req hub.MemoryRollbackRequest) (hub.MemoryRollbackResponse, error) {
	var resp hub.MemoryRollbackResponse
	err := c.call(hub.MethodMemoryRollback, req, &resp)
	return resp, err
}

// Pause 调用 memory.pause RPC。
func (c *Client) Pause(req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error) {
	var resp hub.MemoryPauseResponse
	err := c.call(hub.MethodMemoryPause, req, &resp)
	return resp, err
}

// Resume 调用 memory.resume RPC。
func (c *Client) Resume(req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error) {
	var resp hub.MemoryPauseResponse
	err := c.call(hub.MethodMemoryResume, req, &resp)
	return resp, err
}

func (c *Client) call(method string, params, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.nextID++
	id := fmt.Sprintf("m-%d", c.nextID)
	reqFrame, err := hub.NewRequestFrame(id, method, params)
	if err != nil {
		return err
	}
	if err := c.writer.WriteFrame(reqFrame); err != nil {
		return err
	}
	respFrame, err := c.reader.ReadFrame()
	if err != nil {
		return err
	}
	if respFrame.Failed() {
		return respFrame.Error
	}
	if out != nil {
		if err := respFrame.DecodeResult(out); err != nil {
			return err
		}
	}
	return nil
}
