package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// SessionP1Invocations registers the P1 pure-read owner calls.
func SessionP1Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	toolRecords := components.Execution.ToolRecords
	references := components.Conversation.Reference
	roleSessions := components.Policy.RoleSessions
	out := make(map[string]InvokeHandler)
	if toolRecords != nil {
		out[apphub.UnitMethodToolRecordBoard] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.ToolRecordParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			switch params.Op {
			case contracthub.ToolRecordOpBoard:
				board := toolRecords.Board()
				return contracthub.ToolRecordResult{Board: &board}, nil
			case contracthub.ToolRecordOpEnabled:
				return contracthub.ToolRecordResult{Enabled: toolRecords.Enabled()}, nil
			case contracthub.ToolRecordOpSetEnabled:
				enabled, err := toolRecords.SetEnabled(params.Enabled)
				if err != nil {
					return nil, err
				}
				return contracthub.ToolRecordResult{Enabled: enabled}, nil
			default:
				return nil, fmt.Errorf("unknown tool_record op %q", params.Op)
			}
		}
	}
	if references != nil {
		out[apphub.UnitMethodReferenceResult] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.ReferenceToolResultParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return references.ToolResultContent(ctx, params.ResultRef, params.Offset, params.Limit)
		}
	}
	if roleSessions != nil {
		out[apphub.UnitMethodRoleSessionRead] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.RoleSessionReadParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return roleSessions.RoleSnapshot(params.MainSessionID, params.RoleName, params.RoleSessionID)
		}
	}
	return out
}
