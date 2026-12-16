package hubapp

import (
	"os"
	"path/filepath"
	"testing"

	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// TestHubWorkspaceCatalogProjectsRealStore 钉住板侧 catalog 读面
// （hubWorkspaceBinder.WorkspaceCatalog，首屏「会话全落未关联」那条修复的作答方）的
// 两条纪律，改它等于改首屏分组：
//
//   - 投影必须来自真实 store（workspace_index.json），且用 workspaceadapter 那一份
//     store→protocol 转换（这里只钉"项目清单 + 绑定表都出来了"这个可观察结果，不复制
//     转换本身的细节）；
//   - 投影前必须先 Refresh：绑定表是**跨进程共享文件**，会话进程刚写完绑定时，一块
//     手里拿着旧快照的板如果不刷，就会把刚绑好的会话读成「未关联会话」——这正是用户
//     报的那个症状的第二种复现方式。
func TestHubWorkspaceCatalogProjectsRealStore(t *testing.T) {
	dataRoot := t.TempDir()
	projectA := filepath.Join(dataRoot, "a")
	projectB := filepath.Join(dataRoot, "b")
	for _, dir := range []string{projectA, projectB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	repo, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("open workspace repo: %v", err)
	}
	ws, err := repo.Create("项目 A", projectA, "")
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	if err := repo.BindSession("s-1", ws.ID); err != nil {
		t.Fatalf("bind session: %v", err)
	}

	// 板侧读面：一块只持有 repo 的板（就是 hubapp 装配出来的那个形状）。
	binder := &hubWorkspaceBinder{repo: repo}
	workspaces, bindings, err := binder.WorkspaceCatalog()
	if err != nil {
		t.Fatalf("WorkspaceCatalog: %v", err)
	}
	if len(workspaces) != 1 || workspaces[0].ID != ws.ID {
		t.Fatalf("项目清单投影 = %+v，want 恰好一项 %s", workspaces, ws.ID)
	}
	if got := bindings["s-1"]; got != ws.ID {
		t.Fatalf("绑定表投影 session_workspaces[s-1] = %q，want %q", got, ws.ID)
	}

	// 跨进程新鲜度：另一份 repo（= 会话进程）新建项目并绑会话，板侧这份**没有**被通知。
	other, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("open second workspace repo: %v", err)
	}
	wsB, err := other.Create("项目 B", projectB, "")
	if err != nil {
		t.Fatalf("create second workspace: %v", err)
	}
	if err := other.BindSession("s-2", wsB.ID); err != nil {
		t.Fatalf("bind second session: %v", err)
	}

	workspaces, bindings, err = binder.WorkspaceCatalog()
	if err != nil {
		t.Fatalf("WorkspaceCatalog after external write: %v", err)
	}
	if len(workspaces) != 2 {
		t.Fatalf("跨进程写入后项目清单应有 2 项（说明投影前没 Refresh），实得 %d 项: %+v", len(workspaces), workspaces)
	}
	if got := bindings["s-2"]; got != wsB.ID {
		t.Fatalf("跨进程绑定后 session_workspaces[s-2] = %q，want %q（投影前没 Refresh）", got, wsB.ID)
	}
	if got := bindings["s-1"]; got != ws.ID {
		t.Fatalf("刷新不得丢掉既有绑定：session_workspaces[s-1] = %q，want %q", got, ws.ID)
	}
}

// TestHubWorkspaceCatalogWithoutRepoFailsLoudly：板没装配工作区索引时必须显式报错，
// 不许回一份空目录冒充"这个用户没有任何项目"（空目录会让整屏会话看起来全是未关联，
// 把装配故障伪装成数据事实）。
func TestHubWorkspaceCatalogWithoutRepoFailsLoudly(t *testing.T) {
	var nilBinder *hubWorkspaceBinder
	if _, _, err := nilBinder.WorkspaceCatalog(); err == nil {
		t.Fatal("没有 repo 的板必须报错，不得返回空目录")
	}
	if _, _, err := (&hubWorkspaceBinder{}).WorkspaceCatalog(); err == nil {
		t.Fatal("repo 缺席的板必须报错，不得返回空目录")
	}
}
