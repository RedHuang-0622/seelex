package hub

// 方法名——**逐字**对应实施规格 §3 的四张表。协议里方法名是身份，不是文案：
// 改一个字母就是新增方法（而新增方法必须先升 ProtoVersion）。
//
// 未知方法一律显式拒绝（ErrUnknownMethod / LocalCodeUnknownMethod），
// 因为"静默成功"会让驱动把未执行的命令当成已执行。
const (
	// 驱动 → 板（命令面）
	MethodHello             = "hello"
	MethodTurnOn            = "turn.on"
	MethodTurnOff           = "turn.off"
	MethodInteractionAnswer = "interaction.answer"
	MethodSessionCreate     = "session.create"
	MethodSessionResume     = "session.resume"
	MethodSessionEvict      = "session.evict"
	MethodSessionPin        = "session.pin"
	MethodSessionUnpin      = "session.unpin"
	MethodSessionList       = "session.list"
	MethodObserverRegister  = "observer.register"
	MethodObserverAck       = "observer.ack"
	MethodObserverUnreg     = "observer.unregister"
	MethodBoardState        = "board.state"

	// 驱动 → 板：只读面（v2 新增，见 read.go）。窗口口径 = limits.history_window，
	// 翻页必须含接缝行（相邻页重叠 ≥1 行），否则驱动没有行身份可钉视口。
	MethodSessionSnapshot = "session.snapshot"
	MethodSessionHistory  = "session.history"

	// 驱动 → 板：孤儿审批的人工处置（v4 新增，见 orphan.go）。
	//
	// 为什么必须是两个方法而不是一个"清理"命令：孤儿审批的两条路后果相反
	// （作废 / 重新挂上），合成一条就只能靠参数里的字符串区分——那正是
	// "人到底选了哪条"最容易丢失的地方。而且 list 与 dispose 分开，驱动才能
	// 先给人看清楚"判定依据"再让人点。
	MethodOrphanList    = "orphan.list"
	MethodOrphanDispose = "orphan.dispose"

	// 板 → 驱动（推送面）
	MethodEvent        = "event"
	MethodSessionState = "session_state"
	MethodBoardEvent   = "board_event"
	MethodGap          = "gap"
	MethodReplay       = "replay"
	MethodSynced       = "synced"
	MethodError        = "error"

	// 宿主 → 板
	MethodHostRegister        = "host.register"
	MethodHostHeartbeat       = "host.heartbeat"
	MethodHostAppend          = "host.append"
	MethodHostApprovalOpen    = "host.approval.open"
	MethodHostApprovalClosed  = "host.approval.closed"
	MethodHostSubsessionSpawn = "host.subsession.spawned"
	MethodHostSubsessionExit  = "host.subsession.exited"
	MethodHostDrained         = "host.drained"
	MethodHostDeregister      = "host.deregister"

	// 板 → 宿主
	MethodHostDeliver      = "host.deliver"
	MethodHostInterrupt    = "host.interrupt"
	MethodHostResolve      = "host.resolve"
	MethodHostDrain        = "host.drain"
	MethodHostKill         = "host.kill"
	MethodHostLeaseRevoked = "host.lease_revoked"
)

// MethodDirection 标识方法属于哪条方向。方向错了不是"兼容"，是错投。
type MethodDirection string

// 四个方向（§3 的四张表）。
const (
	DirectionDriverToBoard MethodDirection = "driver_to_board"
	DirectionBoardToDriver MethodDirection = "board_to_driver"
	DirectionHostToBoard   MethodDirection = "host_to_board"
	DirectionBoardToHost   MethodDirection = "board_to_host"
)

// DriverToBoardMethods 返回驱动 → 板的全部方法（§3 表二）。
func DriverToBoardMethods() []string {
	return []string{
		MethodHello,
		MethodTurnOn,
		MethodTurnOff,
		MethodInteractionAnswer,
		MethodSessionCreate,
		MethodSessionResume,
		MethodSessionEvict,
		MethodSessionPin,
		MethodSessionUnpin,
		MethodSessionList,
		MethodObserverRegister,
		MethodObserverAck,
		MethodObserverUnreg,
		MethodBoardState,
		MethodSessionSnapshot,
		MethodSessionHistory,
		MethodOrphanList,
		MethodOrphanDispose,
	}
}

// BoardToDriverMethods 返回板 → 驱动的全部推送方法（§3 表二右列）。
func BoardToDriverMethods() []string {
	return []string{
		MethodEvent,
		MethodSessionState,
		MethodBoardEvent,
		MethodGap,
		MethodReplay,
		MethodSynced,
		MethodError,
	}
}

// HostToBoardMethods 返回宿主 → 板的全部方法（§3 表三）。
func HostToBoardMethods() []string {
	return []string{
		MethodHostRegister,
		MethodHostHeartbeat,
		MethodHostAppend,
		MethodHostApprovalOpen,
		MethodHostApprovalClosed,
		MethodHostSubsessionSpawn,
		MethodHostSubsessionExit,
		MethodHostDrained,
		MethodHostDeregister,
	}
}

// BoardToHostMethods 返回板 → 宿主的全部方法（§3 表四）。
func BoardToHostMethods() []string {
	return []string{
		MethodHostDeliver,
		MethodHostInterrupt,
		MethodHostResolve,
		MethodHostDrain,
		MethodHostKill,
		MethodHostLeaseRevoked,
	}
}

// MethodsByDirection 返回某个方向的全部方法；未知方向返回 nil。
func MethodsByDirection(direction MethodDirection) []string {
	switch direction {
	case DirectionDriverToBoard:
		return DriverToBoardMethods()
	case DirectionBoardToDriver:
		return BoardToDriverMethods()
	case DirectionHostToBoard:
		return HostToBoardMethods()
	case DirectionBoardToHost:
		return BoardToHostMethods()
	default:
		return nil
	}
}

// MethodDirectionOf 查方法所属方向；未知方法返回 false（调用方必须显式拒绝）。
func MethodDirectionOf(method string) (MethodDirection, bool) {
	for _, direction := range []MethodDirection{
		DirectionDriverToBoard,
		DirectionBoardToDriver,
		DirectionHostToBoard,
		DirectionBoardToHost,
	} {
		for _, known := range MethodsByDirection(direction) {
			if known == method {
				return direction, true
			}
		}
	}
	return "", false
}

// IsKnownMethod 判断方法名是否在契约方法表内。
func IsKnownMethod(method string) bool {
	_, ok := MethodDirectionOf(method)
	return ok
}
