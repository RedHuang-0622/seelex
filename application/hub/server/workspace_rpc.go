package server

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// workspaceSettingsCommitTimeout bounds best-effort settings.delta fan-out
// after workspace.write has already committed on the owning sessiond.
// Unresponsive sibling hosts must not block the driver's workspace.write RPC
// past the client timeout or stall the driver connection's serveConn loop.
const workspaceSettingsCommitTimeout = 2 * time.Second

func handleWorkspaceWrite(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.WorkspaceWriteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.write 参数无法解析: "+err.Error(), "op 与 session_id 必填")
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.write 参数非法: "+err.Error(), "检查 op")
	}
	if (params.Op == contracthub.WorkspaceWriteOpBind || params.Op == contracthub.WorkspaceWriteOpUnbind) &&
		s.opts.WorkspaceBinder != nil {
		if entry, err := s.opts.Index.Get(ctx, params.SessionID); err == nil && s.isUnmaterializedEmptyDraft(entry) {
			targetWorkspace := strings.TrimSpace(params.WorkspaceID)
			if params.Op == contracthub.WorkspaceWriteOpUnbind {
				targetWorkspace = ""
			}
			if bindErr := s.opts.WorkspaceBinder.BindSessionWorkspace(ctx, params.SessionID, targetWorkspace); bindErr != nil {
				return nil, protocolError(LocalCodeBadFrame, "更新空草稿归属失败: "+bindErr.Error(), "检查 workspace_id 是否存在")
			}
			return &contracthub.WorkspaceWriteResult{
				WorkspaceID: targetWorkspace,
			}, nil
		}
	}
	raw, refusal := s.invokeOwnerWithActor(
		ctx, params.SessionID, contracthub.MethodWorkspaceWrite,
		apphub.UnitMethodWorkspaceWrite, params, hostInvokeActor(conn),
	)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.WorkspaceWriteResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "workspace.write 回执非法: "+err.Error(), "宿主必须回对应字段")
	}
	if workspaceSettingsMutation(params.Op) {
		scopes := workspaceSettingsScopes(params, result, s.projectIDForSession(params.SessionID))
		if len(scopes) == 0 {
			result.SettingsError = "workspace.write succeeded but no project scope was available for the settings delta"
		} else {
			settingsCtx, cancel := context.WithTimeout(ctx, workspaceSettingsCommitTimeout)
			defer cancel()
			for _, scopeID := range scopes {
				if _, err := s.commitSettingsDelta(settingsCtx, params.SessionID,
					dto.SettingsProject, scopeID, workspaceSettingsPatch(params)); err != nil {
					// The workspace mutation already happened. Returning a protocol
					// failure would invite callers to retry a non-idempotent write;
					// report the settings degradation on the successful result.
					result.SettingsError = appendError(result.SettingsError, err)
				}
			}
		}
	}
	return &result, nil
}

func workspaceSettingsMutation(op string) bool {
	switch op {
	case contracthub.WorkspaceWriteOpCreate, contracthub.WorkspaceWriteOpBind,
		contracthub.WorkspaceWriteOpUnbind, contracthub.WorkspaceWriteOpCreateBatch:
		return true
	default:
		return false
	}
}

func workspaceSettingsPatch(params contracthub.WorkspaceWriteParams) map[string]any {
	return map[string]any{
		"op": params.Op, "project_id": params.ProjectID, "workspace_id": params.WorkspaceID,
		"name": params.Name, "rel_path": params.RelPath,
	}
}

func workspaceSettingsScopes(
	params contracthub.WorkspaceWriteParams,
	result contracthub.WorkspaceWriteResult,
	sessionProject string,
) []string {
	values := make([]string, 0, 4)
	switch params.Op {
	case contracthub.WorkspaceWriteOpCreateBatch:
		if result.Created != nil {
			for _, created := range result.Created.Workspaces {
				values = append(values, created.ID)
			}
		}
	default:
		values = append(values, result.WorkspaceID)
		values = append(values, params.ProjectID, sessionProject, params.WorkspaceID)
	}
	seen := make(map[string]struct{}, len(values))
	scopes := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		scopes = append(scopes, value)
	}
	return scopes
}

func appendError(previous string, err error) string {
	if err == nil {
		return previous
	}
	if previous == "" {
		return err.Error()
	}
	return previous + "; " + err.Error()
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
	if refusal != nil && isScheduleCapabilityRefusal(refusal) {
		for _, fallbackID := range s.scheduleFallbackSessions(ctx, params.SessionID) {
			fallbackParams := params
			fallbackParams.SessionID = fallbackID
			nextRaw, nextRefusal := s.invokeOwner(ctx, fallbackID, protocolMethod, unitMethod, fallbackParams)
			if nextRefusal == nil {
				raw, refusal = nextRaw, nil
				break
			}
			if !isScheduleCapabilityRefusal(nextRefusal) {
				refusal = nextRefusal
				break
			}
		}
	}
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.ScheduleResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 回执非法: "+err.Error(), "宿主必须回 ScheduleResult")
	}
	return &result, nil
}

// isScheduleCapabilityRefusal 识别目标宿主因角色装配表未登记（如 dot-session 纯管家）
// 而拒绝执行全局定时任务方法（schedule.list / schedule.edit）的错误。
func isScheduleCapabilityRefusal(err *contracthub.ProtocolError) bool {
	return err != nil && err.Code == "INVOKE_FAILED" && strings.Contains(err.Message, "本宿主角色不提供")
}

func isDotStewardSessionID(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	return strings.HasPrefix(sid, "s-dot-") || strings.HasPrefix(sid, "cs-")
}

// scheduleFallbackSessions 收集可承接全局定时任务（schedule.*）的候选普通会话 ID：
// 先取当前在线且已绑定的非 Dot、非子会话宿主（零冷启动），再从索引补充其余普通会话。
func (s *Server) scheduleFallbackSessions(ctx context.Context, excludeID string) []string {
	seen := map[string]struct{}{strings.TrimSpace(excludeID): {}}
	var online []string
	s.hostMu.Lock()
	for sid, bindings := range s.hosts {
		sid = strings.TrimSpace(sid)
		if sid == "" || isDotStewardSessionID(sid) {
			continue
		}
		if _, skip := seen[sid]; skip {
			continue
		}
		for conn, binding := range bindings {
			if conn != nil && binding.parent == nil && binding.hostsSession(sid) {
				online = append(online, sid)
				seen[sid] = struct{}{}
				break
			}
		}
	}
	s.hostMu.Unlock()
	sort.Strings(online)

	if s.opts.Index == nil {
		return online
	}
	entries, err := s.opts.Index.List(ctx)
	if err != nil {
		return online
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].LastActiveAt.After(entries[j].LastActiveAt)
	})
	candidates := online
	for _, entry := range entries {
		sid := strings.TrimSpace(entry.SessionID)
		if sid == "" || isDotStewardSessionID(sid) {
			continue
		}
		if _, skip := seen[sid]; skip {
			continue
		}
		seen[sid] = struct{}{}
		candidates = append(candidates, sid)
	}
	return candidates
}
