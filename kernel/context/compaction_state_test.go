package context_runtime

import (
	"testing"
	"time"
)

// 状态机全迁移链：idle → scheduled → preparing → ready → swapping → idle。
// 每个迁移一次成功，任何一步的返回值都要符合唯一迁移判据（D6）。
func TestAsyncCompactionStateFullChain(t *testing.T) {
	c := &Coordinator{}
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("initial phase = %q, want idle", got)
	}
	if !c.tryTakeAsyncSlot("s1") {
		t.Fatal("schedule from idle should start")
	}
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionScheduled {
		t.Fatalf("phase after schedule = %q, want scheduled", got)
	}
	// scheduled 期间二次触发必须 skip（D6：不排队第二份）。
	if c.tryTakeAsyncSlot("s1") {
		t.Fatal("second trigger while scheduled must be skipped")
	}
	if !c.beginPrepareAsync("s1") {
		t.Fatal("begin prepare from scheduled should transition")
	}
	if c.beginPrepareAsync("s1") {
		t.Fatal("begin prepare must only fire once (from scheduled)")
	}
	material := asyncCompactionMaterial{
		retainedFrom: 3, version: 7, baseSeq: 42,
		summary: "chapter2", summarySource: "replay",
	}
	if !c.completePrepareAsync("s1", material) {
		t.Fatal("complete prepare from preparing should transition to ready")
	}
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionReady {
		t.Fatalf("phase = %q, want ready", got)
	}
	got, ok := c.beginSwapAsync("s1")
	if !ok {
		t.Fatal("begin swap from ready should hand out material")
	}
	if got.summary != "chapter2" || got.baseSeq != 42 {
		t.Fatalf("material = %+v, want prepared copy", got)
	}
	// beginSwap 取走物料后，同一会话的第二次兑换必须失败（防重入）。
	if _, ok := c.beginSwapAsync("s1"); ok {
		t.Fatal("second swap while swapping must fail")
	}
	c.finishSwapAsync("s1", true)
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("phase after swap = %q, want idle (Swapped 自动回)", got)
	}
}

// 失败迁移：preparing 失败 → 直接回 idle（Failed 是瞬态，只留轨迹），可再触发。
func TestAsyncCompactionFailureReturnsToIdle(t *testing.T) {
	c := &Coordinator{}
	if !c.tryTakeAsyncSlot("s1") || !c.beginPrepareAsync("s1") {
		t.Fatal("setup transitions failed")
	}
	c.failPrepareAsync("s1")
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("phase after failure = %q, want idle", got)
	}
	if !c.tryTakeAsyncSlot("s1") {
		t.Fatal("re-trigger after failure should start (D7：下回合收尾自然重触发)")
	}
}

// Stale 丢弃：ready 物料在 D14 不满足时被丢弃并回 idle，不落双份。
func TestAsyncCompactionStaleDropsMaterial(t *testing.T) {
	c := &Coordinator{}
	if !c.tryTakeAsyncSlot("s1") || !c.beginPrepareAsync("s1") {
		t.Fatal("setup transitions failed")
	}
	if !c.completePrepareAsync("s1", asyncCompactionMaterial{baseSeq: 10, summary: "x"}) {
		t.Fatal("prepare completion failed")
	}
	// 显式兑换失败（D14 命中）走 stale 丢弃。
	material, ok := c.beginSwapAsync("s1")
	if !ok || material.summary != "x" {
		t.Fatalf("swap handout = %+v ok=%v, want material", material, ok)
	}
	c.finishSwapAsync("s1", false)
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("phase after stale = %q, want idle", got)
	}
	// 物料必须已释放：回 idle 后再兑换不得拿到旧物料。
	if _, ok := c.beginSwapAsync("s1"); ok {
		t.Fatal("stale material must be released, not re-handed out")
	}
}

// 去重判据（D6）：maybeSchedule 在非 idle 相位一律 skip，不启动 Phase A。
func TestMaybeScheduleSkipsWhenNotIdle(t *testing.T) {
	c := &Coordinator{}
	c.asyncStates = map[string]*compactionState{
		"s1": {phase: asyncCompactionPreparing},
		"s2": {phase: asyncCompactionReady},
		"s3": {phase: asyncCompactionScheduled},
	}
	for _, sessionID := range []string{"s1", "s2", "s3"} {
		if c.tryTakeAsyncSlot(sessionID) {
			t.Fatalf("session %s in non-idle phase must be skipped (状态机唯一去重判据)", sessionID)
		}
	}
}

// 会话删除清理：DropAsyncCompactionState 移除条目并释放物料；此后所有迁移
// 方法都因条目缺席而放弃，**不重建脏条目**（惰性创建只属于调度入口）——
// 已删除会话的后台 Phase A 回来时不得复活条目（删除后零残留）。
func TestDropAsyncCompactionStateLeavesNoResidue(t *testing.T) {
	c := &Coordinator{}
	c.tryTakeAsyncSlot("s1")
	if !c.beginPrepareAsync("s1") {
		t.Fatal("setup: begin prepare failed")
	}
	if !c.completePrepareAsync("s1", asyncCompactionMaterial{baseSeq: 9, summary: "x"}) {
		t.Fatal("setup: prepare completion failed")
	}
	if c.peekAsyncPhase("s1") != asyncCompactionReady {
		t.Fatalf("setup: phase = %q, want ready", c.peekAsyncPhase("s1"))
	}

	c.DropAsyncCompactionState("s1")
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("phase after drop = %q, want idle", got)
	}
	// 条目必须真被移除（不是置回 idle 的占位）。
	if _, exists := c.asyncStates["s1"]; exists {
		t.Fatal("asyncStates entry must be removed, not just reset to idle（删除后零残留）")
	}
	// 后台 Phase A 回来：completePrepareAsync 因条目缺席而放弃，物料不复活。
	if c.completePrepareAsync("s1", asyncCompactionMaterial{baseSeq: 9, summary: "y"}) {
		t.Fatal("completePrepareAsync must not resurrect a dropped entry")
	}
	if got := c.peekAsyncPhase("s1"); got != asyncCompactionIdle {
		t.Fatalf("phase after dropped session's Phase A returns = %q, want idle", got)
	}
	// 兑换路径同样放弃。
	if _, ok := c.beginSwapAsync("s1"); ok {
		t.Fatal("beginSwapAsync must not resurrect a dropped entry")
	}
	// 调度入口仍可用（新会话同名不复存在——sessionID 不会复用，但接口行为
	// 保持一致：占槽是唯一创建者）。
	if !c.tryTakeAsyncSlot("s1") {
		t.Fatal("tryTakeAsyncSlot must still work after drop (唯一惰性创建者)")
	}
}

// 计时器：scheduled → ready 的间隔即 prepare 段；startedAt 必须在 schedule 时定格。
func TestAsyncCompactionTimingAnchors(t *testing.T) {
	c := &Coordinator{}
	c.tryTakeAsyncSlot("s1")
	state := c.asyncStateFor("s1")
	if state == nil || state.material.startedAt.IsZero() {
		t.Fatal("scheduleAsync must anchor startedAt (total 起点)")
	}
	time.Sleep(5 * time.Millisecond)
	if !c.beginPrepareAsync("s1") || !c.completePrepareAsync("s1", asyncCompactionMaterial{}) {
		t.Fatal("transitions failed")
	}
	state = c.asyncStateFor("s1")
	if state.material.readyAt.IsZero() {
		t.Fatal("completePrepareAsync must anchor readyAt (swap_wait 起点)")
	}
	if state.material.readyAt.Before(state.material.startedAt) {
		t.Fatal("readyAt must not precede startedAt")
	}
}
