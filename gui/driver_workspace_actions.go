package gui

import (
	"context"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverWorkspaceActions struct {
	view    *DriverView
	actions port.WorkspaceWriteActions
}

var _ port.WorkspaceActions = (*driverWorkspaceActions)(nil)

func (d *driverWorkspaceActions) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", errors.New("GUI 工作区写面：当前没有选中会话")
	}
	return id, nil
}

func (d *driverWorkspaceActions) CreateWorkspace(ctx context.Context, name, rootPath, gitRemote string) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.CreateWorkspaceFor(ctx, id, name, rootPath, gitRemote)
}

func (d *driverWorkspaceActions) BindWorkspace(ctx context.Context, workspaceID string) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.BindWorkspaceFor(ctx, id, workspaceID)
}

func (d *driverWorkspaceActions) UnbindWorkspace(ctx context.Context) error {
	id, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.UnbindWorkspaceFor(ctx, id)
}

func (d *driverWorkspaceActions) Tree(ctx context.Context, relPath string, depth int) (dto.TreeListing, error) {
	id, err := d.sessionID()
	if err != nil {
		return dto.TreeListing{}, err
	}
	return d.actions.WorkspaceTreeFor(ctx, id, relPath, depth)
}

func (d *driverWorkspaceActions) FileCount(ctx context.Context) (dto.TreeCount, error) {
	id, err := d.sessionID()
	if err != nil {
		return dto.TreeCount{}, err
	}
	return d.actions.WorkspaceFileCountFor(ctx, id)
}

func (d *driverWorkspaceActions) FileContent(ctx context.Context, relPath string, limit int64) (dto.FileContent, error) {
	id, err := d.sessionID()
	if err != nil {
		return dto.FileContent{}, err
	}
	return d.actions.WorkspaceFileContentFor(ctx, id, relPath, limit)
}

func (d *driverWorkspaceActions) WriteFile(ctx context.Context, relPath, content string) (dto.FileWriteResult, error) {
	id, err := d.sessionID()
	if err != nil {
		return dto.FileWriteResult{}, err
	}
	return d.actions.WriteWorkspaceFileFor(ctx, id, relPath, content)
}

type driverComposerMedia struct{ actions port.MediaActions }

var _ port.ComposerMedia = (*driverComposerMedia)(nil)

func (d *driverComposerMedia) AttachUserImage(ctx context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error) {
	return d.actions.AttachUserImageFor(ctx, request)
}

func (d *driverComposerMedia) MediaFilePath(context.Context, string, string) (string, error) {
	return "", &UnwiredError{
		Grid: "媒体原图路径（MediaFilePath）｜port.ComposerMedia", Reason: "主机绝对路径不下发；请用 media.read 读回字节",
	}
}

func (d *driverComposerMedia) ResolveUserImages(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
	return d.actions.ResolveUserImagesFor(ctx, sessionID, refs)
}

func (d *driverComposerMedia) ReadUserImage(ctx context.Context, sessionID, ref string) (dto.ComposerImageData, error) {
	return d.actions.ReadUserImageFor(ctx, sessionID, ref)
}

// documentActions 取文档附件动作面（v31）。
//
// 为什么是能力断言而不是直接调用：`port.MediaActions` 是图片三格的静态形状，
// 文档三格在 `port.ComposerDocumentActions`（同一份 hubclient.Client 结构满足，
// 编译期断言在 driver/hubclient/workspace.go）。媒体动作面的字段类型在这里已经钉死，
// 不带文档面的老实现应当落到显式 UnwiredError，而不是让"上传成功"看起来发生过。
func (d *driverComposerMedia) documentActions() (port.ComposerDocumentActions, error) {
	actions, ok := d.actions.(port.ComposerDocumentActions)
	if !ok {
		return nil, &UnwiredError{
			Grid: "输入框文档（ComposerDocument）｜port.ComposerDocumentActions",
			Reason: "当前驱动的媒体动作面不带文档附件：需 media.attach_document / " +
				"media.resolve_document / media.read_document（v31）",
		}
	}
	return actions, nil
}

func (d *driverComposerMedia) AttachUserDocument(ctx context.Context, request dto.ComposerDocumentRequest) (dto.ComposerDocument, error) {
	actions, err := d.documentActions()
	if err != nil {
		return dto.ComposerDocument{}, err
	}
	return actions.AttachUserDocumentFor(ctx, request)
}

func (d *driverComposerMedia) ResolveUserDocuments(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerDocument, error) {
	actions, err := d.documentActions()
	if err != nil {
		return nil, err
	}
	return actions.ResolveUserDocumentsFor(ctx, sessionID, refs)
}

func (d *driverComposerMedia) ReadUserDocument(ctx context.Context, sessionID, ref string) (dto.ComposerDocumentData, error) {
	actions, err := d.documentActions()
	if err != nil {
		return dto.ComposerDocumentData{}, err
	}
	return actions.ReadUserDocumentFor(ctx, sessionID, ref)
}

type driverWorkItems struct {
	view    *DriverView
	actions port.WorkItemActions
}

var _ port.WorkItems = (*driverWorkItems)(nil)

func (d *driverWorkItems) WorkItemExecution(ctx context.Context, mainSessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error) {
	return d.actions.WorkItemExecutionFor(ctx, mainSessionID, itemID, page)
}

func (d *driverWorkItems) TeammateInspection(ctx context.Context, mainSessionID, role string) (dto.TeammateInspectionView, error) {
	return d.actions.TeammateInspectionFor(ctx, mainSessionID, role)
}

func (d *driverWorkItems) SessionLive(ctx context.Context, sessionID string) dto.TeammateSessionLiveView {
	value, _ := d.actions.SessionLiveFor(ctx, sessionID)
	return value
}

func (d *driverWorkItems) SessionPage(ctx context.Context, sessionID string, offset, limit int) dto.TeammateSessionLiveView {
	value, _ := d.actions.SessionPageFor(ctx, sessionID, offset, limit)
	return value
}

func (d *driverWorkItems) UpdateWorkItemStatus(ctx context.Context, id, status string) error {
	sessionID := strings.TrimSpace(d.view.SessionID())
	if sessionID == "" {
		return errors.New("GUI 工作项：当前没有选中会话")
	}
	return d.actions.UpdateWorkItemStatusFor(ctx, sessionID, id, status)
}

type driverScheduledTasks struct {
	view    *DriverView
	actions port.ScheduledTaskActions
}

var _ port.ScheduledTasks = (*driverScheduledTasks)(nil)

func (d *driverScheduledTasks) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", errors.New("GUI 定时任务：当前没有选中会话")
	}
	return id, nil
}

func (d *driverScheduledTasks) ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	id, err := d.sessionID()
	if err != nil {
		return nil, err
	}
	return d.actions.ScheduleTaskFor(ctx, id, spec)
}

func (d *driverScheduledTasks) UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return nil, err
	}
	return d.actions.UpdateScheduledTaskFor(ctx, sessionID, id, spec)
}

func (d *driverScheduledTasks) CancelScheduledTask(ctx context.Context, id string) error {
	sessionID, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.CancelScheduledTaskFor(ctx, sessionID, id)
}
