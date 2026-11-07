package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const (
	WorkspaceWriteOpCreate      = "create"
	WorkspaceWriteOpBind        = "bind"
	WorkspaceWriteOpUnbind      = "unbind"
	WorkspaceWriteOpTree        = "tree"
	WorkspaceWriteOpCount       = "file_count"
	WorkspaceWriteOpFile        = "file"
	WorkspaceWriteOpWriteFile   = "write_file"
	WorkspaceWriteOpSetEnv      = "set_env"
	WorkspaceWriteOpDeleteEnv   = "delete_env"
	WorkspaceWriteOpDefaultEnv  = "default_env"
	WorkspaceWriteOpCreateBatch = "create_batch"
)

type WorkspaceWriteParams struct {
	SessionID   string                               `json:"session_id"`
	Op          string                               `json:"op"`
	Name        string                               `json:"name,omitempty"`
	RootPath    string                               `json:"root_path,omitempty"`
	GitRemote   string                               `json:"git_remote,omitempty"`
	WorkspaceID string                               `json:"workspace_id,omitempty"`
	RelPath     string                               `json:"rel_path,omitempty"`
	Depth       int                                  `json:"depth,omitempty"`
	Limit       int64                                `json:"limit,omitempty"`
	Content     string                               `json:"content,omitempty"`
	ProjectID   string                               `json:"project_id,omitempty"`
	Change      *protocol.WorkspaceEnvironmentChange `json:"change,omitempty"`
	Requests    []dto.WorkspaceCreateRequest         `json:"requests,omitempty"`
}

func (p WorkspaceWriteParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: workspace.write requires session_id")
	}
	switch p.Op {
	case WorkspaceWriteOpCreate, WorkspaceWriteOpBind, WorkspaceWriteOpUnbind,
		WorkspaceWriteOpTree, WorkspaceWriteOpCount, WorkspaceWriteOpFile, WorkspaceWriteOpWriteFile,
		WorkspaceWriteOpSetEnv, WorkspaceWriteOpDeleteEnv, WorkspaceWriteOpDefaultEnv,
		WorkspaceWriteOpCreateBatch:
		return nil
	default:
		return fmt.Errorf("hub: unknown workspace.write op %q", p.Op)
	}
}

type WorkspaceWriteResult struct {
	Tree        *dto.TreeListing                   `json:"tree,omitempty"`
	Count       *dto.TreeCount                     `json:"count,omitempty"`
	File        *dto.FileContent                   `json:"file,omitempty"`
	Write       *dto.FileWriteResult               `json:"write,omitempty"`
	Environment *protocol.WorkspaceEnvironmentInfo `json:"environment,omitempty"`
	Created     *dto.WorkspaceCreateBatchResult    `json:"created,omitempty"`
	AuditSeq    uint64                             `json:"audit_seq,omitempty"`
	// WorkspaceID is the authoritative project/workspace identity produced by
	// create/bind. Settings propagation uses this rather than guessing from an
	// empty request field after the side effect has happened.
	WorkspaceID   string `json:"workspace_id,omitempty"`
	AuditError    string `json:"audit_error,omitempty"`
	SettingsError string `json:"settings_error,omitempty"`
}

// WorkspaceAuditPayload records the board-side decision context without file
// contents or credentials.
type WorkspaceAuditPayload struct {
	SessionID   string `json:"session_id"`
	Op          string `json:"op"`
	DriverID    string `json:"driver_id,omitempty"`
	DriverKind  string `json:"driver_kind,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	RelPath     string `json:"rel_path,omitempty"`
	Name        string `json:"name,omitempty"`
	Created     int    `json:"created,omitempty"`
	At          string `json:"at"`
}

type MediaAttachParams struct {
	SessionID string `json:"session_id"`
	UploadID  string `json:"upload_id"`
	Offset    int    `json:"offset"`
	Finish    bool   `json:"finish,omitempty"`
	Name      string `json:"name"`
	MimeType  string `json:"mime_type"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Data      []byte `json:"data"`
}

func (p MediaAttachParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Name) == "" ||
		strings.TrimSpace(p.MimeType) == "" || len(p.Data) == 0 {
		return fmt.Errorf("hub: media.attach requires session_id, name, mime_type and data")
	}
	if strings.TrimSpace(p.UploadID) == "" || p.Offset < 0 {
		return fmt.Errorf("hub: media.attach requires upload_id and non-negative offset")
	}
	if len(p.Data) > dto.ComposerImageChunkBytes {
		return fmt.Errorf("hub: media.attach chunk %d exceeds %d bytes", len(p.Data), dto.ComposerImageChunkBytes)
	}
	if p.Offset+len(p.Data) > dto.ComposerImageMaxBytes {
		return fmt.Errorf("hub: media.attach exceeds image limit %d bytes", dto.ComposerImageMaxBytes)
	}
	return nil
}

type MediaAttachResult struct {
	UploadID string             `json:"upload_id"`
	Received int                `json:"received"`
	Complete bool               `json:"complete"`
	Image    *dto.ComposerImage `json:"image,omitempty"`
}

type MediaResolveParams struct {
	SessionID string   `json:"session_id"`
	Refs      []string `json:"refs"`
}

func (p MediaResolveParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || len(p.Refs) == 0 {
		return fmt.Errorf("hub: media.resolve requires session_id and refs")
	}
	return nil
}

type MediaReadParams struct {
	SessionID string `json:"session_id"`
	Ref       string `json:"ref"`
}

func (p MediaReadParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Ref) == "" {
		return fmt.Errorf("hub: media.read requires session_id and ref")
	}
	return nil
}

const (
	WorkItemOpExecution   = "execution"
	WorkItemOpInspection  = "inspection"
	WorkItemOpSessionLive = "session_live"
	WorkItemOpSessionPage = "session_page"
	WorkItemOpSetStatus   = "set_status"
)

type WorkItemParams struct {
	SessionID string                      `json:"session_id"`
	Op        string                      `json:"op"`
	ItemID    string                      `json:"item_id,omitempty"`
	Role      string                      `json:"role,omitempty"`
	Status    string                      `json:"status,omitempty"`
	Offset    int                         `json:"offset,omitempty"`
	Limit     int                         `json:"limit,omitempty"`
	Page      dto.ConversationViewRequest `json:"page,omitempty"`
}

func (p WorkItemParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: work_item requires session_id")
	}
	switch p.Op {
	case WorkItemOpExecution, WorkItemOpInspection, WorkItemOpSessionLive,
		WorkItemOpSessionPage, WorkItemOpSetStatus:
		return nil
	default:
		return fmt.Errorf("hub: unknown work_item op %q", p.Op)
	}
}

type WorkItemResult struct {
	Execution  *dto.WorkItemExecutionView   `json:"execution,omitempty"`
	Inspection *dto.TeammateInspectionView  `json:"inspection,omitempty"`
	Live       *dto.TeammateSessionLiveView `json:"live,omitempty"`
	StatusSet  *bool                        `json:"status_set,omitempty"`
}

const (
	ScheduleOpList   = "list"
	ScheduleOpCreate = "create"
	ScheduleOpUpdate = "update"
	ScheduleOpCancel = "cancel"
)

type ScheduleParams struct {
	SessionID string                 `json:"session_id"`
	Op        string                 `json:"op"`
	ID        string                 `json:"id,omitempty"`
	Spec      *dto.ScheduledTaskSpec `json:"spec,omitempty"`
}

func (p ScheduleParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: schedule operation requires session_id")
	}
	switch p.Op {
	case ScheduleOpList, ScheduleOpCreate, ScheduleOpUpdate, ScheduleOpCancel:
		return nil
	default:
		return fmt.Errorf("hub: unknown schedule op %q", p.Op)
	}
}

type ScheduleResult struct {
	Tasks []dto.ScheduledTaskStatus `json:"tasks,omitempty"`
	Task  *dto.ScheduledTaskStatus  `json:"task,omitempty"`
}
