package store

import (
	"path/filepath"
	"sync"
	"testing"

	storerole "github.com/RedHuang-0622/seelex/store/role"
)

// role_permission_test.go 钉住角色默认账号在真实 Router 布局上的三件事：
//  1. 落盘一份项目级 JSON，换一个 store 实例也能读回来；
//  2. 未设置显式返回 false，与"设置为空"分开；
//  3. 并发：不同角色同时写不丢更新（每项目一把文件锁）。
//
// 权限 v2 S3c（2026-11-22）删除了本文件原来的权限向量 / 会话登记 / Drop 用例：
// 角色级权限向量不再有判定消费者，存储只剩角色默认账号。

const rolePermissionFileName = "role-permissions.json"

func newRolePermissionStore(router *Router) *storerole.PermissionStore {
	return storerole.NewPermissionStore(rolePermissionLayout{router: router})
}

func openRolePermissionRouter(t *testing.T) *Router {
	t.Helper()
	dir := t.TempDir()
	router, err := NewRouter(filepath.Join(dir, "session-storage.json"))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	return router
}

func TestRoleAccountStoreRoundTrip(t *testing.T) {
	router := openRolePermissionRouter(t)
	store := newRolePermissionStore(router)

	if _, ok, err := store.RoleAccount("proj-a", "tl"); err != nil || ok {
		t.Fatalf("未设置 = ok=%v err=%v，want false,nil", ok, err)
	}
	if err := store.SetRoleAccount("proj-a", " tl ", " tl-2 "); err != nil {
		t.Fatalf("SetRoleAccount(tl): %v", err)
	}
	if err := store.SetRoleAccount("proj-a", "coworker", "coworker-1"); err != nil {
		t.Fatalf("SetRoleAccount(coworker): %v", err)
	}

	// 换一个 store 实例 = 只能从盘上读：验证落盘而不是只改了内存。
	reloaded := newRolePermissionStore(router)
	if account, ok, err := reloaded.RoleAccount("proj-a", "tl"); err != nil || !ok || account != "tl-2" {
		t.Fatalf("tl 账号 = %q,%v,%v，want tl-2,true,nil（去空白后落盘）", account, ok, err)
	}
	if account, ok, err := reloaded.RoleAccount("proj-a", "coworker"); err != nil || !ok || account != "coworker-1" {
		t.Fatalf("coworker 账号 = %q,%v,%v", account, ok, err)
	}
	if _, ok, err := reloaded.RoleAccount("proj-a", "nobody"); err != nil || ok {
		t.Fatalf("未设置角色 = ok=%v err=%v，want false,nil", ok, err)
	}
}

// TestRoleAccountConcurrentWritesDoNotLoseUpdates：8 个角色同时写同一份项目文件。
// 落盘共用一把按项目分配的文件锁——缺了它，整份文件的读-改-写会丢别的角色的更新。
func TestRoleAccountConcurrentWritesDoNotLoseUpdates(t *testing.T) {
	router := openRolePermissionRouter(t)
	store := newRolePermissionStore(router)

	roles := []string{"r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8"}
	var wait sync.WaitGroup
	for _, role := range roles {
		role := role
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := store.SetRoleAccount("proj-a", role, role+"-1"); err != nil {
				t.Errorf("SetRoleAccount(%s): %v", role, err)
			}
		}()
	}
	wait.Wait()

	reloaded := newRolePermissionStore(router)
	for _, role := range roles {
		account, ok, err := reloaded.RoleAccount("proj-a", role)
		if err != nil {
			t.Fatalf("RoleAccount(%s): %v", role, err)
		}
		if !ok || account != role+"-1" {
			t.Fatalf("角色 %s 的账号 = %q,%v，want %q,true（并发写覆盖了别人的记录）", role, account, ok, role+"-1")
		}
	}
}

func TestRoleAccountRejectsEmptyCoordinates(t *testing.T) {
	store := newRolePermissionStore(openRolePermissionRouter(t))
	if err := store.SetRoleAccount("proj-a", "  ", "tl-1"); err == nil {
		t.Fatal("缺角色名必须报错")
	}
	if err := store.SetRoleAccount("proj-a", "tl", " "); err == nil {
		t.Fatal("缺账号名必须报错")
	}
	if _, _, err := store.RoleAccount("proj-a", ""); err == nil {
		t.Fatal("缺角色名读取必须报错")
	}
}

// TestRoleAccountStoreWithoutRouter 钉住"没装配存储就别假装成功"。
func TestRoleAccountStoreWithoutRouter(t *testing.T) {
	store := storerole.NewPermissionStore(nil)
	if _, ok, err := store.RoleAccount("proj-a", "tl"); err != nil || ok {
		t.Fatalf("无 router 读 = ok=%v err=%v，want false,nil", ok, err)
	}
	if err := store.SetRoleAccount("proj-a", "tl", "tl-1"); err == nil {
		t.Fatal("无 router 写必须显式失败")
	}
}
