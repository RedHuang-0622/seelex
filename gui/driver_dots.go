package gui

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// driver_dots.go —— Dot 管理面板的驱动面（v26）：读（dot.list）+ 写（dot.edit
// 六个显式 op）。Dot 是数据根级实体（跨会话），所以这里**不取当前选中会话**
// ——与 ScheduledTasks 的 sessionID 门不同（见 driver_workspace_actions.go 的注释）。
//
// unwired 回退与 driver_stubs.go 同一取向：缺端口时显式报"没接线"，不摆 nil。

// unwiredDots 是 Dots 读面的未接线回退。
type unwiredDots struct {
	unwiredGrid
}

func newUnwiredDots() unwiredDots {
	return unwiredDots{unwiredGrid: unwiredGrid{
		grid:   "Dot 管理面板｜port.Dots",
		reason: "缺 port.Dots 的 owner：板上没有 dot.list（旧板子或未装配 Dot 注册表）",
	}}
}

func (u unwiredDots) ListDots(ctx context.Context) ([]dto.DotView, int, error) {
	err := u.unwiredError()
	return nil, 0, err
}

// unwiredDotActions 是 DotActions 写面的未接线回退。
type unwiredDotActions struct {
	unwiredGrid
}

func newUnwiredDotActions() unwiredDotActions {
	return unwiredDotActions{unwiredGrid: unwiredGrid{
		grid:   "Dot 管理面板写面｜port.DotActions",
		reason: "缺 port.DotActions 的 owner：板上没有 dot.edit（旧板子或未装配 Dot 注册表）",
	}}
}

func (u unwiredDotActions) DotCreate(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotDelete(ctx context.Context, id string) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotBindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotUnbindChannel(ctx context.Context, id string) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotStart(ctx context.Context, id string) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotStop(ctx context.Context, id string) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

func (u unwiredDotActions) DotUpdate(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	err := u.unwiredError()
	return dto.DotView{}, err
}

var (
	_ port.Dots        = unwiredDots{}
	_ port.DotActions  = unwiredDotActions{}
	_ port.DotPointers = unwiredDotPointers{}
)

// unwiredDotPointers 是 DotPointers 读/写面的未接线回退（v29）。
type unwiredDotPointers struct {
	unwiredGrid
}

func newUnwiredDotPointers() unwiredDotPointers {
	return unwiredDotPointers{unwiredGrid: unwiredGrid{
		grid:   "Dot 指针管辖面｜port.DotPointers",
		reason: "缺 port.DotPointers 的 owner：板上没有 dot.session.*（旧板子或未装配 Dot 指针仓储）",
	}}
}

func (u unwiredDotPointers) ListDotPointers(ctx context.Context, dotID string) ([]dto.DotPointerView, error) {
	return nil, u.unwiredError()
}

func (u unwiredDotPointers) DotSessionContinue(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return dto.DotPointerView{}, u.unwiredError()
}

func (u unwiredDotPointers) DotSessionEnd(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return dto.DotPointerView{}, u.unwiredError()
}

func (u unwiredDotPointers) DotSessionDelete(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return dto.DotPointerView{}, u.unwiredError()
}

func (u unwiredDotPointers) DotShare(ctx context.Context, dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error) {
	return dto.DotPointerView{}, u.unwiredError()
}

func (u unwiredDotPointers) DotRevoke(ctx context.Context, dotID, sessionID, guestDotID string) (dto.DotPointerView, error) {
	return dto.DotPointerView{}, u.unwiredError()
}

// dotActionsBridge 是 DotActions 的直接转发（Dot 是数据根级实体，无会话门）。
type dotActionsBridge struct {
	actions port.DotActions
}

var _ port.DotActions = (*dotActionsBridge)(nil)

func (b *dotActionsBridge) DotCreate(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	return b.actions.DotCreate(ctx, spec, projectID)
}

func (b *dotActionsBridge) DotDelete(ctx context.Context, id string) (dto.DotView, error) {
	return b.actions.DotDelete(ctx, id)
}

func (b *dotActionsBridge) DotBindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error) {
	return b.actions.DotBindChannel(ctx, id, channel)
}

func (b *dotActionsBridge) DotUnbindChannel(ctx context.Context, id string) (dto.DotView, error) {
	return b.actions.DotUnbindChannel(ctx, id)
}

func (b *dotActionsBridge) DotStart(ctx context.Context, id string) (dto.DotView, error) {
	return b.actions.DotStart(ctx, id)
}

func (b *dotActionsBridge) DotStop(ctx context.Context, id string) (dto.DotView, error) {
	return b.actions.DotStop(ctx, id)
}

func (b *dotActionsBridge) DotUpdate(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	return b.actions.DotUpdate(ctx, id, spec)
}

// unwiredReads 是 Reads 直读口的未接线回退（面板类读数缺端口时显式报，不摆 nil）。
type unwiredReads struct {
	unwiredGrid
}

func newUnwiredReads() unwiredReads {
	return unwiredReads{unwiredGrid: unwiredGrid{
		grid:   "Dot 看板直读｜port.Reads",
		reason: "缺 port.Reads 的 owner：板上没有 session.snapshot",
	}}
}

func (u unwiredReads) Snapshot(ctx context.Context, sessionID string, limit int) (port.Snapshot, error) {
	err := u.unwiredError()
	return port.Snapshot{}, err
}

func (u unwiredReads) History(ctx context.Context, sessionID string, from uint64, limit int) (port.HistoryPage, error) {
	err := u.unwiredError()
	return port.HistoryPage{}, err
}

var _ port.Reads = unwiredReads{}
