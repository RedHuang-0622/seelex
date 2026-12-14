package assemble

// runtime_async.go 是**后台执行表投影面**的宿主转发面。
//
// 落点沿革（P21-10「域方法随类型走」）：字段搬运与其判据（每一列都要到、空表归一为 nil）
// 都搬进作业域 [`backend/tool/jobs`](../../tool/jobs/README.md) 的 `ProjectAsyncRuns`；
// 这里只留两格宿主读数——执行域状态在装配层的 `scopedTools`（`backend/tool/registry` 的
// 路由器）上，宿主只做 nil 守卫与转发。
//
// 投影是只读的、且永不落盘（不变量 I-21：写进注册表会留下永远 running 的假行）。

import (
	"github.com/RedHuang-0622/seelex/backend/tool/jobs"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// AsyncRunsSnapshot 返回后台执行表的探针读数，按派发顺序。
// 能力未开（limits.async_exec.enabled=false）时 tools 层直接返回空——没有执行，
// 也就没有行。
func (r *Runtime) AsyncRunsSnapshot() []dto.AsyncRunRecord {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return jobs.ProjectAsyncRuns(r.scopedTools.AsyncRuns())
}

// AsyncRunEvents 返回后台执行表的变化信号口（core 的第四个生命周期消费者用它）。
func (r *Runtime) AsyncRunEvents() <-chan struct{} {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return r.scopedTools.AsyncRunEvents()
}

// SignalAsyncRunEvents 由装配层对账下级会话终态后触发一次回填扫描。
func (r *Runtime) SignalAsyncRunEvents() {
	if r == nil || r.scopedTools == nil {
		return
	}
	r.scopedTools.SignalAsyncRunEvents()
}

// ChildSessionActivityEvents 返回下级会话活动信号口（派发/追问成功各发一次）。
func (r *Runtime) ChildSessionActivityEvents() <-chan struct{} {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return r.scopedTools.ChildSessionActivityEvents()
}

// ChildSessionsActive 报告最近一次对账缓存里是否还有未到终态的下级会话。
func (r *Runtime) ChildSessionsActive() bool {
	if r == nil || r.scopedTools == nil {
		return false
	}
	return r.scopedTools.ChildSessionsActive()
}

// ChildSessionRunsSnapshot 返回已到终态的下级会话投影（自动回填的第二来源）。
func (r *Runtime) ChildSessionRunsSnapshot() []dto.AsyncRunRecord {
	if r == nil || r.scopedTools == nil {
		return nil
	}
	return r.scopedTools.ChildSessionRunsSnapshot()
}

// AsyncOutputTail 返回某句柄输出文件末尾的有界窗口（详情弹窗实时输出读口）。
// 宿主只做 nil 守卫与转发：句柄查表与文件读取都在执行域（tools 的作业登记表）里。
func (r *Runtime) AsyncOutputTail(handle string, maxBytes int) dto.AsyncOutputTail {
	if r == nil || r.scopedTools == nil {
		return dto.AsyncOutputTail{}
	}
	return r.scopedTools.AsyncOutputTail(handle, maxBytes)
}
