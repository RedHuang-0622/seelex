package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// lease.go — 租约仲裁的 RPC 面（实施规格 §1 D9/D12/D15、§4 wi-p1-lease）。
//
// 这一层只做三件事，**不做**第四件：
//  1. 把 `host.register/heartbeat/append/deregister` 接到 `application/hub.LeaseArbiter`；
//  2. 把仲裁判据翻成线上 13 码之一（`LEASE_HELD` / `EPOCH_STALE` / `SESSION_NOT_FOUND`），
//     不把端口错误的措辞直接吐给对端；
//  3. 在**授予新 epoch 的那一刻**向旧持有者推 `host.lease_revoked`。
//
// 不做的是：**在 hub 内存里存一份 epoch 真相**（D9）。本文件的 `hosts` 表只是
// "哪条连接被告知持有哪一版租约"的路由表（撤销推送要有个收件人），它从不参与
// "谁是写者"的判定——每一次判定都问 store（`Acquire`/`Renew`/`Current`），
// 内存里没有任何可以领先或落后于盘的 epoch 值。

// 租约定参的唯一声明在 contract/hub。server 与宿主都消费同一份契约，
// 这里只保留包内既有调用点的薄别名，不复制数值。
const (
	// LeaseTTL 是一版写权租约的有效期；过期即无持有者，接管方以 epoch=0 拿 旧+1。
	LeaseTTL = contracthub.LeaseTTL
	// HeartbeatInterval 是宿主应发的续租间隔（= LeaseTTL/3）。
	HeartbeatInterval = contracthub.HeartbeatInterval
)

// LeaseRevokeReasonTakenOver 是 `host.lease_revoked` 的唯一理由（P1）：
// 另一份申请拿到了更大的 epoch，被撤销的一方从现在起写任何东西都会是 EPOCH_STALE。
const LeaseRevokeReasonTakenOver = "taken_over"

// LocalCodeLeaseInternal 是**本地**拒绝码（不在 13 个协议码内）：仲裁器返回了
// 一个既不是协议错误、也不是端口 sentinel 的失败。这种失败不允许被冒充成
// `LEASE_HELD`/`EPOCH_STALE`——错报会让驱动重试或放弃一个其实没结论的请求。
const LocalCodeLeaseInternal = "LEASE_INTERNAL"

// leaseErrorRule 是"端口判据 → 线上错误码"映射表的一行。
//
// 判等**只用 errors.Is**（判据是 sentinel 的身份），匹配文案是被明令禁止的做法：
// 措辞会漂移，sentinel 不会。
type leaseErrorRule struct {
	cause error
	code  string
}

// leaseErrorRules 是端口 sentinel 的映射表（逐条有测试：lease_test.go 的
// `TestLeaseErrorCodeMappingTable` 遍历这张表本身，不挑选子集）。
//
// 为什么 `ErrLeaseNotFound` 也映成 `EPOCH_STALE`：对着**要求写权**的对端，
// "没有有效租约（从未授予/已释放/已过期）"与"epoch 落后"是同一句话——你手上这份
// 写权已失效，用 epoch=0 重新 register 拿 旧+1。store 侧实现已经把这两种情况一并
// 包成 `EPOCH_STALE`（见 `store.leaseNoLiveLease`），这张表保证内存实现与持久实现
// 在线上是同一种答复。
var leaseErrorRules = []leaseErrorRule{
	{cause: apphub.ErrLeaseHeld, code: contracthub.ErrCodeLeaseHeld},
	{cause: apphub.ErrLeaseStale, code: contracthub.ErrCodeEpochStale},
	{cause: apphub.ErrLeaseNotFound, code: contracthub.ErrCodeEpochStale},
	{cause: apphub.ErrSessionNotFound, code: contracthub.ErrCodeSessionNotFound},
}

// leaseErrorMapping 把仲裁器的失败翻成 (线上码, 处置建议)。
//
// 顺序即语义：
//  1. 错误链上已经有协议码（`store.LeaseArbiter` 用 `WrapProtocolError` 包的）→ 以它为准，
//     不在 server 再猜一次；
//  2. 端口 sentinel → 查 `leaseErrorRules`；
//  3. 其余 → `LEASE_INTERNAL`（本地码）：装配/存储故障不该伪装成租约冲突。
func leaseErrorMapping(err error) (code, remedy string) {
	if err != nil {
		if existing := contracthub.ErrorCodeOf(err); existing != "" {
			return existing, leaseRemedy(existing)
		}
		for _, rule := range leaseErrorRules {
			if errors.Is(err, rule.cause) {
				return rule.code, leaseRemedy(rule.code)
			}
		}
	}
	return LocalCodeLeaseInternal, leaseRemedy(LocalCodeLeaseInternal)
}

// leaseRemedy 给每个码一句"下一步怎么办"（驱动不必靠猜把用户卡在死路上）。
func leaseRemedy(code string) string {
	switch code {
	case contracthub.ErrCodeLeaseHeld:
		return "同一会话同一时刻只有一个写者：等当前持有者的心跳停超过 lease_ttl（30s）后，用 epoch=0 重新 " +
			contracthub.MethodHostRegister + "（store 会给 旧+1）；不要强抢，也不要用 PID 判活"
	case contracthub.ErrCodeEpochStale:
		return "你手上的写权已失效（epoch 落后，或租约已过期/已释放）：用 epoch=0 重新 " +
			contracthub.MethodHostRegister + "，拿到的 epoch 一定大于旧值；不要带着旧 epoch 重试"
	case contracthub.ErrCodeSessionNotFound:
		return "该会话不在索引里：先 session.create（或用 session.list 确认 session_id）"
	case LocalCodeLeaseInternal:
		return "hub 侧租约仲裁不可用（装配缺失或存储故障）：看 hub 日志；这不是可以靠重试解决的错误"
	}
	return "按 error.code 与 hub 日志排查；不要盲目重试"
}

// leaseHeldPayload 是 `LEASE_HELD` 的 error.data：当前持有者。
//
// 为什么把它放在结构化字段里而不是 message 里：驱动面板要显示"谁在写"
// （pid / started_at / 到期时间），从文案里抠数据是等着坏的做法。
type leaseHeldPayload struct {
	Holder contracthub.Lease `json:"holder"`
	Hint   string            `json:"hint,omitempty"`
}

// leaseFailureError 把仲裁器失败翻成回给对端的协议错误（消息是对端视角的人话）。
func leaseFailureError(err error, current contracthub.Lease, upid contracthub.UPID) *contracthub.ProtocolError {
	code, remedy := leaseErrorMapping(err)
	switch code {
	case contracthub.ErrCodeLeaseHeld:
		holder := current
		message := fmt.Sprintf("会话 %q 的写权已被另一个宿主持有", upid.SessionID)
		if !holder.IsZero() {
			message = fmt.Sprintf("会话 %q 的写权已被另一任宿主持有：epoch=%d pid=%d started_at=%s 到期=%s",
				upid.SessionID, holder.Epoch, holder.UPID.PID,
				holder.UPID.StartedAt.UTC().Format(time.RFC3339Nano),
				holder.ExpiresAt.UTC().Format(time.RFC3339Nano))
		}
		protocol := protocolError(code, message, remedy)
		if data, marshalErr := json.Marshal(leaseHeldPayload{
			Holder: holder,
			Hint:   "接管只能等租约到期（心跳停止超过 lease_ttl）后用 epoch=0 申请",
		}); marshalErr == nil {
			protocol.Data = data
		}
		return protocol
	case contracthub.ErrCodeEpochStale:
		return protocolError(code, fmt.Sprintf("会话 %q 的写权已失效：%s", upid.SessionID, staleReason(err)), remedy)
	case contracthub.ErrCodeSessionNotFound:
		return protocolError(code, fmt.Sprintf("会话 %q 不存在", upid.SessionID), remedy)
	}
	// 本地码（LEASE_INTERNAL）：这里必须带上底下的原因，否则存储故障无从查起。
	return protocolError(code, "租约仲裁失败: "+err.Error(), remedy)
}

// staleReason 给 EPOCH_STALE 挑一句对端能行动的原因（过期 / 落后 / 已释放）。
func staleReason(err error) string {
	if errors.Is(err, apphub.ErrLeaseNotFound) {
		return "租约已过期或已释放"
	}
	if errors.Is(err, apphub.ErrLeaseStale) {
		return "epoch 不是当前值"
	}
	if message := err.Error(); message != "" {
		return message
	}
	return "epoch 不是当前值"
}

// registerParent 是 Parent 块的归一形态：归属解析要的是**父会话 ID**，
// 身份投影要的是完整那几格，审计要的是 ParentUPID 原文。
type registerParent struct {
	sessionID  string
	parentUPID string
	subID      string
	identity   contracthub.SubsessionIdentity
}

// decodeRegisterParent 解 Parent 块：nil / 全空 = 主宿主（不是错，老宿主也没有这一块）。
//
// 给了就严格校验：Parent 块是"这条连接属于哪个会话"的唯一来源，猜一个父会话
// 比拒绝它坏得多（猜错 = 命令路由到别人的会话）。
func decodeRegisterParent(raw *contracthub.SubsessionIdentity, method string) (*registerParent, *contracthub.ProtocolError) {
	if raw == nil || raw.IsZero() {
		var noParent *registerParent // 主宿主无 parent 块
		return noParent, nil
	}
	identity := *raw
	if strings.TrimSpace(identity.SubID) == "" {
		return nil, protocolError(LocalCodeBadFrame, method+" 的 parent 块缺少 sub_id",
			"子进程注册必须带 parent.sub_id（= 父宿主上报 spawned 时用的那个 sub_id）")
	}
	if err := identity.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, method+" 的 parent 块身份非法: "+err.Error(),
			"parent 块的形状与 host.subsession.spawned 的 sub 段同一份（contract/hub.SubsessionIdentity）")
	}
	parentSessionID, ok := contracthub.SessionIDFromKey(identity.ParentUPID)
	if !ok {
		return nil, protocolError(LocalCodeBadFrame,
			method+" 的 parent.parent_upid 不是 UPID.Key() 形态: "+identity.ParentUPID,
			"写成 upid.Key()，例如 \"s-abc|e3|p4242|2026-11-09T10:00:00Z\"；板子取第一段作为父会话 ID")
	}
	return &registerParent{
		sessionID:  parentSessionID,
		parentUPID: identity.ParentUPID,
		subID:      strings.TrimSpace(identity.SubID),
		identity:   identity,
	}, nil
}

// childSubsessionIdentity 把"子进程自己的那一版租约"折成索引投影里的身份段：
// pid / epoch 取**已授予的那一版**（对一次运行来说它才是权威），其余字段原样来自
// Parent 块。父宿主随后上报的 `spawned` 只会补上它知道的那几格（见
// mergeSubsessionIdentity：非空才覆盖）。
func childSubsessionIdentity(parent registerParent, lease contracthub.Lease) contracthub.SubsessionIdentity {
	identity := parent.identity
	identity.SubID = parent.subID
	if lease.UPID.PID > 0 {
		identity.PID = lease.UPID.PID
	}
	identity.Epoch = lease.Epoch
	return identity
}

// handleHostRegister 申请写权：冲突 → LEASE_HELD（错误体带当前持有者），
// 旧 epoch → EPOCH_STALE；授予成功则向同会话的旧持有者推 lease_revoked，
// 并在本次授予是"接管"时补写上一任留下的未完成回合（wi-p2-recover）。
func handleHostRegister(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.HostRegisterParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.register 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{"session_id","epoch","pid","started_at"}}；首次注册 epoch=0`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.register 的 upid 非法: "+err.Error(),
			"upid 四段缺一不可（session_id / pid / started_at；epoch 可由 store 分配，传 0）")
	}
	// Parent 块要在**授予租约之前**解完：归属块不合法却已经把写权授出去，
	// 会让子进程以为自己没注册成功、而租约其实被它占着（要等 TTL 才回来）。
	parent, parentRefusal := decodeRegisterParent(params.Parent, "host.register")
	if parentRefusal != nil {
		return nil, parentRefusal
	}
	now := s.opts.Now().UTC()
	// 上一任是谁、什么时候到期的：这两个读数只用于**解释**（日志/回执）与
	// "这一版是不是接管"的判定，不参与授予。授予的唯一依据仍是 Acquire。
	// `Current` 的契约是过期也把旧行交回来（配 ErrLeaseNotFound），所以这里既能
	// 拿到 PreviousEpoch，也能拿到"它已经过期了"这件事。
	previous, _ := arbiter.Current(ctx, upid.SessionID)
	previous = s.previousHostReadout(ctx, previous, upid.SessionID)
	candidate := contracthub.Lease{
		SessionID: upid.SessionID,
		Epoch:     upid.Epoch,
		UPID:      upid,
		ExpiresAt: now.Add(LeaseTTL),
	}
	lease, err := arbiter.Acquire(ctx, candidate)
	if err != nil {
		return nil, leaseFailureError(err, lease, upid)
	}
	// 授予成功：先记路由（这条连接被告知持有这一版），再通知被顶掉的旧连接。
	// 顺序不能反：撤销推送要基于"新租约已落盘"这个事实，而不是基于"我打算授予"。
	revoked := s.bindHost(conn, lease, params.ProjectID, now)
	s.pushLeaseRevoked(revoked, lease)
	s.noteHostRegistered(ctx, lease, parent != nil)
	// 子进程：写权已经在它自己的会话名下（上面这一行就是全部，两套模型不存在），
	// 这里只是把**归属**登记到父会话——路由链（hostlink.go 的同一张路由表）
	// 与索引投影（m0 §6.3）各写一格，二者都不参与"谁是写者"的判定。
	if parent != nil {
		s.bindSubsessionHost(conn, lease, params.ProjectID, *parent, now)
		s.upsertSubsession(ctx, parent.sessionID, childSubsessionIdentity(*parent, lease))
		s.residency.NoteSubsessionIdentified(parent.sessionID, parent.subID, true)
		s.logf("host.register 子进程：child_session=%s parent=%s sub=%s epoch=%d pid=%d",
			lease.SessionID, parent.sessionID, parent.subID, lease.Epoch, lease.UPID.PID)
	}
	// 宿主起来 = 这个会话真的被使用了（真实活动，写 LastActiveAt）。
	s.noteActivity(ctx, lease.SessionID)
	// 宿主换代：上一任的运行期事实作废（running 不落盘、不跨宿主代存活）。
	// 不在这里清，新宿主第一次观察到空闲会被误判成"跑完了"（假绿点）。
	if s.statusLedger != nil {
		s.statusLedger.ResetRunning(lease.SessionID)
	}
	// v26 C-3：宿主自我钉住（Dot master 宿主从 spec 读到自己是谁的那一刻就
	// 注定不进 LRU 候选）。判据复用 applyUserPinned 这一份记账；写失败**不拒绝
	// 注册**（宿主已经拿到租约，拒绝只会让它崩循环），但必须留下可查的日志——
	// 一个"自以为钉住了"的 master 在容量满时会被 sweep 收掉。
	if params.Pinned {
		if err := s.applyUserPinned(ctx, lease.SessionID, true); err != nil {
			s.logf("host.register pinned 写入失败（session=%s）：宿主自称 pinned 但索引未记账，容量满时可能被淘汰: %v",
				lease.SessionID, err)
		}
	}
	result := &contracthub.HostRegisterResult{
		Lease:               lease,
		Registered:          true,
		EpochAssigned:       upid.Epoch == 0,
		PreviousEpoch:       previous.Epoch,
		Takeover:            takeoverWasTakenOver(previous, lease),
		LeaseTTLMS:          LeaseTTL.Milliseconds(),
		HeartbeatIntervalMS: HeartbeatInterval.Milliseconds(),
		ServerTime:          now.Format(time.RFC3339Nano),
	}
	if s.settings != nil {
		snapshot, err := s.settings.Snapshot()
		if err == nil {
			result.SettingsVersion = snapshot.Version
			result.Settings = snapshot.Values
		}
	}
	// 崩溃接管：hub 只记录这次换了写者，不读取或补写会话事实。新 sessiond
	// 在 register 回执后用本机 in-flight 标记完成恢复；hub 再补一条会与它双写。
	if upid.Epoch == 0 {
		record := s.noteTakeover(lease, previous, len(revoked))
		result.InterruptedTurns = record.Interrupted
	}
	s.logf("host.register ok: session=%s epoch=%d pid=%d takeover=%v interrupted=%v",
		lease.SessionID, lease.Epoch, lease.UPID.PID, result.Takeover, result.InterruptedTurns)
	// 承载可观测（P0）：登记的来源是 store 刚授予的那版 lease（pid/started_at/epoch）。
	// 它不改变任何授权结论——写权早已在上面 fence 过。
	s.noteHostBound(lease, now)
	// 容量闸门（D13）：新宿主注册是最自然的一个"决策点"——活宿主数刚变过。
	// 收敛在 sweep 里（TryLock），所以并发注册不会各自淘汰一遍。
	s.sweep(ctx)
	return result, nil
}

// handleHostHeartbeat 同时做两件事：**续租**（store 续 `ExpiresAt`）与
// **更新宿主活性**（hub 侧路由表里的 last_seen）。
//
// 两者不可分：只续租不记活性，Hub 就不知道"这条连接还活着"；只记活性不续租，
// 则会退化成"用连接活跃度判活"——那正是 D10 禁止的那条路。
func handleHostHeartbeat(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.HostHeartbeatParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.heartbeat 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{"session_id","epoch","pid","started_at"}}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.heartbeat 的 upid 非法: "+err.Error(),
			"心跳必须带完整 UPID（只带 session_id 无法 fencing：同会话可能有另一任宿主）")
	}
	now := s.opts.Now().UTC()
	lease, err := arbiter.Renew(ctx, upid, now.Add(LeaseTTL))
	if err != nil {
		return nil, leaseFailureError(err, lease, upid)
	}
	s.touchHost(conn, lease, now)
	// 承载阶段（P0）：心跳是唯一带"我现在什么阶段"的既有事实面。空串 = 宿主没报，
	// 登记表保持上一次观测（不把"没报"写成 idle）。
	s.noteHostPhase(upid.SessionID, strings.TrimSpace(params.Phase), upid.PID)
	// 心跳**只**更新"这条连接还活着"与宿主声明的 busy 快照；它不写 LastActiveAt：
	// 心跳是 10 秒一次的机械行为，把它算成活动，空闲会话就永远不会被淘汰。
	s.residency.SetDeclared(upid.SessionID, params.BusyReasons)
	return &contracthub.HostHeartbeatResult{
		Lease:               lease,
		LeaseTTLMS:          LeaseTTL.Milliseconds(),
		HeartbeatIntervalMS: HeartbeatInterval.Milliseconds(),
		ServerTime:          now.Format(time.RFC3339Nano),
	}, nil
}

// hostAppendParams 是宿主要落的事件（形状与 contract/hub.HostAppendParams 同一份）。
type hostAppendParams = contracthub.HostAppendParams

// handleHostAppend 是**写权闸门 + 落盘**：先 fencing（旧 epoch / 非持有者一律先拒），
// 通过之后交给 appendHostEvents 做"先落盘、再 Publish"。
//
// 顺序不可换：先 fence 再谈落盘，判据要的就是"旧 epoch 发 append → EPOCH_STALE"，
// 而不是"未实现"或"已落盘才发现写者不对"。
func handleHostAppend(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params hostAppendParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.append 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"events":[{"kind":"turn.started","payload":{}}]}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.append 的 upid 非法: "+err.Error(),
			"append 必须带完整 UPID：只带 session_id 分不清是哪一任宿主在写")
	}
	if refusal := s.fenceWrite(ctx, arbiter, upid); refusal != nil {
		return nil, refusal
	}
	return s.appendHostEvents(ctx, upid, params.Events)
}

// handleHostEventPublish is the live path: fencing still applies, but no
// journal write or durable seq allocation occurs.
func handleHostEventPublish(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.HostEventPublishParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.event.publish 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"events":[{"kind":"item.delta","source_seq":12,"payload":{}}]}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.event.publish 的 upid 非法: "+err.Error(),
			"实时发布必须带完整 UPID：只带 session_id 分不清是哪一任宿主在写")
	}
	if refusal := s.fenceWrite(ctx, arbiter, upid); refusal != nil {
		return nil, refusal
	}
	// 展示状态事实（未读 / 模型原因失败 / 运行态观察）由板**消费**：它们是目录读面的
	// 事实来源，不是会话时间线内容。其余事件才进 live lane。
	forwarded, consumed := s.applySessionStatusFacts(upid.SessionID, params.Events)
	if len(forwarded) == 0 {
		return &contracthub.HostEventPublishResult{Accepted: consumed}, nil
	}
	result, err := apphub.PublishHostLiveEvents(ctx, s.opts.Push, upid, forwarded, s.opts.Now().UTC())
	if err == nil {
		result.Accepted += consumed
		live := make([]contracthub.HostEvent, 0, len(forwarded))
		for _, event := range forwarded {
			live = append(live, contracthub.HostEvent{
				Kind: event.Kind, At: event.At, Payload: event.Payload,
			})
		}
		s.noteLiveFacts(ctx, upid.SessionID, live)
		// 纯观测面：SEELEX_LIVE_EVENT_PROBE=1 时逐事件打一行有界诊断；未设时空转。
		s.probeLiveEventPublish(upid, forwarded, result.DeliverySeq)
		return &result, nil
	}
	var failure *apphub.HostPublishFailure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case apphub.HostPublishEmpty, apphub.HostPublishInvalidEvent:
			return nil, protocolError(LocalCodeBadFrame, "host.event.publish 的事件不合法: "+failure.Error(),
				"检查 kind 与 payload JSON")
		case apphub.HostPublishMissing:
			return nil, protocolError(LocalCodePublishFailed, failure.Error(),
				"检查 push 扇出器装配")
		}
	}
	return nil, protocolError(LocalCodePublishFailed, err.Error(),
		"检查会话 lane 与连接状态后重试；已进入 lane 的事件不会因本次错误撤回")
}

// fenceWrite 判定"这次写入是否由当前写者发起"。
//
// 判据全部来自 store（`Current`），不看连接上记的 epoch（那是路由信息，不是真相）：
//   - 读不到有效租约 → 拒绝（fail-closed），并把"过期/释放"与"换过宿主"分开说明；
//   - epoch 不符 → EPOCH_STALE（旧宿主复活）；
//   - epoch 相符但 pid/started_at 不同 → LEASE_HELD（同 epoch 的另一段运行，不可能合法）。
func (s *Server) fenceWrite(ctx context.Context, arbiter apphub.LeaseArbiter, upid contracthub.UPID) *contracthub.ProtocolError {
	current, err := arbiter.Current(ctx, upid.SessionID)
	if err != nil {
		if contracthub.ErrorCodeOf(err) == contracthub.ErrCodeLeaseHeld {
			return leaseFailureError(err, current, upid)
		}
		s.logf("fence: session=%s epoch=%d 读不到有效租约: %v", upid.SessionID, upid.Epoch, err)
		_, remedy := leaseErrorMapping(err)
		return protocolError(contracthub.ErrCodeEpochStale,
			fmt.Sprintf("会话 %q 当前没有有效写权（租约已过期/已释放，或 epoch 落后）", upid.SessionID), remedy)
	}
	if current.Epoch != upid.Epoch {
		_, remedy := leaseErrorMapping(apphub.ErrLeaseStale)
		return protocolError(contracthub.ErrCodeEpochStale,
			fmt.Sprintf("会话 %q 的 epoch=%d 不是当前值（当前 %d）", upid.SessionID, upid.Epoch, current.Epoch), remedy)
	}
	if !current.UPID.Equal(upid) {
		// 同一个 epoch 却换了 pid/started_at：只可能是"另一段运行拿着同一个期号"，
		// 这正是 PID 复用/状态复制会造出来的双写形态，必须按冲突拒绝。
		return leaseFailureError(
			fmt.Errorf("%w: same epoch %d but different run", apphub.ErrLeaseHeld, upid.Epoch),
			current, upid)
	}
	return nil
}

// hostDeregisterParams 是宿主主动交还写权（正常退出）。
type hostDeregisterParams struct {
	UPID contracthub.UPID `json:"upid"`
}

type hostDeregisterResult struct {
	SessionID string `json:"session_id"`
	Epoch     uint64 `json:"epoch"`
	Released  bool   `json:"released"`
}

// handleHostDeregister 交还写权（保留 epoch，下一次授予继续 +1）。
//
// 进程**崩溃**不走这里：崩溃由连接 EOF → dropHost 主动释放租约（v24，RC-2）与
// TTL 到期接管兜底，不靠 PID 判活。释放租约不影响写权安全——旧宿主复活继续写
// 会被 EPOCH_STALE fencing 拦住（fencing 论证见 dropHost 注释）。
func handleHostDeregister(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params hostDeregisterParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.deregister 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{"session_id","epoch","pid","started_at"}}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.deregister 的 upid 非法: "+err.Error(),
			"交还写权必须带完整 UPID（旧 epoch 交还 = EPOCH_STALE）")
	}
	if err := arbiter.Release(ctx, upid); err != nil {
		return nil, leaseFailureError(err, contracthub.Lease{}, upid)
	}
	s.recordLifecycle("host.deregister")
	s.dropHost(conn)
	// 宿主退场：易失记账（回合/审批/子会话）随之失效，索引收敛成 dormant。
	// 不清就会留下"这个会话还在跑"的谎话，让它永远躲过 LRU。
	s.residency.Clear(upid.SessionID)
	if s.statusLedger != nil {
		// 运行期观察同样属于"那一任宿主"，退场即作废。
		s.statusLedger.ResetRunning(upid.SessionID)
	}
	s.markDormant(ctx, upid.SessionID)
	return &hostDeregisterResult{SessionID: upid.SessionID, Epoch: upid.Epoch, Released: true}, nil
}

// leaseArbiter 取装配进来的仲裁端口；没有装配时**显式拒绝**，绝不假装授予。
//
// 为什么可能没装配：hub 只有知道数据根（`--store-path`）才能仲裁持久 epoch。
// 不知道数据根还去仲裁，就会在错的根上分配期号——那等于给两个宿主发同一个 epoch。
func (s *Server) leaseArbiter() (apphub.LeaseArbiter, *contracthub.ProtocolError) {
	if s.opts.Leases == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"租约仲裁未装配（Options.Leases 为空）",
			"hub 启动时用 --store-path 指向数据根（sessions-json 的上层目录）：没有持久 epoch 就不该仲裁写权")
	}
	return s.opts.Leases, nil
}

// previousHostReadout 取"上一任是谁"的解释性读数（RC-2 释放租约后的归属兜底）。
//
// 主读数是 store 的 `Current`：过期租约也把旧行交回来，足够解释"上一任是谁"。
// v24 起宿主异常死亡会在断连时主动 Release（dropHost，RC-2）——Release 保留
// epoch 但清掉 Holder，`Current` 读不出持有者，而崩溃恢复的期号归属
// （interrupted.previous_epoch、takeover 判定，判据见 test/sessiond_recover_test.go）
// 需要这个事实。此时退回**索引行**：noteHostRegistered 在每次授予成功时把
// UPID 写进索引（持久），断连释放不清它（MarkDormant 只在 deregister/evict
// 路径调用）。
//
// 边界：读数仍只用于**解释**与"是否接管"的判定，不参与授予——授予的唯一依据
// 仍是 Acquire（D9）。索引行缺席或 epoch=0（首次注册、deregister 后已 dormant）
// 时如实交回 Current 的零值：干净的交还本来就该按"非接管"解释。
func (s *Server) previousHostReadout(ctx context.Context, current contracthub.Lease, sessionID string) contracthub.Lease {
	if current.Epoch > 0 || s.opts.Index == nil {
		return current
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil || entry.UPID.Epoch == 0 || entry.UPID.SessionID != sessionID {
		return current
	}
	return contracthub.Lease{
		SessionID: sessionID,
		Epoch:     entry.UPID.Epoch,
		UPID:      entry.UPID,
	}
}

// leaseRevokedNotice 是推给旧持有者的 `host.lease_revoked` 载荷。
//
// 它不是"命令"而是"事实通报"：旧宿主要据此停止写入并重新注册（它的写入从现在起
// 一定 EPOCH_STALE）。RevokedEpoch / CurrentEpoch 同时给出，是因为"被推翻了"与
// "被推到第几任"是两件事，驱动面板需要后者。
type leaseRevokedNotice struct {
	SessionID    string            `json:"session_id"`
	RevokedUPID  contracthub.UPID  `json:"revoked_upid"`
	RevokedEpoch uint64            `json:"revoked_epoch"`
	CurrentUPID  contracthub.UPID  `json:"current_upid"`
	CurrentEpoch uint64            `json:"current_epoch"`
	ExpiresAt    time.Time         `json:"expires_at"`
	Reason       string            `json:"reason"`
	RevokedAt    string            `json:"revoked_at"`
	Remedy       string            `json:"remedy"`
	Holder       contracthub.Lease `json:"holder"`
}

// revokedHost 是"需要被撤销的一条连接"：连接句柄 + 它被告知持有的那一版租约。
type revokedHost struct {
	conn *connState
	upid contracthub.UPID
}

// bindHost 记录"这条连接被告知持有这一版租约"，并返回需要撤销的其它连接。
//
// 这张表是**路由表，不是 epoch 真相**（D9）：值的来源只有一处——store 在
// `Acquire` 里刚返回的 `lease`。表里没有"我认为当前 epoch 是几"这种字段，
// 任何判定都要再去问 store，所以它不可能领先/落后于盘。
//
// 同会话的两条连接分三种情况：
//   - 同一段运行（UPID 四段相同）：只是换了连接——摘掉旧路由，**不推撤销**
//     （写权没变，推撤销会让一个健康的宿主停写）；
//   - 不同运行：旧的那条被推翻 → 收 `lease_revoked`；
//   - 同一连接重复 register（幂等续约）：自己不算"其它连接"。
func (s *Server) bindHost(conn *connState, lease contracthub.Lease, projectID string, now time.Time) []revokedHost {
	s.markDriverAsHostConn(conn)
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if s.hosts == nil {
		s.hosts = make(map[string]map[*connState]hostBinding)
	}
	entries := s.hosts[lease.SessionID]
	if entries == nil {
		entries = make(map[*connState]hostBinding)
		s.hosts[lease.SessionID] = entries
	}
	var revoked []revokedHost
	for other, binding := range entries {
		if other == conn {
			continue
		}
		delete(entries, other)
		if binding.upid.Equal(lease.UPID) {
			continue
		}
		revoked = append(revoked, revokedHost{conn: other, upid: binding.upid})
	}
	// 保留可能已有的归属指针：子进程重注册（或幂等续约）不自己重报 Parent 块时，
	// 它仍是那个父会话的子进程，这一格不许被一次重新绑定抹掉。
	binding := entries[conn]
	binding.upid = lease.UPID
	binding.lastSeenAt = now
	binding.projectID = strings.TrimSpace(projectID)
	entries[conn] = binding
	return revoked
}

// touchHost 更新"这条连接还活着"的时间戳（心跳的成功回执已经说明它活着）。
//
// 它不改变任何写权结论：活性是给人看的（撤销/诊断），不是授权依据。
func (s *Server) touchHost(conn *connState, lease contracthub.Lease, now time.Time) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	entries := s.hosts[lease.SessionID]
	if entries == nil {
		entries = make(map[*connState]hostBinding)
		s.hosts[lease.SessionID] = entries
	}
	// 与 bindHost 同一个理由：心跳只刷新"还活着"，不许把归属指针抹掉
	// （子进程的心跳本来也不带 Parent 块）。
	binding := entries[conn]
	binding.upid = lease.UPID
	binding.lastSeenAt = now
	entries[conn] = binding
}

// dropHost 摘掉一条连接的全部路由（连接结束 / 主动 deregister）。
//
// 摘路由之后，对"因此不再有任何绑定"的每个会话**主动释放写权租约**（v24，RC-2）：
// 宿主进程异常死亡时连接 EOF 走到这里，若只摘路由，租约要等 TTL（30s）过期才
// 允许接管——期间每次唤醒的新宿主吃 LEASE_HELD 自退，用户输入 20s 内必然
// HOST_UNREACHABLE。主动释放把"新宿主多久能接管"从 ~30s 压到立即。
//
// 为什么释放是安全的（fencing 论证）：租约是**活性记账，不是写权归属真相**——
// "谁在写"的每一次判定都由 store 在写入时现场 fence（fenceWrite 读 Current）。
// 释放后旧宿主若仍活着继续写：store 读不到有效租约（fail-closed）或读到更新的
// epoch，一律 EPOCH_STALE 拒绝。所以释放租约只影响"新宿主多久能接管"，
// 不影响写权安全；静默放权会造出双写的那条老路（D10）靠的正是 fencing 而不是
// "租约还挂着"。
//
// 为什么用 Background：调用点遍布 serveConn（无 ctx）、sendHostFrame 失败路径与
// deregister handler，穿 ctx 要改一串无收益的签名；Release 是一次本地 store 写
// （有界、快），取消语义对"活性记账的注销"没有意义。
//
// deregister 路径（handleHostDeregister）先 Release 再 dropHost——这里会拿到
// "租约已释放/无持有者"，按正常结局处理，不算错误。
func (s *Server) dropHost(conn *connState) {
	if conn == nil {
		return
	}
	s.hostMu.Lock()
	// orphaned 只在"会话因此不再有任何绑定"时成对收集（sessionID, upid）：
	// 还有别的连接挂着（例如换连接重注册的瞬间）说明写权路由还在，不释放。
	// upid 必须在删除绑定**之前**捕获：删完就查不到了，而 Release 要带完整 UPID。
	type orphanedLease struct {
		sessionID string
		upid      contracthub.UPID
	}
	emptied := make([]string, 0, 2)
	orphaned := make([]orphanedLease, 0, 2)
	for sessionID, entries := range s.hosts {
		if binding, tracked := entries[conn]; tracked {
			delete(entries, conn)
			if len(entries) == 0 {
				delete(s.hosts, sessionID)
				emptied = append(emptied, sessionID)
				orphaned = append(orphaned, orphanedLease{sessionID: sessionID, upid: binding.upid})
			}
		}
	}
	s.hostMu.Unlock()
	// 断连释放租约（RC-2）。
	for _, lease := range orphaned {
		s.releaseOrphanedLease(context.Background(), lease.sessionID, lease.upid)
	}
	// 承载可观测（P0）：这条连接走了、而且这个会话不再有别的连接 → 登记行也走。
	// 留一行"看起来还在承载"的幽灵比没有这一行更坏（读的人会去找一个不存在的 pid）。
	for _, sessionID := range emptied {
		s.forgetHost(sessionID)
		// 崩溃/断连时没有 deregister：这条连接是那一任宿主最后的证据，运行期
		// 观察必须随之作废，否则侧栏会一直显示"进行中"。
		if s.statusLedger != nil {
			s.statusLedger.ResetRunning(sessionID)
		}
	}
	if len(emptied) > 0 {
		s.signalIdleHub()
	}
}

// releaseOrphanedLease 释放一版因连接断开而失去持有者的写权租约。
//
// EPOCH_STALE / 无持有者 = 正常结局（宿主已主动交还，或已被下一任接管），只记
// 日志：deregister 路径先 Release 再 dropHost，这里必然命中该分支。其余失败也只
// 记日志不回错误——调用方是连接收尾路径，没有"回给谁"；真正兜底的是 TTL。
func (s *Server) releaseOrphanedLease(ctx context.Context, sessionID string, upid contracthub.UPID) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil || arbiter == nil {
		// 未装配仲裁（无 --store-path）：没有租约可放，不是错误。
		return
	}
	err := arbiter.Release(ctx, upid)
	switch {
	case err == nil:
		s.logf("断连释放租约：session=%s epoch=%d pid=%d（下一任可用 epoch=0 立即接管）",
			sessionID, upid.Epoch, upid.PID)
	case errors.Is(err, apphub.ErrLeaseStale), errors.Is(err, apphub.ErrLeaseNotFound):
		// 已被接管或已交还：正常结局。
		s.logf("断连释放租约跳过（租约已交还或已被接管）：session=%s epoch=%d: %v",
			sessionID, upid.Epoch, err)
	default:
		s.logf("断连释放租约失败（TTL 兜底，接管延后到租约到期）：session=%s epoch=%d: %v",
			sessionID, upid.Epoch, err)
	}
}

// hostBindingOf 读某会话当前的宿主绑定（测试与诊断用；返回副本）。
func (s *Server) hostBindingOf(sessionID string) (contracthub.UPID, time.Time, bool) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	entries := s.hosts[sessionID]
	for _, binding := range entries {
		return binding.upid, binding.lastSeenAt, true
	}
	return contracthub.UPID{}, time.Time{}, false
}

// pushLeaseRevoked 向被推翻的连接推 `host.lease_revoked`。
//
// 推送失败只记日志、不影响本次 register：**授予已经在 store 里生效了**，这时候
// 回错误给新宿主，只会让它以为自己没拿到写权（于是不敢写），而旧宿主也不会因此
// 恢复写权。真正兜底的是 fencing：旧宿主下一次写一定 EPOCH_STALE。
func (s *Server) pushLeaseRevoked(revoked []revokedHost, granted contracthub.Lease) {
	for _, entry := range revoked {
		if entry.conn == nil || entry.conn.writer == nil {
			continue
		}
		notice := leaseRevokedNotice{
			SessionID:    granted.SessionID,
			RevokedUPID:  entry.upid,
			RevokedEpoch: entry.upid.Epoch,
			CurrentUPID:  granted.UPID,
			CurrentEpoch: granted.Epoch,
			ExpiresAt:    granted.ExpiresAt,
			Reason:       LeaseRevokeReasonTakenOver,
			RevokedAt:    s.opts.Now().UTC().Format(time.RFC3339Nano),
			Remedy:       "停止写入并重新 " + contracthub.MethodHostRegister + "（epoch=0）；带旧 epoch 的任何调用都会被 EPOCH_STALE 拒绝",
			Holder:       granted,
		}
		frame, err := contracthub.NewRequestFrame("", contracthub.MethodHostLeaseRevoked, notice)
		if err != nil {
			s.logf("push lease_revoked: 编码失败（session=%s revoked_epoch=%d）: %v",
				granted.SessionID, notice.RevokedEpoch, err)
			continue
		}
		if err := entry.conn.writer.WriteFrame(frame); err != nil {
			s.logf("push lease_revoked: 写帧失败（session=%s revoked_epoch=%d）: %v",
				granted.SessionID, notice.RevokedEpoch, err)
		}
	}
}
