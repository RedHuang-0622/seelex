package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func SessionP4Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	out := make(map[string]InvokeHandler)
	workspace := components.Workspace.Switch
	projects := components.Workspace.Projects
	if workspace != nil || projects != nil {
		out[apphub.UnitMethodWorkspaceWrite] = workspaceWriteHandler(workspace, projects)
	}
	if sessionAssembly.Runtime != nil {
		media := sessionAssembly.Runtime.ComposerMedia()
		if media != nil {
			uploads := newMediaUploadBuffer(media)
			out[apphub.UnitMethodMediaAttach] = func(ctx context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.MediaAttachParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				return uploads.Stage(ctx, params)
			}
			out[apphub.UnitMethodMediaResolve] = func(ctx context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.MediaResolveParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				if err := params.Validate(); err != nil {
					return nil, err
				}
				return media.ResolveUserImages(ctx, params.SessionID, params.Refs)
			}
			out[apphub.UnitMethodMediaRead] = func(ctx context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.MediaReadParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				if err := params.Validate(); err != nil {
					return nil, err
				}
				return media.ReadUserImage(ctx, params.SessionID, params.Ref)
			}
		}
	}
	if items := components.Execution.WorkItem; items != nil {
		out[apphub.UnitMethodWorkItemBoard] = workItemHandler(items, false)
		out[apphub.UnitMethodWorkItemWrite] = workItemHandler(items, true)
	}
	if scheduler := components.Runtime.Scheduler; scheduler != nil {
		out[apphub.UnitMethodScheduleList] = scheduleHandler(scheduler, sessionAssembly, false)
		out[apphub.UnitMethodScheduleEdit] = scheduleHandler(scheduler, sessionAssembly, true)
	}
	return out
}

type workspaceActionOwner interface {
	CreateWorkspace(string, string, string) error
	BindWorkspace(string) error
	UnbindWorkspace() error
	Tree(string, int) (dto.TreeListing, error)
	FileCount() (dto.TreeCount, error)
	FileContent(string, int64) (dto.FileContent, error)
	WriteFile(string, string) (dto.FileWriteResult, error)
}

func workspaceWriteHandler(owner workspaceActionOwner, projects workspaceProjectOwner) InvokeHandler {
	return func(_ context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.WorkspaceWriteParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if err := params.Validate(); err != nil {
			return nil, err
		}
		switch params.Op {
		case contracthub.WorkspaceWriteOpCreate:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(create): owner unavailable")
			}
			return contracthub.WorkspaceWriteResult{}, owner.CreateWorkspace(params.Name, params.RootPath, params.GitRemote)
		case contracthub.WorkspaceWriteOpBind:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(bind): owner unavailable")
			}
			return contracthub.WorkspaceWriteResult{}, owner.BindWorkspace(params.WorkspaceID)
		case contracthub.WorkspaceWriteOpUnbind:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(unbind): owner unavailable")
			}
			return contracthub.WorkspaceWriteResult{}, owner.UnbindWorkspace()
		case contracthub.WorkspaceWriteOpTree:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(tree): owner unavailable")
			}
			value, err := owner.Tree(params.RelPath, params.Depth)
			return contracthub.WorkspaceWriteResult{Tree: &value}, err
		case contracthub.WorkspaceWriteOpCount:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(count): owner unavailable")
			}
			value, err := owner.FileCount()
			return contracthub.WorkspaceWriteResult{Count: &value}, err
		case contracthub.WorkspaceWriteOpFile:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(file): owner unavailable")
			}
			value, err := owner.FileContent(params.RelPath, params.Limit)
			return contracthub.WorkspaceWriteResult{File: &value}, err
		case contracthub.WorkspaceWriteOpWriteFile:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(write_file): owner unavailable")
			}
			value, err := owner.WriteFile(params.RelPath, params.Content)
			return contracthub.WorkspaceWriteResult{Write: &value}, err
		case contracthub.WorkspaceWriteOpSetEnv:
			if projects == nil || params.Change == nil {
				return nil, fmt.Errorf("workspace.write(set_env): project owner or change unavailable")
			}
			value, err := projects.SetWorkspaceEnvironment(params.ProjectID, params.Name, *params.Change)
			return contracthub.WorkspaceWriteResult{Environment: &value}, err
		case contracthub.WorkspaceWriteOpDeleteEnv:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(delete_env): project owner unavailable")
			}
			return contracthub.WorkspaceWriteResult{}, projects.DeleteWorkspaceEnvironment(params.ProjectID, params.Name)
		case contracthub.WorkspaceWriteOpDefaultEnv:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(default_env): project owner unavailable")
			}
			return contracthub.WorkspaceWriteResult{}, projects.SetDefaultWorkspaceEnvironment(params.ProjectID, params.Name)
		case contracthub.WorkspaceWriteOpCreateBatch:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(create_batch): project owner unavailable")
			}
			value, err := projects.CreateWorkspaces(params.Requests)
			return contracthub.WorkspaceWriteResult{Created: &value}, err
		default:
			return nil, fmt.Errorf("workspace.write: unknown op %q", params.Op)
		}
	}
}

type workspaceProjectOwner interface {
	SetWorkspaceEnvironment(string, string, protocol.WorkspaceEnvironmentChange) (protocol.WorkspaceEnvironmentInfo, error)
	DeleteWorkspaceEnvironment(string, string) error
	SetDefaultWorkspaceEnvironment(string, string) error
	CreateWorkspaces([]dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error)
}

type workItemOwner interface {
	WorkItemExecution(context.Context, string, string, dto.ConversationViewRequest) (dto.WorkItemExecutionView, error)
	TeammateInspection(context.Context, string, string) (dto.TeammateInspectionView, error)
	SessionLive(string) dto.TeammateSessionLiveView
	SessionPage(string, int, int) dto.TeammateSessionLiveView
	UpdateWorkItemStatus(string, string) error
}

func workItemHandler(owner workItemOwner, write bool) InvokeHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.WorkItemParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if err := params.Validate(); err != nil {
			return nil, err
		}
		switch params.Op {
		case contracthub.WorkItemOpExecution:
			value, err := owner.WorkItemExecution(ctx, params.SessionID, params.ItemID, params.Page)
			return contracthub.WorkItemResult{Execution: &value}, err
		case contracthub.WorkItemOpInspection:
			value, err := owner.TeammateInspection(ctx, params.SessionID, params.Role)
			return contracthub.WorkItemResult{Inspection: &value}, err
		case contracthub.WorkItemOpSessionLive:
			value := owner.SessionLive(params.SessionID)
			return contracthub.WorkItemResult{Live: &value}, nil
		case contracthub.WorkItemOpSessionPage:
			value := owner.SessionPage(params.SessionID, params.Offset, params.Limit)
			return contracthub.WorkItemResult{Live: &value}, nil
		case contracthub.WorkItemOpSetStatus:
			if !write {
				return nil, fmt.Errorf("work_item.board does not accept set_status")
			}
			err := owner.UpdateWorkItemStatus(params.ItemID, params.Status)
			set := err == nil
			return contracthub.WorkItemResult{StatusSet: &set}, err
		default:
			return nil, fmt.Errorf("work_item: unknown op %q", params.Op)
		}
	}
}

type schedulerOwner interface {
	ScheduleTask(context.Context, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	UpdateScheduledTask(context.Context, string, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)
	CancelScheduledTask(string) error
}

func scheduleHandler(owner schedulerOwner, assembly *SessionAssembly, edit bool) InvokeHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.ScheduleParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if err := params.Validate(); err != nil {
			return nil, err
		}
		if !edit {
			if params.Op != contracthub.ScheduleOpList {
				return nil, fmt.Errorf("schedule.list only accepts list")
			}
			return contracthub.ScheduleResult{Tasks: assembly.Runtime.ScheduledTasksSnapshot()}, nil
		}
		switch params.Op {
		case contracthub.ScheduleOpCreate:
			if params.Spec == nil {
				return nil, fmt.Errorf("schedule.create requires spec")
			}
			value, err := owner.ScheduleTask(ctx, *params.Spec)
			return contracthub.ScheduleResult{Task: value}, err
		case contracthub.ScheduleOpUpdate:
			if params.Spec == nil {
				return nil, fmt.Errorf("schedule.update requires spec")
			}
			value, err := owner.UpdateScheduledTask(ctx, params.ID, *params.Spec)
			return contracthub.ScheduleResult{Task: value}, err
		case contracthub.ScheduleOpCancel:
			return contracthub.ScheduleResult{}, owner.CancelScheduledTask(params.ID)
		default:
			return nil, fmt.Errorf("schedule.edit does not accept op %q", params.Op)
		}
	}
}
