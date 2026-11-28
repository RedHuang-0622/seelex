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
)

// infra/ 是"薄 main + 装配"层（docs/arch/infra-binaries-and-entries.md §2）。
// 这三条护栏把纪律变成可执行断言：
//  1. infra 源码不得直接 import 业务实现包（application/kernel/backend/store/gui/tui…）；
//  2. infra 每个文件 ≤200 行——超了就是业务在往里长；
//  3. 协议版本在 boot/infra 只有一个声明点（boot/sessiond.go：合并后别名
//     contract/hub.ProtoVersion，合并前是同值占位 + TODO(P1)），infra 不 import
//     contract/hub，且构建脚本确实产出四个产物。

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

// TestProtoVersionSingleDeclarationSite 断言协议版本在 boot/infra 里只有一个声明点，
// 且该声明点的取值来源合法。
//
// 口径（leader 纠偏后）：contract/hub 属并行工作项 wi-p0-contract，本工作项不在其包内
// 新增文件；协议版本允许两种合法形态，但都必须"只有一个位置"：
//   - 合并前的 P0 占位：`const protoVersion = 1`，且带 TODO(P1) 指明改为
//     contract/hub.ProtoVersion；
//   - wi-p0-contract 合并后：`const protoVersion = contracthub.ProtoVersion`，即别名
//     契约常量，不再自带字面量。
//
// 两种形态都不许在第二处再声明——那才是协议版本漂移的源头。
func TestProtoVersionSingleDeclarationSite(t *testing.T) {
	t.Parallel()

	// declFile 是唯一允许声明协议版本的地方（boot 内三个读者的同包名）。
	const declFile = "boot/sessiondapp_compat.go"

	var declSites, declLines []string
	for _, dir := range []string{"infra", "boot"} {
		files, _ := goFilesUnder(t, dir)
		for _, rel := range files {
			data, err := os.ReadFile(rel)
			if err != nil {
				t.Fatalf("读 %s: %v", rel, err)
			}
			for _, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				for _, prefix := range []string{"const protoVersion", "const ProtoVersion", "protoVersion =", "ProtoVersion ="} {
					if strings.HasPrefix(trimmed, prefix) {
						declSites = append(declSites, rel)
						declLines = append(declLines, trimmed)
						break
					}
				}
			}
		}
	}
	if len(declSites) != 1 || declSites[0] != declFile {
		t.Fatalf("协议版本声明点应为唯一的 %s，实际 %v：权威定义属 contract/hub（D25），"+
			"别处再声明就是版本漂移的源头", declFile, declSites)
	}

	src, err := os.ReadFile(declFile)
	if err != nil {
		t.Fatalf("读 %s: %v", declFile, err)
	}
	text := string(src)
	decl := declLines[0]

	switch {
	case strings.Contains(decl, "contracthub.ProtoVersion"):
		// 合并后形态：别名契约常量。要求确实 import 了契约包，否则只是重名巧合。
		if !strings.Contains(text, `contracthub "github.com/RedHuang-0622/seelex/contract/hub"`) {
			t.Errorf("%s 把协议版本别名为 contracthub.ProtoVersion，却没有 import 契约包：%q", declFile, decl)
		}
	case strings.Contains(decl, "= 1"):
		// P0 占位形态：必须留换引用的 TODO，否则占位会永久化。
		if !strings.Contains(text, "TODO(P1)") || !strings.Contains(text, "contract/hub.ProtoVersion") {
			t.Errorf("%s 的 P0 占位必须带 TODO(P1) 注释指明改为 contract/hub.ProtoVersion：%q", declFile, decl)
		}
	default:
		t.Errorf("%s 的协议版本声明既不是 contracthub.ProtoVersion 别名、也不是 P0 占位 1：%q", declFile, decl)
	}
}

// TestInfraDoesNotImportContractHub 断言 infra/ 不 import contract/hub。
//
// 理由：该包由并行工作项 wi-p0-contract（architect）交付，infra 侧一旦自己引用，
// 合并时就是重复定义/字段错位的冲突面；infra 只经 boot 拿协议版本。
func TestInfraDoesNotImportContractHub(t *testing.T) {
	t.Parallel()

	const forbidden = "github.com/RedHuang-0622/seelex/contract/hub"

	files, _ := infraGoFiles(t)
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
			if imported == forbidden || strings.HasPrefix(imported, forbidden+"/") {
				t.Errorf("%s import 了 %q：该包属并行工作项 wi-p0-contract，"+
					"协议版本请经 boot 的声明点获取", rel, imported)
			}
		}
	}
}

// TestBuildScriptBuildsProducts 断言构建脚本确实产出全部产物
// （v30 D8 起：四产物 + Dot 纯管家的 seelex-dot-sessiond，薄壳入口
// ./infra/dot-sessiond，100% 委托 boot/sessiondapp 内核）。
//
// 令牌按脚本的**真实写法**取：产物路径是 `"$BIN_DIR/seelex_tui.exe"`，而
// `BIN_DIR="$ROOT/dist/bin"` 在别处成立。旧令牌写的是字面量 `dist/bin/seelex_tui`，
// 脚本改成分组构建之后这个拼接串就不存在了——守卫跟着失真成"永远红"，反而没人看。
func TestBuildScriptBuildsProducts(t *testing.T) {
	t.Parallel()

	script := readRepoFile(t, "scripts/build-dev.sh")
	for _, token := range []string{
		`BIN_DIR="$ROOT/dist/bin"`,
		`"$BIN_DIR/seelex_tui.exe"`, `"$BIN_DIR/seelex_gui.exe"`,
		`"$BIN_DIR/seelex-hub.exe"`, `"$BIN_DIR/seelex-sessiond.exe"`,
		`"$BIN_DIR/seelex-dot-sessiond.exe"`,
		"./infra/hub", "./infra/sessiond", "./infra/dot-sessiond",
	} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少产物构建 token %q", token)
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
