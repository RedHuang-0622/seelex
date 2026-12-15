package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// lease_epoch_arbiter.go — `application/hub.LeaseArbiter`（每会话写权仲裁端口）
// 在存储侧的持久实现骨架（实施规格 §1 D9/D12、§4 wi-p0-lease）。
//
// 它不是另一套审批/编排，只是把"谁在写这个会话"这件事落到 epoch 行上：
//   - **授予**：同会话已有有效租约 → `LEASE_HELD`（并把当前持有者交回去，驱动要能
//     告诉用户"谁在写"）；没有有效租约 → `epoch+1` 并把持有者与到期时间在同一次
//     写入里落盘（不留"epoch 已加但没主人"的窗口）。
//   - **fencing**：持有者带着旧 epoch 来（崩溃后复活、被撤销后还在跑）→ `EPOCH_STALE`，
//     绝不覆盖。这是 D12 的全部防线：**只靠 lease + epoch，不靠文件锁**。
//   - **接管**：崩溃不需要判活。租约到期（`ExpiresAt` 过去）本身就是可观测事实，
//     新宿主以 `Epoch=0` 申请即拿到 `旧+1`（D10：不用 PID 判活，PID 会被复用）。
//
// 依赖方向：store → contract/hub（只借 UPID/Lease 的数据形状与 13 个协议错误码），
// 不 import application/hub；端口一致性靠编译期断言反钉（见 lease_epoch_test.go），
// 这样 application 层换接口时先崩测试，而不是运行期悄悄不再满足端口。

// 端口级失败判据（store 侧身份）。它们回答"为什么失败"；其中三个有线上身份的
// （`LEASE_HELD` / `EPOCH_STALE`）额外用 contract/hub 的协议码包一层，让 P1 的 RPC 层
// 直接 `contracthub.ErrorCodeOf(err)` 就能拿到 code，不需要再维护一张
// "store 错误 → 协议码"的映射表（多一张表就是多一处会漂移的口径）。
// `ErrLeaseNotFound` 是"本会话现有无有效租约"的本地判断，不是"会话不存在"
// （SESSION_NOT_FOUND）这个事实；它在**要求写权**的路径上一律包成 `EPOCH_STALE`
// （见 leaseNoLiveLease），只有 `errors.Is` 还能把它从 cause 里分出来。
var (
	// ErrLeaseHeld 表示该会话已有有效租约，且持有者不是本次申请者。
	ErrLeaseHeld = errors.New("session storage: lease held by another upid")
	// ErrLeaseStale 表示申请/续租携带的 epoch 不是当前 epoch（旧宿主复活）。
	ErrLeaseStale = errors.New("session storage: lease epoch is stale")
	// ErrLeaseNotFound 表示该会话当前没有有效租约（从未授予 / 已释放 / 已过期）。
	ErrLeaseNotFound = errors.New("session storage: no live lease for session")
	// ErrLeaseExpiryNotFuture 表示调用方要求了一个"已经过期"的到期时间（TTL 算错的典型）。
	ErrLeaseExpiryNotFuture = errors.New("session storage: lease expiry must be in the future")
)

// 心跳续租合并的判据常量（只用 contract/hub 已声明的租约定参，不复制数值）。
//
// 宿主的续租节奏是 HeartbeatInterval（= LeaseTTL/3 = 10s）；TTL 为 30s 时，如果每次
// 心跳都 temp+Sync+rename 整行，每个活跃会话每 10s 就要一次真实 fsync + rename。
// 只要盘上持久行的剩余租期 > 一个心跳周期 + 半个心跳周期的抖动余量，就可以安全地
// 跳过这次写盘并**如实返回盘上已持久化的到期时间**：
//   - 下一次心跳到来时盘上租期仍至少剩半个心跳周期（不会因调度抖动误判过期）；
//   - 返回的 ExpiresAt 始终 ≤ 盘上 ExpiresAt，绝不向对端报告未落盘的 TTL；
//   - 未落盘窗口内到期时刻不前进，争抢者按盘上事实接管，fencing/epoch 单调性不变；
//   - 标准心跳请求（horizon ≤ LeaseTTL）最多每两个心跳落盘一次，调用方要求超过
//     标准 TTL 的续租仍立即落盘（不吞掉显式延长）。
const (
	leaseRenewCoalesceSlack  = contracthub.HeartbeatInterval / 2
	leaseRenewCoalesceMargin = contracthub.HeartbeatInterval + leaseRenewCoalesceSlack
)

// leaseFailure 把 store 判据包装成带协议码的错误（errors.Is 仍能穿透到 cause）。
func leaseFailure(code, message string, cause error) error {
	return contracthub.WrapProtocolError(code, message, cause)
}

// leaseNoLiveLease 把"本会话当前没有有效租约"包成线上身份 `EPOCH_STALE`。
//
// 口径（wi-p1-lease 定的）：对**任何要求写权的调用**（续租 / 交还 / 写权查询），
// "没有有效租约（从未授予、已释放、已过期）"与"epoch 落后"在对端是同一句话——
// 你手上这份写权已失效，**用 epoch=0 重新 Acquire 拿 旧+1**。分成两个线上码只会让
// 每个宿主各写一套处理，且驱动无从知道"要不要重新注册"。
//
// cause 仍是 `ErrLeaseNotFound`：本地诊断照样能用 `errors.Is` 区分"过期/释放"与
// "真的落后"，RPC 层也不需要在文案上做猜测（§4 wi-p1-lease：不得把端口错误直接吐给对端）。
func leaseNoLiveLease(format string, args ...any) error {
	return contracthub.WrapProtocolError(contracthub.ErrCodeEpochStale, fmt.Sprintf(format, args...), ErrLeaseNotFound)
}

// LeaseArbiter 是 `application/hub.LeaseArbiter` 的存储侧实现（持久 epoch + 仲裁）。
//
// 并发模型：所有状态都在 epoch 行上，所有改写在 `LeaseEpochStore` 的每会话临界区里
// 完成；本结构自身只有只读字段，可以随装配复制（`WithClock` 就是复制）。
type LeaseArbiter struct {
	epochs *LeaseEpochStore
	now    func() time.Time
}

// NewLeaseArbiter 在给定 epoch 行存储上装配仲裁器。
func NewLeaseArbiter(epochs *LeaseEpochStore) *LeaseArbiter {
	return &LeaseArbiter{epochs: epochs, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock 返回使用指定时钟的副本（只给测试注入过期时刻用；生产不要换时钟）。
func (arbiter *LeaseArbiter) WithClock(now func() time.Time) *LeaseArbiter {
	if arbiter == nil {
		return nil
	}
	clone := *arbiter
	if now != nil {
		clone.now = now
	}
	return &clone
}

// Acquire 申请/续接某会话的写权。
//
// 判据顺序（顺序本身是语义，别重排）：
//  1. `candidate.Epoch != 0` 且不等于当前 epoch → ErrLeaseStale（fencing 优先于一切）。
//  2. 当前持有者就是本 UPID → 幂等续约（epoch 不变，只推到期时间）。这条让"同一宿主
//     重连后重放同一个 acquire"不会把自己的 epoch 顶掉。
//  3. 存在有效租约且持有者是别人 → ErrLeaseHeld，并把当前租约一并返回。
//  4. 租约空或已过期：`Epoch == 0`（"我不知道自己是第几任"）→ 分配 `当前+1`；
//     否则（带着旧 epoch 来抢）→ ErrLeaseStale，必须用 0 重新申请。
func (arbiter *LeaseArbiter) Acquire(_ context.Context, candidate contracthub.Lease) (contracthub.Lease, error) {
	if arbiter == nil || arbiter.epochs == nil {
		return contracthub.Lease{}, errors.New("session storage: lease arbiter is not assembled")
	}
	if err := candidate.Validate(); err != nil {
		return contracthub.Lease{}, err
	}
	now := arbiter.now()
	expiresAt := candidate.ExpiresAt.UTC()
	if !expiresAt.After(now) {
		return contracthub.Lease{}, fmt.Errorf("%w: expires_at=%s now=%s",
			ErrLeaseExpiryNotFuture, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	}
	upid := candidate.UPID
	runKey := leaseRunKey(upid)
	requestedEpoch := candidate.Epoch
	var conflict LeaseEpochRow
	row, err := arbiter.epochs.Update(candidate.SessionID, func(current LeaseEpochRow) (LeaseEpochRow, error) {
		if requestedEpoch != 0 && requestedEpoch != current.Epoch {
			return current, leaseFailure(contracthub.ErrCodeEpochStale,
				fmt.Sprintf("requested epoch %d, current epoch %d", requestedEpoch, current.Epoch), ErrLeaseStale)
		}
		live := current.Live(now)
		switch {
		case live && current.HeldByRun(runKey):
			// 幂等续约：同一段运行再次申请，epoch 不动，只把到期时间往后推。
			// 判等用 RunKey（不含期号）：重启前以为是 0、其实已经是第 3 届，是常态。
			current.RenewedAt = now
			current.ExpiresAt = expiresAt
			return current, nil
		case live:
			conflict = current
			return current, leaseFailure(contracthub.ErrCodeLeaseHeld,
				"session is held by "+current.Holder.Key, ErrLeaseHeld)
		case requestedEpoch != 0:
			return current, leaseFailure(contracthub.ErrCodeEpochStale,
				fmt.Sprintf("epoch %d is no longer current; re-acquire with epoch 0", requestedEpoch), ErrLeaseStale)
		}
		// 空或已过期：授予新一届租约。过期后即便 RunKey 相同也换 epoch ——
		// "过期期间发出的写入"必须因为期号落后而被 fenced。
		current.Epoch++
		granted := upid
		granted.Epoch = current.Epoch
		current.Holder = &LeaseEpochHolder{
			Key:       granted.Key(),
			RunKey:    runKey,
			PID:       upid.PID,
			StartedAt: upid.StartedAt.UTC(),
			Token:     storeroot.RandomID(),
		}
		current.RenewedAt = now
		current.ExpiresAt = expiresAt
		return current, nil
	})
	if err != nil {
		if errors.Is(err, ErrLeaseHeld) && conflict.Holder != nil {
			// 端口契约：冲突时交出当前持有者，让驱动能回答"谁在写"。
			return leaseEpochLeaseOf(conflict), err
		}
		return contracthub.Lease{}, err
	}
	return leaseEpochLeaseOf(row), nil
}

// Renew 续租：只有当前 epoch 的当前持有者能续，且只对**未过期**的租约有效。
//
// 过期后不许"续活"是刻意的：过期即失去写权，要回来必须重新 Acquire 拿 `epoch+1`，
// 否则两个宿主会停在同一个 epoch 上（一个刚过期、一个刚续上），fencing 就失明了。
func (arbiter *LeaseArbiter) Renew(_ context.Context, upid contracthub.UPID, expiresAt time.Time) (contracthub.Lease, error) {
	if arbiter == nil || arbiter.epochs == nil {
		return contracthub.Lease{}, errors.New("session storage: lease arbiter is not assembled")
	}
	if err := upid.Validate(); err != nil {
		return contracthub.Lease{}, err
	}
	now := arbiter.now()
	expires := expiresAt.UTC()
	if expiresAt.IsZero() || !expires.After(now) {
		return contracthub.Lease{}, fmt.Errorf("%w: expires_at=%s now=%s",
			ErrLeaseExpiryNotFuture, expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	}
	row, err := arbiter.epochs.update(upid.SessionID, func(current LeaseEpochRow) (LeaseEpochRow, bool, error) {
		if current.Epoch == 0 || current.Epoch != upid.Epoch {
			return current, false, leaseFailure(contracthub.ErrCodeEpochStale,
				fmt.Sprintf("renew epoch %d, current epoch %d", upid.Epoch, current.Epoch), ErrLeaseStale)
		}
		if current.Holder == nil {
			return current, false, leaseNoLiveLease("session %q has no lease holder; re-acquire with epoch 0", upid.SessionID)
		}
		if !current.HeldByRun(leaseRunKey(upid)) {
			return current, false, leaseFailure(contracthub.ErrCodeLeaseHeld,
				"session is held by "+current.Holder.Key, ErrLeaseHeld)
		}
		if current.Expired(now) {
			return current, false, leaseNoLiveLease("lease of session %q expired at %s; re-acquire with epoch 0",
				upid.SessionID, current.ExpiresAt.Format(time.RFC3339Nano))
		}
		// 心跳续租合并：判据与安全边界见 leaseRenewCoalesceMargin 的注释。
		// 合并时不改任何字段，直接返回盘上持久行（ExpiresAt/RenewedAt 保持旧值）。
		if expires.Sub(now) <= contracthub.LeaseTTL && current.ExpiresAt.Sub(now) > leaseRenewCoalesceMargin {
			return current, false, nil
		}
		current.RenewedAt = now
		// 到期时间只前进不后退：调用方给的 TTL 变短不该让人提前失去写权。
		if expires.After(current.ExpiresAt) {
			current.ExpiresAt = expires
		}
		return current, true, nil
	})
	if err != nil {
		return contracthub.Lease{}, err
	}
	return leaseEpochLeaseOf(row), nil
}

// Release 主动交还写权（保留 epoch，下一次授予继续 +1）。
func (arbiter *LeaseArbiter) Release(_ context.Context, upid contracthub.UPID) error {
	if arbiter == nil || arbiter.epochs == nil {
		return errors.New("session storage: lease arbiter is not assembled")
	}
	if err := upid.Validate(); err != nil {
		return err
	}
	_, err := arbiter.epochs.Update(upid.SessionID, func(current LeaseEpochRow) (LeaseEpochRow, error) {
		if current.Epoch == 0 || current.Epoch != upid.Epoch {
			return current, leaseFailure(contracthub.ErrCodeEpochStale,
				fmt.Sprintf("release epoch %d, current epoch %d", upid.Epoch, current.Epoch), ErrLeaseStale)
		}
		if current.Holder == nil {
			return current, leaseNoLiveLease("session %q has no lease holder; re-acquire with epoch 0", upid.SessionID)
		}
		if !current.HeldByRun(leaseRunKey(upid)) {
			return current, leaseFailure(contracthub.ErrCodeLeaseHeld,
				"session is held by "+current.Holder.Key, ErrLeaseHeld)
		}
		current.Holder = nil
		current.RenewedAt = time.Time{}
		current.ExpiresAt = time.Time{}
		return current, nil
	})
	return err
}

// Current 返回某会话当前的**有效**持有者（端口里的 Holder 面）。
//
// 过期即视为没有持有者：返回旧行（供诊断"上一任是谁、什么时候过期的"）配
// ErrLeaseNotFound，让调用方不会把一具尸体当成写者。
func (arbiter *LeaseArbiter) Current(_ context.Context, sessionID string) (contracthub.Lease, error) {
	if arbiter == nil || arbiter.epochs == nil {
		return contracthub.Lease{}, errors.New("session storage: lease arbiter is not assembled")
	}
	row, err := arbiter.epochs.Read(sessionID)
	if err != nil {
		if errors.Is(err, ErrLeaseEpochNotFound) {
			return contracthub.Lease{}, leaseNoLiveLease("session %q has no lease epoch row", sessionID)
		}
		return contracthub.Lease{}, err
	}
	if row.Holder == nil {
		return contracthub.Lease{}, leaseNoLiveLease("session %q has no lease holder", sessionID)
	}
	lease := leaseEpochLeaseOf(row)
	if row.Expired(arbiter.now()) {
		return lease, leaseNoLiveLease("lease of session %q expired at %s", sessionID,
			row.ExpiresAt.Format(time.RFC3339Nano))
	}
	return lease, nil
}

// leaseRunKey 是"同一段运行"的坐标：会话 + PID + 启动时刻，**不含期号**。
//
// 期号是租约的编号，不是进程身份：一个进程崩溃前拿到第 3 届租约、重启后手里只有
// "我是谁"（会话/PID/启动时刻），拿期号去判"是不是同一个申请者"必然误判。
// PID 复用由启动时刻挡住（同一 PID 的两次运行启动时刻不同，nanosecond 粒度）。
func leaseRunKey(upid contracthub.UPID) string {
	return upid.SessionID + "|p" + strconv.Itoa(upid.PID) + "|" + upid.StartedAt.UTC().Format(time.RFC3339Nano)
}

// leaseEpochLeaseOf 把磁盘行投影成端口上的租约（Holder 为 nil 时只带 session/epoch）。
func leaseEpochLeaseOf(row LeaseEpochRow) contracthub.Lease {
	lease := contracthub.Lease{SessionID: row.SessionID, Epoch: row.Epoch}
	if row.Holder == nil {
		return lease
	}
	lease.UPID = contracthub.UPID{
		SessionID: row.SessionID,
		Epoch:     row.Epoch,
		PID:       row.Holder.PID,
		StartedAt: row.Holder.StartedAt.UTC(),
	}
	lease.ExpiresAt = row.ExpiresAt
	return lease
}
