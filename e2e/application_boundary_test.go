package e2e

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTUIImportsStayOnContractLayers 钉住 TUI 的**直接**依赖面：只许碰契约层
// （contract/*）与纯词汇层（kernel/event），不得回头依赖 `application` 门面，
// 也不得碰 backend / store 实现层。
//
// 2026-11-07 架构裁决（走契约方向）后的替换件：原 TestTUIStaysOnApplicationBoundary
// 要求 TUI 经 `application` 门面消费状态，与该裁决方向相反，已退役。方向依据：
// docs/2026-11-03-tui-driver-ports/README.md「驱动只能认契约：视图状态改由端口给出」。
//
// 与 test/tui_imports_test.go 的分工：那条用 `go list -deps` 看**传递闭包**
// （判据 1 = 0，防间接漏），这条用 AST 看**直接 import**，报错能直接点名是哪个文件
// 越的界。两条同向、互补，不是重复。
func TestTUIImportsStayOnContractLayers(t *testing.T) {
	allowed := []string{
		"github.com/RedHuang-0622/seelex/contract",
		"github.com/RedHuang-0622/seelex/kernel/event",
		"github.com/RedHuang-0622/seelex/tui",
		// W1 契约搬家（`ab21a4fa`，32 个接口声明从 gui 搬到 driver/port）之后
		// TUI 直接消费驱动端口。依据不在本门禁原来的口径里，而在搬迁施工图：
		// board-migration-plan.md §0.1「前端只认 `driver/port`」+ §1.1「新的 port
		// 接口一律落在 `driver/port`，GUI/TUI/headless 三方共用，**不允许**任何一个
		// 前端在自己的包内再声明一遍同形接口」——把端口挪回前端包内才是违规。
		// 记账：WORK-PLAN.md §3 W1 第一批 / D18（Subscribe* 因为要 kernel/event 的
		// 活对象而**没搬**，仍在 tui 本地声明——这正是本条只放 port、不放实现的理由）。
		// 边界没放宽：实现层（application/backend/store）的那三条 forbidden 原样保留，
		// 且新增的 TestFrontendDoesNotImportDriverImplementation 挡住 driver/hubclient
		// 与 boot——消费端口可以，拿实现不行。
		"github.com/RedHuang-0622/seelex/driver/port",
		// split 前端共用视图窗口缓存；它只依赖 contract/* 与 driver/port，
		// 不持有 hub 路由、租约或业务判据。TUI 直接使用同一份 Cache。
		"github.com/RedHuang-0622/seelex/driver/boardview",
	}
	forbidden := []string{
		"github.com/RedHuang-0622/seelex/application",
		"github.com/RedHuang-0622/seelex/backend",
		"github.com/RedHuang-0622/seelex/store",
	}

	entries, err := os.ReadDir("../tui")
	if err != nil {
		t.Fatalf("读取 tui: %v", err)
	}
	fileSet := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, filepath.Join("../tui", entry.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 tui/%s: %v", entry.Name(), err)
		}
		for _, imported := range file.Imports {
			path := strings.Trim(imported.Path.Value, `"`)
			if !strings.HasPrefix(path, seelexModulePrefix) {
				continue
			}
			for _, prefix := range forbidden {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					t.Errorf("tui/%s 依赖了实现层 %s：驱动只能认契约（docs/2026-11-03-tui-driver-ports）",
						entry.Name(), path)
				}
			}
			permitted := false
			for _, prefix := range allowed {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					permitted = true
					break
				}
			}
			if !permitted {
				t.Errorf("tui/%s 直接依赖了契约层之外的 %s：新增依赖要在本门禁的 allowed 里写明理由",
					entry.Name(), path)
			}
		}
	}
}
