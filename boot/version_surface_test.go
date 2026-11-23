package boot

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 这个文件守的是 P0 判据「四个产物的 --version 输出里 Version 与 ProtoVersion 完全一致」。
//
// 判据原文不允许改，缺口只能从产物侧补：seelex_tui / seelex_gui 过去走仓库根 main
// 包自己的 fmt.Println(buildinfo.Version)，只印一行 Version；seelex-hub /
// seelex-sessiond 走 boot.WriteVersion，印两行。于是"版本面"变成两套，现场排查时
// 只有一半产物能回答"你参与的是哪个协议版本"。
//
// 现在四产物共用 boot.WriteVersion（infra/tui / infra/gui / infra/hub /
// infra/sessiond 各自的组合根入口都调这一条 helper，不是又抄了一份格式），
// 下面三条用例分别钉住：输出格式本身、四个入口确实共用这一个 helper、
// 构建脚本确实把这四个产物映射到那几个组合根入口（mono 产物退役 2026-11-21 后，
// seelex.exe 也从 infra/tui 构建、同样经 --version 报两行）。

// TestWriteVersionPrintsVersionAndProtocolVersion 钉输出格式。
// 四产物一致的前提是"只有一种格式"，而这个格式的唯一实现就是这里。
func TestWriteVersionPrintsVersionAndProtocolVersion(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteVersion(&buf, "1.2.3"); err != nil {
		t.Fatalf("WriteVersion: %v", err)
	}
	got := buf.String()
	// 格式逐字钉死；**版本号不在这里重写一遍**——它必须来自 contract/hub.ProtoVersion
	// 这个唯一声明点（D25），否则协议号一升版这里就变成第二个"版本事实"。
	want := "1.2.3\nproto v" + strconv.Itoa(contracthub.ProtoVersion) + "\n"
	if got != want {
		t.Fatalf("WriteVersion 输出 = %q；期望 %q（四产物逐字比对靠它，改格式等于改判据）", got, want)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("WriteVersion 必须印两行（Version / 协议版本），实际 %d 行：%q", len(lines), got)
	}
	if lines[0] != "1.2.3" {
		t.Errorf("第一行必须是 Version 原文，实际 %q（脚本拿 head -1 比对版本）", lines[0])
	}
	proto := regexp.MustCompile(`^proto v([0-9]+)$`).FindStringSubmatch(lines[1])
	if proto == nil {
		t.Fatalf("第二行必须是 `proto vN`，实际 %q", lines[1])
	}
	if proto[1] != strconv.Itoa(contracthub.ProtoVersion) {
		t.Errorf("第二行的协议版本 = %s；期望 %d（contract/hub.ProtoVersion）", proto[1], contracthub.ProtoVersion)
	}
}

// TestProtoVersionHasOneDeclaration 钉 D25：协议版本只有一个声明点（contract/hub）。
// boot 里那份必须等于它，否则"四产物一致"一致到的可能是另一套版本。
func TestProtoVersionHasOneDeclaration(t *testing.T) {
	if protoVersion != contracthub.ProtoVersion {
		t.Fatalf("boot.protoVersion = %d，contract/hub.ProtoVersion = %d："+
			"两处声明必然漂移，--version 报的协议版本就不是线上握手用的那个",
			protoVersion, contracthub.ProtoVersion)
	}
	if protoVersion <= 0 {
		t.Fatalf("protoVersion = %d：未声明的协议版本不许进 --version 输出", protoVersion)
	}
}

// versionSurfaceEntry 是一个产物入口。四个产物四个入口：tui/gui 在各自 infra
// 组合根，hub/sessiond 在 infra/hub、infra/sessiond（根包 main 已随 M3b 退役，
// docs/2026-11-11-tui-slimming/plan.md）。
type versionSurfaceEntry struct {
	artifact string
	file     string
}

func versionSurfaceEntries() []versionSurfaceEntry {
	return []versionSurfaceEntry{
		{"seelex_tui", "infra/tui/main.go"},
		{"seelex_gui", "infra/gui/main.go"},
		{"seelex-hub", "infra/hub/main.go"},
		{"seelex-sessiond", "infra/sessiond/main.go"},
	}
}

// TestVersionSurfaceEntriesShareOnePrinter 机械地钉"四产物一致"：
//   - 每个入口都必须调用 boot.WriteVersion（同一个 helper）；
//   - 每个入口都不许自己格式化 buildinfo.Version（过去 TUI/GUI 就是这么只印一行的）。
//
// 把它改回裸 fmt.Println(buildinfo.Version) 这条用例立刻红。
func TestVersionSurfaceEntriesShareOnePrinter(t *testing.T) {
	root := versionSurfaceRepoRoot(t)
	for _, entry := range versionSurfaceEntries() {
		path := filepath.Join(root, filepath.FromSlash(entry.file))
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s（%s）：读不到入口源码：%v", entry.artifact, entry.file, err)
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatalf("%s（%s）：解析失败：%v", entry.artifact, entry.file, err)
		}

		usesHelper := false
		var selfFormatted []string
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := versionSurfaceCalleeName(call.Fun)
			switch name {
			case "boot.WriteVersion", "shared.WriteVersion", "hubapp.WriteVersion", "sessiondapp.WriteVersion":
				usesHelper = true
				return true
			}
			// 任何"直接把 buildinfo.Version 递给打印函数"的写法都在自己造格式。
			if !strings.HasPrefix(name, "fmt.Print") && !strings.Contains(name, "Stdout.Write") {
				return true
			}
			for _, arg := range call.Args {
				if strings.HasSuffix(versionSurfaceCalleeName(arg), "buildinfo.Version") ||
					versionSurfaceCalleeName(arg) == "buildinfo.Version" {
					selfFormatted = append(selfFormatted, name)
					break
				}
			}
			return true
		})

		if !usesHelper {
			t.Errorf("%s（%s）没有调用共享 WriteVersion：--version 会走它自己的格式，"+
				"四产物就不再逐字一致", entry.artifact, entry.file)
		}
		if len(selfFormatted) > 0 {
			t.Errorf("%s（%s）自己格式化 Version（%s）：-version 分支必须交给 "+
				"boot.WriteVersion，否则报不出 ProtoVersion",
				entry.artifact, entry.file, strings.Join(selfFormatted, ", "))
		}
	}
}

// TestBuildScriptBuildsFourArtifactsFromThreeEntries 钉"版本面有唯一 helper"这件事
// （测试名保留"三入口"历史语义。mono 产物退役（2026-11-21）后：infra/mono 组合根
// 已删除，seelex.exe（发布链产物）与 seelex_tui 同根 infra/tui、带 -tags tui 构建，
// --version 比对集的四产物入口不变）：
// seelex_tui / seelex_gui / seelex-hub / seelex-sessiond 必须各从自己的组合根
// 构建（infra/tui 带 -tags tui，infra/gui 带 gui 生产标签；回滚变量见 build-dev.sh）。
// 产物路径本身不动（D18 旧路径转发壳另有用例）。
func TestBuildScriptBuildsFourArtifactsFromThreeEntries(t *testing.T) {
	root := versionSurfaceRepoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "scripts", "build-dev.sh"))
	if err != nil {
		t.Fatalf("读不到 scripts/build-dev.sh：%v", err)
	}
	script := string(raw)
	rules := map[string]*regexp.Regexp{
		"seelex":          regexp.MustCompile(`(?m)^\s*build_stage\s+"seelex"\s+"[^"]*"\s+"[^"]*"\s+-tags\s+tui\s+"\$\{SEELEX_TUI_BUILD_PACKAGE[^}]*\}"\s*$`),
		"seelex_tui":      regexp.MustCompile(`(?m)^\s*build_stage\s+"seelex_tui"\s+"[^"]*"\s+"[^"]*"\s+-tags\s+tui\s+"\$\{SEELEX_TUI_BUILD_PACKAGE[^}]*\}"\s*$`),
		"seelex_gui":      regexp.MustCompile(`(?m)^\s*build_stage\s+"seelex_gui"\s+"[^"]*"\s+"[^"]*"\s+-tags\s+"gui,desktop,production"\s+"[^"]+"\s*$`),
		"seelex-hub":      regexp.MustCompile(`(?m)^\s*build_stage\s+"seelex-hub"\s+"[^"]*"\s+"[^"]*"\s+\./infra/hub\s*$`),
		"seelex-sessiond": regexp.MustCompile(`(?m)^\s*build_stage\s+"seelex-sessiond"\s+"[^"]*"\s+"[^"]*"\s+\./infra/sessiond\s*$`),
	}
	for artifact, rule := range rules {
		if !rule.MatchString(script) {
			t.Errorf("scripts/build-dev.sh 里找不到 %s 从约定组合根构建的 build_stage 行："+
				"入口归属一变，--version 的覆盖面就跟着变（tui 产物必须带 -tags tui 从 infra/tui 构建）",
				artifact)
		}
	}
}

// versionSurfaceRepoRoot 从测试工作目录（boot/）往上找到带 go.mod 的仓库根。
func versionSurfaceRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录：%v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 往上找不到 go.mod", dir)
		}
		dir = parent
	}
}

// versionSurfaceCalleeName 把调用目标/表达式渲染成 "pkg.Name" 形状的点号路径，
// 用于按名字比较（不解析类型信息：这里只关心"谁在打印版本"）。
func versionSurfaceCalleeName(expr ast.Expr) string {
	var parts []string
	for {
		switch typed := expr.(type) {
		case *ast.Ident:
			parts = append([]string{typed.Name}, parts...)
			return strings.Join(parts, ".")
		case *ast.SelectorExpr:
			parts = append([]string{typed.Sel.Name}, parts...)
			expr = typed.X
		case *ast.CallExpr:
			expr = typed.Fun
		case *ast.ParenExpr:
			expr = typed.X
		case *ast.UnaryExpr:
			expr = typed.X
		case *ast.BasicLit:
			return typed.Value
		default:
			return strings.Join(parts, ".")
		}
	}
}
