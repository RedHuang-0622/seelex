package server

import (
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// presence.go —— **承载可观测**（P0，不改行为）：`board.state` 的 `hosts[]` /
// `frontends[]` 两张登记表在传输层这一侧的**窄面**。
//
// 背景：M3 的 `wi-m3-server-narrow` 按 board-migration-plan.md §2.2 把这两张表的
// 状态与判据整块搬到了 `application/hub/units/boardunit`（`presence.go`）。判据、
// 两张表和那一把锁都在那个 unit 里，生产调用点一律直连 `s.presence.X(...)`。
//
// 本文件只保留 11 个**一条语句、零判据**的方法，理由只有一条：它们已经是既有判据
// （`server` 包内测试）直接调用的名字（`presence_test.go` / `board_shutdown_test.go` /
// `push_test.go` / `lease_test.go`）。改这些名字要动测试，而「搬家前后行为不变」
// 的口径里包含"既存判据一字不改"。
//
// 纪律（与 residency_facade.go、boot/mono_*_adapter.go 的 D20 同一条）：
// **谁在这些方法体里加第一个 `if`，谁就把判据复制成了第二份**——判据属于
// boardunit，这里只许转发。

// noteHostBound 转给 boardunit：记录"这个会话现在由这个进程承载"。
func (s *Server) noteHostBound(lease contracthub.Lease, now time.Time) {
	s.presence.NoteHostBound(lease, now)
}

// noteHostPhase 转给 boardunit：覆盖一次宿主自报的阶段。
func (s *Server) noteHostPhase(sessionID, phase string, pid int) {
	s.presence.NoteHostPhase(sessionID, phase, pid)
}

// noteHostDrained 转给 boardunit：把阶段钉成 drained。
func (s *Server) noteHostDrained(upid contracthub.UPID) { s.presence.NoteHostDrained(upid) }

// forgetHost 转给 boardunit：摘掉一个会话的宿主登记。
func (s *Server) forgetHost(sessionID string) { s.presence.ForgetHost(sessionID) }

// hostEntries 转给 boardunit：宿主登记的稳定快照（按 session_id 升序）。
func (s *Server) hostEntries() []contracthub.HostEntry { return s.presence.HostEntries() }

// attachFrontend 转给 boardunit：登记一个前端实例。
func (s *Server) attachFrontend(observation contracthub.Observation, pid int, buildID string, now time.Time) {
	s.presence.AttachFrontend(observation, pid, buildID, now)
}

// ackFrontend 转给 boardunit：把一次 ack 的钳制后游标落到登记表。
func (s *Server) ackFrontend(observerID string, cursors map[string]uint64) {
	s.presence.AckFrontend(observerID, cursors)
}

// forgetFrontend 转给 boardunit：摘掉一个前端实例。
func (s *Server) forgetFrontend(observerID string) { s.presence.ForgetFrontend(observerID) }

// frontendEntries 转给 boardunit：前端登记的稳定快照（按 observer_id 升序）。
func (s *Server) frontendEntries() []contracthub.FrontendEntry { return s.presence.FrontendEntries() }

// Frontends 是前端登记的只读快照（运维读面 / 判据用）。
func (s *Server) Frontends() []contracthub.FrontendEntry { return s.frontendEntries() }

// Hosts 是宿主登记的只读快照（运维读面 / 判据用）。
func (s *Server) Hosts() []contracthub.HostEntry { return s.hostEntries() }
