package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
)

// hub_dots_test.go —— Dot 注册表装配面（apphub.DotRegistry 真实现）的判据。
//
// 业务判据在端口实现（渠道防串线 / master 唯一 / N4 上限）；hub 处理器只翻译。
// 这里打的是**真文件**（t.TempDir 数据根）：投影、不变式、上限都以落盘为准。

func TestHubDotRegistryCreateAndBind(t *testing.T) {
	root := t.TempDir()
	registry := newHubDotRegistry(root, 0)

	view, err := registry.Create(context.Background(), dto.DotSpec{Name: "atlas", Plugin: "atlas"}, "p-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if view.Status != dto.DotStatusUnbound || view.Project != "p-1" || view.Name != "atlas" {
		t.Fatalf("create 投影不符：%+v", view)
	}
	if !strings.HasPrefix(view.ID, "dot-") {
		t.Fatalf("ID 未盖章：%q", view.ID)
	}

	// 重名显式拒绝。
	if _, err := registry.Create(context.Background(), dto.DotSpec{Name: "atlas"}, ""); err == nil {
		t.Fatal("重名 create 应被拒绝")
	}

	// 渠道换绑（显式命令）。
	bound, err := registry.BindChannel(context.Background(), view.ID, dto.DotChannel{Platform: "telegram", ChatID: "42", Title: "值班群"})
	if err != nil {
		t.Fatalf("bind channel: %v", err)
	}
	if bound.Channel == nil || bound.Channel.ChatID != "42" {
		t.Fatalf("渠道绑定丢失：%+v", bound)
	}

	// 防串线：同一渠道绑给第二个 Dot 必须拒绝。
	other, err := registry.Create(context.Background(), dto.DotSpec{Name: "scout"}, "")
	if err != nil {
		t.Fatalf("create scout: %v", err)
	}
	if _, err := registry.BindChannel(context.Background(), other.ID, dto.DotChannel{Platform: "telegram", ChatID: "42"}); err == nil {
		t.Fatal("渠道已被 atlas 持有，bind 应拒绝（防串线不变式）")
	}

	// master 绑定 + 反查。
	master, err := registry.BindMaster(context.Background(), view.ID, "s-master")
	if err != nil {
		t.Fatalf("bind master: %v", err)
	}
	if master.Status != dto.DotStatusBound || master.MasterSessionRef == nil ||
		master.MasterSessionRef.SessionID != "s-master" || master.MasterSessionRef.Kind != dto.ConversationMain {
		t.Fatalf("master 绑定投影不符：%+v", master)
	}
	bySession, ok, err := registry.BySession(context.Background(), "s-master")
	if err != nil || !ok || bySession.ID != view.ID {
		t.Fatalf("BySession 反查失败：ok=%v err=%v", ok, err)
	}
	byChannel, ok, err := registry.ByChannel(context.Background(), "telegram", "42")
	if err != nil || !ok || byChannel.ID != view.ID {
		t.Fatalf("ByChannel 路由反查失败：ok=%v err=%v", ok, err)
	}

	// master 唯一：已绑定时再次 BindMaster 拒绝。
	if _, err := registry.BindMaster(context.Background(), view.ID, "s-other"); err == nil {
		t.Fatal("已绑定 master 的 Dot 再次 bind 应拒绝（一个 Dot 至多一个活跃 master）")
	}

	// 解绑（幂等）+ 删除。
	if _, err := registry.UnbindMaster(context.Background(), view.ID); err != nil {
		t.Fatalf("unbind master: %v", err)
	}
	if _, err := registry.UnbindMaster(context.Background(), view.ID); err != nil {
		t.Fatal("重复 unbind 应幂等成功")
	}
	if err := registry.Delete(context.Background(), view.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := registry.Delete(context.Background(), view.ID); err == nil {
		t.Fatal("删除不存在的 Dot 应显式拒绝")
	}
}

// TestHubDotRegistryNoIdentityCap —— v30 D14（裁决 15）翻新：废除"最多 N 个
// bound Dot"的身份硬上限。Dot 是身份、会话才是进程：身份建档不占常驻内存，
// 驻留预算落在活跃 seelex-dot-sessiond 会话进程池上（--idle-suspend 休眠 +
// hub LRU 淘汰）。旧断言"超过上限的 bind master 应被拒绝"随上限一起退场。
func TestHubDotRegistryNoIdentityCap(t *testing.T) {
	root := t.TempDir()
	registry := newHubDotRegistry(root, 2)
	ids := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		view, err := registry.Create(context.Background(), dto.DotSpec{Name: string(rune('a' + i))}, "")
		if err != nil {
			t.Fatalf("create #%d: %v", i, err)
		}
		ids = append(ids, view.ID)
	}
	// limit 旋钮仍可传入（读面展示用），但**不再构成绑定的拒绝判据**：
	// 5 个 bound > limit 2，全部成功。
	for i := 0; i < 5; i++ {
		if _, err := registry.BindMaster(context.Background(), ids[i], "s-"+ids[i]); err != nil {
			t.Fatalf("bind master #%d 不应被身份上限拒绝: %v", i, err)
		}
	}
	if got := registry.Limit(); got != 0 {
		t.Fatalf("Limit() 应为 0（不设身份数上限），实得 %d", got)
	}
}

func TestWriteMasterSpecOnlyForDotSessions(t *testing.T) {
	root := t.TempDir()
	storePath := filepath.Join(root, "sessions")
	pluginsDir := filepath.Join(root, "plugins")
	// 身份包：plugin.md front matter + 正文（人设）。
	pkg := filepath.Join(pluginsDir, "atlas")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "plugin.md"),
		[]byte("---\nname: atlas\n---\n\n# Atlas\n\n你是 atlas，一个常驻的 Dot master。\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	registry := newHubDotRegistry(root, 0)
	view, err := registry.Create(context.Background(), dto.DotSpec{Name: "atlas", Plugin: "atlas"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.BindMaster(context.Background(), view.ID, "s-master"); err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(root, "seelex-sessiond.exe")
	if err := os.WriteFile(binPath, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:     binPath,
		StorePath:  storePath,
		Dots:       registry,
		PluginsDir: pluginsDir,
	})
	if err != nil {
		t.Fatalf("NewSessiondLauncher: %v", err)
	}
	specPath, err := launcher.writeMasterSpec(context.Background(), "s-master", "")
	if err != nil {
		t.Fatalf("writeMasterSpec: %v", err)
	}
	if specPath == "" {
		t.Fatal("master 会话必须生成 spec")
	}
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("读 spec: %v", err)
	}
	text := string(raw)
	for _, want := range []string{`"` + view.ID + `"`, `"atlas"`, `"s-master"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("spec 缺 %q：\n%s", want, text)
		}
	}
	if !strings.Contains(text, `"pinned": true`) {
		// pinned 不进 spec（它由 sessiond 从 dot 段推导）；这一条反着钉：spec 里
		// 不该有 pinned 字段，避免第二份事实。
		if strings.Contains(text, `"pinned"`) {
			t.Fatalf("spec 不应带 pinned 字段（判据由 dot 段推导）：%s", text)
		}
	}
	if !strings.Contains(text, "常驻的 Dot master") {
		t.Fatalf("spec 缺 plugin 人设正文：\n%s", text)
	}

	// 普通会话：空 spec（不带 --spec，v25 行为逐字不变）。
	plainPath, err := launcher.writeMasterSpec(context.Background(), "s-plain", "")
	if err != nil {
		t.Fatalf("writeMasterSpec(plain): %v", err)
	}
	if plainPath != "" {
		t.Fatalf("普通会话不应生成 spec：%s", plainPath)
	}
}

func TestWriteMasterSpecFailsLoudlyOnMissingPlugin(t *testing.T) {
	root := t.TempDir()
	storePath := filepath.Join(root, "sessions")
	pluginsDir := filepath.Join(root, "plugins")
	registry := newHubDotRegistry(root, 0)
	view, err := registry.Create(context.Background(), dto.DotSpec{Name: "atlas", Plugin: "atlas"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.BindMaster(context.Background(), view.ID, "s-master"); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(root, "seelex-sessiond.exe")
	if err := os.WriteFile(binPath, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:     binPath,
		StorePath:  storePath,
		Dots:       registry,
		PluginsDir: pluginsDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := launcher.writeMasterSpec(context.Background(), "s-master", ""); err == nil {
		t.Fatal("身份包缺失时 Launch 必须显式失败（不静默起一个没有人格的 master）")
	}
}

func TestHubDotRegistryRejectsUndefinedPluginOnCreateAndUpdate(t *testing.T) {
	root := t.TempDir()
	pluginsDir := filepath.Join(root, "plugins")
	pkg := filepath.Join(pluginsDir, "software-engineering")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "plugin.md"),
		[]byte("---\nname: software-engineering\n---\n\n# Software Engineering\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	registry := newHubDotRegistryWithPlugins(root, 0, pluginsDir)
	ctx := context.Background()

	// 1. Create 传拼错的身份包名必须当场拒绝，不得落盘。
	if _, err := registry.Create(ctx, dto.DotSpec{Name: "test", Plugin: "solf_engineering"}, ""); err == nil {
		t.Fatal("Create 应拒绝未定义的身份包 solf_engineering")
	}
	if list, _ := registry.List(ctx); len(list) != 0 {
		t.Fatalf("Create 被拒后不得残留记录，实得 %d 条", len(list))
	}

	// 2. Create 传空身份包（默认）或已装身份包必须放行。
	created, err := registry.Create(ctx, dto.DotSpec{Name: "test", Plugin: ""}, "")
	if err != nil {
		t.Fatalf("Create(空身份包) 应放行: %v", err)
	}

	// 3. Update 改成未定义身份包必须拒绝；改成已装 software-engineering 必须放行。
	if _, err := registry.Update(ctx, created.ID, dto.DotSpec{Name: "test", Plugin: "solf_engineering"}); err == nil {
		t.Fatal("Update 应拒绝未定义的身份包 solf_engineering")
	}
	updated, err := registry.Update(ctx, created.ID, dto.DotSpec{Name: "test", Plugin: "software-engineering"})
	if err != nil {
		t.Fatalf("Update(software-engineering) 应放行: %v", err)
	}
	if updated.Plugin != "software-engineering" {
		t.Fatalf("Plugin=%q want software-engineering", updated.Plugin)
	}
}

func TestHubDotRegistryResolvesFolderRoutesAndListsWorkspaces(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "repo-alpha")
	dirB := filepath.Join(root, "repo-beta")
	if err := os.MkdirAll(dirA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o700); err != nil {
		t.Fatal(err)
	}

	registry := newHubDotRegistry(root, 0)
	ctx := context.Background()
	created, err := registry.Create(ctx, dto.DotSpec{Name: "steward"}, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// 用户通过「选择文件夹」批量交由该 Dot 管辖（不手填 workspace_id）。
	updated, err := registry.Update(ctx, created.ID, dto.DotSpec{
		Name: "steward",
		ProjectMap: dto.ProjectRoutingBundle{
			Projects: []dto.ProjectRouteEntry{
				{ProjectName: "alpha", RootPath: dirA, ResponsibilityNote: "核心后端"},
				{ProjectName: "beta", RootPath: dirB, ResponsibilityNote: "桌面端 GUI"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Update(批量文件夹工作区): %v", err)
	}
	if len(updated.ProjectMap) != 2 {
		t.Fatalf("ProjectMap len=%d want 2", len(updated.ProjectMap))
	}
	if updated.ProjectMap[0].WorkspaceID == "" || updated.ProjectMap[1].WorkspaceID == "" {
		t.Fatalf("文件夹路径应自动注册并回填权威 WorkspaceID: %+v", updated.ProjectMap)
	}
	if updated.ProjectMap[0].RootPath == "" || updated.ProjectMap[0].ProjectName != "alpha" {
		t.Fatalf("读回投影应保留名称与真实路径: %+v", updated.ProjectMap[0])
	}

	// 再次保存同一路径应复用同一 WorkspaceID（幂等去重，不重复建工作区）。
	firstID := updated.ProjectMap[0].WorkspaceID
	updatedAgain, err := registry.Update(ctx, created.ID, dto.DotSpec{
		Name: "steward",
		ProjectMap: dto.ProjectRoutingBundle{
			Projects: []dto.ProjectRouteEntry{
				{ProjectName: "alpha", RootPath: dirA, ResponsibilityNote: "核心后端（更新说明）"},
			},
		},
	})
	if err != nil {
		t.Fatalf("二次 Update: %v", err)
	}
	if updatedAgain.ProjectMap[0].WorkspaceID != firstID {
		t.Fatalf("同路径重复保存产生了新 WorkspaceID: got %s want %s", updatedAgain.ProjectMap[0].WorkspaceID, firstID)
	}

	cat, ok := registry.(*hubDotRegistry)
	if !ok {
		t.Fatalf("registry 类型不符: %T", registry)
	}
	if ws := cat.InstalledWorkspaces(); len(ws) != 2 {
		t.Fatalf("InstalledWorkspaces len=%d want 2 (%+v)", len(ws), ws)
	}
}

func TestHubDotRegistryCreatePrewarmsDirectConversation(t *testing.T) {
	root := t.TempDir()
	registry := newHubDotRegistry(root, 0)
	ctx := context.Background()

	created, err := registry.Create(ctx, dto.DotSpec{Name: "hermes"}, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	directID := dto.DotConversationSessionID(created.ID)
	cs, found, getErr := chatstore.New().Get(root, directID)
	if getErr != nil || !found || cs.Kind != chatstore.KindDirect || cs.OwnerDotID != created.ID {
		t.Fatalf("Dot 注册那一刻应预热 1:1 私聊建档 %s，实际 found=%v cs=%+v err=%v", directID, found, cs, getErr)
	}
	workdir := filepath.Join(root, "dots", created.ID)
	if _, statErr := os.Stat(workdir); statErr != nil {
		t.Fatalf("Dot 注册那一刻应预建专属工作目录 %s，实际 err=%v", workdir, statErr)
	}
}
