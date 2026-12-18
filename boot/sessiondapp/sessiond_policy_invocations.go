package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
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
		if params.Op == contracthub.PolicyOpEffectivePermissionProfile {
			if switches == nil {
				return nil, fmt.Errorf("policy: switch owner is unavailable")
			}
			return contracthub.PolicyResult{
				StringValue: switches.EffectivePermissionProfile(params.SessionID),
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
	case contracthub.PolicyOpSetPermissionProfile:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, foldedFrom, err := switches.SetPermissionProfileFor(params.SessionID, params.StringValue)
		return contracthub.PolicyResult{StringValue: value, FoldedFrom: foldedFrom}, err
	case contracthub.PolicyOpSetAllowDesktop:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, err := switches.SetAllowDesktopFor(params.SessionID, params.BoolValue)
		return contracthub.PolicyResult{BoolValue: &value, AllowDesktop: &value}, err
	case contracthub.PolicyOpSetAllowNet:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		value, err := switches.SetAllowNetFor(params.SessionID, params.BoolValue)
		return contracthub.PolicyResult{BoolValue: &value, AllowNet: &value}, err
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
	case contracthub.PolicyOpPluginsReload:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		return contracthub.PolicyResult{}, switches.ReloadPlugins(ctx)
	case contracthub.PolicyOpPluginDocument:
		if switches == nil {
			return contracthub.PolicyResult{}, fmt.Errorf("policy: switch owner is unavailable")
		}
		doc, err := switches.ReadPluginDocument(ctx, params.Plugin, params.DocKind, params.Skill)
		if err != nil {
			return contracthub.PolicyResult{}, err
		}
		return contracthub.PolicyResult{PluginDocument: &doc}, nil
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
	SetPermissionProfile(string) (string, string, error)
	SetPermissionProfileFor(string, string) (string, string, error)
	SetAllowDesktop(bool) (bool, error)
	SetAllowDesktopFor(string, bool) (bool, error)
	SetAllowNet(bool) (bool, error)
	SetAllowNetFor(string, bool) (bool, error)
	EffectivePermissionProfile(string) string
	SwitchEffort(string) error
	SetReasoningEffort(string) error
	SetLoopLimit(int) error
	SetSessionReleaseWindow(int) (int, error)
	SessionReleaseWindow() int
	SwitchPlugin(context.Context, string) error
	ReloadPlugins(context.Context) error
	ReadPluginDocument(context.Context, string, string, string) (dto.PluginDocument, error)
}

type roleOwner interface {
	RoleAccount(string, string) (string, bool, error)
	SetRoleAccount(string, string, string) error
}
