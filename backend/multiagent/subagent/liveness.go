package session

// liveness.go — 子代理活性的**唯一一份**判据（三态：live / unobserved / dead）。
//
// 为什么要有这一份：详情页、树、工作表三处都折过同一个问题——"这个子代理还活着吗"，
// 而旧口径把「本进程看不到它的内容」折成"已中断"：跨进程派发的子代理从不注册会话，
// 父进程**永远**看不到它的内容，于是正在跑的子代理被误报成中断。
//
// 三态的语义（"看不到"与"已停"必须分开）：
//
//	live       本进程会话注册表里有它（内容通道在）
//	unobserved 记录说在跑，但本进程没有内容通道，且**没有任何"已停"证据**
//	dead       有确凿证据表明它已停
//
// 判定顺序也是判据的一部分（顺序换了语义就换了），逐条判据见 `ResolveLiveness`。
//
// 本文件**只依赖标准库**：记录"在不在跑"的判据是 `workunit.InFlight`（"记录说自己在跑"
// 的唯一一份判据），由调用方算好后经 `LivenessEvidence.RecordInFlight` 传进来——
// 于是本包不必 import `backend/workunit`，也不必自己再写一份状态词表（两处各写一份
// 必然漂移）。
//
// 反孤立门禁：这份判据的消费者是 `backend/engine/assemble` 的子代理详情面（M4 接上）；
// 在那之前它由本包的用例钉住语义，不许另写第二份折法。

// LivenessState 是子代理活性的三态结论。
type LivenessState string

const (
	// LivenessLive：内容通道在本进程，正常展示实时内容。
	LivenessLive LivenessState = "live"
	// LivenessUnobserved：记录说在跑，但本进程没有它的内容通道，且无"已停"证据。
	LivenessUnobserved LivenessState = "unobserved"
	// LivenessDead：有确凿证据表明它已停。
	LivenessDead LivenessState = "dead"
)

// LivenessEvidence 是判据的输入（每一格都是**已算好的读数**，本包不自己再算）。
type LivenessEvidence struct {
	// SessionVisible：本进程会话注册表里有它（内容通道在）。
	SessionVisible bool
	// RecordInFlight：记录说它在跑（调用方用 `workunit.InFlight(record.Status)` 算好）。
	RecordInFlight bool
	// TreeTerminal：子代理树节点已终态。
	TreeTerminal bool
	// TaskTerminal：任务表条目已终态。
	TaskTerminal bool
	// ProcessAlive：窄端口读回的子进程存活读数；nil = 未装配该端口
	// （读不到不等于已停——nil 必须回落 unobserved）。
	ProcessAlive *bool
}

// ResolveLiveness 按唯一判据折出子代理的活性三态。
//
// 判据（顺序固定）：
//
//  1. SessionVisible                       → live（内容通道在本进程，先判活）
//  2. !RecordInFlight                      → dead（记录已是终态）
//  3. TreeTerminal || TaskTerminal         → dead（树节点或任务条目已收口）
//  4. ProcessAlive != nil && !*ProcessAlive → dead（子进程确实不在了）
//  5. 其余                                  → unobserved（绝不能因"看不到"就判 dead）
func ResolveLiveness(ev LivenessEvidence) LivenessState {
	switch {
	case ev.SessionVisible:
		return LivenessLive
	case !ev.RecordInFlight:
		return LivenessDead
	case ev.TreeTerminal || ev.TaskTerminal:
		return LivenessDead
	case ev.ProcessAlive != nil && !*ev.ProcessAlive:
		return LivenessDead
	default:
		return LivenessUnobserved
	}
}
