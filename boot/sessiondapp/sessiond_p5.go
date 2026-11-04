package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func SessionP5Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	out := make(map[string]InvokeHandler)
	if account := components.Admin.Account; account != nil {
		out[apphub.UnitMethodAccountDetails] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountDetailsParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return account.AccountDetails(params.Name)
		}
		out[apphub.UnitMethodAccountUpsert] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountUpsertParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			if params.Draft != nil {
				return account.AddAccount(ctx, *params.Draft)
			}
			return account.UpdateAccount(*params.Update)
		}
		out[apphub.UnitMethodAccountDelete] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountDetailsParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return account.DeleteAccount(params.Name)
		}
		out[apphub.UnitMethodAccountWindow] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountWindowParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return account.SetAccountWindow(ctx, params.Name, params.Window)
		}
	}
	if ssh := components.Session.SSH; ssh != nil {
		out[apphub.UnitMethodSSHUserSpaces] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountRouteParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			return ssh.State(ctx, params.SessionID)
		}
		out[apphub.UnitMethodSSHSet] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SSHSetParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			switch params.Op {
			case contracthub.SSHSetOpAllowed:
				return ssh.SetAllowed(ctx, params.SessionID, params.Envs)
			case contracthub.SSHSetOpEnv:
				return ssh.SetEnv(ctx, params.SessionID, params.ProjectID, params.Env)
			default:
				return nil, fmt.Errorf("ssh.set: unknown op %q", params.Op)
			}
		}
	}
	return out
}
