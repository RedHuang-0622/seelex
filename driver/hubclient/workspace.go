package hubclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.WorkspaceWriteActions   = (*Client)(nil)
	_ port.MediaActions            = (*Client)(nil)
	_ port.ComposerDocumentActions = (*Client)(nil)
	_ port.WorkItemActions         = (*Client)(nil)
	_ port.ScheduledTaskActions    = (*Client)(nil)
	_ port.SessionSubmitter        = (*Client)(nil)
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
	// workspace.write 经板侧 ensureHostForInvoke 可能先唤醒休眠 sessiond
	// （waitBind 预算 20s）再执行宿主写盘与审计，走唤醒预算（LifecycleWakeBudget=35s）
	// 避免缺省 15s 在合法唤醒窗口内提前超时。
	reply, err := c.callWithTimeout(ctx, contracthub.MethodWorkspaceWrite, params, LifecycleWakeBudget)
	if err != nil {
		return contracthub.WorkspaceWriteResult{}, err
	}
	var result contracthub.WorkspaceWriteResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.WorkspaceWriteResult{}, fmt.Errorf("workspace.write 回执解码: %w", err)
	}
	return result, nil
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
	var image dto.ComposerImage
	err = eachUploadChunk("media.attach", request.Data, dto.ComposerImageChunkBytes,
		func(offset int, chunk []byte, finish bool) (bool, error) {
			params := contracthub.MediaAttachParams{
				SessionID: request.SessionID, UploadID: uploadID, Offset: offset,
				Finish: finish, Name: request.Name, MimeType: request.MimeType,
				Width: request.Width, Height: request.Height, Data: chunk,
			}
			reply, callErr := c.call(ctx, contracthub.MethodMediaAttach, params)
			if callErr != nil {
				return false, callErr
			}
			result, decodeErr := decodeResult[contracthub.MediaAttachResult](reply, "media.attach")
			if decodeErr != nil {
				return false, decodeErr
			}
			if result.UploadID != uploadID {
				return false, fmt.Errorf("media.attach upload id mismatch")
			}
			if !finish {
				if result.Complete || result.Received != offset+len(chunk) {
					return false, fmt.Errorf("media.attach chunk acknowledgement = %+v", result)
				}
				return false, nil
			}
			if !result.Complete || result.Image == nil {
				return false, fmt.Errorf("media.attach final response incomplete")
			}
			image = *result.Image
			return true, nil
		})
	if err != nil {
		return dto.ComposerImage{}, err
	}
	return image, nil
}

// eachUploadChunk 是图片与文档共用的分片循环（v31 抽出）：按 chunkBytes 切片、
// 逐帧调用 send，finish 只出现在最后一帧。send 返回 done=true 表示它已在
// finish 帧取到结果；循环因此不会对空/越界数据做出自己的解释。
func eachUploadChunk(
	label string,
	data []byte,
	chunkBytes int,
	send func(offset int, chunk []byte, finish bool) (bool, error),
) error {
	for offset := 0; offset < len(data); offset += chunkBytes {
		end := min(offset+chunkBytes, len(data))
		done, err := send(offset, data[offset:end], end == len(data))
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
	return fmt.Errorf("%s produced no final chunk", label)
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

// AttachUserDocumentFor 把输入框里的文档按 ComposerDocumentChunkBytes 分片送上板
// （`media.attach_document`），finish 帧取回已落盘的 ComposerDocument。
//
// 上限在本地先判一次（dto.DocumentFormatOf 的格式档）：超限文档不该先传满
// 32 MiB 再被宿主拒。分片循环与图片共用 eachUploadChunk，不另写一份簿记。
func (c *Client) AttachUserDocumentFor(ctx context.Context, request dto.ComposerDocumentRequest) (dto.ComposerDocument, error) {
	spec, err := dto.DocumentFormatOf(request.Name, request.MimeType)
	if err != nil {
		return dto.ComposerDocument{}, fmt.Errorf("media.attach_document: %w", err)
	}
	if len(request.Data) == 0 || len(request.Data) > spec.MaxBytes {
		return dto.ComposerDocument{}, fmt.Errorf(
			"media.attach_document: document size %d outside 1..%d", len(request.Data), spec.MaxBytes,
		)
	}
	kind := request.Kind
	if kind == "" {
		kind = dto.ComposerDocumentKind
	}
	if kind != dto.ComposerDocumentKind {
		return dto.ComposerDocument{}, fmt.Errorf("media.attach_document: kind %q is not %q", kind, dto.ComposerDocumentKind)
	}
	uploadID, err := mediaUploadID()
	if err != nil {
		return dto.ComposerDocument{}, err
	}
	var document dto.ComposerDocument
	err = eachUploadChunk("media.attach_document", request.Data, dto.ComposerDocumentChunkBytes,
		func(offset int, chunk []byte, finish bool) (bool, error) {
			params := contracthub.MediaAttachDocumentParams{
				SessionID: request.SessionID, UploadID: uploadID, Offset: offset, Finish: finish,
				Name: request.Name, MimeType: request.MimeType, Kind: kind, Data: chunk,
			}
			reply, callErr := c.call(ctx, contracthub.MethodMediaAttachDocument, params)
			if callErr != nil {
				return false, callErr
			}
			result, decodeErr := decodeResult[contracthub.MediaAttachDocumentResult](reply, "media.attach_document")
			if decodeErr != nil {
				return false, decodeErr
			}
			if result.UploadID != uploadID {
				return false, fmt.Errorf("media.attach_document upload id mismatch")
			}
			if !finish {
				// 中间帧带 Document 说明宿主把半成品当成了完成——显式失败。
				if result.Document != nil {
					return false, fmt.Errorf("media.attach_document intermediate chunk carried a document")
				}
				return false, nil
			}
			if result.Document == nil {
				return false, fmt.Errorf("media.attach_document final response incomplete")
			}
			document = *result.Document
			return true, nil
		})
	if err != nil {
		return dto.ComposerDocument{}, err
	}
	return document, nil
}

func (c *Client) ResolveUserDocumentsFor(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerDocument, error) {
	reply, err := c.call(ctx, contracthub.MethodMediaResolveDocument,
		contracthub.MediaResolveDocumentParams{SessionID: sessionID, Refs: refs})
	if err != nil {
		return nil, err
	}
	return decodeResult[[]dto.ComposerDocument](reply, "media.resolve_document")
}

func (c *Client) ReadUserDocumentFor(ctx context.Context, sessionID, ref string) (dto.ComposerDocumentData, error) {
	reply, err := c.call(ctx, contracthub.MethodMediaReadDocument,
		contracthub.MediaReadDocumentParams{SessionID: sessionID, Ref: ref})
	if err != nil {
		return dto.ComposerDocumentData{}, err
	}
	return decodeResult[dto.ComposerDocumentData](reply, "media.read_document")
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

// SubmitToSessionWithImages 是无回执的遗留提交面：身份缺席时回退静态键并打点。
// 有调用方身份的提交一律走 SubmitToSessionWithImagesReceipt（静态值在那里唯一）。
func (c *Client) SubmitToSessionWithImages(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error {
	_, err := c.SubmitToSessionWithImagesReceipt(ctx, sessionID, text, images, "")
	return err
}

// SubmitToSessionWithImagesReceipt 是带回执的提交面（提交链身份 WP-1）：
//
// clientMsgID 由**输入的产生方**（前端/提交面）生成，本包只透传进 `turn.on` 的
// client_msg_id，不改写；板上的幂等表按这个 id 去重。调用方没给（遗留面）才回退
// 静态键 `sessionID+":submit"` 并打点——同会话两条同文的遗留提交会命中同一个幂等键
// （第二封被当成第一封的重放），所以回退必须显式可见，不许悄悄沿用。
//
// 形状与 `gui.SessionReceiptSubmitter` 逐格一致（split GUI 的桥面用类型断言透传 id；
// 断言不写 gui 的接口是因为依赖方向是 gui → 本包，形状钉在 submit_identity_test.go）。
func (c *Client) SubmitToSessionWithImagesReceipt(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	attachments := make([]string, 0, len(images))
	for _, image := range images {
		attachments = append(attachments, image.Ref)
	}
	id := strings.TrimSpace(clientMsgID)
	if id == "" {
		id = sessionID + ":submit"
		fmt.Fprintf(c.opts.Out,
			"[hubclient] turn.on 没有 client_msg_id，回退静态幂等键 %q（同会话同文重投会命中板上去重表）\n", id)
	}
	receipt, err := c.StartTurn(ctx, port.TurnRequest{
		SessionID: sessionID, ClientMsgID: id, Text: text, Attachments: attachments,
	})
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	if !receipt.Accepted {
		return dto.ChatReceipt{}, fmt.Errorf("turn.on was not accepted")
	}
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: id, State: dto.RecoveryLive,
	}, nil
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
