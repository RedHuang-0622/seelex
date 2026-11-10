package server

// board_shutdown.go —— P2 的**板级收工**：驱动说"整台机器收工"，板负责把它翻成
// 逐宿主的收尾，并在收完之后（且 `--exit-when-drained`）让进程自己退出。
//
// 三道纪律（判据直接测它们）：
//  1. **回执不等收尾**：受理即回 `{accepted, hosts[], mode}`。等收完再回，驱动会
//     卡在一条 RPC 上——而托盘"退出"必须立刻让人看到反应（主文档 §8.6）。
//  2. **归属解析只走 `sendHostFrame`**：板不在这里自建"会话 → 进程"的第二张表
//     （那张表只有 `hostConn`/`sendHostFrame` 一处，见 hostlink.go 的注记）。
//  3. **幂等**：收尾中再收到一次，照旧回 accepted + 当前在册宿主，不重复下发。
//
// 超时分支是**兜底**而不是"另一条正常路径"：8s 之后还在的宿主一律 `host.kill`，
// 并留下一条 `shutdown.killed` 的板级事件——"被兜底杀掉"必须可查，否则人只会看到
// 宿主莫名其妙消失。

import (
	"context"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 板级收工的本地拒绝码（不在 13 个协议错误码内）。
//
// 形状不对（mode 不在词表 / 参数不可解析）**复用**既有码：
// `CAPABILITY_MISSING` + remedy（见 §6 K5：收尾中收到新命令也要能说清"正在退出"），
// 所以这里**不新增**协议错误码——`errors.go` 仍是 13 个。
const LocalCodeShutdownRejected = "SHUTDOWN_REJECTED"

// handleBoardShutdown 是 `board.shutdown`（驱动 → 板，v7）。
func handleBoardShutdown(_ context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.BoardShutdownParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "board.shutdown 参数无法解析: "+err.Error(),
			`参数形如 {"mode":"drain|force","timeout_ms":8000}`)
	}
	normalized, ok := params.Normalized()
	if !ok {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"board.shutdown 的 mode="+params.Mode+" 不在词表内",
			"只接受 drain（先让宿主收尾，超时才强杀）| force（直接强杀）；留空等于 drain")
	}
	result := s.beginBoardShutdown(normalized, conn)
	return &result, nil
}

// RequestBoardShutdown is the in-process lifecycle entry used by the hub-owned
// tray. It shares the exact admission and drain sequence with board.shutdown;
// only the frame decoding differs.
func (s *Server) RequestBoardShutdown(params contracthub.BoardShutdownParams) (contracthub.BoardShutdownResult, error) {
	normalized, ok := params.Normalized()
	if !ok {
		return contracthub.BoardShutdownResult{}, fmt.Errorf("unsupported shutdown mode %q", params.Mode)
	}
	return s.beginBoardShutdown(normalized, nil), nil
}

func (s *Server) beginBoardShutdown(normalized contracthub.BoardShutdownParams, caller *connState) contracthub.BoardShutdownResult {
	s.shutdownMu.Lock()
	hosts := s.liveSessionIDs()
	if s.draining {
		// 幂等：第二次点"退出"不再下发第二套收尾（那会让同一批宿主收到两遍 drain）。
		s.shutdownMu.Unlock()
		s.logf("board.shutdown 重复受理（已在收尾）：%d 个在册宿主", len(hosts))
		return contracthub.BoardShutdownResult{Accepted: true, Hosts: hosts, Mode: normalized.Mode}
	}
	s.draining = true
	s.shutdownMu.Unlock()

	s.logf("board.shutdown：mode=%s timeout=%dms 在册宿主=%v", normalized.Mode, normalized.TimeoutMS, hosts)
	// 逐宿主下发（mode=force 直接 kill）。写失败只记日志：收尾不会因为
	// "某个宿主已经不在了"而中止——awaitDrained 会按在册清零收口。
	for _, sessionID := range hosts {
		if normalized.Mode == contracthub.ShutdownModeForce {
			if err := s.KillHost(sessionID, "board.shutdown: force"); err != nil {
				s.logf("board.shutdown：force 收尾 session=%s 下发失败: %v", sessionID, err)
			}
			continue
		}
		if err := s.DrainHost(sessionID, int64(normalized.TimeoutMS)); err != nil {
			s.logf("board.shutdown：drain session=%s 下发失败: %v", sessionID, err)
		}
	}
	if normalized.Wait {
		// 显式同步屏障：只等 sessiond 收完；frontend/hub 的退出由各自生命周期负责。
		s.awaitDrained(hosts, normalized.TimeoutMS, caller)
	} else {
		// 默认异步收口：回执不等它。
		go s.awaitDrained(hosts, normalized.TimeoutMS, nil)
	}
	return contracthub.BoardShutdownResult{Accepted: true, Hosts: hosts, Mode: normalized.Mode}
}

// awaitDrained 等到在册宿主清零；到点还没清零的，一律 `host.kill` 并留痕。
func (s *Server) awaitDrained(hosts []string, timeoutMS int, caller *connState) {
	timeout := time.Duration(timeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Duration(contracthub.DefaultShutdownTimeoutMS) * time.Millisecond
	}
	deadline := time.After(timeout)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			remaining := s.liveSessionIDs()
			for _, sessionID := range remaining {
				// 兜底：到点还在的宿主强杀。这一步是"级联有界"的唯一保证。
				if err := s.KillHost(sessionID, "board.shutdown: 超时兜底"); err != nil {
					s.logf("board.shutdown：兜底 kill session=%s 下发失败: %v", sessionID, err)
				}
				// 留痕：一条板级事件 + 一张 failed 记录（谁被兜底杀了、为什么）。
				s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
					"kind": "shutdown.killed", "session_id": sessionID,
					"reason": "board.shutdown 超时（drain 未在预算内完成）",
				})
				s.recordShutdownKill(sessionID, timeout)
			}
			s.logf("board.shutdown：到点（%s），兜底 kill 了 %d 个宿主", timeout, len(remaining))
			// The timeout branch is still a completed shutdown attempt. Announce
			// quiescence so --exit-when-drained can terminate the hub even when a
			// host never deregisters after the forced kill.
			s.markHostsDrained()
			s.closeAllManagedFrontends("board.shutdown: 超时兜底", caller)
			return
		case <-tick.C:
			if len(s.liveSessionIDs()) == 0 {
				s.logf("board.shutdown：全部宿主已收尾（%d 个）", len(hosts))
				s.markHostsDrained()
				s.closeAllManagedFrontends("board.shutdown", caller)
				return
			}
		}
	}
}

func (s *Server) attachDriverConn(conn *connState, hello helloParams) {
	if s == nil || conn == nil {
		return
	}
	s.shutdownMu.Lock()
	if !conn.driverCounted && isFrontendKind(hello.Kind) {
		conn.driverCounted = true
		conn.frontendID = hello.DriverID
		conn.frontendPID = hello.PID
		conn.frontendKind = hello.Kind
		s.driverConns++
		s.frontends[conn] = frontendBinding{
			FrontendID: hello.DriverID, PID: hello.PID, Kind: hello.Kind,
		}
	}
	s.shutdownMu.Unlock()
}

func (s *Server) markDriverAsHostConn(conn *connState) {
	if s == nil || conn == nil {
		return
	}
	s.shutdownMu.Lock()
	if conn.driverCounted {
		conn.driverCounted = false
		if s.driverConns > 0 {
			s.driverConns--
		}
	}
	delete(s.frontends, conn)
	s.signalDrainedAllLocked()
	s.shutdownMu.Unlock()
}

func (s *Server) detachDriverConn(conn *connState) {
	if s == nil || conn == nil {
		return
	}
	wasFrontend := conn.frontendKind != ""
	s.shutdownMu.Lock()
	if conn.driverCounted {
		conn.driverCounted = false
		if s.driverConns > 0 {
			s.driverConns--
		}
	}
	delete(s.frontends, conn)
	s.signalDrainedAllLocked()
	s.shutdownMu.Unlock()
	if wasFrontend {
		s.signalIdleHub()
	}
}

func (s *Server) markHostsDrained() {
	s.shutdownMu.Lock()
	s.hostsDrained = true
	s.signalDrainedAllLocked()
	s.shutdownMu.Unlock()
}

// recordShutdownKill 记一条"被兜底杀掉"的事实（运维读面与判据的证据）。
func (s *Server) recordShutdownKill(sessionID string, waited time.Duration) {
	s.turnMu.Lock()
	s.shutdownKills = append(s.shutdownKills, shutdownKill{
		SessionID: sessionID, Reason: "drain 超时，被兜底 kill", Waited: waited, At: s.opts.Now().UTC(),
	})
	s.turnMu.Unlock()
}

// shutdownKill 是一条兜底强杀记录。
type shutdownKill struct {
	SessionID string
	Reason    string
	Waited    time.Duration
	At        time.Time
}

// ShutdownKills 返回兜底强杀记录（副本；判据 R4 从这里取"记录里写明了兜底"）。
func (s *Server) ShutdownKills() []shutdownKill {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	out := make([]shutdownKill, len(s.shutdownKills))
	copy(out, s.shutdownKills)
	return out
}

// signalDrainedAllLocked announces the explicit board.shutdown quiescence:
// sessiond hosts are gone and every frontend has closed its hub connection.
// The caller holds shutdownMu.
func (s *Server) signalDrainedAllLocked() {
	if !s.hostsDrained {
		return
	}
	s.closeDrainedAllLocked()
}

// closeDrainedAllLocked is the single channel-close implementation shared by
// explicit board.shutdown and the idle-hub lifecycle path.
func (s *Server) closeDrainedAllLocked() {
	if s.driverConns > 0 {
		return
	}
	channel := s.drainedAll
	if channel == nil {
		return
	}
	s.drainedOnce.Do(func() { close(channel) })
}

// signalIdleHub closes a hub that has no frontend and no live sessiond. This is
// the escape hatch for closing the last frontend: without it, the hub remains
// running with no control surface and can only be stopped by killing the
// process. A hub with any live host stays up so that running sessions keep
// their router and a later frontend can reattach.
func (s *Server) signalIdleHub() {
	if s == nil || len(s.liveSessionIDs()) > 0 {
		return
	}
	s.shutdownMu.Lock()
	defer s.shutdownMu.Unlock()
	if s.driverConns != 0 || len(s.frontends) != 0 {
		return
	}
	s.closeDrainedAllLocked()
}

// Drained returns the quiescence signal used by --exit-when-drained. It closes
// after an explicit board.shutdown or after the last frontend leaves an idle
// hub with no registered sessiond.
func (s *Server) Drained() <-chan struct{} { return s.drainedAll }

// Draining 报告本板是否处于收尾中（K5：收尾期间新命令要显式回"正在退出"）。
func (s *Server) Draining() bool {
	s.shutdownMu.Lock()
	defer s.shutdownMu.Unlock()
	return s.draining
}
