package e2e

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// sessiond_role_kernel_gate_test.go —— sessiond 角色拆分的内核结构门禁（M1）。
//
// 判据只有一条：**内核里看不到角色**。`boot/sessiondapp` 的生产文件不得出现
// 角色常量（`SessiondRole*`）或按角色比较的分支（`opts.Role ==` / `opts.Role !=`）。
// 角色差异只允许出现在装配表（`boot/shared` 的 `RoleAssembly`）与策略调用点
// （内核读表字段，不读角色名）。
//
// 为什么连注释一起扫：门禁按**字面出现次数**判（与 sessiond_binary_boundary_test.go
// 的退役符号台账同一口径），注释里写着角色常量同样会让人以为内核认识角色。
//
// 为什么只扫 `boot/sessiondapp` 这一层（不递归）：装配表与角色数据在
// `boot/shared`，本包不含生产子包；一旦将来出现生产子包，由
// TestSessiondGateCoversEverySessiondSubpackage 那条门禁负责（不得静默漏扫）。

// sessiondKernelProductionFiles 返回内核包的生产 .go 文件（不含 _test.go，按名排序）。
func sessiondKernelProductionFiles(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join(repoRoot(), "boot", "sessiondapp")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读内核目录 %s: %v", dir, err)
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("内核目录 %s 没有生产 .go 文件（门禁扫不到东西等于死规则）", dir)
	}
	return files
}

// sessiondRoleMarkers 是内核生产文件里**不许出现**的角色判据。
var sessiondRoleMarkers = []string{
	"SessiondRole", // 角色常量（含别名与注释）
	"opts.Role ==", // 按角色比较
	"opts.Role !=", // 按角色比较
	".Role == shared.SessiondRole",
	".Role != shared.SessiondRole",
}

func TestSessiondKernelHasNoRoleBranches(t *testing.T) {
	for _, file := range sessiondKernelProductionFiles(t) {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读 %s: %v", file, err)
		}
		text := string(raw)
		for _, marker := range sessiondRoleMarkers {
			if count := strings.Count(text, marker); count > 0 {
				t.Errorf("内核生产文件 %s 出现角色判据 %q 共 %d 次："+
					"角色差异只能出现在装配表（boot/shared）与策略调用点（读表字段）",
					filepath.Base(file), marker, count)
			}
		}
	}
}
