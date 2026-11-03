package server

import (
	"context"
	"sync"
	"time"
)

// sweep_timer.go 是 LRU 空闲收敛的**定时触发面**（wi-p4-gui-tray 顺带补的 P3 缺口）。
//
// 为什么需要它：P3 的 sweep 只在**决策点**触发（驱动每次开口 / 宿主注册）。
// 判据本身没错——"空闲多久"完全由 LastActiveAt 与注入时钟算出，不需要轮询——
// 但只要没人开口，就永远没有决策点：一个 15 分钟没人用的宿主会一直占着内存，
// 直到下一个请求进来才被收掉。零请求场景（托盘里挂着的 GUI、夜里没人用的机器）
// 恰好是最需要收敛的时候。
//
// 三条纪律（判据直接测它们）：
//  1. **判据一字不改**：定时器只调 sweep，sweep 的输入仍然只有
//     `LastActiveAt + Busy + Limits`。定时器自己不写 LastActiveAt，
//     也不碰任何"活跃"信号——所以"轮询 session.list 不算活动"这条仍然成立。
//  2. **可与决策点并存**：sweep 已被 evictMu 串行化，定时触发与请求触发撞车时
//     只有一个真的跑（另一个 TryLock 失败直接返回）。
//  3. **能停**：Close 关闭信号并等循环退出；不会在 Shutdown 之后还去 drain 宿主。

// DefaultSweepInterval 是定时扫描的出厂间隔。
//
// 为什么是 30s：被判超时的量级是"分钟"（MaxIdleMinutes 出厂 15），30s 只决定
// "最晚多久发现"，不影响"发现了就立刻收"。再密就是空转，再疏则 15 分钟的
// 语义会漂到 15.5 分钟。
const DefaultSweepInterval = 30 * time.Second

// startSweepTimer 起定时扫描循环（Serve 里调一次；interval <= 0 表示不启用）。
//
// interval < 0 是**显式的关闭**（装配方自己驱动 sweep，例如测试），
// 0 取出厂值：与 LRULimits 的"零值取出厂值"同一取向，避免"忘了配 = 永不收敛"。
func (s *Server) startSweepTimer(interval time.Duration) {
	if interval < 0 {
		return
	}
	if interval == 0 {
		interval = DefaultSweepInterval
	}
	s.sweepOnce.Do(func() {
		// Add 与 Close 里的 Wait 必须在**同一把锁**下线性化。
		//
		// 为什么（原来这里是裸的 Add）：Close 可能早于 Serve 跑，甚至就在
		// Serve 走进 startSweepTimer 的前一刻。此时 Wait 看到计数 0 立刻返回，
		// 而 Add 随后才发生 —— WaitGroup 的契约正是「Wait 返回后不容许再有
		// Add」，于是 Close 已经返回、定时循环却才起来继续扫（漏停，Shutdown
		// 之后还在 drain 宿主；-race 把它判成 Add-vs-Wait 竞态）。
		//
		// 所以关掉之后再来的 start 连 Add 都不做：起不来的循环不需要人停。
		s.sweepLifeMu.Lock()
		defer s.sweepLifeMu.Unlock()
		if s.sweepClosed {
			return
		}
		s.sweepStarted = true
		s.sweepWG.Add(1)
		go s.sweepLoop(interval)
	})
}

func (s *Server) sweepLoop(interval time.Duration) {
	defer s.sweepWG.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.sweepStop:
			return
		case <-ticker.C:
			s.sweepTick()
		}
	}
}

// sweepTick 是一次定时扫描：记一笔读数（判据/运维的读面）再走既有的 sweep。
func (s *Server) sweepTick() {
	s.sweepMu.Lock()
	s.sweepTicks++
	live := len(s.liveSessionIDs())
	s.sweepMu.Unlock()

	// 只在"确实有活宿主"时说话：空闲的板子每个 tick 都刷一行日志没有信息量，
	// 而有候选时这一行正好是"零请求也收敛了"的证据（带候选数，便于对账）。
	if live > 0 {
		s.logf("定时扫描：活宿主 %d 个（判据仍为 LastActiveAt）", live)
	}
	ctx := s.sweepCtx
	if ctx == nil {
		ctx = context.Background()
	}
	s.sweep(ctx)
}

// stopSweepTimer 停循环并等它退出（Close 里调一次；幂等）。
func (s *Server) stopSweepTimer() {
	s.sweepStopOnce.Do(func() {
		// 先取消：正在跑的 sweep 会在下一次 waitUnbind 立刻返回，不再等满 DrainTimeout。
		if s.sweepCancel != nil {
			s.sweepCancel()
		}
		if s.sweepStop != nil {
			close(s.sweepStop)
		}
	})
	// 先把"本板已关"在锁内置位（从此 startSweepTimer 不再 Add），再 Wait：
	// 两者在同一把锁上线性化之后，Wait 只可能等到**已经起来**的那个循环的 Done，
	// 而不可能是"计数还是 0 就先返回、循环随后才起"。
	s.sweepLifeMu.Lock()
	s.sweepClosed = true
	s.sweepLifeMu.Unlock()
	s.sweepWG.Wait()
}

// SweepTicks 返回定时扫描已经跑了多少轮（判据读面：零请求场景下这个数必须继续涨）。
func (s *Server) SweepTicks() int {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	return s.sweepTicks
}

// SweepLoopStarted 报定时循环**有没有起来过**（判据读面，与 SweepTicks 同性质）。
//
// 为什么需要这个读数：Add-vs-Wait 那条缺陷的可见后果不是"少跑了几轮"（循环起来
// 后第一次 tick 之前 Close 已经关了信号，轮数照样是 0），而是"Close 返回之后
// 还有一个循环被起起来了"。只看 tick 数抓不到它，所以把 start 的决策本身暴露成
// 可读事实：Close 之后这个读数必须保持 false。
func (s *Server) SweepLoopStarted() bool {
	s.sweepLifeMu.Lock()
	defer s.sweepLifeMu.Unlock()
	return s.sweepStarted
}

// sweepTimerState 是定时器的运行态（与判定无关，所以单独一把锁）。
type sweepTimerState struct {
	sweepOnce     sync.Once
	sweepStopOnce sync.Once
	sweepStop     chan struct{}
	// sweepCtx 是定时扫描的根 context：Close 先取消它再等循环退出——否则一次
	// 正在 drain/kill 宿主的扫描会让 Shutdown 卡到 DrainTimeout（30s）。
	sweepCtx    context.Context
	sweepCancel context.CancelFunc
	sweepWG     sync.WaitGroup
	sweepMu     sync.Mutex
	sweepTicks  int
	// sweepLifeMu 线性化"起循环的 Add"与"Close 的 Wait"；sweepClosed 与
	// sweepStarted 都由它保护（sweepStarted 是判据读面，见 SweepLoopStarted）。
	sweepLifeMu  sync.Mutex
	sweepClosed  bool
	sweepStarted bool
}
