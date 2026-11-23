package workspace

import (
	"path/filepath"
	"testing"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// dot_virtual_test.go —— Dot 的 ID 绕过工作区绑定（docs/arch/dots-storage-jurisdiction.md D1）：
// 会话绑定到保留 ID `dot:<dot_id>` 时，SessionWorkspace 给出一个**虚拟**工作区
// （不进 workspace_index.workspaces、不出现在 List），其 ID 就是 Dot 对话的项目键。

func TestDotBoundSessionResolvesVirtualWorkspace(t *testing.T) {
	dataRoot := t.TempDir()
	repo, err := NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("NewRepoWithStore: %v", err)
	}
	dotProject := storeroot.DotConversationProject("dot-abc123")
	if err := repo.BindSession("s-master", dotProject); err != nil {
		t.Fatalf("BindSession: %v", err)
	}
	info, ok := repo.SessionWorkspace("s-master")
	if !ok || info.ID != dotProject {
		t.Fatalf("SessionWorkspace = %+v ok=%v，want ID %q", info, ok, dotProject)
	}
	wantRoot := filepath.Join(dataRoot, "dots", "dot-abc123", "workdir")
	if info.RootPath != wantRoot {
		t.Fatalf("RootPath = %q, want %q", info.RootPath, wantRoot)
	}
	if got := repo.List(); len(got) != 0 {
		t.Fatalf("虚拟工作区不得出现在项目列表：%+v", got)
	}
	if _, err := repo.Get(dotProject); err == nil {
		t.Fatal("虚拟工作区不得被 Get 当成真实项目")
	}
}

func TestInvalidDotBindingDoesNotResolve(t *testing.T) {
	repo, err := NewRepoWithStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"dot:../x", "dot:", "dot:notadot"} {
		if err := repo.BindSession("s", bad); err != nil {
			t.Fatal(err)
		}
		if info, ok := repo.SessionWorkspace("s"); ok {
			t.Fatalf("非法 dot 绑定 %q 不应解析出工作区：%+v", bad, info)
		}
	}
	if _, ok := NewRepo().SessionWorkspace("none"); ok {
		t.Fatal("无绑定不得解析")
	}
}
