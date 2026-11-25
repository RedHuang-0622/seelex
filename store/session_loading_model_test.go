package store

import (
	"context"
	"testing"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// TestM0_T8_RouterWriteScopeFollowsBindingNotView 验证 I4/T8：
// 即使进程级 Router.SetWorkspace 被视图切到 "ws-view"，
// 当会话 "s-bound" 的归属解析为 "ws-owner" 时，Router 的写操作必须落到 "ws-owner" 而非 "ws-view"。
func TestM0_T8_RouterWriteScopeFollowsBindingNotView(t *testing.T) {
	ctx := context.Background()
	allowMulti := true
	stores, err := OpenStores(t.TempDir(), storeroot.Settings{AllowMultiProcess: &allowMulti})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	defer stores.Close()

	const sid = "s-m0-t8-router"
	const ownerProject = "ws-owner"
	const viewProject = "ws-view"

	// 模拟视图切换把全局写作用域改成了 ws-view
	stores.Router.SetWorkspace(viewProject)
	AttachSessionWorkspaceResolver(stores.Router, func(sessionID string) string {
		if sessionID == sid {
			return ownerProject
		}
		return ""
	})

	// 写入 framework event（无显式 Workspace 后缀的方法）
	if err := stores.Router.AppendFrameworkEvent(ctx, sid, EventLogEntry{
		Seq:     1,
		Payload: []byte(`{"kind":"test_write_scope"}`),
	}); err != nil {
		t.Fatalf("AppendFrameworkEvent: %v", err)
	}

	// 检查实际落盘位置：当前 Router 没有绑定解析器，因此会漂移到 ws-view
	inOwner, err := stores.Router.ReadFrameworkEventsWorkspace(ctx, ownerProject, sid)
	if err != nil {
		t.Fatalf("ReadFrameworkEventsWorkspace(owner): %v", err)
	}
	if len(inOwner) != 1 {
		t.Fatalf("T8/I4 FAIL: events in ownerProject %q = %d, want 1 (wrote to viewProject %q instead)",
			ownerProject, len(inOwner), viewProject)
	}
}
