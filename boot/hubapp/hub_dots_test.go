package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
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

func TestHubDotRegistryN4Cap(t *testing.T) {
	root := t.TempDir()
	registry := newHubDotRegistry(root, 2)
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		view, err := registry.Create(context.Background(), dto.DotSpec{Name: string(rune('a' + i))}, "")
		if err != nil {
			t.Fatalf("create #%d: %v", i, err)
		}
		ids = append(ids, view.ID)
	}
	// 上限 2：两个 bound 之后，第三个 bind 拒绝（N4：pinned master 预算）。
	for i := 0; i < 2; i++ {
		if _, err := registry.BindMaster(context.Background(), ids[i], "s-"+ids[i]); err != nil {
			t.Fatalf("bind master #%d: %v", i, err)
		}
	}
	if _, err := registry.BindMaster(context.Background(), ids[2], "s-third"); err == nil {
		t.Fatal("超过 N4 上限的 bind master 应被拒绝")
	}
	if got := registry.Limit(); got != 2 {
		t.Fatalf("Limit() = %d", got)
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
