package store_test

// workunit_roots_test.go — 根 store 的 **workunit 会话根适配器** 用例（外部测试包）。
//
// 为什么放在外部测试包：M3-1 之后根 `store` **不得** import 领域包
// `store/workunit`（依赖方向单向：领域包不反向依赖根包，根包也不再认识领域类型），
// 所以「根适配器 + 记录存储」的组合用例只能落在包外。
//
// 记录形状、原子写、缺失语义与写侧责任链由领域包自己的用例负责
// （store/workunit），这里只钉**适配器**这一格：路径口径、项目键口径与未装配语义。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// newWorkUnitRootsFixture 打开一个指向临时数据根的 Router，并返回它的存储根。
//
// 数据根口径：NewRouter(dir) 把会话布局落在 <dir>/sessions-json
// （store/session 的 Normalize 是唯一拼接口径）。
func newWorkUnitRootsFixture(t *testing.T) (*store.Router, string) {
	t.Helper()
	dir := t.TempDir()
	router, err := store.NewRouter(dir)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	return router, filepath.Join(dir, "sessions-json")
}

// workUnitSessionStore 按生产组合根的同一路径构造记录存储（根适配器 + 领域包）。
func workUnitSessionStore(router *store.Router) *storeworkunit.SessionStore {
	return storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))
}

// workUnitTestMessages 造 n 条测试消息（根包同款夹具在 package store 内，包外不可见）。
func workUnitTestMessages(count int, role string) []types.Message {
	messages := make([]types.Message, 0, count)
	for index := 0; index < count; index++ {
		content := fmt.Sprintf("m%d", index)
		messages = append(messages, types.Message{Role: role, Content: &content})
	}
	return messages
}

// TestWorkUnitSessionRootsResolvesSessionDir 钉住适配器的路径口径：
// 显式项目 + 主会话 → <root>/project-<hash>/session-<hash>。
func TestWorkUnitSessionRootsResolvesSessionDir(t *testing.T) {
	router, root := newWorkUnitRootsFixture(t)
	roots := store.NewWorkUnitSessionRoots(router)
	var resolved string
	if err := roots.WithSessionRoot("project-a", "sess_main", func(dir string) error {
		resolved = dir
		return nil
	}); err != nil {
		t.Fatalf("WithSessionRoot: %v", err)
	}
	want := filepath.Join(root,
		"project-"+storeroot.Hash("project-a"), "session-"+storeroot.Hash("sess_main"))
	if resolved != want {
		t.Fatalf("会话根 = %q，want %q", resolved, want)
	}
}

// TestWorkUnitSessionRootsCurrentProjectID 钉住项目键口径：适配器返回 Router 的
// active workspace（未设置时为空）。
func TestWorkUnitSessionRootsCurrentProjectID(t *testing.T) {
	router, _ := newWorkUnitRootsFixture(t)
	roots := store.NewWorkUnitSessionRoots(router)
	if got := roots.CurrentProjectID(); got != "" {
		t.Fatalf("未设置 workspace 时项目键 = %q，want 空", got)
	}
	router.SetWorkspace("project-w")
	if got := roots.CurrentProjectID(); got != "project-w" {
		t.Fatalf("项目键 = %q，want %q", got, "project-w")
	}
}

// TestWorkUnitSessionRootsWithoutRouterFailsLoud 未装配时必须显式报错，不许静默成功。
func TestWorkUnitSessionRootsWithoutRouterFailsLoud(t *testing.T) {
	roots := store.NewWorkUnitSessionRoots(nil)
	if got := roots.CurrentProjectID(); got != "" {
		t.Fatalf("未装配时项目键 = %q，want 空", got)
	}
	if err := roots.WithSessionRoot("project-a", "sess-main", func(string) error { return nil }); err == nil {
		t.Fatal("未装配时必须报错，不许静默成功")
	}
}

// TestWorkUnitSessionStoreRoundTrip 钉住「根适配器 + 记录存储」的组合面：
// 记录按 <mainSessionID>-<subSessionID>.json 落盘并可读回。
func TestWorkUnitSessionStoreRoundTrip(t *testing.T) {
	router, root := newWorkUnitRootsFixture(t)
	sessionStore := workUnitSessionStore(router)
	mainID := "sess_main_test"
	subID := "node-deadbeef"

	record := storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		NodeID:        "fork-a",
		SessionID:     subID,
		MainSessionID: mainID,
		Goal:          "inspect scope",
		Status:        "done",
		Summary:       "ok",
		History:       workUnitTestMessages(2, "sub"),
		ContextJSON:   []byte(`{"goal":"inspect scope"}`),
		StagesJSON:    []byte(`[{"stage":"running"}]`),
		ResultJSON:    []byte(`{"status":"completed"}`),
		StartedAt:     time.Now().UTC().Add(-time.Minute),
		EndedAt:       time.Now().UTC(),
		UpdatedAt:     time.Now().UTC(),
	}
	if err := sessionStore.Save("project-a", mainID, record); err != nil {
		t.Fatalf("save node session: %v", err)
	}

	// 文件路径符合用户约定：主会话目录 subagents/ 下 <main>-<sub>.json。
	mainDir := filepath.Join(root,
		"project-"+storeroot.Hash("project-a"), "session-"+storeroot.Hash(mainID))
	filePath := filepath.Join(mainDir, storeworkunit.DirName, storeworkunit.FileName(mainID, subID))
	if _, err := os.Stat(filePath); err != nil {
		t.Fatalf("expected node session file at %s: %v", filePath, err)
	}
	if filepath.Base(filePath) != mainID+"-"+subID+".json" {
		t.Fatalf("file name = %s, want %s-%s.json", filepath.Base(filePath), mainID, subID)
	}

	loaded, err := sessionStore.Load("project-a", mainID, subID)
	if err != nil {
		t.Fatalf("load node session: %v", err)
	}
	if loaded.NodeID != record.NodeID || loaded.Status != "done" || len(loaded.History) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if string(loaded.ContextJSON) != `{"goal":"inspect scope"}` {
		t.Fatalf("context json = %s", loaded.ContextJSON)
	}
}

// TestWorkUnitSessionStoreListFromMainIndex 验证从主会话索引直接列举全部子会话。
func TestWorkUnitSessionStoreListFromMainIndex(t *testing.T) {
	router, _ := newWorkUnitRootsFixture(t)
	sessionStore := workUnitSessionStore(router)
	mainID := "sess_main_list"
	for _, sub := range []string{"node-aaaa", "node-bbbb", "node-cccc"} {
		if err := sessionStore.Save("project-a", mainID, storeworkunit.Record{
			SchemaVersion: storeworkunit.SchemaVersion, NodeID: sub, SessionID: sub,
			MainSessionID: mainID, Status: "done", UpdatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("save %s: %v", sub, err)
		}
	}
	records, err := sessionStore.List("project-a", mainID)
	if err != nil {
		t.Fatalf("list node sessions: %v", err)
	}
	got := make([]string, 0, len(records))
	for _, record := range records {
		got = append(got, record.SessionID)
	}
	want := []string{"node-aaaa", "node-bbbb", "node-cccc"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
	// 其它主会话索引下为空（互不串写）。
	other, err := sessionStore.List("project-a", "sess_other")
	if err != nil || len(other) != 0 {
		t.Fatalf("other main index = %v err=%v, want empty", other, err)
	}
}

// TestWorkUnitSessionStoreMissingAndDelete 验证缺失语义与删除。
func TestWorkUnitSessionStoreMissingAndDelete(t *testing.T) {
	router, _ := newWorkUnitRootsFixture(t)
	sessionStore := workUnitSessionStore(router)
	mainID := "sess_main_del"
	if _, err := sessionStore.Load("project-a", mainID, "node-missing"); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("load missing = %v, want ErrNotFound", err)
	}
	if err := sessionStore.Save("project-a", mainID, storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion, NodeID: "n", SessionID: "node-1",
		MainSessionID: mainID, Status: "failed", UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := sessionStore.Delete("project-a", mainID, "node-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := sessionStore.Load("project-a", mainID, "node-1"); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("load after delete = %v, want ErrNotFound", err)
	}
}

// TestWorkUnitSessionStoreProjectIsolation 验证跨项目隔离。
func TestWorkUnitSessionStoreProjectIsolation(t *testing.T) {
	router, _ := newWorkUnitRootsFixture(t)
	sessionStore := workUnitSessionStore(router)
	record := storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion, NodeID: "n", SessionID: "node-x",
		MainSessionID: "sess_main", Status: "running", UpdatedAt: time.Now().UTC(),
	}
	if err := sessionStore.Save("project-a", "sess_main", record); err != nil {
		t.Fatal(err)
	}
	if _, err := sessionStore.Load("project-b", "sess_main", "node-x"); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("cross-project load = %v, want ErrNotFound", err)
	}
}
