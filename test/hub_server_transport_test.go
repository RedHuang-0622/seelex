package test

// hub_server_transport_test.go —— W3 的机器判据：`application/hub/server` 只能是传输层。
//
// 依据 docs/2026-11-09-residency-and-startup/board-migration-plan.md §2.2 的最后一条
// 纪律：**`server/` 里的文件只允许 import `contract/*` 与 `application/hub`（板侧聚合），
// 不允许直接 import 某个 unit 内的领域包**——否则传输层又长出一份判据。
//
// 为什么用"直接 import 白名单"而不是"传递闭包黑名单"：传输层的病不是"它间接用到了
// 存储"（板本来就要落盘），而是"它在自己的文件里写业务判定"。直接 import 列表正好
// 卡住这一点，而且违规时的报错能直接指出是哪个文件、哪个包。
//
// 空转必须出声：白名单命中为 0 或目录不存在时记日志，不让"没查到"被读成"查过了"。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const hubServerPackage = "github.com/RedHuang-0622/seelex/application/hub/server"

// hubServerAllowedPrefixes 是传输层允许直接 import 的 seelex 包。
var hubServerAllowedPrefixes = []string{
	"github.com/RedHuang-0622/seelex/contract",
}

var hubServerAllowedExact = map[string]bool{
	"github.com/RedHuang-0622/seelex/application/hub":  true,
	"github.com/RedHuang-0622/seelex/internal/hubwire": true,
}

func TestHubServerStaysPureTransport(t *testing.T) {
	t.Parallel()

	// 测试的 CWD 在不同 runner 下可能是包目录也可能是仓库根：两种都试。
	// 只试一条会让门禁在"路径不存在"时**静默空转通过**——那正是它要防的假绿。
	present := false
	for _, candidate := range []string{
		filepath.Join("application", "hub", "server"),
		filepath.Join("..", "application", "hub", "server"),
	} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			present = true
			break
		}
	}
	if !present {
		t.Fatalf("找不到 application/hub/server：本门禁不能空转通过（CWD=%s）", mustWorkingDir(t))
	}
	output, err := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, hubServerPackage).CombinedOutput()
	if err != nil {
		t.Fatalf("go list %s: %v\n%s", hubServerPackage, err, output)
	}
	var forbidden []string
	checked := 0
	for _, dep := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		dep = strings.TrimSpace(dep)
		if dep == "" || !strings.HasPrefix(dep, "github.com/RedHuang-0622/seelex") {
			continue // 标准库与第三方：不是本门禁的靶子
		}
		checked++
		allowed := hubServerAllowedExact[dep]
		for _, prefix := range hubServerAllowedPrefixes {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				allowed = true
				break
			}
		}
		if !allowed {
			forbidden = append(forbidden, dep)
		}
	}
	if checked == 0 {
		t.Logf("注意：%s 没有 import 任何 seelex 包，本门禁当前为空转", hubServerPackage)
	}
	if len(forbidden) > 0 {
		t.Fatalf("application/hub/server 直接 import 了非传输层包 %v：\n"+
			"传输层只做帧编解码 / 监听 / 写超时 / 平台 IO，判据属于 boardunit 或对应的 unit"+
			"（board-migration-plan.md §2.2）", forbidden)
	}
}

// TestHubServerBusinessLogicStaysOutOfTransport 钉住从 server 下沉的判据：
// recovery 只负责 IO/路由，候选由 sessionunit 生成；append 只负责协议映射，
// persist-then-publish 由 application/hub 的唯一实现执行。
func TestHubServerBusinessLogicStaysOutOfTransport(t *testing.T) {
	t.Parallel()
	cases := []struct {
		file      string
		function  string
		forbidden []string
	}{
		{
			file:     "application/hub/server/recover.go",
			function: "recoverAfterTakeover",
			forbidden: []string{
				"contracthub.OpenTurns(",
				"json.Marshal(",
			},
		},
		{
			file:     "application/hub/server/lru.go",
			function: "candidates",
			forbidden: []string{
				"Index.Get(",
				"residency.Reasons(",
			},
		},
		{
			file:     "application/hub/server/lru.go",
			function: "evictLocked",
			forbidden: []string{
				"Index.Get(",
				"residency.Reasons(",
			},
		},
		{
			file:     "application/hub/server/hostlink.go",
			function: "appendHostEvents",
			forbidden: []string{
				"Journal.Append(",
				"Push.Publish(",
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.FromSlash(tc.file))
			if err != nil {
				t.Fatalf("读 %s: %v", tc.file, err)
			}
			text := hubServerFunctionSource(t, tc.file, raw, tc.function)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(text, forbidden) {
					t.Fatalf("%s:%s 仍包含业务判据 %q；应下沉到 sessionunit/application-hub",
						tc.file, tc.function, forbidden)
				}
			}
		})
	}
}

func hubServerFunctionSource(t *testing.T, path string, raw []byte, function string) string {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, filepath.FromSlash(path), raw, 0)
	if err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	var found *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == function {
			found = fn
			break
		}
	}
	if found == nil {
		t.Fatalf("%s 找不到函数 %s，判据不能空转", path, function)
	}
	start := set.Position(found.Pos()).Offset
	end := set.Position(found.End()).Offset
	return string(raw[start:end])
}

// mustWorkingDir 只用于失败信息：让"找不到路径"能被人一眼定位。
func mustWorkingDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		return "unknown"
	}
	return dir
}
