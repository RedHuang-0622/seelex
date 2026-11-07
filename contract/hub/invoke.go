package hub

import (
	"encoding/json"
	"errors"
)

// ErrInvokeMissingMethod 表示 host.invoke 没说自己要调哪个方法。
var ErrInvokeMissingMethod = errors.New("hub: host.invoke 缺少 method")

// invoke.go —— 板 → 宿主的**单元调用**（v8 的传输隧道）。
//
// ## 为什么需要它（实测推出的结论，不是设计偏好）
//
// 板今天没有执行面：它要么自己链 `store` 查库（`boot/hub.go` 的 `Reads`），要么没有。
// 而 105 个前端方法里有 89 个要落到 owner（真正的实现在 sessiond 进程里）。
// plan §8.3 原来估"26–30 条协议方法"，逐条实测后发现真正的缺口不是"方法太少"，
// 而是**没有一条能把调用送进 sessiond 并取回结果的通路**——先把方法表铺开，
// 只会得到一批恒回 METHOD_NOT_IMPLEMENTED 的 handler（见 w1-contract-census §11）。
//
// ## 为什么是隧道而不是 26 条方法
//
// 每条 unit 方法都新增一个协议常量，意味着：方法名成为跨版本契约的一部分、每加一条
// 就要升一次版本、驱动侧的兼容矩阵跟着膨胀。而板与宿主是**同一台机器上的两个进程、
// 同一个 install_id、同一份产物**——它们之间本来就不需要"跨版本兼容"。
//
// 所以：**传输层只留一条 `host.invoke`，方法名由 unit 注册表在宿主侧显式认领**。
// 这不是"任意透传"：
//   - 宿主只回答它**注册过**的方法（未注册 → METHOD_NOT_IMPLEMENTED，不猜语义）；
//   - 板侧只转它自己方法表里有的方法（见 sessionunit 的调用点）；
//   - 参数与结果各自是一段原始 JSON，形状由 unit 自己定，协议不为它们背书。
//
// 这条决定（D22）**取代**了 plan §8.3 的"26–30 条新方法"估算：协议面从 26 条降到 1 条，
// 而 unit 依旧各自持有自己的形状与判据。

// HostInvokeParams 是板发起的一次单元调用。
type HostInvokeParams struct {
	// Method 是 unit 方法名（例如 "session.meta"），由**宿主侧注册表**决定认不认。
	Method string `json:"method"`
	// Params 是该方法自己的参数 JSON；可以缺省（无参方法）。
	//
	// 用 json.RawMessage 而不是 []byte：后者在 JSON 里会被 **base64** 编码，
	// 于是线上形状变成一串看不懂的字符串，人用肉眼对着帧查问题时也帮不上忙。
	Params json.RawMessage `json:"params,omitempty"`
	// Actor is the routed driver identity attached by the hub, never by the
	// driver-supplied unit params. Owners use it for audit facts without
	// trusting a caller-controlled field.
	Actor *HostInvokeActor `json:"actor,omitempty"`
	// TimeoutMS is the caller-visible execution budget. The hub uses it to
	// propagate the same deadline into the sessiond handler, so an owner call
	// cannot outlive the pending RPC and block the host receive loop forever.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// HostInvokeActor identifies the driver whose request reached the owner.
type HostInvokeActor struct {
	DriverID   string `json:"driver_id,omitempty"`
	DriverKind string `json:"driver_kind,omitempty"`
}

// Validate 只检查"这条调用有没有说自己要调谁"。
//
// 不在这里校验 Method 是否属于某个白名单：白名单在**宿主侧注册表**里，
// 板不该持有第二份（否则两处名单迟早不一致，而分歧会表现为"板说可以、宿主说不认识"）。
func (p HostInvokeParams) Validate() error {
	if p.Method == "" {
		return ErrInvokeMissingMethod
	}
	return nil
}

// 回执**不再套一层信封**：结果帧的 `result` 直接就是 handler 返回值的 JSON。
//
// 为什么不信封化：信封只会让线上多一层"result 里再放一个 result"，而调用方要的
// 永远是 handler 那段 JSON 本身；多一层就多一处形状要维护，也更容易出现
// "外层对、内层空"这种最难查的错。
