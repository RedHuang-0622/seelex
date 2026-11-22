package integration

import (
	"errors"
	"strings"
	"testing"

	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// role_settings_test.go（原 role_permissions_test.go）钉住「角色默认账号」这条链：
// 未设置 = 显式返回 false、写入先推运行时再落盘、落盘失败回滚运行时、恢复只应用
// 显式设置过的账号。
//
// 权限 v2 S3c（2026-11-22）删除了本文件里的权限向量 / 五层来源 / 继承用例：
// 判据已唯一收敛到 `defaultpolicy.Judge`，角色级权限向量不再有判定消费者。
// 存储侧的并发与盘面形状由 store 包的 permission_test.go 钉，这里钉应用层顺序。

// rolePermissionFakeSessions 是实现了可选 roleDefaultPort 的会话端口桩。
type rolePermissionFakeSessions struct {
	fakeSessions
	accounts map[string]map[string]string
}

func newRolePermissionFakeSessions() *rolePermissionFakeSessions {
	return &rolePermissionFakeSessions{
		accounts: map[string]map[string]string{},
	}
}

func (fake *rolePermissionFakeSessions) RoleAccount(sessionID, role string) (string, bool, error) {
	account, ok := fake.accounts[sessionID][role]
	return account, ok, nil
}

func (fake *rolePermissionFakeSessions) SetRoleAccount(sessionID, role, account string) error {
	if fake.accounts[sessionID] == nil {
		fake.accounts[sessionID] = map[string]string{}
	}
	fake.accounts[sessionID][role] = account
	return nil
}

func TestRoleAccountRoundTrip(t *testing.T) {
	sessions := newRolePermissionFakeSessions()
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))
	if account, explicit, err := service.components.roleApplication.RoleAccount("sess-1", "teammate"); err != nil || explicit || account != "" {
		t.Fatalf("未设置 = %q %v %v", account, explicit, err)
	}
	if err := service.components.roleApplication.SetRoleAccount("sess-1", "teammate", "teammate-2"); err != nil {
		t.Fatal(err)
	}
	account, explicit, err := service.components.roleApplication.RoleAccount("sess-1", "teammate")
	if err != nil || !explicit || account != "teammate-2" {
		t.Fatalf("读回 = %q %v %v", account, explicit, err)
	}
}

type roleAccountRuntimeSpy struct {
	*fakeRuntime
	role, account string
}

func (spy *roleAccountRuntimeSpy) SetRoleAccount(role, account string) error {
	spy.role, spy.account = role, account
	return nil
}

func TestRoleAccountPushesToRuntimeAndRestores(t *testing.T) {
	sessions := newRolePermissionFakeSessions()
	runtime := &roleAccountRuntimeSpy{fakeRuntime: &fakeRuntime{}}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions), withTestRuntime(runtime))
	if err := service.components.roleApplication.SetRoleAccount("sess-1", "teammate", "teammate-2"); err != nil {
		t.Fatal(err)
	}
	if runtime.role != "teammate" || runtime.account != "teammate-2" {
		t.Fatalf("运行时收到 %q %q", runtime.role, runtime.account)
	}
	runtime.role, runtime.account = "", ""
	if err := service.components.roleApplication.RestoreRoleAccounts("sess-1"); err != nil {
		t.Fatal(err)
	}
	if runtime.role != "teammate" || runtime.account != "teammate-2" {
		t.Fatalf("恢复后运行时收到 %q %q", runtime.role, runtime.account)
	}
}

func TestRoleAccountApplicationSetAccountRollsBackRuntime(t *testing.T) {
	storeErr := errors.New("store failed")
	var calls []string
	port := &roleAccountApplicationFakeStore{
		roleAccount: func(string, string) (string, bool, error) {
			return "old-account", true, nil
		},
		setRoleAccount: func(string, string, string) error {
			calls = append(calls, "store")
			return storeErr
		},
	}
	runtimePort := &roleAccountApplicationFakeRuntime{
		setRoleAccount: func(role, account string) error {
			calls = append(calls, role+":"+account)
			return nil
		},
	}
	application := applicationpolicy.NewRoleApplication(applicationpolicy.Deps{
		RoleDefaults: func() applicationpolicy.RoleDefaultsPort { return port },
		Runtime:      func() contract.AccountRoleSelectionPort { return runtimePort },
	})

	err := application.SetRoleAccount(" sess-1 ", " teammate ", " teammate-2 ")
	if !errors.Is(err, storeErr) {
		t.Fatalf("SetRoleAccount error = %v", err)
	}
	want := "teammate:teammate-2,store,teammate:"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

func TestRoleAccountApplicationRestoreSkipsExplicitlyMissingAccount(t *testing.T) {
	port := &roleAccountApplicationFakeStore{
		roleAccount: func(_ string, role string) (string, bool, error) {
			if role == string(dto.RoleTeammate) {
				return "teammate-2", true, nil
			}
			return "", false, nil
		},
	}
	var calls []string
	runtimePort := &roleAccountApplicationFakeRuntime{
		setRoleAccount: func(role, account string) error {
			calls = append(calls, role+":"+account)
			return nil
		},
	}
	application := applicationpolicy.NewRoleApplication(applicationpolicy.Deps{
		RoleDefaults: func() applicationpolicy.RoleDefaultsPort { return port },
		Runtime:      func() contract.AccountRoleSelectionPort { return runtimePort },
	})

	if err := application.RestoreRoleAccounts("sess-1"); err != nil {
		t.Fatal(err)
	}
	if want := string(dto.RoleTeammate) + ":teammate-2"; strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
}

type roleAccountApplicationFakeStore struct {
	applicationpolicy.RoleDefaultsPort
	roleAccount    func(string, string) (string, bool, error)
	setRoleAccount func(string, string, string) error
}

func (store *roleAccountApplicationFakeStore) RoleAccount(sessionID, role string) (string, bool, error) {
	return store.roleAccount(sessionID, role)
}

func (store *roleAccountApplicationFakeStore) SetRoleAccount(sessionID, role, account string) error {
	return store.setRoleAccount(sessionID, role, account)
}

type roleAccountApplicationFakeRuntime struct{ setRoleAccount func(string, string) error }

func (runtime *roleAccountApplicationFakeRuntime) SetRoleAccount(role, account string) error {
	return runtime.setRoleAccount(role, account)
}
