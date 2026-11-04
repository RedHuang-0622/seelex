package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const (
	ToolRecordOpBoard      = "board"
	ToolRecordOpEnabled    = "enabled"
	ToolRecordOpSetEnabled = "set_enabled"
)

// ToolRecordParams is the grouped tool-record read/write shape.
type ToolRecordParams struct {
	SessionID string `json:"session_id"`
	Op        string `json:"op"`
	Enabled   bool   `json:"enabled,omitempty"`
}

func (p ToolRecordParams) Validate() error {
	switch strings.TrimSpace(p.Op) {
	case ToolRecordOpBoard, ToolRecordOpEnabled, ToolRecordOpSetEnabled:
		if strings.TrimSpace(p.SessionID) == "" {
			return fmt.Errorf("hub: tool_record requires session_id")
		}
		return nil
	default:
		return fmt.Errorf("hub: unknown tool_record op %q", p.Op)
	}
}

// ToolRecordResult carries the requested board or enabled value.
type ToolRecordResult struct {
	Board   *protocol.ToolRecordBoard `json:"board,omitempty"`
	Enabled bool                      `json:"enabled"`
}

// ReferenceToolResultParams reads one referenced tool-result window.
type ReferenceToolResultParams struct {
	SessionID string `json:"session_id"`
	ResultRef string `json:"result_ref"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

func (p ReferenceToolResultParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.ResultRef) == "" {
		return fmt.Errorf("hub: reference.tool_result requires session_id and result_ref")
	}
	return nil
}

// RoleSessionReadParams identifies one role session snapshot.
type RoleSessionReadParams struct {
	MainSessionID string `json:"main_session_id"`
	RoleName      string `json:"role_name"`
	RoleSessionID string `json:"role_session_id"`
}

func (p RoleSessionReadParams) Validate() error {
	if strings.TrimSpace(p.MainSessionID) == "" || strings.TrimSpace(p.RoleName) == "" {
		return fmt.Errorf("hub: role_session.read requires main_session_id and role_name")
	}
	return nil
}

// RoleSessionReadResult is the role-session snapshot wire result.
type RoleSessionReadResult = dto.RoleSnapshot
