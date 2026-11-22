package role

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// fakeLayout 是 ProjectLayoutPort 的测试实现：项目目录落在 t.TempDir() 下，
// 不碰真实根 store（这层契约正是为了让领域包能被独立测试）。
type fakeLayout struct {
	root string
}

func newFakeLayout(t *testing.T) *fakeLayout {
	t.Helper()
	return &fakeLayout{root: t.TempDir()}
}

// dir 复刻实现里的项目目录解析（projectID → 目录），供断言直接读盘用。
func (layout *fakeLayout) dir(projectID string) string {
	return filepath.Join(layout.root, "projects", storeroot.Hash(projectID))
}

func (layout *fakeLayout) WithProjectDir(projectID string, fn func(dir string) error) error {
	dir := layout.dir(projectID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fn(dir)
}

// permissionPath 返回该项目的角色设置文件物理路径。
func (layout *fakeLayout) permissionPath(projectID string) string {
	return filepath.Join(layout.dir(projectID), rolePermissionFileName)
}

// TestRoleAccountRoundTrip：写账号后读回命中；未设置的角色报 ok=false。
func TestRoleAccountRoundTrip(t *testing.T) {
	layout := newFakeLayout(t)
	store := NewPermissionStore(layout)

	if _, ok, err := store.RoleAccount("project", "goalplan"); err != nil || ok {
		t.Fatalf("未设置的账号 = ok=%v err=%v，want false,nil", ok, err)
	}
	if err := store.SetRoleAccount("project", "goalplan", " work "); err != nil {
		t.Fatalf("SetRoleAccount: %v", err)
	}
	account, ok, err := store.RoleAccount("project", "goalplan")
	if err != nil || !ok || account != "work" {
		t.Fatalf("RoleAccount = %q,%v,%v，want work,true,nil", account, ok, err)
	}
}

// TestPermissionFileShapeAndMode：文件名、版本、目录/文件权限与原子写后的 JSON 形状。
func TestPermissionFileShapeAndMode(t *testing.T) {
	layout := newFakeLayout(t)
	store := NewPermissionStore(layout)
	if err := store.SetRoleAccount("project", "reviewer", "reviewer-1"); err != nil {
		t.Fatalf("SetRoleAccount: %v", err)
	}
	path := layout.permissionPath("project")
	if filepath.Base(path) != "role-permissions.json" {
		t.Fatalf("文件名 = %q，want role-permissions.json（改名即数据迁移）", filepath.Base(path))
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取角色设置文件：%v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("角色设置文件必须是合法 JSON：%v", err)
	}
	version, ok := decoded["version"].(float64)
	if !ok || int(version) != rolePermissionLayoutVer {
		t.Fatalf("version = %v，want %d", decoded["version"], rolePermissionLayoutVer)
	}
	defaults, ok := decoded["role_defaults"].(map[string]any)
	if !ok {
		t.Fatalf("role_defaults 形状漂移：%s", payload)
	}
	if _, ok := defaults["reviewer"].(map[string]any); !ok {
		t.Fatalf("role_defaults 必须按角色名分组：%s", payload)
	}
	if _, drift := decoded["permission_vector"]; drift {
		t.Fatalf("权限向量字段不得再落盘：%s", payload)
	}
	// 权限位只在 POSIX 上可断言（Windows 的 Mode().Perm() 恒为 0666，读不出 0600）。
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != rolePermissionFileMode {
			t.Fatalf("角色设置文件 mode = %#o, want %#o", info.Mode().Perm(), rolePermissionFileMode)
		}
	}
}

// TestCorruptPermissionFileReadsEmptyThenRewrites：坏文件按空登记读，
// 下一次写回要重建成合法文件。
func TestCorruptPermissionFileReadsEmptyThenRewrites(t *testing.T) {
	layout := newFakeLayout(t)
	store := NewPermissionStore(layout)
	if err := os.MkdirAll(layout.dir("project"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.permissionPath("project"), []byte("{ 不是 JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.RoleAccount("project", "reviewer"); err != nil || ok {
		t.Fatalf("坏文件读面 = ok=%v err=%v，want false,nil", ok, err)
	}

	if err := store.SetRoleAccount("project", "reviewer", "reviewer-1"); err != nil {
		t.Fatalf("坏文件存在时 SetRoleAccount: %v", err)
	}
	payload, err := os.ReadFile(layout.permissionPath("project"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded permissionFile
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("写回后必须是合法 JSON：%v（%s）", err, payload)
	}
	if decoded.Version != rolePermissionLayoutVer {
		t.Fatalf("写回后 version = %d", decoded.Version)
	}
	if got := decoded.RoleDefaults["reviewer"].Account; got != "reviewer-1" {
		t.Fatalf("写回后账号 = %q", got)
	}
}

// TestLegacyPermissionFieldsIgnored：旧文件的权限向量/继承/会话登记字段在解码时被
// 忽略，账号照常读；下一次写回把它们从盘上清掉（权限 v2 S3c 的破坏性变更口径）。
func TestLegacyPermissionFieldsIgnored(t *testing.T) {
	layout := newFakeLayout(t)
	if err := os.MkdirAll(layout.dir("project"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := `{
	  "version": 1,
	  "sessions": {"session-1": {"reviewer": {"session_id": "session-1", "role": "reviewer", "permission_vector": ["read"]}}},
	  "role_defaults": {"reviewer": {"role": "reviewer", "account": "reviewer-1", "inherit_main_agent": true, "permission_vector": ["read", "write"]}}
	}`
	if err := os.WriteFile(layout.permissionPath("project"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewPermissionStore(layout)
	account, ok, err := store.RoleAccount("project", "reviewer")
	if err != nil || !ok || account != "reviewer-1" {
		t.Fatalf("旧文件账号 = %q,%v,%v，want reviewer-1,true,nil", account, ok, err)
	}

	if err := store.SetRoleAccount("project", "reviewer", "reviewer-2"); err != nil {
		t.Fatalf("SetRoleAccount: %v", err)
	}
	payload, err := os.ReadFile(layout.permissionPath("project"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"sessions", "permission_vector", "inherit_main_agent"} {
		if _, found := decoded[gone]; found {
			t.Fatalf("写回后 %s 必须消失（概念已删除）：%s", gone, payload)
		}
	}
	if defaults, ok := decoded["role_defaults"].(map[string]any); ok {
		if record, ok := defaults["reviewer"].(map[string]any); ok {
			if _, found := record["permission_vector"]; found {
				t.Fatalf("写回后 permission_vector 必须消失：%s", payload)
			}
		}
	}
}

// TestConcurrentSetRoleAccountDifferentRolesKeepsAll：同一个项目文件被多个角色并发写，
// 谁都不许覆盖别人的记录（缺文件锁就会只剩最后一份）。
func TestConcurrentSetRoleAccountDifferentRolesKeepsAll(t *testing.T) {
	layout := newFakeLayout(t)
	store := NewPermissionStore(layout)
	roles := []string{"agent", "subagent", "goalplan", "teammate", "reviewer", "tl", "main", "user"}

	var wait sync.WaitGroup
	wait.Add(len(roles))
	for _, role := range roles {
		role := role
		go func() {
			defer wait.Done()
			if err := store.SetRoleAccount("project", role, role+"-1"); err != nil {
				t.Errorf("SetRoleAccount(%s): %v", role, err)
			}
		}()
	}
	wait.Wait()

	// 独立实例重读（绕过进程内缓存），确认盘上真的都在。
	fresh := NewPermissionStore(layout)
	for _, role := range roles {
		account, ok, err := fresh.RoleAccount("project", role)
		if err != nil {
			t.Fatalf("RoleAccount(%s): %v", role, err)
		}
		if !ok || account != role+"-1" {
			t.Fatalf("角色 %s 的账号 = %q,%v，want %q,true（并发写覆盖了别人的记录）", role, account, ok, role+"-1")
		}
	}
}

// TestValidationErrorsAndUnassembledStore：参数校验与未装配端口的显式失败。
func TestValidationErrorsAndUnassembledStore(t *testing.T) {
	layout := newFakeLayout(t)
	store := NewPermissionStore(layout)
	if err := store.SetRoleAccount("project", "", "work"); err == nil {
		t.Fatal("空 role 必须报错")
	}
	if err := store.SetRoleAccount("project", "goalplan", ""); err == nil {
		t.Fatal("空 account 必须报错")
	}
	if _, _, err := store.RoleAccount("project", ""); err == nil {
		t.Fatal("空 role RoleAccount 必须报错")
	}

	// 未装配端口：读退化为空登记，写显式失败（不假装写成功）。
	unassembled := NewPermissionStore(nil)
	if account, ok, err := unassembled.RoleAccount("project", "agent"); err != nil || ok || account != "" {
		t.Fatalf("未装配的读 = %q,%v,%v，want 空且无错", account, ok, err)
	}
	if err := unassembled.SetRoleAccount("project", "agent", "agent-1"); err == nil {
		t.Fatal("未装配的写必须显式失败")
	}
	// nil 接收者：读路径有显式判据，退化为空登记而不是崩。
	var nilStore *PermissionStore
	if account, ok, err := nilStore.RoleAccount("project", "agent"); err != nil || ok || account != "" {
		t.Fatalf("nil 接收者的读 = %q,%v,%v，want 空且无错", account, ok, err)
	}
	if err := nilStore.mutate("project", func(*permissionFile) {}); err == nil {
		t.Fatal("nil 接收者的写必须显式失败")
	}
}
