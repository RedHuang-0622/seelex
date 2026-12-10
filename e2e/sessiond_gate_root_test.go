package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sessiond_gate_root_test.go —— sessiond 门禁的扫描根（M2）。
//
// 背景：e2e/sessiond_binary_boundary_test.go 的两条门禁（退役符号计数、生产文件
// import 测试专用包）都按**目录**扫 `boot/sessiondapp`。一旦内核长出生产子包，
// 目录扫描会静默漏掉它——门禁还在，但已经是死规则。
//
// 三条判据：
//
//  1. 内核不得出现**未登记**的生产子包（当前为零：角色差异收敛在 boot/shared 的
//     装配表里，零新包——闭包门禁 `count=182` = `sessiondClosureMax=182`，新增包必红
//     且禁止为转绿上调上限；Dot/工程专属实现的单二进制组合根在 `boot/dotsessiondapp`
//     与 `boot/sessiondworkerapp`，不是内核子包）。真要新增子包时：先在本文件登记目录名与理由，同时在
//     `e2e/testdata/sessiond_binary_closure_allowlist.json` 登记并说明理由，
//     **不得**上调 `sessiondClosureMax`。
//  2. 扫描根覆盖工具链认到的全部生产文件：目录里的非测试 .go 文件集合必须与
//     `go list` 的 `GoFiles + IgnoredGoFiles` 逐个相同（IgnoredGoFiles = 被构建约束
//     排除的平台文件，目录扫描同样要覆盖它们）。
//  3. 两个二进制的依赖闭包里不得出现未登记的内核子包。

const sessiondKernelPkg = "github.com/RedHuang-0622/seelex/boot/sessiondapp"

// sessiondKernelSubpackages 是**已登记**的内核生产子包（目录名 -> 登记理由）。
// 当前为空。
var sessiondKernelSubpackages = map[string]string{}

func TestSessiondGateCoversEverySessiondSubpackage(t *testing.T) {
	dir := filepath.Join(repoRoot(), "boot", "sessiondapp")

	// —— 判据 1：未登记的生产子包 ——
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读 %s: %v", dir, err)
	}
	productionSubpkgs := map[string]struct{}{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		sub := filepath.Join(dir, entry.Name())
		subEntries, readErr := os.ReadDir(sub)
		if readErr != nil {
			t.Fatalf("读 %s: %v", sub, readErr)
		}
		for _, file := range subEntries {
			name := file.Name()
			if file.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			productionSubpkgs[entry.Name()] = struct{}{}
			break
		}
	}
	for name := range productionSubpkgs {
		reason, registered := sessiondKernelSubpackages[name]
		if !registered {
			t.Errorf("内核出现未登记的生产子包 %s：门禁按目录扫描会漏掉它（死规则）。"+
				"要么把它并回内核包，要么在 sessiondKernelSubpackages 登记目录名与理由，"+
				"并在 sessiond_binary_closure_allowlist.json 登记该包（不得上调 sessiondClosureMax）", name)
			continue
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("生产子包 %s 已登记但没写理由：登记必须说清它为什么必须是独立包", name)
		}
	}
	// 反孤立：登记条目必须真实存在。
	for name, reason := range sessiondKernelSubpackages {
		if _, ok := productionSubpkgs[name]; !ok {
			t.Errorf("登记了生产子包 %s（理由：%s），但它不存在或没有生产文件：删掉这条登记", name, reason)
		}
	}

	// —— 判据 2：扫描根覆盖工具链认到的全部生产文件 ——
	listed := map[string]struct{}{}
	for _, line := range runGoList(t, "list", "-f",
		"{{range .GoFiles}}{{.}}\n{{end}}{{range .IgnoredGoFiles}}{{.}}\n{{end}}", "./boot/sessiondapp") {
		listed[line] = struct{}{}
	}
	onDisk := map[string]struct{}{}
	for _, file := range packageGoFiles(t, dir) {
		onDisk[filepath.Base(file)] = struct{}{}
	}
	for name := range onDisk {
		if _, ok := listed[name]; !ok {
			t.Errorf("内核目录里的生产文件 %s 不在 go list 的 GoFiles+IgnoredGoFiles 里："+
				"要么它不是这个包的成员，要么门禁扫描根与工具链认知不一致", name)
		}
	}
	for name := range listed {
		if _, ok := onDisk[name]; !ok {
			t.Errorf("go list 认到生产文件 %s，但目录扫描没扫到：门禁扫描根漏了它", name)
		}
	}

	// —— 判据 3：二进制闭包里不得出现未登记的内核子包 ——
	for _, binary := range []string{sessiondBinary, dotSessiondBinary} {
		for _, dependency := range goListDependencies(t, binary) {
			if !strings.HasPrefix(dependency, sessiondKernelPkg+"/") {
				continue
			}
			name := strings.TrimPrefix(dependency, sessiondKernelPkg+"/")
			if _, ok := sessiondKernelSubpackages[name]; !ok {
				t.Errorf("%s 的依赖闭包出现未登记的内核子包 %s：先在 sessiondKernelSubpackages 登记并说明理由", binary, dependency)
			}
		}
	}
}
