package schedule

// run_now.go — "立即运行一次"这一条动作（scheduled_task_manage 的 run_now）。
//
// 它不新增执行路径：只把任务的到期时刻拉到当前，由既有 tick → executeTask 执行并
// 回写。放在独立文件是因为它属于"运维动作"这一面，与排期算法/定义归一不同族。

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// RunNow 把一条任务**立即**排入执行（下一次 tick 就会跑它），返回前只改
// "什么时候跑"，不改"怎么跑"：执行、状态回写、周期重算仍走既有的
// tick → executeTask 这一条路径（不存在第二条手动执行分支）。
//
// 三条显式拒绝（不静默降级，也不替调用方"顺手启用"）：
//   - 任务不存在；
//   - 任务已停用——停用态不进 tick 的到期扫描，先 enable 再 run_now；
//   - 任务正在运行——同一任务不重叠执行是调度器既有不变量。
//
// 一次性任务同理：启用态下可以立即跑（跑完按既有语义自动停用）。
func (s *State) RunNow(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("任务 ID 不能为空")
	}
	now := time.Now()
	s.mu.Lock()
	t, exists := s.tasks[id]
	if !exists {
		s.mu.Unlock()
		return fmt.Errorf("定时任务 %q 不存在", id)
	}
	if t.running {
		s.mu.Unlock()
		return fmt.Errorf("定时任务 %q 正在运行，不能重复触发", id)
	}
	if !t.spec.Enabled {
		s.mu.Unlock()
		return fmt.Errorf("定时任务 %q 已停用（先启用再立即运行）", id)
	}
	// 只动 due 时刻：tick 到点后会清零 NextRunAt、置 running，再按定义重算下一次。
	t.nextRun = now
	t.status.NextRunAt = now
	s.mu.Unlock()
	s.Start()
	s.observe()
	return nil
}
