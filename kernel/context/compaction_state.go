package context_runtime

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// 被动压缩异步化的显式状态机（D6：唯一去重判据，owner = kernel/context）。
//
// 迁移图（预决 §4）：
//
//	idle ──过线触发(D1/D2)──> scheduled ──gate 拿到(D4)──> preparing
//	preparing ──Phase A 完成──> ready
//	preparing ──失败(D7)──>（Failed 瞬态轨迹）──> idle
//	ready ──边界兑换成功(D13+D14)──>（swapping 内部态）──> idle
//	ready ──D14 任一不满足──>（Stale 瞬态轨迹）──> idle
//	scheduled/preparing/ready ──新触发──> 跳过（不重复起 LLM、不排队第二份）
//
// swapping 是兑换重演期间的内部防重入态：兑换复用 compactTaskContextFor，重演
// 会再次进入装配入口的 BeginAsyncSwapIfReady——此刻状态机必须回答"不在 ready"，
// 否则无限递归。它不在预决图上，Swapped 后自动回 idle。
//
// 锁纪律：asyncMu 独立短锁，只保护 asyncStates；所有迁移方法各自取锁，
// 调用点不得持有 Core.ViewMu（与 pendingCompactMu 同一口径，避免嵌套）。
// 物料（摘要章节/区间锚）只存在于 ready 期间：兑换取走副本或丢弃即释放。
// 状态不进快照、不加事件；可见面仍走 compaction.progress（D8）。
type compactionPhase string

const (
	asyncCompactionIdle      compactionPhase = "idle"
	asyncCompactionScheduled compactionPhase = "scheduled"
	asyncCompactionPreparing compactionPhase = "preparing"
	asyncCompactionReady     compactionPhase = "ready"
	asyncCompactionSwapping  compactionPhase = "swapping"
)

// asyncCompactionMaterial 是 Phase A 制备、Phase B 兑换的物料包：全部是制备
// 时刻的**只读值快照**（D3：Phase A 不改任何状态）。
type asyncCompactionMaterial struct {
	// retainedFrom / version 是制备时刻 state.ContextRetainedFrom /
	// state.ContextVersion 的快照：D14-① 的"未被其它压缩推进"判据对。
	retainedFrom int
	version      uint64
	// baseSeq 是制备时刻 transcript 长度：兑换的折区间锚点（swapAnchor）。
	// append-only 保证 [retainedFrom..baseSeq] 内容此后字节不变（D5）。
	baseSeq int
	// anchorHeadSeq / anchorTailSeq 是区间首尾事件的 Seq 锚：D14-② 防
	// fork/卸载/重载换代表（重排后 Seq 对不上 → Stale）。
	anchorHeadSeq uint64
	anchorTailSeq uint64
	// 摘要三元组：Phase A 实测读数闸的产出，Phase B 兑换时经 precomputed
	// 通道带下去（同一次压缩只有一次模型调用，D3）。
	summary       string
	summarySource string
	summaryNote   string
	// startedAt / readyAt 是分段计时锚：total 起点（scheduled 时刻）与
	// swap_wait 起点（ready 时刻）。
	startedAt time.Time
	readyAt   time.Time
}

// compactionState 是每会话一份的状态机实例。
type compactionState struct {
	phase    compactionPhase
	material asyncCompactionMaterial
}

// asyncStateFor 返回（惰性创建）会话的状态机实例。调用方持有 asyncMu。
func (c *Coordinator) asyncStateFor(sessionID string) *compactionState {
	if c.asyncStates == nil {
		c.asyncStates = make(map[string]*compactionState)
	}
	state := c.asyncStates[sessionID]
	if state == nil {
		state = &compactionState{phase: asyncCompactionIdle}
		c.asyncStates[sessionID] = state
	}
	return state
}

// existingAsyncStateFor 只读查表：条目不存在（会话已删除/卸载清理过）返回
// nil，**不创建**。惰性创建只属于调度入口（tryTakeAsyncSlot）——已删除会话
// 的后台 Phase A 兑换回来时，迁移方法因条目缺席而放弃，不会复活脏条目
// （删除后零残留）。
func (c *Coordinator) existingAsyncStateFor(sessionID string) *compactionState {
	return c.asyncStates[sessionID]
}

// DropAsyncCompactionState 丢弃指定会话的异步压缩状态机条目（会话卸载/删除
// 时的资源清理）：释放 ready 物料（若有）并移除条目。此后该会话的所有迁移
// 方法都因条目缺席而放弃。清理只拿 asyncMu，不碰 ViewMu（release 序列的
// 调用点在 ViewMu 之外）。
func (c *Coordinator) DropAsyncCompactionState(sessionID string) {
	if c == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	if c.asyncStates == nil {
		return
	}
	if state, ok := c.asyncStates[sessionID]; ok && state.phase != asyncCompactionIdle {
		log.Printf("[compaction-async] session=%s state dropped at %s (session released, material discarded)",
			sessionID, state.phase)
	}
	delete(c.asyncStates, sessionID)
}

// peekAsyncPhase 读当前相位（只读，短锁）；条目不存在 → idle。
func (c *Coordinator) peekAsyncPhase(sessionID string) compactionPhase {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	if state := c.existingAsyncStateFor(sessionID); state != nil {
		return state.phase
	}
	return asyncCompactionIdle
}

// tryTakeAsyncSlot 尝试 idle → scheduled（占槽并锚定 total 起点）：
// false = 相位非 idle，触发被状态机去重跳过（D6）。
func (c *Coordinator) tryTakeAsyncSlot(sessionID string) bool {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.asyncStateFor(sessionID)
	if state.phase != asyncCompactionIdle {
		return false
	}
	state.phase = asyncCompactionScheduled
	state.material = asyncCompactionMaterial{startedAt: time.Now()}
	log.Printf("[compaction-async] session=%s scheduled", sessionID)
	return true
}

// abortScheduleAsync 撤销一次 scheduled 占槽（gate 没拿到，D4：本次不启动）。
func (c *Coordinator) abortScheduleAsync(sessionID string) {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state != nil && state.phase == asyncCompactionScheduled {
		state.phase = asyncCompactionIdle
		state.material = asyncCompactionMaterial{}
	}
	log.Printf("[compaction-async] session=%s aborted (gate busy, retry next turn boundary)", sessionID)
}

// beginPrepareAsync scheduled → preparing（Phase A goroutine 开跑时）。
func (c *Coordinator) beginPrepareAsync(sessionID string) bool {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state == nil || state.phase != asyncCompactionScheduled {
		return false
	}
	state.phase = asyncCompactionPreparing
	log.Printf("[compaction-async] session=%s preparing", sessionID)
	return true
}

// completePrepareAsync preparing → ready，物料定格（readyAt = swap_wait 起点）。
func (c *Coordinator) completePrepareAsync(sessionID string, material asyncCompactionMaterial) bool {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state == nil || state.phase != asyncCompactionPreparing {
		return false
	}
	material.startedAt = state.material.startedAt
	material.readyAt = time.Now()
	state.material = material
	state.phase = asyncCompactionReady
	log.Printf("[compaction-async] session=%s ready anchor=[%d..%d] version=%d summary_source=%s",
		sessionID, material.retainedFrom, material.baseSeq, material.version, material.summarySource)
	return true
}

// failPrepareAsync preparing → idle（D7：Failed 是瞬态轨迹，自动回 idle，
// 下回合收尾线仍过线自然重触发，无定时重试风暴）。
func (c *Coordinator) failPrepareAsync(sessionID string) {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state != nil && state.phase == asyncCompactionPreparing {
		state.phase = asyncCompactionIdle
		state.material = asyncCompactionMaterial{}
	}
	log.Printf("[compaction-async] session=%s prepare-failed (back to idle, retry on next crossing)", sessionID)
}

// beginSwapAsync ready → swapping，交出物料副本。false = 相位非 ready
// （含 swapping 自身：防兑换重演递归）。
func (c *Coordinator) beginSwapAsync(sessionID string) (asyncCompactionMaterial, bool) {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state == nil || state.phase != asyncCompactionReady {
		return asyncCompactionMaterial{}, false
	}
	state.phase = asyncCompactionSwapping
	material := state.material
	state.material = asyncCompactionMaterial{}
	log.Printf("[compaction-async] session=%s swapping", sessionID)
	return material, true
}

// finishSwapAsync swapping → idle：ok=true = 兑换完成（Swapped 自动回），
// ok=false = D14 失败/Stale 丢弃。物料已在 beginSwap 时取走，这里只归位。
// 时延打点由兑换路径负责（它手里有各段锚点），状态机不重复记。
func (c *Coordinator) finishSwapAsync(sessionID string, ok bool) {
	c.asyncMu.Lock()
	state := c.existingAsyncStateFor(sessionID)
	if state != nil && state.phase == asyncCompactionSwapping {
		state.phase = asyncCompactionIdle
		state.material = asyncCompactionMaterial{}
	}
	c.asyncMu.Unlock()
	if ok {
		log.Printf("[compaction-async] session=%s swapped (auto path)", sessionID)
		return
	}
	log.Printf("[compaction-async] session=%s stale-dropped (D14 guard hit, no dual record)", sessionID)
}

// MaybeScheduleAsyncCompaction 是回合收尾评估点（D1）：过线且状态机空闲且
// gate 空闲时，后台启动 Phase A 制备。三个守卫依次为：
//
//  1. 状态机去重（D6）：scheduled/preparing/ready/swapping 一律 skip，
//     不重复起 LLM、不排队第二份；
//  2. gate 互斥（D4）：显式压缩正占用时本次不启动（TryAcquire 失败），
//     下回合收尾再判；
//  3. 触发判据（D2）：对话流阀门 ≥ compactionSoftLine（95% 软线，非
//     budget.SoftThreshold——那是硬线同值，见 compactionSoftLine 注释）。
func (c *Coordinator) MaybeScheduleAsyncCompaction(sessionID string) {
	if c == nil || c.compactionGate == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	// 快速门：非 idle 直接 skip（不评估判据——评估是 L1 重活，没必要跑）。
	if phase := c.peekAsyncPhase(sessionID); phase != asyncCompactionIdle {
		log.Printf("[compaction-async] session=%s trigger skipped (state=%s)", sessionID, phase)
		return
	}
	valve, softLine, ok := c.estimateAsyncCompactionTrigger(sessionID)
	if !ok || valve < softLine {
		return
	}
	if !c.tryTakeAsyncSlot(sessionID) {
		log.Printf("[compaction-async] session=%s trigger skipped (state raced to %s)", sessionID, c.peekAsyncPhase(sessionID))
		return
	}
	if !c.compactionGate.TryAcquireAsyncCompaction(sessionID) {
		c.abortScheduleAsync(sessionID)
		return
	}
	go c.runAsyncPrepare(sessionID)
}

// CompactionLatencyStats 返回自动路径兑换时延的聚合读面（D10-b）：进程级
// 样本环（跨会话聚合——压缩是全局行为，分位统计需要样本量；口径与"只记
// 自动路径"见 latencyRecorder）。空样本返回零值，投影侧 Samples==0 不出
// wire，前端按 "—" 渲染。
func (c *Coordinator) CompactionLatencyStats() dto.CompactionLatencyStats {
	if c == nil {
		return dto.CompactionLatencyStats{}
	}
	return c.latencies.Stats()
}

// valveTokens 是压缩阀门口径的唯一实现（判据单实现纪律）：判据量 = 整条
// 请求估算 − 固定装配（引擎级 system 前缀 + 工具 schema）。装配路径的判据
// 闭包（coordinator.go 的 valve）与异步触发的收尾估算（estimateAsyncCompaction
// Trigger）都读这一份，禁止第二份扣减逻辑。
func valveTokens(total, fixedTokens int) int {
	if value := total - fixedTokens; value > 0 {
		return value
	}
	return 0
}

// BeginAsyncSwapIfReady 是边界兑换入口（D13：装配入口 / 回合收尾评估点，
// 先到先兑）。ready 物料依次过四道守卫，任何一道不过都安全让位或丢弃：
//
//  1. 状态机（swapping 防重入：兑换重演再次进入时直接 false）；
//  2. 显式压缩占用（D4/D15：让位——显式先落地，物料保留待下边界）；
//  3. 身份与 D14 有效性（①版本对未推进 ②锚区间身份未变 ③会话在）；
//     失配 = 物料永久失效 → Stale 丢弃；
//  4. 兑换重演失败 → 丢弃（重演内部失败痕照发）。
//
// requestID 为装配入口调用的当前回合身份（走当前纪元兑换）；tail 收尾调用
// 传空串（走维护身份，Begin/End 纪律与 compactSessionContextWithoutEpoch
// 相同）。返回 true = 本次调用完成了兑换。
func (c *Coordinator) BeginAsyncSwapIfReady(sessionID, requestID string) bool {
	if c == nil || c.compactionGate == nil {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	material, ok := c.beginSwapAsync(sessionID)
	if !ok {
		return false
	}
	swapped := false
	deferred := false
	defer func() {
		if deferred {
			c.cancelSwapAsync(sessionID, material)
			return
		}
		c.finishSwapAsync(sessionID, swapped)
		if swapped {
			now := time.Now()
			prepareMS := material.readyAt.Sub(material.startedAt).Milliseconds()
			swapWaitMS := now.Sub(material.readyAt).Milliseconds()
			totalMS := now.Sub(material.startedAt).Milliseconds()
			c.latencies.Record(prepareMS, swapWaitMS, totalMS)
			log.Printf("[compaction-async] session=%s latency prepare=%dms swap_wait=%dms total=%dms (auto path sample)",
				sessionID, prepareMS, swapWaitMS, totalMS)
		}
	}()
	// 显式压缩正占用：让位（显式先落地；若显式推进版本，下边界 D14-① 命中
	// Stale——兜底永远不被异步阻塞，D15）。
	if c.compactionGate.ExplicitCompactionBusy(sessionID) {
		deferred = true
		return false
	}
	effective := requestID
	if requestID != "" {
		// 装配入口调用：当前回合已 Begin，state.RequestID 必须等于它。失配 =
		// 纪元已换人（并发提交竞速），让位——否则重演会在 epoch 早退上静默
		// 空转（返回 nil 但没兑），状态机假报 Swapped。
		c.ViewMu.Lock()
		state := c.tasks.CurrentTaskExecutionFor(sessionID)
		matched := state != nil && state.RequestID == requestID
		c.ViewMu.Unlock()
		if !matched {
			log.Printf("[compaction-async] session=%s swap deferred: turn identity mismatch", sessionID)
			deferred = true
			return false
		}
	} else {
		// 维护身份（纪律照抄 compactSessionContextWithoutEpoch :406-418）：
		// Begin 需要调用方持 ViewMu；返回空串 = 期间开了回合（互斥窗口），让位。
		c.ViewMu.Lock()
		maintenanceReq := c.tasks.BeginSessionContextMaintenanceLocked(sessionID)
		c.ViewMu.Unlock()
		if maintenanceReq == "" {
			log.Printf("[compaction-async] session=%s swap deferred: maintenance identity unavailable (turn raced in)", sessionID)
			deferred = true
			return false
		}
		effective = maintenanceReq
	}
	if deferReason, staleReason := c.asyncSwapGuard(sessionID, material); deferReason != "" {
		log.Printf("[compaction-async] session=%s swap deferred: %s (material kept for next boundary)", sessionID, deferReason)
		deferred = true
		if requestID == "" {
			c.releaseMaintenanceIdentity(sessionID, effective)
		}
		return false
	} else if staleReason != "" {
		log.Printf("[compaction-async] session=%s swap stale: %s (material dropped, no dual record)", sessionID, staleReason)
		if requestID == "" {
			c.releaseMaintenanceIdentity(sessionID, effective)
		}
		return false
	}
	// 兑换重演：走既有压缩路径全链（判据 force 直过、precomputed 跳过摘要
	// LLM、锚定装配保尾部），兑换后 checkpoint 按会话归属落盘。
	swapErr := c.compactTaskContextFor(sessionID, effective, prepareOptions{
		forceCompact:             true,
		swapAnchor:               material.baseSeq,
		precomputedSummary:       material.summary,
		precomputedSummarySource: material.summarySource,
		precomputedSummaryNote:   material.summaryNote,
	})
	if requestID == "" {
		// 无论成败都撤销维护身份（留下假身份会让这个会话的后续压缩与回合
		// 都拿不到干净的状态——与既有维护路径同一纪律）。
		c.releaseMaintenanceIdentity(sessionID, effective)
	}
	if swapErr != nil {
		log.Printf("[compaction-async] session=%s swap failed: %v (material dropped)", sessionID, swapErr)
		return false
	}
	swapped = true
	return true
}

// releaseMaintenanceIdentity 撤销维护身份（End 需要调用方持 ViewMu）。
func (c *Coordinator) releaseMaintenanceIdentity(sessionID, requestID string) {
	c.ViewMu.Lock()
	c.tasks.EndSessionContextMaintenanceLocked(sessionID, requestID)
	c.ViewMu.Unlock()
}

// asyncSwapGuard 是兑换前的 D14 有效性校验（ViewMu 短锁）。返回
// (deferReason, staleReason)：defer = 暂时让位（物料回 ready），
// stale = 永久失效（物料丢弃）。
func (c *Coordinator) asyncSwapGuard(sessionID string, material asyncCompactionMaterial) (string, string) {
	c.ViewMu.Lock()
	defer c.ViewMu.Unlock()
	state := c.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil {
		return "", "no execution state (session unloaded?)"
	}
	// D14-①：版本对未被其它压缩推进（显式 /compact 或同步兜底先落地会推进）。
	if state.ContextVersion != material.version || state.ContextRetainedFrom != material.retainedFrom {
		return "", "compaction state advanced (version/retained_from)"
	}
	// D14-②③：锚区间身份（append-only 增长合法；缩短或 Seq 变化 = 换代表
	// ——fork/卸载/重载），baseSeq 越界同理。只读锚点长度与首尾 Seq，不再复制
	// 整份 transcript（含 ToolCalls）。
	length := c.tasks.TranscriptLenFor(sessionID)
	if material.baseSeq > length {
		return "", "transcript shorter than baseSeq"
	}
	if material.retainedFrom >= length || material.baseSeq == 0 {
		return "", "empty compaction range"
	}
	headSeq, ok := c.tasks.TranscriptSeqAtFor(sessionID, material.retainedFrom)
	if !ok || headSeq != material.anchorHeadSeq {
		return "", "anchor head seq mismatch"
	}
	tailSeq, ok := c.tasks.TranscriptSeqAtFor(sessionID, material.baseSeq-1)
	if !ok || tailSeq != material.anchorTailSeq {
		return "", "anchor tail seq mismatch"
	}
	return "", ""
}

// cancelSwapAsync swapping → ready：兑换让位（显式占用 / 身份失配 / 维护
// 身份拿不到），物料还原，下一边界再兑。
func (c *Coordinator) cancelSwapAsync(sessionID string, material asyncCompactionMaterial) {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	state := c.existingAsyncStateFor(sessionID)
	if state != nil && state.phase == asyncCompactionSwapping {
		state.phase = asyncCompactionReady
		state.material = material
	}
	log.Printf("[compaction-async] session=%s swap deferred back to ready", sessionID)
}

// 都以这份快照为准（判据评估与制备之间 transcript 可能增长，以制备时刻
// 锚定，兑换时 D14 校验兜底）。
type asyncPrepareSnapshot struct {
	retainedFrom   int
	version        uint64
	baseSeq        int
	anchorHeadSeq  uint64
	anchorTailSeq  uint64
	overflow       []contract.EngineMessage
	replayMaterial []contract.EngineMessage
}

// snapshotForAsyncPrepare 在 ViewMu 短锁内取齐 Phase A 的只读材料（D3：
// Phase A 不改任何状态）。
func (c *Coordinator) snapshotForAsyncPrepare(sessionID string) (asyncPrepareSnapshot, bool) {
	c.ViewMu.Lock()
	state := c.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil {
		c.ViewMu.Unlock()
		return asyncPrepareSnapshot{}, false
	}
	// TranscriptFor 已返回独立深拷贝，调用方只读消费，不再叠加第二份整切片复制。
	events := c.tasks.TranscriptFor(sessionID)
	retainedFrom := 0
	if state.ContextRetainedFrom > 0 && state.ContextRetainedFrom <= len(events) {
		retainedFrom = state.ContextRetainedFrom
	}
	snapshot := asyncPrepareSnapshot{
		retainedFrom: retainedFrom,
		version:      state.ContextVersion,
		baseSeq:      len(events),
	}
	if retainedFrom >= len(events) {
		// 累积段为空：没有可折区间，制备无从谈起。
		c.ViewMu.Unlock()
		return asyncPrepareSnapshot{}, false
	}
	snapshot.anchorHeadSeq = events[retainedFrom].Seq
	snapshot.anchorTailSeq = events[snapshot.baseSeq-1].Seq
	accumulated := events[retainedFrom:]
	c.ViewMu.Unlock()
	snapshot.overflow = task_context.TranscriptEventMessages(accumulated)
	snapshot.replayMaterial = replayMaterialFor(c.sessionHistory(sessionID), nil)
	return snapshot, true
}

// runAsyncPrepare 是 Phase A：估算判据已过线（调度前判过），这里只做重活
// ——摘要 LLM 实测读数（锁外，走账号池既有租约，D5）——并制备物料。
// 成功 → ready；失败 → idle（D7，无持久失败痕：异步身份没有装配载体，
// 精校偏差见交付报告）。
func (c *Coordinator) runAsyncPrepare(sessionID string) {
	defer c.compactionGate.ReleaseAsyncCompaction(sessionID)
	if !c.beginPrepareAsync(sessionID) {
		return
	}
	snapshot, ok := c.snapshotForAsyncPrepare(sessionID)
	if !ok {
		c.failPrepareAsync(sessionID)
		return
	}
	// 实测读数闸（与同步路径同一实现：readbackCompactionSummary，RequestID
	// 为空的无纪元调用是既有先例）。失败 → 这次不制备，回 idle。
	receipt, attempted := c.readbackCompactionSummary(sessionID, snapshot.overflow, snapshot.replayMaterial)
	if !attempted || !receipt.hasModelSummary() {
		note := "readback not attempted"
		if attempted {
			note = receipt.SummaryNote
		}
		log.Printf("[compaction-async] session=%s prepare aborted: no model summary (%s)", sessionID, note)
		c.failPrepareAsync(sessionID)
		return
	}
	if !c.completePrepareAsync(sessionID, asyncCompactionMaterial{
		retainedFrom:  snapshot.retainedFrom,
		version:       snapshot.version,
		baseSeq:       snapshot.baseSeq,
		anchorHeadSeq: snapshot.anchorHeadSeq,
		anchorTailSeq: snapshot.anchorTailSeq,
		summary:       receipt.Summary,
		summarySource: receipt.SummarySource,
		summaryNote:   strings.TrimSpace(receipt.SummaryNote),
	}) {
		c.failPrepareAsync(sessionID)
	}
}

// estimateAsyncCompactionTrigger 是回合收尾的快速 token 估算（D1：L1 命中
// 不全量重扫）：返回阀门口径判据量与 compactionSoftLine。ok=false 表示会话
// 还没有可评估的执行状态（冷加载等），本轮不触发。
func (c *Coordinator) estimateAsyncCompactionTrigger(sessionID string) (valve, softLine int, ok bool) {
	existing := c.sessionHistory(sessionID)
	c.ViewMu.RLock()
	systemPrompt := c.prompts.SystemPromptForActiveTaskLockedFor(sessionID)
	c.ViewMu.RUnlock()
	visibleTools := c.Deps.Runtime.VisibleTools(context.Background())
	tools := c.frozenToolsFor(sessionID, visibleTools)
	fixedTokens := c.tasks.CountFixedTokens(systemPrompt, tools)
	budget := task_context.ContextBudgetFor(c.Deps.Runtime).ForFixed(fixedTokens)
	softLine = compactionSoftLine(budget)

	c.ViewMu.Lock()
	state := c.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil {
		c.ViewMu.Unlock()
		return 0, 0, false
	}
	// TranscriptFor 已返回独立深拷贝，调用方只读消费，不再叠加第二份整切片复制。
	events := c.tasks.TranscriptFor(sessionID)
	retainedFrom := 0
	if state.ContextRetainedFrom > 0 && state.ContextRetainedFrom <= len(events) {
		retainedFrom = state.ContextRetainedFrom
	}
	world := c.prefixWorld(sessionID)
	c.ViewMu.Unlock()

	// 收尾口径：没有当轮输入（回合已结束），只有工具目录尾巴。
	var rawTokens int
	if retainedFrom >= len(events) {
		// 累积段为空：判据量只剩工具尾巴（远低于任何线），直接判不过。
		return 0, softLine, true
	}
	accumulated := events[retainedFrom:]
	keyMaterials := PrefixKeyMaterials{System: systemPrompt, Tools: tools, RetainedFrom: retainedFrom}
	contextKey := BuildPrefixKey(keyMaterials, world, 0)
	contextL1, l1Hit := c.resumeContextL1(sessionID, contextKey, events, retainedFrom)
	if l1Hit {
		rawTokens = contextL1.Tokens + c.requestTailTokens("", tools)
		// 引擎在 L1 之后还持有的 in-flight 尾巴单独计价（与装配判据同一口径：
		// 有界后缀补 token 峰值，不重扫整段历史）。
		base := contextL1.ReuseBaseMessages
		if base < 0 || base > len(contextL1.Messages) {
			base = len(contextL1.Messages)
		}
		if len(existing) > base {
			rawTokens -= c.historyTokens(contextL1.Messages[base:])
			rawTokens += c.historyTokens(existing[base:])
		}
	} else {
		// L1 未命中：全量重算（收尾点非热路径，正确性优先）。
		rawTokens = c.tasks.CountRequestTokens(systemPrompt, task_context.TranscriptEventMessages(accumulated), "", tools)
		if cacheTokens := c.tasks.CountRequestTokens(systemPrompt, existing, "", tools); cacheTokens > rawTokens {
			rawTokens = cacheTokens
		}
	}
	return valveTokens(rawTokens, fixedTokens), softLine, true
}
