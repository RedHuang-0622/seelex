package policy

import (
	"errors"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 权限 v2 S3c：本包只剩角色默认账号（向量 / 默认向量 / 继承已删除）。
func TestRoleApplicationRoleAccountRoundTrip(t *testing.T) {
	defaults := &roleDefaultsFake{accounts: map[string]string{}}
	application := NewRoleApplication(Deps{
		RoleDefaults: func() RoleDefaultsPort { return defaults },
	})

	if account, ok, err := application.RoleAccount("session-a", string(dto.RoleTeammate)); err != nil || ok || account != "" {
		t.Fatalf("未设置 = %q,%v,%v", account, ok, err)
	}
	if err := application.SetRoleAccount("session-a", string(dto.RoleTeammate), " teammate-1 "); err != nil {
		t.Fatal(err)
	}
	account, ok, err := application.RoleAccount(" session-a ", string(dto.RoleTeammate))
	if err != nil || !ok || account != "teammate-1" {
		t.Fatalf("读回 = %q,%v,%v，want teammate-1,true,nil", account, ok, err)
	}
}

func TestRoleApplicationRollsBackRuntimeAccountOnPersistenceFailure(t *testing.T) {
	persistErr := errors.New("persist failed")
	defaults := &roleDefaultsFake{setAccountErr: persistErr}
	runtime := &runtimeAccountFake{}
	application := NewRoleApplication(Deps{
		RoleDefaults: func() RoleDefaultsPort { return defaults },
		Runtime:      func() contract.AccountRoleSelectionPort { return runtime },
	})

	err := application.SetRoleAccount("session-a", string(dto.RoleAgent), "primary")
	if !errors.Is(err, persistErr) {
		t.Fatalf("SetRoleAccount error = %v, want %v", err, persistErr)
	}
	want := []string{"primary", ""}
	if !reflect.DeepEqual(runtime.calls, want) {
		t.Fatalf("runtime calls = %#v, want %#v", runtime.calls, want)
	}
}

func TestRoleApplicationFailsLoudlyWithoutRoleDefaults(t *testing.T) {
	application := NewRoleApplication(Deps{})
	if _, _, err := application.RoleAccount("session-a", "root"); !errors.Is(err, ErrRolePermissionsUnavailable) {
		t.Fatalf("RoleAccount error = %v", err)
	}
	if err := application.SetRoleAccount("session-a", "root", "agent-1"); !errors.Is(err, ErrRolePermissionsUnavailable) {
		t.Fatalf("SetRoleAccount error = %v", err)
	}
	if err := application.RestoreRoleAccounts("session-a"); !errors.Is(err, ErrRolePermissionsUnavailable) {
		t.Fatalf("RestoreRoleAccounts error = %v", err)
	}
}

type roleDefaultsFake struct {
	accounts      map[string]string
	setAccountErr error
}

func (fake *roleDefaultsFake) RoleAccount(sessionID, role string) (string, bool, error) {
	value, ok := fake.accounts[sessionID+"\x00"+role]
	return value, ok, nil
}

func (fake *roleDefaultsFake) SetRoleAccount(sessionID, role, account string) error {
	if fake.setAccountErr != nil {
		return fake.setAccountErr
	}
	if fake.accounts == nil {
		fake.accounts = make(map[string]string)
	}
	fake.accounts[sessionID+"\x00"+role] = account
	return nil
}

type runtimeAccountFake struct {
	calls []string
}

func (fake *runtimeAccountFake) SetRoleAccount(role, account string) error {
	fake.calls = append(fake.calls, account)
	return nil
}
