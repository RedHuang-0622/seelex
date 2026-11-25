package session

import (
	"errors"
	"fmt"
)

// writescope.go — 写权边界（实施规格 §1 D11、§4 P3 `wi-p3-store`）。
//
// 落点（P6 `wi-p6-store-root-shrink`）：本文件的类型原本在根包 `store/writescope.go`。
// 写权边界回答的是"哪个进程能写哪个会话"——这是会话域的判据，不是存储布局机制，
// 所以归位会话域包；根包只留 `guardWriteScope`（写路径上的唯一入口，签名里带
// `*storeEngine`，属于根包的引擎内部判据）。
//
// 多进程共用一个数据根之后，"谁能写哪一块"不能再靠数据根文件锁回答：那把锁在
// `limits.runtime.allow_multi_process=true` 时**退化为诊断**（不持锁、不续租、不删
// 别人的记录，见 store/root/data_root_lock.go）。于是纪律必须由写者身份来守：
//
//   - hub（`HostRoleHub`）：全权。跨会话破坏性操作（会话删除 / 淘汰 / 退役 /
//     保留策略执行 / 索引重建）**只有它能做**——它持有索引与 LRU 判定所需的全局事实。
//   - sessiond（`HostRoleSessiond`）：只写自己承载的那**一个**会话
//     （`session-<mainID>/…` 及其 `subagent_*` / 角色子树）。别人的会话只在读侧可见。
//
// 拒绝是**显式错误**（`ErrCrossSessionWrite`），不是静默失败也不是静默成功：后者
// 会让"我以为删掉了"和"其实没删"在盘上长得一样，而这两件事的补救方式完全相反。
//
// 不做什么（同样重要）：
//   - **不做文件锁**：同会话双写由 per-session lease + epoch 拦（D12，`EPOCH_STALE`），
//     文件锁只管数据根级互斥；
//   - **不另开数据根、不另建造第二套编排**：scope 只是挂在既有 storeEngine 上的一个
//     判据字段，容量为零。

// HostRole 是写权主体身份（D11 里的两种写者）。
type HostRole string

const (
	// HostRoleHub 是控制板：跨会话操作的唯一 owner（同时也是 LRU/索引的事实持有者）。
	HostRoleHub HostRole = "hub"
	// HostRoleSessiond 是会话宿主：一会话一进程，只写自己那一个会话。
	HostRoleSessiond HostRole = "sessiond"
)

// ErrCrossSessionWrite 是"越出写权边界"的统一判据。
//
// 用 `errors.Is` 判定，不要比对文案：会话宿主把这条错误上行给 hub 时，hub 需要能
// 分辨"越权"与"存储坏了"——前者是纪律（该由 hub 来做），后者是故障。
var ErrCrossSessionWrite = errors.New("session storage: cross-session write refused (D11 write scope)")

// WriteScope 是一个进程被允许写的会话集合。
//
// 零值语义：`nil *WriteScope` = 全权（hub / 单进程主程序 / 测试）。
// 非 nil 且 `Role == HostRoleHub` 也等于全权（把"我是 hub"写成数据，而不是靠不传）。
type WriteScope struct {
	// Role 是主体身份：hub（全权）或 sessiond（只写 SessionID 一个）。
	Role HostRole
	// SessionID 是 sessiond 承载的会话。Role=sessiond 时必填。
	SessionID string
	// Subsession 标记该会话是否为子代理/子会话（写入 guide.json 供扫描识别）。
	Subsession bool
	// Ephemeral 标记该子会话是否为临时会话（退出时清理，重启扫描跳过索引）。
	Ephemeral bool
}

// Unrestricted 报告本 scope 是否全权（nil 也算全权）。
func (scope *WriteScope) Unrestricted() bool {
	if scope == nil {
		return true
	}
	return scope.Role == HostRoleHub || scope.Role == ""
}

// Allows 判定一次写是否落在边界内。全权 → nil；越界 → 包 `ErrCrossSessionWrite`
// 并说清三件事：想写哪个会话、本进程是谁、该由谁来做。
func (scope *WriteScope) Allows(sessionID, operation string) error {
	if scope.Unrestricted() {
		return nil
	}
	if sessionID == scope.SessionID {
		return nil
	}
	return fmt.Errorf(
		"%w: 本进程是 %s，只承载会话 %q，不得%s会话 %q；"+
			"跨会话破坏性操作（淘汰/退役/保留策略/索引重建/会话删除）只能由 hub 执行——"+
			"请把该请求发给 hub（例如 session.evict / 会话删除 RPC），不要在宿主进程里直连存储",
		ErrCrossSessionWrite, scope.Role, scope.SessionID, operation, sessionID)
}

// SessionScope 是会话宿主的便捷构造（sessiond / subsession）。
func SessionScope(sessionID string) *WriteScope {
	return &WriteScope{Role: HostRoleSessiond, SessionID: sessionID}
}

// SubsessionScope 是子会话宿主的便捷构造，记录 subsession 与 ephemeral 标记。
func SubsessionScope(sessionID string, ephemeral bool) *WriteScope {
	return &WriteScope{
		Role:       HostRoleSessiond,
		SessionID:  sessionID,
		Subsession: true,
		Ephemeral:  ephemeral,
	}
}

// HubScope 是控制板的全权构造（写出来是让人看见"这里确实全权"）。
func HubScope() *WriteScope { return &WriteScope{Role: HostRoleHub} }
