// Package observability contains application adapters for read-only runtime
// metrics. Calculations remain in the middle-layer view package.
package observability

import (
	"errors"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// PerfDeps supplies the view lock and the three bounded metric inputs.
type PerfDeps struct {
	LockView       func()
	UnlockView     func()
	Snapshot       func() model.Snapshot
	HistoryWindow  func() int
	ToolResultRefs func() []model.ToolResultRef
}

// PerfApplication coordinates the read lock around the authoritative metric
// calculation. It does not own snapshots, limits or tool-result state.
type PerfApplication struct {
	deps PerfDeps
}

// NewPerfApplication constructs the performance metrics application.
func NewPerfApplication(deps PerfDeps) *PerfApplication {
	return &PerfApplication{deps: deps}
}

// PerfStats returns content-free performance metrics for the GUI poller.
//
// 返回 error（D21）：它要在视图读锁内取快照、遍历工具结果引用，装配没接上时
// （服务或因快照源缺席）今天是**锁里 panic**——轮询线程一崩，界面看到的是"卡住"。
// 现在把它变成一条可上报的失败：前端显示"性能读数不可用"，其余界面照常。
func (application *PerfApplication) PerfStats() (model.PerfStats, error) {
	if application == nil || application.deps.Snapshot == nil {
		return model.PerfStats{}, errors.New("observability: perf stats need a wired snapshot source")
	}
	application.deps.LockView()
	defer application.deps.UnlockView()
	return PerfStats(
		application.deps.Snapshot(),
		application.deps.HistoryWindow(),
		application.deps.ToolResultRefs(),
	), nil
}
