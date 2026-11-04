package sessiondapp

import (
	"context"
	"encoding/json"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func SessionP6Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	out := make(map[string]InvokeHandler)
	if owner := components.Session.Fork; owner != nil {
		out[apphub.UnitMethodSessionFork] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SessionForkParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return owner.ForkLatest(params.ParentSessionID)
		}
	}
	if owner := components.Session.Delete; owner != nil {
		out[apphub.UnitMethodSessionDelete] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SessionDeleteParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return nil, owner.Delete(params.SessionID)
		}
	}
	if owner := components.Session.Archive; owner != nil {
		out[apphub.UnitMethodSessionArchive] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SessionArchiveParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return nil, owner.Archive(params.SessionID)
		}
	}
	if owner := components.Session.Meta; owner != nil {
		out[apphub.UnitMethodSessionMeta] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SessionMetaParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return nil, owner.SetSessionMeta(params.SessionID, params.Meta)
		}
	}
	return out
}
