package monoapp

// mono_board_adapter.go —— W1 第二批（roleunit / workitemunit / subagentunit /
// toolrecordunit / scheduleunit）的形状适配器（D20）。
//
// 同一姿势、同一纪律：**每个方法一行转发、零判据**，受
// `test/mono_adapter_shape_test.go` 的 AST 门禁管辖。
//
// 五个 unit 各一格到两格，owner 分属五个包，所以这里有五个类型——按"谁的方法就包谁"
// 分组，不按调用方分组。

import (
	"context"
	admin "github.com/RedHuang-0622/seelex/application/admin"

	"github.com/RedHuang-0622/seelex/application/execution"
	"github.com/RedHuang-0622/seelex/application/execution/toolrecord"
	"github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoToolRecords 折 `port.ToolRecords`（toolrecordunit）。
type monoToolRecords struct {
	owner *toolrecord.Application
}

var _ port.ToolRecords = monoToolRecords{}

func (adapter monoToolRecords) Board(_ context.Context) protocol.ToolRecordBoard {
	return adapter.owner.Board()
}

func (adapter monoToolRecords) Enabled(_ context.Context) bool {
	return adapter.owner.Enabled()
}

func (adapter monoToolRecords) SetEnabled(_ context.Context, enabled bool) (bool, error) {
	return adapter.owner.SetEnabled(enabled)
}

// monoWorkItems 折 `port.WorkItems`（workitemunit）。
type monoWorkItems struct {
	owner *execution.WorkItemApplication
}

var _ port.WorkItems = monoWorkItems{}

func (adapter monoWorkItems) WorkItemExecution(ctx context.Context, mainSessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error) {
	return adapter.owner.WorkItemExecution(ctx, mainSessionID, itemID, page)
}

func (adapter monoWorkItems) TeammateInspection(ctx context.Context, mainSessionID, role string) (dto.TeammateInspectionView, error) {
	return adapter.owner.TeammateInspection(ctx, mainSessionID, role)
}

func (adapter monoWorkItems) SessionLive(_ context.Context, sessionID string) dto.TeammateSessionLiveView {
	return adapter.owner.SessionLive(sessionID)
}

func (adapter monoWorkItems) SessionPage(_ context.Context, sessionID string, offset, limit int) dto.TeammateSessionLiveView {
	return adapter.owner.SessionPage(sessionID, offset, limit)
}

func (adapter monoWorkItems) UpdateWorkItemStatus(_ context.Context, id, status string) error {
	return adapter.owner.UpdateWorkItemStatus(id, status)
}

// monoSubagentInspector 折 `port.SubagentInspector`（subagentunit；D19：gui 侧字段叫
// `Subagents`，端口里叫 `SubagentInspector`）。
type monoSubagentInspector struct {
	owner *execution.SubagentApplication
}

var _ port.SubagentInspector = monoSubagentInspector{}

func (adapter monoSubagentInspector) Detail(_ context.Context, nodeID string) (*protocol.SubagentDetail, error) {
	return adapter.owner.Detail(nodeID)
}

func (adapter monoSubagentInspector) ClearTree(_ context.Context) error {
	return adapter.owner.ClearTree()
}

// monoRoleSessionReader 折 `port.RoleSessionReader`（roleunit）。
//
// owner 是 `contract.RoleSessionsPort`（**宿主端口**）：它自己的签名本来就不带 ctx，
// 这里按 D20 丢掉驱动侧的 ctx。这也是"同一个方法两份形状"的又一例——驱动面要跨进程、
// 宿主面不跨。
type monoRoleSessionReader struct {
	owner contract.RoleSessionsPort
}

var _ port.RoleSessionReader = monoRoleSessionReader{}

func (adapter monoRoleSessionReader) RoleSnapshot(_ context.Context, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	return adapter.owner.RoleSnapshot(mainSessionID, roleName, roleSessionID)
}

// monoRoleSettings 折 `port.RoleSettings`（policyunit 的第二组）。
type monoRoleSettings struct {
	owner *policy.RoleApplication
}

var _ port.RoleSettings = monoRoleSettings{}

func (adapter monoRoleSettings) RolePermissionVector(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RolePermissionVector(sessionID, role)
}

func (adapter monoRoleSettings) SetRolePermissionVector(_ context.Context, sessionID, role string, vector []string) error {
	return adapter.owner.SetRolePermissionVector(sessionID, role, vector)
}

func (adapter monoRoleSettings) RoleDefaultVector(_ context.Context, sessionID, role string) ([]string, bool, error) {
	return adapter.owner.RoleDefaultVector(sessionID, role)
}

func (adapter monoRoleSettings) SetRoleDefaultVector(_ context.Context, sessionID, role string, vector []string) error {
	return adapter.owner.SetRoleDefaultVector(sessionID, role, vector)
}

func (adapter monoRoleSettings) RoleAccount(_ context.Context, sessionID, role string) (string, bool, error) {
	return adapter.owner.RoleAccount(sessionID, role)
}

func (adapter monoRoleSettings) SetRoleAccount(_ context.Context, sessionID, role, account string) error {
	return adapter.owner.SetRoleAccount(sessionID, role, account)
}

func (adapter monoRoleSettings) RoleInheritMainAgent(_ context.Context, sessionID, role string) (bool, error) {
	return adapter.owner.RoleInheritMainAgent(sessionID, role)
}

func (adapter monoRoleSettings) SetRoleInheritMainAgent(_ context.Context, sessionID, role string, inherit bool) error {
	return adapter.owner.SetRoleInheritMainAgent(sessionID, role, inherit)
}

func (adapter monoRoleSettings) RoleSSHUserSpaces(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RoleSSHUserSpaces(sessionID, role)
}

func (adapter monoRoleSettings) RoleDefaultSSHUserSpaces(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RoleDefaultSSHUserSpaces(sessionID, role)
}

func (adapter monoRoleSettings) SetRoleSSHUserSpaces(_ context.Context, sessionID, role string, paths []string) error {
	return adapter.owner.SetRoleSSHUserSpaces(sessionID, role, paths)
}

func (adapter monoRoleSettings) SetRoleSessionSSHUserSpaces(_ context.Context, sessionID, role string, paths []string) error {
	return adapter.owner.SetRoleSessionSSHUserSpaces(sessionID, role, paths)
}

// monoAccounts 折 `port.Accounts`（accountunit）。
//
// owner `*admin.AccountApplication` 同时实现 **`contract.AccountAdminPort`**（宿主端口）——
// 那个端口的方法本来就不带 ctx（`AccountDetails(name)`、`UpdateAccount(update)`…），
// 而驱动面要跨进程。所以这里丢 ctx 是 D20 的正常姿势：同一份实现，驱动面多一层
// 形状适配器，宿主面原样用。改的只有 `driver/port` 一侧，`contract/**` 与
// `internal/host/**` 一行未动——这正是选 B 而不是 A 的分界线。
type monoAccounts struct {
	owner *admin.AccountApplication
}

var _ port.Accounts = monoAccounts{}

func (adapter monoAccounts) AddAccount(ctx context.Context, draft dto.AccountDraft) (dto.AccountAddResult, error) {
	return adapter.owner.AddAccount(ctx, draft)
}

func (adapter monoAccounts) AccountDetails(_ context.Context, name string) (dto.AccountDetails, error) {
	return adapter.owner.AccountDetails(name)
}

func (adapter monoAccounts) UpdateAccount(_ context.Context, update dto.AccountUpdate) (dto.AccountDetails, error) {
	return adapter.owner.UpdateAccount(update)
}

func (adapter monoAccounts) DeleteAccount(_ context.Context, name string) (dto.AccountDetails, error) {
	return adapter.owner.DeleteAccount(name)
}

func (adapter monoAccounts) AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error) {
	return adapter.owner.AccountBalance(ctx, name)
}

func (adapter monoAccounts) SelectAccount(ctx context.Context, name string) error {
	return adapter.owner.SelectAccount(ctx, name)
}

func (adapter monoAccounts) SetAccountWindow(ctx context.Context, name string, window int) (int, error) {
	return adapter.owner.SetAccountWindow(ctx, name, window)
}
