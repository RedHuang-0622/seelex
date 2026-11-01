package server

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**崩溃接管**（wi-p2-recover）：新宿主拿到 epoch+1 的那一刻，把上一任
// 留在时间线上的"没有结局的回合"补成 `turn.interrupted`。
//
// 分工（为什么由板做，而不是新宿主自己做）：
//   - 判据"崩溃检测"只有一条 —— 租约到期（D28 的 30s），不看 PID、不看连接（D10）；
//     这件事的唯一权威是 store，而板是问 store 的那一方。
//   - 补写必须**恰好一次**，且必须早于新宿主的第一个回合。授予 epoch 与补写放在
//     同一条 register 路径上（补写完成才回执），新宿主才知道"我能写了"，于是它
//     不可能抢在补写前面写自己的 turn.started。
//   - 旧宿主已经死了，它没法再上报任何事实；板手里有同一份事件库，是唯一能
//     把"这一轮没人给它写结局"落成事实的地方。**不假装成功、也不静默丢弃**：
//     写 `interrupted`，并带上原因与"由第几任接管"。
//
// 归属判据（不误伤新宿主刚起的回合）：turn.started 的载荷里带**起跑时的 epoch**，
// 只补 `epoch < 本次授予的 epoch` 的回合（`epoch == 0` 的老数据按可能未完成处理）。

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

// recoverAfterTakeover 补写未完成回合，并留一条可核对的日志。
//
// 失败**不影响** register 的回执：写权已经在 store 里授予了，这时候回错误只会让
// 新宿主以为自己没拿到写权（于是不敢写），而旧回合依然没有结局。所以失败只记
// 日志并把原因写进 takeoverRecord.Note —— 让运维看得见，而不是让它悄悄消失。
func (s *Server) recoverAfterTakeover(
	ctx context.Context,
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
	}
	switch {
	case s.opts.Journal == nil:
		record.Note = "事件库未装配：无法判定上一任有没有没跑完的回合（host.append 同样会被拒）"
	case s.opts.Push == nil:
		record.Note = "推送扇出器未装配：补写的 interrupted 只能落盘、无法送达观察者"
	}
	if record.Note != "" {
		s.logf(label+" session=%s：epoch %d → %d；%s",
			record.SessionID, record.PreviousEpoch, record.NewEpoch, record.Note)
		s.recordTakeover(record)
		return record
	}

	events, err := s.opts.Journal.Tail(ctx, lease.SessionID)
	if err != nil {
		record.Note = "读时间线失败，未补写 interrupted: " + err.Error()
		s.logf(label+" session=%s：%s", record.SessionID, record.Note)
		s.recordTakeover(record)
		return record
	}
	open := contracthub.OpenTurns(events)
	orphans := make([]contracthub.OpenTurn, 0, len(open))
	for _, turn := range open {
		// 归属：只认"更早一届"留下的回合；`epoch == 0` 是没记期号的老数据，
		// 按可能未完成处理（fail-closed）。本次授予的 epoch 自己的回合一律不碰。
		if turn.Epoch == 0 || turn.Epoch < lease.Epoch {
			orphans = append(orphans, turn)
		}
	}
	if len(orphans) == 0 {
		record.Note = "时间线上没有未完成回合（上一任跑完或被中断过），无需补写"
		s.logf(label+" session=%s：epoch %d → %d；%s；%s",
			record.SessionID, record.PreviousEpoch, record.NewEpoch, record.Note, s.revokeNote(revoked))
		s.recordTakeover(record)
		return record
	}

	patches := make([]contracthub.HostEvent, 0, len(orphans))
	for _, turn := range orphans {
		payload, marshalErr := json.Marshal(contracthub.TurnInterruptedPayload{
			TurnID:           turn.TurnID,
			Epoch:            turn.Epoch,
			Reason:           contracthub.TurnInterruptedReasonHostCrashed,
			PreviousEpoch:    record.PreviousEpoch,
			RecoveredByEpoch: lease.Epoch,
			RecoveredAt:      now,
		})
		if marshalErr != nil {
			record.Note = "补写 payload 编码失败: " + marshalErr.Error()
			s.logf(label+" session=%s：%s", record.SessionID, record.Note)
			s.recordTakeover(record)
			return record
		}
		patches = append(patches, contracthub.HostEvent{
			Kind: contracthub.HostEventTurnInterrupted, At: now, Payload: payload,
		})
		record.Interrupted = append(record.Interrupted, turn.TurnID)
	}
	// 复用 host.append 的同一条路径：先落盘、再扇出（顺序不在这里另写一份）。
	if _, refused := s.appendHostEvents(ctx, lease.UPID, patches); refused != nil {
		record.Note = "补写 interrupted 失败（回合仍无结局，需人工核对）: " + refused.Message
		record.Interrupted = nil
		s.logf(label+" session=%s：%s", record.SessionID, record.Note)
		s.recordTakeover(record)
		return record
	}
	s.logf(label+" session=%s：epoch %d → %d；补写 interrupted %v（%s）；%s",
		record.SessionID, record.PreviousEpoch, record.NewEpoch, record.Interrupted,
		contracthub.TurnInterruptedReasonHostCrashed, s.revokeNote(revoked))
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
// 判据只看两个从 store 读来的数：上一次的 epoch（> 0）与这一次拿到的是不是它 +1。
// 这不是"猜有没有崩溃"：崩溃的判据仍然是租约到期；本函数只决定日志该怎么写、
// 以及要不要把"接管"这个结论交给宿主。
func takeoverWasTakenOver(previous contracthub.Lease, granted contracthub.Lease) bool {
	return previous.Epoch > 0 && granted.Epoch == previous.Epoch+1
}
