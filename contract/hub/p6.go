package hub

import protocol "github.com/RedHuang-0622/seelex/contract/protocol"

type SessionForkParams struct {
	ParentSessionID string `json:"parent_session_id"`
}

type SessionForkResult struct {
	ChildSessionID string `json:"child_session_id"`
}

type SessionDeleteParams struct {
	SessionID string `json:"session_id"`
}

type SessionArchiveParams struct {
	SessionID string `json:"session_id"`
}

type SessionMetaParams struct {
	SessionID string               `json:"session_id"`
	Meta      protocol.SessionMeta `json:"meta"`
}
