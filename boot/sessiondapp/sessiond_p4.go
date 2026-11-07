package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type WorkspaceFactEmitter func(context.Context, contracthub.HostEvent) (uint64, error)

func SessionP4Invocations(
	sessionAssembly *SessionAssembly,
	audit WorkspaceFactEmitter,
) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	out := make(map[string]InvokeHandler)
	workspace := components.Workspace.Switch
	projects := components.Workspace.Projects
	if workspace != nil || projects != nil {
		out[apphub.UnitMethodWorkspaceWrite] = workspaceWriteHandler(workspace, projects, audit)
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
	CreateWorkspaceAndBind(string, string, string) (protocol.WorkspaceInfo, error)
	BindWorkspace(string) error
	UnbindWorkspace() error
	Tree(string, int) (dto.TreeListing, error)
	FileCount() (dto.TreeCount, error)
	FileContent(string, int64) (dto.FileContent, error)
	WriteFile(string, string) (dto.FileWriteResult, error)
}

func workspaceWriteHandler(
	owner workspaceActionOwner,
	projects workspaceProjectOwner,
	audit WorkspaceFactEmitter,
) InvokeHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.WorkspaceWriteParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if err := params.Validate(); err != nil {
			return nil, err
		}
		var result contracthub.WorkspaceWriteResult
		var err error
		switch params.Op {
		case contracthub.WorkspaceWriteOpCreate:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(create): owner unavailable")
			}
			var info protocol.WorkspaceInfo
			info, err = owner.CreateWorkspaceAndBind(params.Name, params.RootPath, params.GitRemote)
			result.WorkspaceID = info.ID
		case contracthub.WorkspaceWriteOpBind:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(bind): owner unavailable")
			}
			err = owner.BindWorkspace(params.WorkspaceID)
			result.WorkspaceID = params.WorkspaceID
		case contracthub.WorkspaceWriteOpUnbind:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(unbind): owner unavailable")
			}
			err = owner.UnbindWorkspace()
		case contracthub.WorkspaceWriteOpTree:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(tree): owner unavailable")
			}
			value, err := owner.Tree(params.RelPath, params.Depth)
			result.Tree = &value
			return finishWorkspaceWrite(ctx, params, result, err, audit)
		case contracthub.WorkspaceWriteOpCount:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(count): owner unavailable")
			}
			value, err := owner.FileCount()
			result.Count = &value
			return finishWorkspaceWrite(ctx, params, result, err, audit)
		case contracthub.WorkspaceWriteOpFile:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(file): owner unavailable")
			}
			value, err := owner.FileContent(params.RelPath, params.Limit)
			result.File = &value
			return finishWorkspaceWrite(ctx, params, result, err, audit)
		case contracthub.WorkspaceWriteOpWriteFile:
			if owner == nil {
				return nil, fmt.Errorf("workspace.write(write_file): owner unavailable")
			}
			value, callErr := owner.WriteFile(params.RelPath, params.Content)
			result.Write = &value
			err = callErr
		case contracthub.WorkspaceWriteOpSetEnv:
			if projects == nil || params.Change == nil {
				return nil, fmt.Errorf("workspace.write(set_env): project owner or change unavailable")
			}
			value, callErr := projects.SetWorkspaceEnvironment(params.ProjectID, params.Name, *params.Change)
			result.Environment = &value
			result.WorkspaceID = value.WorkspaceID
			err = callErr
		case contracthub.WorkspaceWriteOpDeleteEnv:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(delete_env): project owner unavailable")
			}
			err = projects.DeleteWorkspaceEnvironment(params.ProjectID, params.Name)
			result.WorkspaceID = params.ProjectID
		case contracthub.WorkspaceWriteOpDefaultEnv:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(default_env): project owner unavailable")
			}
			err = projects.SetDefaultWorkspaceEnvironment(params.ProjectID, params.Name)
			result.WorkspaceID = params.ProjectID
		case contracthub.WorkspaceWriteOpCreateBatch:
			if projects == nil {
				return nil, fmt.Errorf("workspace.write(create_batch): project owner unavailable")
			}
			value, callErr := projects.CreateWorkspaces(params.Requests)
			result.Created = &value
			if len(value.Workspaces) == 1 {
				result.WorkspaceID = value.Workspaces[0].ID
			}
			err = callErr
		default:
			return nil, fmt.Errorf("workspace.write: unknown op %q", params.Op)
		}
		return finishWorkspaceWrite(ctx, params, result, err, audit)
	}
}

func finishWorkspaceWrite(
	ctx context.Context,
	params contracthub.WorkspaceWriteParams,
	result contracthub.WorkspaceWriteResult,
	writeErr error,
	audit WorkspaceFactEmitter,
) (any, error) {
	if writeErr != nil {
		return result, writeErr
	}
	if !workspaceAuditMutation(params.Op) {
		return result, nil
	}
	actor := InvocationActor(ctx)
	created := 0
	if result.Created != nil {
		created = len(result.Created.Workspaces)
	}
	workspaceID := firstNonEmpty(result.WorkspaceID, params.WorkspaceID, params.ProjectID)
	at := time.Now().UTC()
	payload := contracthub.WorkspaceAuditPayload{
		SessionID: params.SessionID, Op: params.Op,
		DriverID: actor.DriverID, DriverKind: actor.DriverKind,
		ProjectID: params.ProjectID, WorkspaceID: workspaceID,
		RelPath: params.RelPath, Name: params.Name, Created: created,
		At: at.Format(time.RFC3339Nano),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		result.AuditError = "encode workspace audit: " + err.Error()
		return result, nil
	}
	if audit == nil {
		result.AuditError = "workspace audit sink is not assembled"
		return result, nil
	}
	seq, err := audit(ctx, contracthub.HostEvent{Kind: "workspace.changed", At: at, Payload: raw})
	result.AuditSeq = seq
	if err != nil {
		result.AuditError = err.Error()
	}
	return result, nil
}

func workspaceAuditMutation(op string) bool {
	switch op {
	case contracthub.WorkspaceWriteOpCreate, contracthub.WorkspaceWriteOpBind,
		contracthub.WorkspaceWriteOpUnbind, contracthub.WorkspaceWriteOpWriteFile,
		contracthub.WorkspaceWriteOpSetEnv, contracthub.WorkspaceWriteOpDeleteEnv,
		contracthub.WorkspaceWriteOpDefaultEnv, contracthub.WorkspaceWriteOpCreateBatch:
		return true
	default:
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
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
