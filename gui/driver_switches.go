package gui

import (
	"context"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverSwitches struct {
	view    *DriverView
	actions port.SwitchActions
}

var _ port.Switches = (*driverSwitches)(nil)

func (d *driverSwitches) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", errors.New("GUI 策略旋钮：当前没有选中会话")
	}
	return id, nil
}

func (d *driverSwitches) SetFullAccess(ctx context.Context, on bool) (bool, error) {
	id, err := d.sessionID()
	if err != nil {
		return false, err
	}
	return d.actions.SetFullAccessFor(ctx, id, on)
}

func (d *driverSwitches) SetPermissionProfile(ctx context.Context, profile string) (string, error) {
	id, err := d.sessionID()
	if err != nil {
		return "", err
	}
	return d.actions.SetPermissionProfileFor(ctx, id, profile)
}

func (d *driverSwitches) SetAllowDesktop(ctx context.Context, on bool) (bool, error) {
	id, err := d.sessionID()
	if err != nil {
		return false, err
	}
	return d.actions.SetAllowDesktopFor(ctx, id, on)
}

func (d *driverSwitches) SetAllowNet(ctx context.Context, on bool) (bool, error) {
	id, err := d.sessionID()
	if err != nil {
		return false, err
	}
	return d.actions.SetAllowNetFor(ctx, id, on)
}

func (d *driverSwitches) SwitchEffort(ctx context.Context, level string) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.SwitchEffortFor(ctx, id, level)
}

func (d *driverSwitches) SetReasoningEffort(ctx context.Context, effort string) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.SetReasoningEffortFor(ctx, id, effort)
}

func (d *driverSwitches) SetLoopLimit(ctx context.Context, limit int) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.SetLoopLimitFor(ctx, id, limit)
}

func (d *driverSwitches) SetSessionReleaseWindow(ctx context.Context, window int) (int, error) {
	id, err := d.sessionID()
	if err != nil {
		return 0, err
	}
	return d.actions.SetSessionReleaseWindowFor(ctx, id, window)
}

func (d *driverSwitches) SessionReleaseWindow(ctx context.Context) int {
	id, err := d.sessionID()
	if err != nil {
		return 0
	}
	return d.actions.SessionReleaseWindowFor(ctx, id)
}

func (d *driverSwitches) SwitchPlugin(ctx context.Context, name string) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.SwitchPluginFor(ctx, id, name)
}

func (d *driverSwitches) ReloadPlugins(ctx context.Context) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.ReloadPluginsFor(ctx, id)
}

func (d *driverSwitches) ReadPluginDocument(ctx context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	id, err := d.sessionID()
	if err != nil {
		return dto.PluginDocument{}, err
	}
	return d.actions.ReadPluginDocumentFor(ctx, id, pluginName, kind, skillName)
}
