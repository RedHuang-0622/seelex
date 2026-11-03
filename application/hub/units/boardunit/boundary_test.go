package boardunit_test

// boundary_test.go —— boardunit 的**反向依赖**机器判据（与 sessionunit 同一取向）。
//
// 为什么门禁要跟着包走：unit 是"要被别人 import"的那一侧，方向错了它就是第二份
// 传输层。门禁写在包里，搬包/拆包时不会忘。
//
// 两条口径（与 test/hub_server_transport_test.go 同一取向：直接 import 白名单 +
// 传递依赖黑名单）：
//  1. **直接 import** 只许落在 contract/* 与 application/hub（含其下的其它 unit）；
//  2. **传递依赖**里不许出现 application/hub/server（反向依赖，哪怕绕一圈）。
//
// 空转必须出声：go list 读不出东西时判红，不许"没查到"被读成"查过了没问题"。

import (
	"os/exec"
	"strings"
	"testing"
)

const boardUnitPackage = "github.com/RedHuang-0622/seelex/application/hub/units/boardunit"

// boardUnitAllowedPrefixes 是本 unit 允许直接 import 的 seelex 包前缀。
var boardUnitAllowedPrefixes = []string{
	"github.com/RedHuang-0622/seelex/contract",
	"github.com/RedHuang-0622/seelex/application/hub",
}

// boardUnitForbiddenDeps 是**传递闭包**里一个都不许出现的包（反向依赖）。
var boardUnitForbiddenDeps = []string{
	"github.com/RedHuang-0622/seelex/application/hub/server",
}

func goListBoard(t *testing.T, format string) []string {
	t.Helper()
	output, err := exec.Command("go", "list", "-f", format, boardUnitPackage).CombinedOutput()
	if err != nil {
		t.Fatalf("go list %s: %v\n%s", boardUnitPackage, err, output)
	}
	trimmed := strings.TrimSpace(string(output))
	if trimmed == "" {
		t.Fatalf("go list %s 没有输出：本门禁不能空转通过", boardUnitPackage)
	}
	return strings.Split(trimmed, "\n")
}

func TestBoardUnitImportsOnlyDomainPackages(t *testing.T) {
	t.Parallel()

	checked := 0
	var forbidden []string
	for _, dep := range goListBoard(t, `{{join .Imports "\n"}}`) {
		dep = strings.TrimSpace(dep)
		if dep == "" || !strings.HasPrefix(dep, "github.com/RedHuang-0622/seelex") {
			continue // 标准库与第三方：不是本门禁的靶子
		}
		checked++
		allowed := false
		for _, prefix := range boardUnitAllowedPrefixes {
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
		t.Fatalf("boardunit 没有 import 任何 seelex 包：本门禁当前为空转")
	}
	if len(forbidden) > 0 {
		t.Fatalf("boardunit 直接 import 了非领域包 %v：\n"+
			"unit 只许用 contract/* 与 application/hub 的端口；store/backend 的实现层与\n"+
			"传输层都在它之上（board-migration-plan.md §2.2）", forbidden)
	}
}

func TestBoardUnitNeverDependsOnTransport(t *testing.T) {
	t.Parallel()

	deps := 0
	for _, dep := range goListBoard(t, `{{join .Deps "\n"}}`) {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		deps++
		for _, forbidden := range boardUnitForbiddenDeps {
			if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
				t.Fatalf("boardunit 的传递依赖里出现了 %s：unit 与传输层的方向只能是\n"+
					"server → unit，反向依赖会让 transport 的判据被 unit 复制成第二份", dep)
			}
		}
	}
	if deps == 0 {
		t.Fatalf("go list -deps 没有给出任何依赖：本门禁不能空转通过")
	}
}
