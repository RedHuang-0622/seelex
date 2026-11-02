package hub

import (
	"encoding/json"
	"errors"
	"fmt"
)

// 线上协议错误码——**逐字**对应实施规格 §3「错误码」一行（13 个，不多不少）。
//
// 这些常量是拒绝语义的唯一身份：宿主/板/驱动都按 code 判定，
// 不得再说一套自己的字符串（措辞会漂移，code 不会）。
const (
	ErrCodeVersionUnsupported = "VERSION_UNSUPPORTED"
	ErrCodeHubMismatch        = "HUB_MISMATCH"
	ErrCodeHubUnreachable     = "HUB_UNREACHABLE"
	ErrCodeSessionNotFound    = "SESSION_NOT_FOUND"
	ErrCodeSessionBusy        = "SESSION_BUSY"
	ErrCodeLeaseHeld          = "LEASE_HELD"
	ErrCodeEpochStale         = "EPOCH_STALE"
	ErrCodeSurfaceMismatch    = "SURFACE_MISMATCH"
	ErrCodeSiteConflict       = "SITE_CONFLICT"
	// ErrCodeSubsessionLimit 是**板侧**拒绝派生的唯一理由码：会话级子会话数已达上限。
	//
	// **今天它是预留码**（W10 定案，2026-11-03）：全仓没有任何生产代码返回它。
	// 理由不是"漏了"，而是判定点还不存在——按 §4.1，这条判定属于板侧在发
	// `host.subsession.spawn` 之前读自己的 `SessionEntry.SubsessionCount`，
	// 而 hub 侧今天**还没有**这条命令的发送路径（`test/subsession_process_test.go`
	// 的"缺口 1/2"用例就在登记这件事）。
	//
	// 接线点（将来只在这一处判，不要在宿主侧补一份）：板侧在 `host.subsession.spawn`
	// 发送前比对会话级计数 → 超限则不发送、按本码回绝；宿主侧的同名分支只负责
	// "本进程没接子进程面"与"会话不是自己承载的"两种拒因（见
	// `boot/sessiond_host.go` 的 spawnSubsession）。
	//
	// **不得删除**：13 个协议错误码是固定集合（C3），删了就是协议面变更，
	// 而且会让将来接线时多一次版本讨论。
	ErrCodeSubsessionLimit   = "SUBSESSION_LIMIT"
	ErrCodeCapabilityMissing = "CAPABILITY_MISSING"
	ErrCodeQueueFull         = "QUEUE_FULL"
	ErrCodeHostUnreachable   = "HOST_UNREACHABLE"
)

// ErrorCodes 按 §3 的表格顺序返回全部 13 个协议错误码（返回副本，调用方可排序）。
func ErrorCodes() []string {
	return []string{
		ErrCodeVersionUnsupported,
		ErrCodeHubMismatch,
		ErrCodeHubUnreachable,
		ErrCodeSessionNotFound,
		ErrCodeSessionBusy,
		ErrCodeLeaseHeld,
		ErrCodeEpochStale,
		ErrCodeSurfaceMismatch,
		ErrCodeSiteConflict,
		ErrCodeSubsessionLimit,
		ErrCodeCapabilityMissing,
		ErrCodeQueueFull,
		ErrCodeHostUnreachable,
	}
}

// IsKnownErrorCode 判断 code 是否在 13 个协议错误码内。
func IsKnownErrorCode(code string) bool {
	for _, known := range ErrorCodes() {
		if code == known {
			return true
		}
	}
	return false
}

// LocalCodeUnknownMethod 是**本地**拒绝码：不在 §3 的 13 个协议错误码内。
//
// 它对应"未知方法显式拒绝"（向前兼容只允许加字段，不允许加方法名）：
// 收到不认识的方法必须回错，不能静默成功。名字故意不叫 ErrCode*，
// 以免与协议错误码表混淆。
const LocalCodeUnknownMethod = "UNKNOWN_METHOD"

// ProtocolError 是帧里的 error 对象（设计 §4.5：code / message / remedy）。
//
// Remedy 给"下一步怎么办"（重新发现、重启板子、换会话……），
// 让驱动不必靠猜把用户卡在死路上。
type ProtocolError struct {
	Code    string          `json:"code"`
	Message string          `json:"message,omitempty"`
	Remedy  string          `json:"remedy,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error 让 ProtocolError 可当普通 error 使用。
func (e *ProtocolError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// NewProtocolError 构造协议错误；code 必须是 13 个协议错误码之一（否则 panic 级 bug）。
func NewProtocolError(code, message string) *ProtocolError {
	if !IsKnownErrorCode(code) {
		panic("hub: unknown protocol error code " + code)
	}
	return &ProtocolError{Code: code, Message: message}
}

// NewUnknownMethodError 构造"未知方法"的本地拒绝。
func NewUnknownMethodError(method string) *ProtocolError {
	return &ProtocolError{
		Code:    LocalCodeUnknownMethod,
		Message: "unknown method " + method,
		Remedy:  "检查协议版本；方法名只能由 contract/hub 的方法常量表给出",
	}
}

// WithRemedy 追加处置建议（链式，返回同一指针）。
func (e *ProtocolError) WithRemedy(remedy string) *ProtocolError {
	if e != nil {
		e.Remedy = remedy
	}
	return e
}

// ErrorCodeOf 从错误链里取出协议错误码；不是 ProtocolError 则返回空串。
func ErrorCodeOf(err error) string {
	var protocol *ProtocolError
	if errors.As(err, &protocol) && protocol != nil {
		return protocol.Code
	}
	return ""
}

// IsErrorCode 判断错误链上是否携带指定协议错误码。
func IsErrorCode(err error, code string) bool {
	return ErrorCodeOf(err) == code
}

// WrapProtocolError 把底层错误包装成协议错误并保留原因（errors.Is/As 仍可穿透）。
func WrapProtocolError(code, message string, cause error) error {
	protocol := NewProtocolError(code, message)
	if cause == nil {
		return protocol
	}
	return fmt.Errorf("%w: %w", protocol, cause)
}
