package hubapp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestHubWorkerPluginCatalogListsInstalledPlugins 钉住 hub 侧插件目录窄端口：
// 返回已安装插件名（排序），供派发期存在性校验与拒绝文案点名用；复用
// lookupInstalledPlugin 这一份唯一解析实现。
func TestHubWorkerPluginCatalogListsInstalledPlugins(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"beta", "default", "alpha"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := "---\nschema_version: 1\nname: " + name + "\ndescription: " + name + " plugin\n---\n# " + name + "\n"
		if err := os.WriteFile(filepath.Join(dir, "plugin.md"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog := newHubWorkerPluginCatalog(root)
	names, err := catalog.InstalledWorkerPlugins()
	if err != nil {
		t.Fatalf("InstalledWorkerPlugins: %v", err)
	}
	want := []string{"alpha", "beta", "default"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("已安装插件 = %v，want %v", names, want)
	}
}
