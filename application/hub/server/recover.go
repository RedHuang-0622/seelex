package server

import (
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件只保留 hub 侧的接管观察记录。会话恢复的唯一写者是拿到写权后的
// sessiond：它读取本机 in-flight 标记，先本地落盘 interrupted，再走 live lane。
// hub 不再读取旧 journal 判定 open turn，也不替宿主补写会话事实。

// takeoverRecord 是一次接管的事实（测试与运维读面：判据 1/2 的证据）。
type takeoverRecord struct {
	SessionID       string    `json:"session_id"`
	PreviousEpoch   uint64    `json:"previous_epoch"`
	NewEpoch        uint64    `json:"new_epoch"`
	PreviousPID     int       `json:"previous_pid,omitempty"`
	PreviousExpires time.Time `json:"previous_expires_at,omitempty"`
	// RevokedTargets 是收到 `host.lease_revoked` 的连接数（0 = 旧宿主已经死了，
	// 路由表里没有收件人；日志会解释"为什么不需要推"）。
	RevokedTargets int       `json:"revoked_targets"`
	Interrupted    []string  `json:"interrupted_turns,omitempty"`
	At             time.Time `json:"at"`
	// Note 是"这次接管为什么没补写/补写失败"的人话说明（空 = 一切正常）。
	Note string `json:"note,omitempty"`
}

// noteTakeover 记录一次写者更换，并解释恢复职责已经下移到 sessiond。
func (s *Server) noteTakeover(
	lease contracthub.Lease,
	previous contracthub.Lease,
	revoked int,
) takeoverRecord {
	now := s.opts.Now().UTC()
	label := s.recoveryLabel(previous, lease)
	record := takeoverRecord{
		SessionID:       lease.SessionID,
		PreviousEpoch:   previous.Epoch,
		NewEpoch:        lease.Epoch,
		PreviousPID:     previous.UPID.PID,
		PreviousExpires: previous.ExpiresAt.UTC(),
		RevokedTargets:  revoked,
		At:              now,
		Note:            "会话恢复由新 sessiond 读取本机 in-flight 标记完成；hub 不读旧 journal、不补写会话事实",
	}
	s.logf(label+" session=%s：epoch %d → %d；%s；%s",
		record.SessionID, record.PreviousEpoch, record.NewEpoch, record.Note, s.revokeNote(revoked))
	s.recordTakeover(record)
	return record
}

// revokeNote 解释"这一版承租有没有向旧持有者推过 host.lease_revoked"。
//
// 判据 1 明确允许"旧宿主没收到 lease_revoked"（它已经死了），但要求**日志能解释
// 为什么不需要**：答案不是"忘了推"，而是路由表里没有收件人（连接随进程一起消失），
// 而旧写权由 epoch fencing 兜底（它若复活，任何写都会 EPOCH_STALE）。
func (s *Server) revokeNote(revoked int) string {
	if revoked > 0 {
		return fmt.Sprintf("已向 %d 条旧连接推 host.lease_revoked", revoked)
	}
	return "未推 host.lease_revoked：旧宿主的连接已随进程消失，路由表里没有收件人（不需要推）；旧写权由 epoch fencing 兜底"
}

// recordTakeover 追加一条**接管**记录（派生观察面，不进任何判定）。
//
// 只记真的换了写者的那一次（上一任期号 +1）：首次注册与幂等续约也跑同一条
// 恢复扫描（幂等、无副作用），但它们不是"接管"，混进同一个读面只会让判据 1
// 的"两个 epoch 值"变成一堆噪声。
func (s *Server) recordTakeover(record takeoverRecord) {
	if record.PreviousEpoch == 0 || record.NewEpoch != record.PreviousEpoch+1 {
		return
	}
	s.turnMu.Lock()
	s.takeovers = append(s.takeovers, record)
	s.turnMu.Unlock()
}

// recoveryLabel 给日志挑一个准确的说法：接管 / 首次注册 / 幂等续约。
//
// 三者在代码路径上是同一条（都要扫一遍时间线），但在运维眼里是三件事：
// 把首次注册说成"接管"会让日志里凭空多出一堆崩溃现场。
func (s *Server) recoveryLabel(previous contracthub.Lease, granted contracthub.Lease) string {
	if takeoverWasTakenOver(previous, granted) {
		return "接管"
	}
	if previous.Epoch == 0 {
		return "首次注册"
	}
	return "幂等续约"
}

// Takeovers 返回接管记录副本（测试与运维读面）。
func (s *Server) Takeovers() []takeoverRecord {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	out := make([]takeoverRecord, len(s.takeovers))
	copy(out, s.takeovers)
	return out
}

// takeoverWasTakenOver 判断一次授予是否**换了一任**（而不是首次注册或幂等续约）。
//
// 判据只看两个数：上一次的 epoch（> 0）与这一次拿到的是不是它 +1。上一次的
// 读数以 store 的 Current 为主；断连已释放租约时由持久索引行兜底（见
// previousHostReadout）。这不是"猜有没有崩溃"：崩溃的判据仍然是租约到期；
// 本函数只决定日志该怎么写、以及要不要把"接管"这个结论交给宿主。
func takeoverWasTakenOver(previous contracthub.Lease, granted contracthub.Lease) bool {
	return previous.Epoch > 0 && granted.Epoch == previous.Epoch+1
}
