package test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// infra/ 是"薄 main + 装配"层（docs/arch/infra-binaries-and-entries.md §2）。
// 这三条护栏把纪律变成可执行断言：
//  1. infra 源码不得直接 import 业务实现包（application/kernel/backend/store/gui/tui…）；
//  2. infra 每个文件 ≤200 行——超了就是业务在往里长；
//  3. 协议版本只有 contract/hub.ProtoVersion 一处定义（D25），且构建脚本确实产出四个产物。

// infraMaxFileLines 是单个 infra 源文件的行数上限（含注释与空行）。
const infraMaxFileLines = 200

// infraForbiddenImports 是 infra 不得直接依赖的业务实现包。
//
// 允许的只有 stdlib、contract（形状与常量）、internal（工具）、boot（装配根）：
// infra → boot 单向，boot 里才允许出现 application/backend。
var infraForbiddenImports = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/kernel",
	"github.com/RedHuang-0622/seelex/backend",
	"github.com/RedHuang-0622/seelex/store",
	"github.com/RedHuang-0622/seelex/gui",
	"github.com/RedHuang-0622/seelex/tui",
	"github.com/RedHuang-0622/seelex/headless",
	"github.com/RedHuang-0622/seelex/console",
}

// TestInfraImportsStayOutOfBusinessLayers 断言 infra/ 的直接 import 面。
func TestInfraImportsStayOutOfBusinessLayers(t *testing.T) {
	t.Parallel()

	files, pkgs := infraGoFiles(t)
	if len(files) == 0 {
		t.Fatalf("infra/ 下没有任何 .go 文件：产物入口必须存在（infra/hub、infra/sessiond）")
	}
	for _, pak := range sortedKeys(pkgs) {
		t.Logf("被测包：%s", pak)
	}

	fset := token.NewFileSet()
	for _, rel := range files {
		file, err := parser.ParseFile(fset, rel, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 %s: %v", rel, err)
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: import 路径 %s 不可解: %v", rel, spec.Path.Value, err)
			}
			if forbidden := infraForbiddenMatch(imported); forbidden != "" {
				t.Errorf("%s 直接 import 了业务实现包 %q（命中 %q）：infra 只做解析/装配/Run，"+
					"把这段逻辑放回 boot 或 application", rel, imported, forbidden)
			}
		}
	}
}

// TestInfraFilesStayThin 断言 infra 每个文件 ≤200 行。
func TestInfraFilesStayThin(t *testing.T) {
	t.Parallel()

	files, _ := infraGoFiles(t)
	for _, rel := range files {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("读 %s: %v", rel, err)
		}
		lines := strings.Count(string(data), "\n")
		if lines > infraMaxFileLines {
			t.Errorf("%s 有 %d 行（上限 %d）：超过就说明业务逻辑正在往 infra 里长，"+
				"拆到 boot/ 或 application/", rel, lines, infraMaxFileLines)
		}
	}
}

// TestProtoVersionSingleSource 断言协议版本只有一份，且构建脚本产出四个产物。
func TestProtoVersionSingleSource(t *testing.T) {
	t.Parallel()

	if strings.TrimSpace(contracthub.ProtoVersion) == "" {
		t.Fatal("contract/hub.ProtoVersion 为空：D25 要求四产物共享同一协议版本")
	}

	// 除 contract/hub 外，任何地方再定义 ProtoVersion 常量都算版本漂移的源头。
	for _, dir := range []string{"infra", "boot"} {
		files, _ := goFilesUnder(t, dir)
		for _, rel := range files {
			data, err := os.ReadFile(rel)
			if err != nil {
				t.Fatalf("读 %s: %v", rel, err)
			}
			for _, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "ProtoVersion =") || strings.HasPrefix(trimmed, "const ProtoVersion") {
					t.Errorf("%s 自己定义了 ProtoVersion：唯一常量在 contract/hub（D25）", rel)
				}
			}
		}
	}

	script := readRepoFile(t, "scripts/build-dev.sh")
	for _, token := range []string{
		"dist/bin/seelex_tui", "dist/bin/seelex_gui",
		"dist/bin/seelex-hub", "dist/bin/seelex-sessiond",
		"./infra/hub", "./infra/sessiond",
	} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少四产物构建 token %q", token)
		}
	}
}

// infraGoFiles 返回 infra 下的 .go 文件（仓库相对路径）与所在包集合。
func infraGoFiles(t *testing.T) ([]string, map[string]bool) {
	t.Helper()

	return goFilesUnder(t, "infra")
}

func goFilesUnder(t *testing.T, dir string) ([]string, map[string]bool) {
	t.Helper()

	var files []string
	pkgs := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		files = append(files, filepath.ToSlash(p))
		pkgs[path.Dir(filepath.ToSlash(p))] = true
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s: %v", dir, err)
	}
	return files, pkgs
}

func infraForbiddenMatch(imported string) string {
	for _, prefix := range infraForbiddenImports {
		if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
			return prefix
		}
	}
	return ""
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
