package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStoreDDDM9RoleWorkUnitOwnershipGate 是 M9 的所有权门禁。
//
// 判据（对齐 milestones.md §13）：
//  1. `store/workunit` 持有 node/subagent 记录的落盘（文件目录 subagents/、原子写、
//     缺失即 ErrNotFound），而不是继续挂在根 `jsonRepository` 上；
//  2. `store/role` 持有 role draft 的文件形态（只追加 + 崩溃残尾 + 每角色锁）、
//     permission 的落盘，以及角色会话子树的路径与提交身份推导；
//  3. **sync 语义在 role 域里闭环**：先 commit 再删 draft，commit 失败绝不删
//     draft（半失败不许丢证据）；
//  4. 根包只剩单层转发：不得再持有 JSON 编解码、文件锁、排序或路径推导；
//  5. 根 `storeEngine` 上的递归式上帝方法（roleStore/newSubagent 等同型子引擎
//     入口）已删除，改由单一机制工厂 `newSubsessionEngine` 提供。
func TestStoreDDDM9RoleWorkUnitOwnershipGate(t *testing.T) {
	root := repoRoot()
	read := func(parts ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, parts...)...)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取 %s：%v", filepath.Join(parts...), err)
		}
		return string(body)
	}
	assertContains := func(name, text string, markers ...string) {
		t.Helper()
		for _, marker := range markers {
			if !strings.Contains(text, marker) {
				t.Errorf("%s 缺少 owner 标记 %q", name, marker)
			}
		}
	}
	assertAbsent := func(name, text string, markers ...string) {
		t.Helper()
		for _, marker := range markers {
			if strings.Contains(text, marker) {
				t.Errorf("%s 仍持有实现标记 %q：M9 后只允许单层转发", name, marker)
			}
		}
	}
	assertNoRootImport := func(name, text string) {
		t.Helper()
		if strings.Contains(text, `"github.com/RedHuang-0622/seelex/store"`) {
			t.Errorf("%s 不得 import 根 store：领域包禁止反向依赖", name)
		}
	}

	// 1) store/workunit：记录形状 + 落盘 owner。
	record := read("store", "workunit", "record.go")
	assertContains("store/workunit/record.go", record,
		"SchemaVersion = 1",
		`json:"schema_version"`,
		`json:"node_id"`,
		`json:"main_session_id"`,
		"ErrNotFound",
	)
	assertNoRootImport("store/workunit/record.go", record)

	workunitStore := read("store", "workunit", "store.go")
	assertContains("store/workunit/store.go", workunitStore,
		`DirName = "subagents"`,
		"os.MkdirAll",
		"storeroot.WriteAtomic",
		"os.ReadDir",
		"sort.Slice",
		"os.Remove",
		"func FileName(",
	)
	assertNoRootImport("store/workunit/store.go", workunitStore)
	if _, err := os.Stat(filepath.Join(root, "store", "workunit", "README.md")); err != nil {
		t.Fatalf("store/workunit 缺少模块 README：%v", err)
	}

	// 2) 根 node/subagent wrapper 已物理删除；作用域入口由 owner 提供，根包只留路径适配器。
	nodeStore := read("store", "workunit", "session_store.go")
	assertContains("store/workunit/session_store.go", nodeStore,
		"func (s *SessionStore) Save(", "func (s *SessionStore) Load(", "func (s *SessionStore) List(", "func (s *SessionStore) Delete(")
	assertNoRootImport("store/workunit/session_store.go", nodeStore)
	rootRoots := read("store", "workunit_roots.go")
	assertContains("store/workunit_roots.go", rootRoots, "WithSessionRoot", "NewWorkUnitSessionRoots")
	if _, err := os.Stat(filepath.Join(root, "store", "node_session_store.go")); !os.IsNotExist(err) {
		t.Fatalf("store/node_session_store.go 应已物理删除，实际 err=%v", err)
	}
	if writerBytes, err := os.ReadFile(filepath.Join(root, "store", "unit_record_writer.go")); err == nil {
		writer := string(writerBytes)
		assertContains("store/unit_record_writer.go", writer, "workunit.")
		assertAbsent("store/unit_record_writer.go", writer, "errors.New", "NodeSessionStore")
	} else if !os.IsNotExist(err) {
		t.Fatalf("读取 store/unit_record_writer.go：%v", err)
	}

	// 3) store/role：draft（只追加 + 残尾 + 每角色锁 + 排序 + 同步语义）。
	draft := read("store", "role", "draft.go")
	assertContains("store/role/draft.go", draft,
		"storeroot.TruncateCrashTail",
		"storeroot.Hash",
		"sync.Map",
		"sort.SliceStable",
		"func DraftPath(",
		"func AppendDraft(",
		"func ReadDraft(",
		"func DeleteDraft(",
		"func SortDraftRows(",
		"func DraftCommitID(",
		"func SyncDraft(",
		"func RowsToEvents(",
		"sync published but draft cleanup failed",
		"AlreadySynced",
	)
	assertNoRootImport("store/role/draft.go", draft)

	// 4) store/role：permission（角色默认账号）落盘 owner。
	//
	// `func normalizedRoleVector(` 这条标记在权限 v2 S3c（2026-11-22，cf50330c）随
	// "角色级权限向量"整条删除：判定唯一收敛到 `defaultpolicy.Judge`，向量不再有
	// 任何消费者（见 store/role/permission.go 文件头）。旧标记因此从那天起就是
	// **指着已删符号的陈旧断言**——不能用"恢复一个死函数声明"来喂它，那会把刚删掉
	// 的第二份权限判据重新种回去（AGENTS.md §8）。这里改为钉当前 owner 面：两个
	// 公开读写入口、读/写文件的私有实现与原子写；判据只收紧不放松。
	permission := read("store", "role", "permission.go")
	assertContains("store/role/permission.go", permission,
		`rolePermissionFileName  = "role-permissions.json"`,
		"storeroot.WriteAtomic",
		"func (store *PermissionStore) RoleAccount(",
		"func (store *PermissionStore) SetRoleAccount(",
		"func readPermissionFile(",
		"func writePermissionFile(",
		"RolePermissionRecord",
	)
	assertNoRootImport("store/role/permission.go", permission)

	// 5) store/role：角色会话子树的路径与提交身份。
	sessionPath := read("store", "role", "session_path.go")
	assertContains("store/role/session_path.go", sessionPath,
		`prefix = "goal_"`,
		`prefix := "role_"`,
		"func SessionRoot(",
		"func SessionCommitID(",
		"func BackupCommitID(",
	)

	// 6) 根 role 文件只剩转发。
	rootRole := read("store", "role_session.go")
	assertAbsent("store/role_session.go", rootRole,
		"os.OpenFile", "sync.Map", "sort.SliceStable", "json.Unmarshal",
		"storeroot.TruncateCrashTail", "storeroot.Hash(", "func roleDraftLock(",
		"func (store *storeEngine) roleStore(",
		"func (store *storeEngine) roleSessionRoot(",
	)
	rootRoleAdapter := read("store", "role_session_adapter.go")
	assertContains("store/role_session_adapter.go", rootRoleAdapter,
		"storerole.AppendDraft(", "storerole.ReadDraft(")
	assertContains("store/role_session.go", rootRole,
		"storerole.SyncDraft(", "storerole.SessionRoot(", "storerole.BuildSnapshot(",
		"storerole.ResolveWireWindow(", "storerole.MergeWirePending(", "storerole.BuildWireSnapshot(")
	assertAbsent("store/role_session_adapter.go", rootRoleAdapter, "func (router *Router)")

	if _, err := os.Stat(filepath.Join(root, "store", "role_permission.go")); !os.IsNotExist(err) {
		t.Fatalf("store/role_permission.go 应已物理删除，实际 err=%v", err)
	}
	stores := read("store", "stores.go")
	assertContains("store/stores.go", stores, "RolePermissions *storerole.PermissionStore", "storerole.NewPermissionStore(")

	// 7) 根 storeEngine 不再有递归式子引擎入口；单一机制工厂在位。
	forks := read("store", "fork_store.go")
	assertAbsent("store/fork_store.go", forks,
		"func (store *storeEngine) subagentRoot(",
		"func (store *storeEngine) newSubagent(",
		"newStoreEngine(",
	)
	heads := read("store", "module_heads.go")
	assertContains("store/module_heads.go", heads, "func newSubsessionEngine(")
}
