package headless

// driver_unwired.go 是 split 形态下尚未拥有板 RPC 的 headless 能力格。
//
// 这些类型只交出“调用即失败并点名缺哪条 RPC”的行为。返回空列表或零值会让
// 自动化把“没有数据”误读成板上真的没有；工作项因此要求每一格都显式失败。

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/contract/dto"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
)

func headlessUnwired(view *DriverView, grid, missing string) error {
	if view != nil {
		view.note(fmt.Sprintf("headless split：%s 未接线（缺 %s）", grid, missing))
	}
	return fmt.Errorf("headless: split 形态下 %s 未接线（缺 %s）", grid, missing)
}

type unwiredFork struct{ view *DriverView }

func (u unwiredFork) ForkLatest(string) (string, error) {
	return "", headlessUnwired(u.view, "头部会话分叉（ForkSessionLatest）", "session.fork")
}

type unwiredWorkspace struct{ view *DriverView }

func (u unwiredWorkspace) CreateWorkspace(string, string, string) error {
	return headlessUnwired(u.view, "创建工作区（CreateWorkspace）", "workspace.write{op:create}")
}

func (u unwiredWorkspace) BindWorkspace(string) error {
	return headlessUnwired(u.view, "绑定工作区（BindWorkspace）", "workspace.write{op:bind}")
}

func (u unwiredWorkspace) UnbindWorkspace() error {
	return headlessUnwired(u.view, "解绑工作区（UnbindWorkspace）", "workspace.write{op:bind}")
}

type unwiredPolicy struct{ view *DriverView }

func (u unwiredPolicy) SetPermissionProfile(string) (string, error) {
	return "", headlessUnwired(u.view, "切换权限模式（SetPermissionProfile）", "policy.write")
}

func (u unwiredPolicy) SetAllowDesktop(bool) (bool, error) {
	return false, headlessUnwired(u.view, "切换允许操作电脑（SetAllowDesktop）", "policy.write")
}

func (u unwiredPolicy) SetAllowNet(bool) (bool, error) {
	return false, headlessUnwired(u.view, "切换允许联网（SetAllowNet）", "policy.write")
}

func (u unwiredPolicy) SwitchPlugin(context.Context, string) error {
	return headlessUnwired(u.view, "切换插件（SwitchPlugin）", "policy.write")
}

type unwiredPerf struct{ view *DriverView }

func (u unwiredPerf) PerfStats() (application.PerfStats, error) {
	return application.PerfStats{}, headlessUnwired(u.view, "性能读数（PerfStats）", "本机 perf owner（该格永不过界）")
}

type unwiredToolRecords struct{ view *DriverView }

func (u unwiredToolRecords) Board() application.ToolRecordBoard {
	u.view.note("headless split：工具记录看板（ToolRecordBoard）未接线（缺 tool_record.board）")
	return application.ToolRecordBoard{}
}

func (u unwiredToolRecords) SetEnabled(bool) (bool, error) {
	return false, headlessUnwired(u.view, "工具记录开关（SetToolRecordEnabled）", "tool_record.write")
}

type unwiredRoles struct{ view *DriverView }

func (u unwiredRoles) CreateRoleSession(string, string, string, uint64) (dto.RoleSessionInfo, error) {
	return dto.RoleSessionInfo{}, headlessUnwired(u.view, "创建角色会话", "role_session.read / policy.write")
}

func (u unwiredRoles) AppendRoleDraft(string, string, string, []dto.RoleDraftRow) error {
	return headlessUnwired(u.view, "写角色草稿", "role_session.read / policy.write")
}

func (u unwiredRoles) ReadRoleDraft(string, string, string) ([]dto.RoleDraftRow, error) {
	return nil, headlessUnwired(u.view, "读角色草稿", "role_session.read")
}

func (u unwiredRoles) SyncRoleDraft(string, string, string, []string) (dto.RoleDraftSyncResult, error) {
	return dto.RoleDraftSyncResult{}, headlessUnwired(u.view, "同步角色草稿", "role_session.read / policy.write")
}

func (u unwiredRoles) AppendRoleSessionRows(string, string, string, []dto.RoleRow) error {
	return headlessUnwired(u.view, "写角色会话记录", "role_session.read / policy.write")
}

func (u unwiredRoles) ReadRoleSessionRows(string, string, string) ([]dto.RoleRow, error) {
	return nil, headlessUnwired(u.view, "读角色会话记录", "role_session.read")
}

func (u unwiredRoles) RoleSnapshot(string, string, string) (dto.RoleSnapshot, error) {
	return dto.RoleSnapshot{}, headlessUnwired(u.view, "读角色快照", "role_session.read")
}

func (u unwiredRoles) AssembleRoleWire(string, string, string, int, int) (dto.RoleWireSnapshot, error) {
	return dto.RoleWireSnapshot{}, headlessUnwired(u.view, "装配角色 wire", "role_session.read")
}

func (u unwiredRoles) SetLifecycleOrder(string, string, []string) error {
	return headlessUnwired(u.view, "写角色顺序", "policy.write")
}

func (u unwiredRoles) SetRoleLifecycle(string, string, string, uint64, *dto.CompactFrameRef) error {
	return headlessUnwired(u.view, "写角色生命周期", "policy.write")
}

func (u unwiredRoles) ListRoleSessions(string) ([]string, error) {
	return nil, headlessUnwired(u.view, "列角色会话", "role_session.read")
}

func (u unwiredRoles) ScheduleRegister(string, dto.ScheduleEventPayload) error {
	return headlessUnwired(u.view, "登记定时任务", "schedule.edit")
}

func (u unwiredRoles) ScheduleCancel(string, dto.ScheduleEventPayload) error {
	return headlessUnwired(u.view, "取消定时任务", "schedule.edit")
}

func (u unwiredRoles) ScheduleFire(string, dto.ScheduleEventPayload) error {
	return headlessUnwired(u.view, "触发定时任务", "schedule.edit")
}

type unwiredGoal struct{ view *DriverView }

func (u unwiredGoal) BeginFor(context.Context, string, goaldomain.BeginRequest) (*goaldomain.GoalRecord, error) {
	return nil, headlessUnwired(u.view, "开始目标", "goal.write")
}

func (u unwiredGoal) UpdateFor(context.Context, string, goaldomain.UpdateRequest) (*goaldomain.GoalRecord, error) {
	return nil, headlessUnwired(u.view, "更新目标", "goal.write")
}

func (u unwiredGoal) DoneFor(context.Context, string, goaldomain.FinishRequest, bool) (*goaldomain.GoalRecord, error) {
	return nil, headlessUnwired(u.view, "结束目标", "goal.write")
}

func (u unwiredGoal) StatusFor(string) (goaldomain.StatusView, error) {
	return goaldomain.StatusView{}, headlessUnwired(u.view, "目标状态", "goal.read")
}

func (u unwiredGoal) GovernanceViewFor(string) *dto.GoalGovernanceView {
	u.view.note("headless split：目标治理视图未接线（缺 goal.read）")
	return nil
}

func (u unwiredGoal) GoalPauseFor(context.Context, string) error {
	return headlessUnwired(u.view, "暂停目标", "goal.pause")
}

func (u unwiredGoal) GoalContinueFor(context.Context, string) error {
	return headlessUnwired(u.view, "继续目标", "goal.continue")
}

type unwiredSubagents struct{ view *DriverView }

func (u unwiredSubagents) ListRecovery(string) ([]dto.SubagentRecoveryView, error) {
	return nil, headlessUnwired(u.view, "列子代理恢复项", "execution.subagent_detail")
}

func (u unwiredSubagents) Fork(context.Context, string, []dto.SubagentForkSpec) (string, error) {
	return "", headlessUnwired(u.view, "派发子代理", "execution.subagent_fork")
}

func (u unwiredSubagents) ResumeInterrupted(context.Context, string) (dto.SubagentResumeReport, error) {
	return dto.SubagentResumeReport{}, headlessUnwired(u.view, "恢复全部子代理", "execution.subagent_recover")
}

func (u unwiredSubagents) Resume(context.Context, string, string) (dto.SubagentResumeResult, error) {
	return dto.SubagentResumeResult{}, headlessUnwired(u.view, "恢复子代理", "execution.subagent_resume")
}

var (
	_ SessionForker             = unwiredFork{}
	_ WorkspaceSwitcher         = unwiredWorkspace{}
	_ PermissionProfileSwitcher = unwiredPolicy{}
	_ PerfReader                = unwiredPerf{}
	_ ToolRecordController      = unwiredToolRecords{}
	_ RoleSessionStore          = unwiredRoles{}
	_ GoalController            = unwiredGoal{}
	_ SubagentRecovery          = unwiredSubagents{}
)
