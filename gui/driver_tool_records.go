package gui

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverToolRecords struct {
	view    *DriverView
	actions port.ToolRecordActions
}

var _ port.ToolRecords = (*driverToolRecords)(nil)

func (d *driverToolRecords) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", fmt.Errorf("GUI 工具记录：当前没有选中会话")
	}
	return id, nil
}

func (d *driverToolRecords) Board(ctx context.Context) protocol.ToolRecordBoard {
	id, err := d.sessionID()
	if err != nil {
		return protocol.ToolRecordBoard{}
	}
	board, err := d.actions.ToolRecordBoardFor(ctx, id)
	if err != nil {
		return protocol.ToolRecordBoard{}
	}
	return board
}

func (d *driverToolRecords) Enabled(ctx context.Context) bool {
	id, err := d.sessionID()
	if err != nil {
		return false
	}
	enabled, err := d.actions.ToolRecordEnabledFor(ctx, id)
	return err == nil && enabled
}

func (d *driverToolRecords) SetEnabled(ctx context.Context, enabled bool) (bool, error) {
	id, err := d.sessionID()
	if err != nil {
		return false, err
	}
	return d.actions.SetToolRecordEnabledFor(ctx, id, enabled)
}

type driverReferences struct {
	view    *DriverView
	actions port.ReferenceActions
}

var _ port.References = (*driverReferences)(nil)

func (d *driverReferences) ToolResultContent(ctx context.Context, resultRef string, offset, limit int) (protocol.ToolResultPage, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return protocol.ToolResultPage{}, fmt.Errorf("GUI 工具结果：当前没有选中会话")
	}
	return d.actions.ToolResultContentFor(ctx, id, resultRef, offset, limit)
}

type driverRoleSessions struct {
	actions port.RoleSessionActions
}

var _ port.RoleSessionReader = (*driverRoleSessions)(nil)

func (d *driverRoleSessions) RoleSnapshot(
	ctx context.Context,
	mainSessionID, roleName, roleSessionID string,
) (dto.RoleSnapshot, error) {
	return d.actions.RoleSnapshotFor(ctx, mainSessionID, roleName, roleSessionID)
}
