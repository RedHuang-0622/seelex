package hubclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.WorkspaceWriteActions = (*Client)(nil)
	_ port.MediaActions          = (*Client)(nil)
	_ port.WorkItemActions       = (*Client)(nil)
	_ port.ScheduledTaskActions  = (*Client)(nil)
	_ port.SessionSubmitter      = (*Client)(nil)
)

func (c *Client) CreateWorkspaceFor(ctx context.Context, sessionID, name, rootPath, gitRemote string) error {
	_, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpCreate,
		Name: name, RootPath: rootPath, GitRemote: gitRemote,
	})
	return err
}

func (c *Client) BindWorkspaceFor(ctx context.Context, sessionID, workspaceID string) error {
	_, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpBind, WorkspaceID: workspaceID,
	})
	return err
}

func (c *Client) UnbindWorkspaceFor(ctx context.Context, sessionID string) error {
	_, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpUnbind,
	})
	return err
}

func (c *Client) WorkspaceTreeFor(ctx context.Context, sessionID, relPath string, depth int) (dto.TreeListing, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpTree, RelPath: relPath, Depth: depth,
	})
	if err != nil {
		return dto.TreeListing{}, err
	}
	if result.Tree == nil {
		return dto.TreeListing{}, fmt.Errorf("workspace.write(tree) missing tree")
	}
	return *result.Tree, nil
}

func (c *Client) WorkspaceFileCountFor(ctx context.Context, sessionID string) (dto.TreeCount, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpCount,
	})
	if err != nil {
		return dto.TreeCount{}, err
	}
	if result.Count == nil {
		return dto.TreeCount{}, fmt.Errorf("workspace.write(file_count) missing count")
	}
	return *result.Count, nil
}

func (c *Client) WorkspaceFileContentFor(ctx context.Context, sessionID, relPath string, limit int64) (dto.FileContent, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpFile, RelPath: relPath, Limit: limit,
	})
	if err != nil {
		return dto.FileContent{}, err
	}
	if result.File == nil {
		return dto.FileContent{}, fmt.Errorf("workspace.write(file) missing file")
	}
	return *result.File, nil
}

func (c *Client) WriteWorkspaceFileFor(ctx context.Context, sessionID, relPath, content string) (dto.FileWriteResult, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpWriteFile, RelPath: relPath, Content: content,
	})
	if err != nil {
		return dto.FileWriteResult{}, err
	}
	if result.Write == nil {
		return dto.FileWriteResult{}, fmt.Errorf("workspace.write(write_file) missing write")
	}
	return *result.Write, nil
}

func (c *Client) workspaceWrite(ctx context.Context, params contracthub.WorkspaceWriteParams) (contracthub.WorkspaceWriteResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.WorkspaceWriteResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodWorkspaceWrite, params)
	if err != nil {
		return contracthub.WorkspaceWriteResult{}, err
	}
	var result contracthub.WorkspaceWriteResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.WorkspaceWriteResult{}, fmt.Errorf("workspace.write 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) SetWorkspaceEnvironmentFor(
	ctx context.Context,
	sessionID, projectID, name string,
	change protocol.WorkspaceEnvironmentChange,
) (protocol.WorkspaceEnvironmentInfo, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpSetEnv,
		ProjectID: projectID, Name: name, Change: &change,
	})
	if err != nil {
		return protocol.WorkspaceEnvironmentInfo{}, err
	}
	if result.Environment == nil {
		return protocol.WorkspaceEnvironmentInfo{}, fmt.Errorf("workspace.write(set_env) missing environment")
	}
	return *result.Environment, nil
}

func (c *Client) DeleteWorkspaceEnvironmentFor(ctx context.Context, sessionID, projectID, name string) error {
	_, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpDeleteEnv, ProjectID: projectID, Name: name,
	})
	return err
}

func (c *Client) SetDefaultWorkspaceEnvironmentFor(ctx context.Context, sessionID, projectID, name string) error {
	_, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpDefaultEnv, ProjectID: projectID, Name: name,
	})
	return err
}

func (c *Client) CreateWorkspacesFor(ctx context.Context, sessionID string, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	result, err := c.workspaceWrite(ctx, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpCreateBatch, Requests: requests,
	})
	if err != nil {
		return dto.WorkspaceCreateBatchResult{}, err
	}
	if result.Created == nil {
		return dto.WorkspaceCreateBatchResult{}, fmt.Errorf("workspace.write(create_batch) missing created")
	}
	return *result.Created, nil
}

func (c *Client) AttachUserImageFor(ctx context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error) {
	if len(request.Data) == 0 || len(request.Data) > dto.ComposerImageMaxBytes {
		return dto.ComposerImage{}, fmt.Errorf("media.attach: image size %d outside 1..%d", len(request.Data), dto.ComposerImageMaxBytes)
	}
	uploadID, err := mediaUploadID()
	if err != nil {
		return dto.ComposerImage{}, err
	}
	for offset := 0; offset < len(request.Data); offset += dto.ComposerImageChunkBytes {
		end := min(offset+dto.ComposerImageChunkBytes, len(request.Data))
		params := contracthub.MediaAttachParams{
			SessionID: request.SessionID, UploadID: uploadID, Offset: offset,
			Finish: end == len(request.Data), Name: request.Name, MimeType: request.MimeType,
			Width: request.Width, Height: request.Height, Data: request.Data[offset:end],
		}
		reply, callErr := c.call(ctx, contracthub.MethodMediaAttach, params)
		if callErr != nil {
			return dto.ComposerImage{}, callErr
		}
		result, decodeErr := decodeResult[contracthub.MediaAttachResult](reply, "media.attach")
		if decodeErr != nil {
			return dto.ComposerImage{}, decodeErr
		}
		if result.UploadID != uploadID {
			return dto.ComposerImage{}, fmt.Errorf("media.attach upload id mismatch")
		}
		if !params.Finish {
			if result.Complete || result.Received != end {
				return dto.ComposerImage{}, fmt.Errorf("media.attach chunk acknowledgement = %+v", result)
			}
			continue
		}
		if !result.Complete || result.Image == nil {
			return dto.ComposerImage{}, fmt.Errorf("media.attach final response incomplete")
		}
		return *result.Image, nil
	}
	return dto.ComposerImage{}, fmt.Errorf("media.attach produced no final chunk")
}

func mediaUploadID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("media.attach upload id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func (c *Client) ResolveUserImagesFor(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
	reply, err := c.call(ctx, contracthub.MethodMediaResolve, contracthub.MediaResolveParams{SessionID: sessionID, Refs: refs})
	if err != nil {
		return nil, err
	}
	return decodeResult[[]dto.ComposerImage](reply, "media.resolve")
}

func (c *Client) ReadUserImageFor(ctx context.Context, sessionID, ref string) (dto.ComposerImageData, error) {
	reply, err := c.call(ctx, contracthub.MethodMediaRead, contracthub.MediaReadParams{SessionID: sessionID, Ref: ref})
	if err != nil {
		return dto.ComposerImageData{}, err
	}
	return decodeResult[dto.ComposerImageData](reply, "media.read")
}

func (c *Client) WorkItemExecutionFor(ctx context.Context, sessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error) {
	result, err := c.workItem(ctx, contracthub.MethodWorkItemBoard, contracthub.WorkItemParams{
		SessionID: sessionID, Op: contracthub.WorkItemOpExecution, ItemID: itemID, Page: page,
	})
	if err != nil || result.Execution == nil {
		return dto.WorkItemExecutionView{}, firstError(err, "work_item.board missing execution")
	}
	return *result.Execution, nil
}

func (c *Client) TeammateInspectionFor(ctx context.Context, sessionID, role string) (dto.TeammateInspectionView, error) {
	result, err := c.workItem(ctx, contracthub.MethodWorkItemBoard, contracthub.WorkItemParams{
		SessionID: sessionID, Op: contracthub.WorkItemOpInspection, Role: role,
	})
	if err != nil || result.Inspection == nil {
		return dto.TeammateInspectionView{}, firstError(err, "work_item.board missing inspection")
	}
	return *result.Inspection, nil
}

func (c *Client) SessionLiveFor(ctx context.Context, sessionID string) (dto.TeammateSessionLiveView, error) {
	result, err := c.workItem(ctx, contracthub.MethodWorkItemBoard, contracthub.WorkItemParams{
		SessionID: sessionID, Op: contracthub.WorkItemOpSessionLive,
	})
	if err != nil || result.Live == nil {
		return dto.TeammateSessionLiveView{}, firstError(err, "work_item.board missing live")
	}
	return *result.Live, nil
}

func (c *Client) SessionPageFor(ctx context.Context, sessionID string, offset, limit int) (dto.TeammateSessionLiveView, error) {
	result, err := c.workItem(ctx, contracthub.MethodWorkItemBoard, contracthub.WorkItemParams{
		SessionID: sessionID, Op: contracthub.WorkItemOpSessionPage, Offset: offset, Limit: limit,
	})
	if err != nil || result.Live == nil {
		return dto.TeammateSessionLiveView{}, firstError(err, "work_item.board missing page")
	}
	return *result.Live, nil
}

func (c *Client) UpdateWorkItemStatusFor(ctx context.Context, sessionID, id, status string) error {
	_, err := c.workItem(ctx, contracthub.MethodWorkItemWrite, contracthub.WorkItemParams{
		SessionID: sessionID, Op: contracthub.WorkItemOpSetStatus, ItemID: id, Status: status,
	})
	return err
}

func (c *Client) workItem(ctx context.Context, method string, params contracthub.WorkItemParams) (contracthub.WorkItemResult, error) {
	reply, err := c.call(ctx, method, params)
	if err != nil {
		return contracthub.WorkItemResult{}, err
	}
	var result contracthub.WorkItemResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.WorkItemResult{}, fmt.Errorf("work_item 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) ListScheduledTasksFor(ctx context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error) {
	result, err := c.schedule(ctx, contracthub.MethodScheduleList, contracthub.ScheduleParams{
		SessionID: sessionID, Op: contracthub.ScheduleOpList,
	})
	return result.Tasks, err
}

func (c *Client) ScheduleTaskFor(ctx context.Context, sessionID string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	result, err := c.schedule(ctx, contracthub.MethodScheduleEdit, contracthub.ScheduleParams{
		SessionID: sessionID, Op: contracthub.ScheduleOpCreate, Spec: &spec,
	})
	return result.Task, err
}

func (c *Client) UpdateScheduledTaskFor(ctx context.Context, sessionID, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	result, err := c.schedule(ctx, contracthub.MethodScheduleEdit, contracthub.ScheduleParams{
		SessionID: sessionID, Op: contracthub.ScheduleOpUpdate, ID: id, Spec: &spec,
	})
	return result.Task, err
}

func (c *Client) CancelScheduledTaskFor(ctx context.Context, sessionID, id string) error {
	_, err := c.schedule(ctx, contracthub.MethodScheduleEdit, contracthub.ScheduleParams{
		SessionID: sessionID, Op: contracthub.ScheduleOpCancel, ID: id,
	})
	return err
}

func (c *Client) schedule(ctx context.Context, method string, params contracthub.ScheduleParams) (contracthub.ScheduleResult, error) {
	reply, err := c.call(ctx, method, params)
	if err != nil {
		return contracthub.ScheduleResult{}, err
	}
	var result contracthub.ScheduleResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.ScheduleResult{}, fmt.Errorf("schedule 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) SubmitToSession(ctx context.Context, sessionID, text string) error {
	return c.SubmitToSessionWithImages(ctx, sessionID, text, nil)
}

func (c *Client) SubmitToSessionWithImages(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error {
	attachments := make([]string, 0, len(images))
	for _, image := range images {
		attachments = append(attachments, image.Ref)
	}
	receipt, err := c.StartTurn(ctx, port.TurnRequest{
		SessionID: sessionID, ClientMsgID: sessionID + ":submit", Text: text, Attachments: attachments,
	})
	if err != nil {
		return err
	}
	if !receipt.Accepted {
		return fmt.Errorf("turn.on was not accepted")
	}
	return nil
}

func decodeResult[T any](reply contracthub.Frame, method string) (T, error) {
	var result T
	if err := reply.DecodeResult(&result); err != nil {
		return result, fmt.Errorf("%s 回执解码: %w", method, err)
	}
	return result, nil
}

func firstError(err error, message string) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%s", message)
}
