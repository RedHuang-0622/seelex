package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func SessionP3Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	switches := components.Policy.Switch
	roles := components.Policy.Role
	if switches == nil && roles == nil {
		return nil
	}
	handler := func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.PolicyParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if err := params.Validate(); err != nil {
			return nil, err
		}
		if params.Op == contracthub.PolicyOpEffectivePermissionTier {
			if switches == nil {
				return nil, fmt.Errorf("policy: switch owner is unavailable")
			}
			return contracthub.PolicyResult{
				StringValue: switches.EffectivePermissionTier(params.SessionID),
			}, nil
		}
		return applyPolicy(ctx, params, switches, roles)
	}
	return map[string]InvokeHandler{
		apphub.UnitMethodPolicyRead:  handler,
		apphub.UnitMethodPolicyWrite: handler,
	}
}

func applyPolicy(
	ctx context.Context,
	params contracthub.PolicyParams,
	switches switchOwner,
	roles roleOwner,
) (contracthub.PolicyResult, error) {
	switch params.Op {
	case contracthub.PolicyOpFullAccess:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, err := switches.SetFullAccess(params.BoolValue)
		return contracthub.PolicyResult{BoolValue: &value}, err
	case contracthub.PolicyOpSetPermissionTier:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, err := switches.SetPermissionTierFor(params.SessionID, params.StringValue)
		return contracthub.PolicyResult{StringValue: value}, err
	case contracthub.PolicyOpEffort:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{}, switches.SwitchEffort(params.StringValue)
	case contracthub.PolicyOpReasoningEffort:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{}, switches.SetReasoningEffort(params.StringValue)
	case contracthub.PolicyOpLoopLimit:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{}, switches.SetLoopLimit(params.IntValue)
	case contracthub.PolicyOpSetSessionReleaseWindow:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, err := switches.SetSessionReleaseWindow(params.IntValue)
		return contracthub.PolicyResult{IntValue: value}, err
	case contracthub.PolicyOpSessionReleaseWindow:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{IntValue: switches.SessionReleaseWindow()}, nil
	case contracthub.PolicyOpPlugin:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{}, switches.SwitchPlugin(ctx, params.StringValue)
	}
	if roles == nil {
		return contracthub.PolicyResult{}, fmt.Errorf("policy: role owner is unavailable")
	}
	switch params.Op {
	case contracthub.PolicyOpRoleAccount:
		value, set, err := roles.RoleAccount(params.SessionID, params.Role)
		return contracthub.PolicyResult{Account: value, AccountSet: &set}, err
	case contracthub.PolicyOpSetRoleAccount:
		return contracthub.PolicyResult{}, roles.SetRoleAccount(params.SessionID, params.Role, params.StringValue)
	default:
		return contracthub.PolicyResult{}, fmt.Errorf("policy: unknown op %q", params.Op)
	}
}

type switchOwner interface {
	SetFullAccess(bool) (bool, error)
	SetPermissionTier(string) (string, error)
	SetPermissionTierFor(string, string) (string, error)
	EffectivePermissionTier(string) string
	SwitchEffort(string) error
	SetReasoningEffort(string) error
	SetLoopLimit(int) error
	SetSessionReleaseWindow(int) (int, error)
	SessionReleaseWindow() int
	SwitchPlugin(context.Context, string) error
}

type roleOwner interface {
	RoleAccount(string, string) (string, bool, error)
	SetRoleAccount(string, string, string) error
}
