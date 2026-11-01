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
	s.sweepWG.Wait()
}

// SweepTicks 返回定时扫描已经跑了多少轮（判据读面：零请求场景下这个数必须继续涨）。
func (s *Server) SweepTicks() int {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	return s.sweepTicks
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
}
