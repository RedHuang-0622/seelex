package dto

// 本文件是**孤儿审批处置**的结论词表（`orphan_dispose` 条目的 `option` 列）。
//
// 为什么单独一个文件而不是塞进 `decision.go`：那个文件已到行数预算边上，
// 而"处置结论"是这套账本里唯一一组**互相排斥、后果相反**的取值，独立成篇
// 更好读，也方便线上形状（`contract/hub/orphan.go`）直接复用同一份字面量。
//
// 为什么是两条、不能合并成一条"已处置"：作废与重新挂上的后果相反——
//
//	作废     ：这张卡不再算数，别再挡住会话（决策点作废，**不是**替人拍板）；
//	重新挂上 ：它仍然有效，继续等人拍板（卡片留着，会话继续被它挡住）。
//
// 合成一个状态的话，审计就答不出人到底选了哪条，看板也只能自己猜。
const (
	// DecisionDisposeVoid：人已知悉并作废。
	//
	// 作废**不写**结论选项：说"同意"或"拒绝"都是替人做了裁决，而人当时说的是
	// "这张卡我不再等了"。所以它落的是 `orphan_dispose{void}`，绝不是
	// `decision{approve|deny}`。
	DecisionDisposeVoid = "void"
	// DecisionDisposeReattach：人确认仍有效、重新挂上（卡片继续挂着等人拍板）。
	//
	// 折账时它**不**把提案标成已结案（见 store/decision/fold.go 的
	// `Claimed`）——标成结案会让看板「待你拍板」列凭空少一张最该被看见的卡。
	DecisionDisposeReattach = "reattach"
)

// DecisionDispositions 返回处置结论词表（稳定序：void 在前，与看板列顺序一致）。
func DecisionDispositions() []string {
	return []string{DecisionDisposeVoid, DecisionDisposeReattach}
}

// IsDecisionDisposition 判断处置结论是否在词表内。
//
// 校验它而不是"随便写个词"：账本是 append-only，写错的处置结论再也改不回来
// （只能再追加一条 correction），所以入口就把外来词挡掉——宁可当场拒绝，
// 也不要账本里留下一行没人解释得清的历史。
func IsDecisionDisposition(action string) bool {
	for _, candidate := range DecisionDispositions() {
		if action == candidate {
			return true
		}
	}
	return false
}
