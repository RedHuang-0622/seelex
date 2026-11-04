package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type WorkspaceWriteActions interface {
	CreateWorkspaceFor(ctx context.Context, sessionID, name, rootPath, gitRemote string) error
	BindWorkspaceFor(ctx context.Context, sessionID, workspaceID string) error
	UnbindWorkspaceFor(ctx context.Context, sessionID string) error
	WorkspaceTreeFor(ctx context.Context, sessionID, relPath string, depth int) (dto.TreeListing, error)
	WorkspaceFileCountFor(ctx context.Context, sessionID string) (dto.TreeCount, error)
	WorkspaceFileContentFor(ctx context.Context, sessionID, relPath string, limit int64) (dto.FileContent, error)
	WriteWorkspaceFileFor(ctx context.Context, sessionID, relPath, content string) (dto.FileWriteResult, error)
	SetWorkspaceEnvironmentFor(ctx context.Context, sessionID, projectID, name string, change protocol.WorkspaceEnvironmentChange) (protocol.WorkspaceEnvironmentInfo, error)
	DeleteWorkspaceEnvironmentFor(ctx context.Context, sessionID, projectID, name string) error
	SetDefaultWorkspaceEnvironmentFor(ctx context.Context, sessionID, projectID, name string) error
	CreateWorkspacesFor(ctx context.Context, sessionID string, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error)
}

type MediaActions interface {
	AttachUserImageFor(ctx context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error)
	ResolveUserImagesFor(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error)
	ReadUserImageFor(ctx context.Context, sessionID, ref string) (dto.ComposerImageData, error)
}

type WorkItemActions interface {
	WorkItemExecutionFor(ctx context.Context, sessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error)
	TeammateInspectionFor(ctx context.Context, sessionID, role string) (dto.TeammateInspectionView, error)
	SessionLiveFor(ctx context.Context, sessionID string) (dto.TeammateSessionLiveView, error)
	SessionPageFor(ctx context.Context, sessionID string, offset, limit int) (dto.TeammateSessionLiveView, error)
	UpdateWorkItemStatusFor(ctx context.Context, sessionID, id, status string) error
}

type ScheduledTaskActions interface {
	ListScheduledTasksFor(ctx context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error)
	ScheduleTaskFor(ctx context.Context, sessionID string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	UpdateScheduledTaskFor(ctx context.Context, sessionID, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	CancelScheduledTaskFor(ctx context.Context, sessionID, id string) error
}
