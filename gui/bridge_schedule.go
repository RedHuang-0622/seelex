package gui

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (bridge *Bridge) ScheduleTask(spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return bridge.deps.Schedules.ScheduleTask(bridge.requestContext(), spec)
}

// UpdateScheduledTask 编辑既有定时/周期任务（同一份 spec 形状；任务 ID 是操作键，
// 名称只做展示）。
func (bridge *Bridge) UpdateScheduledTask(id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return bridge.deps.Schedules.UpdateScheduledTask(bridge.requestContext(), id, spec)
}

// CancelScheduledTask 取消并移除定时/周期任务。
func (bridge *Bridge) CancelScheduledTask(id string) error {
	return bridge.deps.Schedules.CancelScheduledTask(bridge.requestContext(), id)
}
