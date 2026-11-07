package hub

// shutdown.go —— `board.shutdown` 的线上形状（v7，P2 `residency-cascade`）。
//
// 一句话口径：**托盘"退出"是唯一真退出**，它必须能表达"整台机器收工"。这条命令
// 由驱动发给板，板负责把它翻成逐宿主的收尾，然后（可选）自己退出。
//
// 三条纪律：
//  1. **回执不等收尾**：板受理之后立刻回 `{accepted, hosts[], mode}`。等它收完
//     再回，驱动就会卡在一条 RPC 上——而托盘的"退出"必须立刻让人看到反应。
//     真实的收尾事实由推送面告知（逐条 `host.drained`，最后是板自己退出）。
//     `wait=true` 是调用方显式请求的同步屏障：只等 sessiond 全部退出，仍不等待
//     frontend/hub 生命周期；用于保证关窗发生在会话宿主收完之后。
//  2. **不新增错误码**：形状不对回既有的 `CAPABILITY_MISSING` + remedy；
//     `errors.go` 仍然是 13 个（"只加不删"包含"不因为新命令加新码"）。
//  3. **幂等**：板已经在收尾时再收到一次，照旧回 `accepted=true` 与当前在册宿主，
//     不重复下发、不因为"点了两次退出"而变成两套收尾。

// 收尾口径（与 `boot.ShutdownMode` 同词表）。
const (
	// ShutdownModeDrain：先让宿主自己收尾（等在途回合落盘），超时才强杀。
	ShutdownModeDrain = "drain"
	// ShutdownModeForce：直接强杀（人已经明确不等了）。
	ShutdownModeForce = "force"
)

// DefaultShutdownTimeoutMS 是级联收尾的缺省预算（主文档 §8.6：8s）。
//
// 为什么是 8 秒而不是"跟着宿主的 DrainDeadline（30s）"：托盘的"退出"是人按的，
// 人愿意等的是个位数秒；等不到就该由板兜底杀掉并**留下一条 `failed` 记录**，
// 而不是让人对着一个没反应的托盘猜。
const DefaultShutdownTimeoutMS = 8000

// BoardShutdownParams 是 `board.shutdown` 的请求。
type BoardShutdownParams struct {
	// Mode 留空 = drain。
	Mode string `json:"mode,omitempty"`
	// TimeoutMS 留空/<=0 = DefaultShutdownTimeoutMS。
	TimeoutMS int `json:"timeout_ms,omitempty"`
	// Wait makes the RPC return only after all claimed hosts are gone (or have
	// been killed by the bounded timeout). Default false preserves the accepted
	// receipt semantics.
	Wait bool `json:"wait,omitempty"`
}

// Normalized 归一化请求，并对词表外的 mode 显式失败（不把未知口径当 drain）。
func (p BoardShutdownParams) Normalized() (BoardShutdownParams, bool) {
	mode := p.Mode
	switch mode {
	case "":
		mode = ShutdownModeDrain
	case ShutdownModeDrain, ShutdownModeForce:
	default:
		return BoardShutdownParams{}, false
	}
	timeout := p.TimeoutMS
	if timeout <= 0 {
		timeout = DefaultShutdownTimeoutMS
	}
	return BoardShutdownParams{Mode: mode, TimeoutMS: timeout, Wait: p.Wait}, true
}

// BoardShutdownResult 是 `board.shutdown` 的回执。
//
// Hosts 是**受理那一刻**在册的会话（"我认领了这几笔收尾"），不是"已经收完的"。
// 收完的事实只能从 `hosts[]` 的消失（`board.state`）或推送面看到。
type BoardShutdownResult struct {
	Accepted bool     `json:"accepted"`
	Hosts    []string `json:"hosts"`
	Mode     string   `json:"mode"`
}
