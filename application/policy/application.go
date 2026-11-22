// Package policy contains application-level role policy use cases. It owns
// orchestration and validation, while persistence and runtime routing remain
// in the injected host ports.
package policy

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ErrRolePermissionsUnavailable reports that the session port does not expose
// the role-settings registry.
var ErrRolePermissionsUnavailable = errors.New("role permissions: session port does not expose the role permission registry")

// RoleDefaultsPort is the role-settings capability exposed by the session
// adapter. All methods are scoped by the supplied session so the adapter can
// resolve the owning project.
//
// 权限 v2 S3c（2026-11-22）删除了权限向量 / 默认向量 / 继承 mainagent：判定已唯一
// 收敛到 `defaultpolicy.Judge`，角色级权限向量不再有判定消费者。这里只剩角色默认
// 账号（启动期 `RestoreRoleAccounts` 消费）。
type RoleDefaultsPort interface {
	RoleAccount(sessionID, role string) (string, bool, error)
	SetRoleAccount(sessionID, role, account string) error
}

// Deps contains only the host capabilities needed by role policy use cases.
// Accessor functions preserve call-time port resolution.
type Deps struct {
	RoleDefaults func() RoleDefaultsPort
	Runtime      func() contract.AccountRoleSelectionPort
}

// RoleApplication owns role account application rules.
type RoleApplication struct {
	deps Deps
}

// NewRoleApplication constructs the role policy application.
func NewRoleApplication(deps Deps) *RoleApplication {
	return &RoleApplication{deps: deps}
}

// RoleAccount reads a role's explicit default account.
func (application *RoleApplication) RoleAccount(sessionID, role string) (string, bool, error) {
	port := application.roleDefaults()
	if port == nil {
		return "", false, ErrRolePermissionsUnavailable
	}
	sessionID, role = strings.TrimSpace(sessionID), strings.TrimSpace(role)
	if role == "" {
		return "", false, errors.New("role account: role is required")
	}
	return port.RoleAccount(sessionID, role)
}

// SetRoleAccount applies a role account to the runtime before persisting it
// and rolls the runtime back when persistence fails.
func (application *RoleApplication) SetRoleAccount(sessionID, role, account string) error {
	port := application.roleDefaults()
	if port == nil {
		return ErrRolePermissionsUnavailable
	}
	sessionID, role, account = strings.TrimSpace(sessionID), strings.TrimSpace(role), strings.TrimSpace(account)
	if role == "" || account == "" {
		return errors.New("role account: role and account are required")
	}
	runtimePort := application.runtime()
	if runtimePort != nil {
		if err := runtimePort.SetRoleAccount(role, account); err != nil {
			return err
		}
	}
	if err := port.SetRoleAccount(sessionID, role, account); err != nil {
		if runtimePort != nil {
			_ = runtimePort.SetRoleAccount(role, "")
		}
		return err
	}
	return nil
}

// RestoreRoleAccounts applies all explicitly stored role accounts to the
// runtime. Missing runtime support is a supported no-op.
func (application *RoleApplication) RestoreRoleAccounts(sessionID string) error {
	port := application.roleDefaults()
	if port == nil {
		return ErrRolePermissionsUnavailable
	}
	runtimePort := application.runtime()
	if runtimePort == nil {
		return nil
	}
	for _, role := range dto.AccountRoleVocabulary() {
		account, ok, err := port.RoleAccount(sessionID, role)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := runtimePort.SetRoleAccount(role, account); err != nil {
			return err
		}
	}
	return nil
}

func (application *RoleApplication) roleDefaults() RoleDefaultsPort {
	if application == nil || application.deps.RoleDefaults == nil {
		return nil
	}
	return application.deps.RoleDefaults()
}

func (application *RoleApplication) runtime() contract.AccountRoleSelectionPort {
	if application == nil || application.deps.Runtime == nil {
		return nil
	}
	return application.deps.Runtime()
}
