package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type p1ActionsFake struct {
	toolSession, refSession, roleMain string
}

func (f *p1ActionsFake) ToolRecordBoardFor(_ context.Context, sessionID string) (protocol.ToolRecordBoard, error) {
	f.toolSession = sessionID
	return protocol.ToolRecordBoard{}, nil
}
func (f *p1ActionsFake) ToolRecordEnabledFor(_ context.Context, sessionID string) (bool, error) {
	f.toolSession = sessionID
	return true, nil
}
func (f *p1ActionsFake) SetToolRecordEnabledFor(_ context.Context, sessionID string, enabled bool) (bool, error) {
	f.toolSession = sessionID
	return enabled, nil
}
func (f *p1ActionsFake) ToolResultContentFor(_ context.Context, sessionID, resultRef string, offset, limit int) (protocol.ToolResultPage, error) {
	f.refSession = sessionID
	return protocol.ToolResultPage{ResultRef: resultRef}, nil
}
func (f *p1ActionsFake) RoleSnapshotFor(_ context.Context, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	f.roleMain = mainSessionID
	return dto.RoleSnapshot{RoleName: roleName}, nil
}

func TestDriverP1ReadsUseCurrentViewSession(t *testing.T) {
	fake := &p1ActionsFake{}
	deps, view := DriverDependencies(DriverPortSet{
		ToolRecordActions: fake, ReferenceActions: fake, RoleSessionActions: fake,
	}, DriverOptions{InitialSessionID: "s-view"})
	_ = deps.ToolRecords.Board(context.Background())
	_, _ = deps.References.ToolResultContent(context.Background(), "ref", 0, 10)
	view.Select("s-next")
	_, _ = deps.References.ToolResultContent(context.Background(), "ref", 0, 10)
	_, _ = deps.RoleSessions.RoleSnapshot(context.Background(), "s-main", "impl", "role")
	if fake.toolSession != "s-view" || fake.refSession != "s-next" || fake.roleMain != "s-main" {
		t.Fatalf("session routing = %+v", fake)
	}
}
