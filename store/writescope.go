package store

// writescope.go — 写路径上的写权判据入口（D11）。
//
// 写权边界的**类型**（`HostRole` / `WriteScope` / `ErrCrossSessionWrite` /
// `SessionScope` / `HubScope` / `Allows`）已归位会话域包 `store/session`
// （P6 `wi-p6-store-root-shrink`）：那是会话域的判据，不是存储布局机制。
//
// 本文件只剩 `guardWriteScope`：它的签名里有 `*storeEngine`，是根包引擎内部的
// 唯一写前判据，搬不走也不该搬——搬走就要把引擎字段暴露给领域包。

// guardWriteScope 是写路径上的唯一入口：每次写前问一次边界。
// operation 是人话里的动作名（"写/删除/淘汰…"），会出现在拒绝文案里。
//
// 刻意写成**自由函数**而不是 storeEngine 的方法：store 根包有一道棘轮
// （store/god_type_ratchet_test.go，plan.md §10.2 规则 4）——上帝类型只许收缩，
// 新能力应进领域包。写权边界是判据，不是新能力，所以落成函数。
func guardWriteScope(store *storeEngine, key Key, operation string) error {
	if store == nil || store.scope == nil {
		return nil
	}
	return store.scope.Allows(key.SessionID, operation)
}
