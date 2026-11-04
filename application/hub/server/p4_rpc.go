package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleWorkspaceWrite(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.WorkspaceWriteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.write 参数无法解析: "+err.Error(), "op 与 session_id 必填")
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.write 参数非法: "+err.Error(), "检查 op")
	}
	if workspaceWriteIsMutation(params.Op) {
		if refusal := s.requireWorkspaceWriteTier(ctx, params.SessionID); refusal != nil {
			return nil, refusal
		}
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodWorkspaceWrite, apphub.UnitMethodWorkspaceWrite, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.WorkspaceWriteResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "workspace.write 回执非法: "+err.Error(), "宿主必须回对应字段")
	}
	if workspaceWriteIsMutation(params.Op) {
		auditSeq, auditErr := s.recordWorkspaceAudit(ctx, conn, params)
		if auditErr != nil {
			return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
				"workspace.write 已执行，但板侧审计未落盘: "+auditErr.Error(),
				"不要盲目重试；先检查 hub journal 装配与磁盘，再人工核对刚才的工作区操作")
		}
		result.AuditSeq = auditSeq
	}
	return &result, nil
}

func (s *Server) requireWorkspaceWriteTier(ctx context.Context, sessionID string) *contracthub.ProtocolError {
	raw, refusal := s.invokeOwner(ctx, sessionID, contracthub.MethodPolicyRead, apphub.UnitMethodPolicyRead,
		contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpEffectivePermissionTier})
	if refusal != nil {
		return refusal
	}
	var result contracthub.PolicyResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return protocolError(LocalCodeReadFailed, "workspace.write 权限档读数非法: "+err.Error(),
			"宿主必须回 PolicyResult.string_value")
	}
	if !contracthub.WorkspaceWriteAllowedByTier(result.StringValue) {
		return protocolError(contracthub.ErrCodeCapabilityMissing,
			fmt.Sprintf("会话权限档 %q 不包含项目写能力", result.StringValue),
			"切换到 edit / auto / full 后再执行 workspace.write")
	}
	return nil
}

func workspaceWriteIsMutation(op string) bool {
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

func (s *Server) recordWorkspaceAudit(ctx context.Context, conn *connState, params contracthub.WorkspaceWriteParams) (uint64, error) {
	if s == nil || s.opts.Journal == nil {
		return 0, fmt.Errorf("hub journal is not assembled")
	}
	payload := contracthub.WorkspaceAuditPayload{
		SessionID: params.SessionID, Op: params.Op, ProjectID: params.ProjectID,
		WorkspaceID: params.WorkspaceID, RelPath: params.RelPath, Name: params.Name,
		At: s.opts.Now().UTC().Format(time.RFC3339Nano),
	}
	if conn != nil && conn.hello != nil {
		payload.DriverID = conn.hello.DriverID
		payload.DriverKind = conn.hello.Kind
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	seqs, err := s.opts.Journal.Append(ctx, []apphub.JournalEntry{{
		SessionID: params.SessionID, Kind: "workspace.changed", At: s.opts.Now().UTC(), Payload: raw,
	}})
	if err != nil {
		return 0, err
	}
	if len(seqs) != 1 {
		return 0, fmt.Errorf("journal returned %d seqs for one audit entry", len(seqs))
	}
	return seqs[0], nil
}

func handleMediaAttach(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaAttachParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.attach 参数无法解析: "+err.Error(), "检查 image")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.attach 参数非法: "+err.Error(), "检查 image")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodMediaAttach, apphub.UnitMethodMediaAttach, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.MediaAttachResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.attach 回执非法: "+err.Error(), "宿主必须回 ComposerImage")
	}
	return &result, nil
}

func handleMediaResolve(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaResolveParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.resolve 参数无法解析: "+err.Error(), "检查 refs")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.resolve 参数非法: "+err.Error(), "检查 refs")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodMediaResolve, apphub.UnitMethodMediaResolve, params)
	if refusal != nil {
		return nil, refusal
	}
	var result []dto.ComposerImage
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.resolve 回执非法: "+err.Error(), "宿主必须回 []ComposerImage")
	}
	return &result, nil
}

func handleMediaRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaReadParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.read 参数无法解析: "+err.Error(), "检查 ref")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.read 参数非法: "+err.Error(), "检查 ref")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodMediaRead, apphub.UnitMethodMediaRead, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.ComposerImageData
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.read 回执非法: "+err.Error(), "宿主必须回 ComposerImageData")
	}
	return &result, nil
}

func handleWorkItemBoard(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleWorkItem(ctx, s, frame, contracthub.MethodWorkItemBoard, apphub.UnitMethodWorkItemBoard)
}

func handleWorkItemWrite(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleWorkItem(ctx, s, frame, contracthub.MethodWorkItemWrite, apphub.UnitMethodWorkItemWrite)
}

func handleWorkItem(ctx context.Context, s *Server, frame contracthub.Frame, protocolMethod, unitMethod string) (any, *contracthub.ProtocolError) {
	var params contracthub.WorkItemParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数无法解析: "+err.Error(), "检查 op")
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数非法: "+err.Error(), "检查 op")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, protocolMethod, unitMethod, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.WorkItemResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 回执非法: "+err.Error(), "宿主必须回 WorkItemResult")
	}
	return &result, nil
}

func handleScheduleList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleSchedule(ctx, s, frame, contracthub.MethodScheduleList, apphub.UnitMethodScheduleList)
}

func handleScheduleEdit(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleSchedule(ctx, s, frame, contracthub.MethodScheduleEdit, apphub.UnitMethodScheduleEdit)
}

func handleSchedule(ctx context.Context, s *Server, frame contracthub.Frame, protocolMethod, unitMethod string) (any, *contracthub.ProtocolError) {
	var params contracthub.ScheduleParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数无法解析: "+err.Error(), "检查 op")
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数非法: "+err.Error(), "检查 op")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, protocolMethod, unitMethod, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.ScheduleResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 回执非法: "+err.Error(), "宿主必须回 ScheduleResult")
	}
	return &result, nil
}
