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

// 租约定参（实施规格 §1 D28，wi-p1-lease 定的两个常量）。
//
// 依据（为什么是这两个数）：
//   - **`LeaseTTL = 30s`**：它同时是"崩溃到可接管"的最坏等待上界。P2 的判据是
//     "`kill -9` 宿主后 30s 内接管"（§4 `wi-p2-recover`），把 TTL 定成 30s 之后，
//     "租约到期即可接管"与那条判据是同一个数字，不需要再引入"判活"这条捷径
//     （D10 禁止用 PID 判活：PID 会复用，判活判错就是双写）。
//   - **`HeartbeatInterval = LeaseTTL / 3 = 10s`**：三次机会——单次心跳丢包/调度
//     抖动不至于失权，而连续两次失约仍留一次。这个"TTL/3"不是新发明的口径：
//     `store/root/data_root_lock.go` 的数据根锁心跳就是 `stale_after/3` 并夹在
//     10s–120s（文件头第 2 条），10s 恰好落在它的下限。两套租约用同一个续租
//     节奏，运维只需要记一个数。
//
// 定参的**边界**：TTL 不接受对端指定（`host.register` 的参数里没有 ttl 字段）。
// 允许宿主报 TTL 等于让"我不想被接管"变成一个可以自己声明的权利。
const (
	// LeaseTTL 是一版写权租约的有效期；过期即无持有者，接管方以 epoch=0 拿 旧+1。
	LeaseTTL = 30 * time.Second
	// HeartbeatInterval 是宿主应发的续租间隔（= LeaseTTL/3）。
	HeartbeatInterval = LeaseTTL / 3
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

// hostRegisterParams 是 host.register 的参数：宿主报告"我是谁"（UPID 四段）。
//
// 首次注册 / 崩溃后接管都传 `epoch = 0`（"我不知道自己是第几任"），由 store 分配
// `当前+1`；带着旧的非零 epoch 来只能在**自己还是当前持有者**时续上，否则 EPOCH_STALE。
type hostRegisterParams struct {
	UPID contracthub.UPID `json:"upid"`
	// Parent 是**子进程**（subsession）额外携带的归属块；主宿主不带（nil / 全空）。
	//
	// 形状直接复用 `contract/hub.SubsessionIdentity`（不在这里另造一份身份类型），
	// 字段口径：
	//   - SubID      子进程在父会话下的稳定标识，必须与父宿主 `host.subsession.spawned`
	//                上报的 `sub.sub_id` **是同一个值**（它是投影去重与路由的唯一键）；
	//   - ParentUPID 父宿主完整 UPID 的 `UPID.Key()` 形态（`sid|e<epoch>|p<pid>|<started_at>`），
	//                板子取第一段作为**父会话 ID**——归属解析（hostlink.go）要的就是它；
	//   - Role / Kind / WorkItemID 原样进索引投影；PID / Epoch 以**自己的租约**为准（见下）。
	//
	// ## 一个必须显式拍板的设计点：子会话要不要领自己的写租约？
	//
	// **领。而且是走这条现成的 host.register，不新造第二套租约/写权模型。**
	// 理由（三条，缺一条都得重开这个决定）：
	//  1. 子进程是一个真 sessiond：它写自己的会话事件库（`host.append` 的 fencing 要
	//     判"你是不是当前写者"）。它不领租约就没法 append，而给它一条"免 fence"的旁路
	//     等于把 40 个方法名依赖的 epoch/fencing 语义开一个洞。
	//  2. 租约模型本身就是"**每个会话**最多一个写者"（D9），子会话是一个会话，
	//     落进这个模型不需要任何新概念：它用自己的 session_id 申请、拿自己的 epoch。
	//     lru_rpc.go 里那句"子会话不单独领租约（D6）"约束的是**不要为子会话另开一套
	//     写权体系**（第二套 lease、父租约的从属副本之类），不是"子进程不许有写权"；
	//     本次一行租约判定都没改，D6 因此不破。
	//  3. 额外只带一个 Parent 块：板子据此把这条连接挂到父会话的**归属解析链**
	//     （hostlink.go 的 hostConnFor，同一张路由表）并把身份写进父会话的索引投影。
	//     归属是路由事实，写权是 lease 事实，两件事各在各的表里，不互相冒充。
	//
	// 前提（不满足会得到显式错误，不会静默串会话）：子进程的 `upid.session_id` 必须
	// 与父会话不同——相同就等于两个进程抢同一个会话的写权，那本来就该是 LEASE_HELD。
	Parent *contracthub.SubsessionIdentity `json:"parent,omitempty"`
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
		return nil, nil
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
	parentSessionID, ok := sessionIDOfUPIDKey(identity.ParentUPID)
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

// sessionIDOfUPIDKey 从 `UPID.Key()` 形态里取会话 ID（第一段）。
//
// 为什么按 Key 形态解析而不是要求一个新字段：`SubsessionIdentity.ParentUPID` 在
// 契约里就写明是"父宿主完整 UPID"，`UPID.Key()` 是它既有的字符串形态
// （`contract/hub/identity.go`，索引/日志共用同一口径）。四段缺一即判非法——
// 宁可显式拒绝，也不要从一个半截字符串里"猜"父会话。
func sessionIDOfUPIDKey(key string) (string, bool) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return "", false
	}
	segments := strings.Split(trimmed, "|")
	if len(segments) != 4 {
		return "", false
	}
	for _, segment := range segments {
		if strings.TrimSpace(segment) == "" {
			return "", false
		}
	}
	return segments[0], true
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

type hostRegisterResult struct {
	Lease contracthub.Lease `json:"lease"`
	// Registered 为 true 表示这一版租约已授予本 UPID（不是"排队中"）。
	Registered bool `json:"registered"`
	// EpochAssigned 为 true 表示 epoch 由 store 新分配（请求里带的是 0）。
	EpochAssigned bool `json:"epoch_assigned"`
	// PreviousEpoch 是上一任占用的期号（0 = 这个会话还没有过写者）。
	PreviousEpoch uint64 `json:"previous_epoch,omitempty"`
	// Takeover 为 true 表示这一次是**接管**（上一任期号 +1），而不是首次注册/幂等续约。
	Takeover bool `json:"takeover,omitempty"`
	// InterruptedTurns 是板在本次接管里补写成 `turn.interrupted` 的回合（wi-p2-recover）。
	// 宿主把它打进日志：崩溃现场与时间线补写是两件不同的事实，运维要能对上。
	InterruptedTurns []string `json:"interrupted_turns,omitempty"`
	// LeaseTTLMS / HeartbeatIntervalMS 让宿主不必把 TTL 常量抄一份（抄一份就会漂移）。
	LeaseTTLMS          int64  `json:"lease_ttl_ms"`
	HeartbeatIntervalMS int64  `json:"heartbeat_interval_ms"`
	ServerTime          string `json:"server_time"`
}

// handleHostRegister 申请写权：冲突 → LEASE_HELD（错误体带当前持有者），
// 旧 epoch → EPOCH_STALE；授予成功则向同会话的旧持有者推 lease_revoked，
// 并在本次授予是"接管"时补写上一任留下的未完成回合（wi-p2-recover）。
func handleHostRegister(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	arbiter, refused := s.leaseArbiter()
	if refused != nil {
		return nil, refused
	}
	var params hostRegisterParams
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
	revoked := s.bindHost(conn, lease, now)
	s.pushLeaseRevoked(revoked, lease)
	s.noteHostRegistered(ctx, lease)
	// 子进程：写权已经在它自己的会话名下（上面这一行就是全部，两套模型不存在），
	// 这里只是把**归属**登记到父会话——路由链（hostlink.go 的同一张路由表）
	// 与索引投影（m0 §6.3）各写一格，二者都不参与"谁是写者"的判定。
	if parent != nil {
		s.bindSubsessionHost(conn, lease, *parent, now)
		s.upsertSubsession(ctx, parent.sessionID, childSubsessionIdentity(*parent, lease))
		s.residency.NoteSubsessionIdentified(parent.sessionID, parent.subID, true)
		s.logf("host.register 子进程：child_session=%s parent=%s sub=%s epoch=%d pid=%d",
			lease.SessionID, parent.sessionID, parent.subID, lease.Epoch, lease.UPID.PID)
	}
	// 宿主起来 = 这个会话真的被使用了（真实活动，写 LastActiveAt）。
	s.noteActivity(ctx, lease.SessionID)
	result := &hostRegisterResult{
		Lease:               lease,
		Registered:          true,
		EpochAssigned:       upid.Epoch == 0,
		PreviousEpoch:       previous.Epoch,
		Takeover:            takeoverWasTakenOver(previous, lease),
		LeaseTTLMS:          LeaseTTL.Milliseconds(),
		HeartbeatIntervalMS: HeartbeatInterval.Milliseconds(),
		ServerTime:          now.Format(time.RFC3339Nano),
	}
	// 崩溃接管：只有"新的一届"（请求带 0，store 分配了新期号）才可能换了写者。
	// 同一段运行的幂等续约会走到这里但找不到未完成回合（补写是幂等的：
	// interrupted 一旦落盘，那一轮就结案了），所以不需要额外的去重状态。
	if upid.Epoch == 0 {
		record := s.recoverAfterTakeover(ctx, lease, previous, len(revoked))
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

// hostHeartbeatParams 是宿主心跳：upid 里带着它以为的 epoch（用于 fencing）。
type hostHeartbeatParams struct {
	UPID contracthub.UPID `json:"upid"`
	// BusyReasons 是宿主侧声明"我现在不可淘汰"的理由（设计 §4.4）。
	//
	// 它存在的唯一理由是：**有些忙只在宿主进程里看得见**（后台作业 bash_bg 未收口）。
	// 板子看不到那些作业，只能由宿主上报。语义是"最新快照"（每次心跳覆盖），
	// 不是增量——增量一旦丢一次心跳就会永远忙。
	BusyReasons []string `json:"busy_reasons,omitempty"`
	// Phase 是宿主自报的承载阶段（P0：`idle|busy|draining|drained`）。
	//
	// 为什么挂在心跳里而不是新增方法：`host.heartbeat` 本来就是"我还活着 + 我现在
	// 什么状态"这条 10s 的既有事实面，多一格字段是**只加不删**；新开一个
	// `host.phase` 方法则要升协议版本，而 P0 的承诺是"不改行为"。
	// 缺省（空串）= 宿主没报，登记表保持上一次观测，不猜。
	Phase string `json:"phase,omitempty"`
}

type hostHeartbeatResult struct {
	Lease               contracthub.Lease `json:"lease"`
	LeaseTTLMS          int64             `json:"lease_ttl_ms"`
	HeartbeatIntervalMS int64             `json:"heartbeat_interval_ms"`
	ServerTime          string            `json:"server_time"`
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
	var params hostHeartbeatParams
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
	return &hostHeartbeatResult{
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
// 进程**崩溃**不走这里：崩溃由租约到期接管（D10），不靠 PID 判活、也不靠
// "连接断了就放权"——连接断掉可能只是网络/管道故障，静默放权会让两个宿主都
// 以为自己能写。所以断连时本文件只摘掉路由，不释放租约。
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
func (s *Server) bindHost(conn *connState, lease contracthub.Lease, now time.Time) []revokedHost {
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
func (s *Server) dropHost(conn *connState) {
	if conn == nil {
		return
	}
	s.hostMu.Lock()
	emptied := make([]string, 0, 2)
	for sessionID, entries := range s.hosts {
		if _, tracked := entries[conn]; tracked {
			delete(entries, conn)
			if len(entries) == 0 {
				delete(s.hosts, sessionID)
				emptied = append(emptied, sessionID)
			}
		}
	}
	s.hostMu.Unlock()
	// 承载可观测（P0）：这条连接走了、而且这个会话不再有别的连接 → 登记行也走。
	// 留一行"看起来还在承载"的幽灵比没有这一行更坏（读的人会去找一个不存在的 pid）。
	for _, sessionID := range emptied {
		s.forgetHost(sessionID)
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
