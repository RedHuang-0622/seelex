package monoapp

// mono_schedule_adapter.go —— W4 前奏（D23）：`port.ScheduledTasks` 的形状适配器
// （scheduleunit；mono 形态专用，W8 split 转缺省后整文件删除）。
//
// 这一格原来是**直连**（`gui.Dependencies.Schedules` 直接交出
// `components.Runtime.Scheduler`）：owner 的三条方法里 `CancelScheduledTask` 不带
// `ctx`，所以端口一补 `ctx` 就必须有转发层。同 D20 的判据：改驱动面，不动 owner。
//
// 受 `test/mono_adapter_shape_test.go` 管辖：一行转发、零判据。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/admin/scheduler"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoScheduledTasks 折 `port.ScheduledTasks`（唯一 owner：
// `application/admin/scheduler.SchedulerApplication`）。
type monoScheduledTasks struct {
	owner *scheduler.SchedulerApplication
}

var _ port.ScheduledTasks = monoScheduledTasks{}

// ScheduleTask / UpdateScheduledTask **不丢** ctx：owner 侧这两条真的读它。
func (adapter monoScheduledTasks) ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return adapter.owner.ScheduleTask(ctx, spec)
}

func (adapter monoScheduledTasks) UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return adapter.owner.UpdateScheduledTask(ctx, id, spec)
}

// CancelScheduledTask 丢 ctx：owner 侧只按 id 摘一条登记，不等待、不跨边界。
func (adapter monoScheduledTasks) CancelScheduledTask(_ context.Context, id string) error {
	return adapter.owner.CancelScheduledTask(id)
}
