package sessionunit_test

// boundary_test.go —— sessionunit 的**反向依赖**机器判据（W3 第三条纪律：
// unit 不得 import server；也不得 import store/backend 的实现层）。
//
// 为什么门禁要在这里而不只在 test/：unit 是"要被别人 import"的那一侧，方向错了
// 它就是第二份传输层/第二份存储适配器。门禁跟包走，搬包时不会忘。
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

const sessionUnitPackage = "github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"

// sessionUnitAllowedPrefixes 是本 unit 允许直接 import 的 seelex 包前缀。
var sessionUnitAllowedPrefixes = []string{
	"github.com/RedHuang-0622/seelex/contract",
	"github.com/RedHuang-0622/seelex/application/hub",
}

// sessionUnitForbiddenDeps 是**传递闭包**里一个都不许出现的包（反向依赖）。
var sessionUnitForbiddenDeps = []string{
	"github.com/RedHuang-0622/seelex/application/hub/server",
}

func goList(t *testing.T, format string) []string {
	t.Helper()
	output, err := exec.Command("go", "list", "-f", format, sessionUnitPackage).CombinedOutput()
	if err != nil {
		t.Fatalf("go list %s: %v\n%s", sessionUnitPackage, err, output)
	}
	trimmed := strings.TrimSpace(string(output))
	if trimmed == "" {
		t.Fatalf("go list %s 没有输出：本门禁不能空转通过", sessionUnitPackage)
	}
	return strings.Split(trimmed, "\n")
}

func TestSessionUnitImportsOnlyDomainPackages(t *testing.T) {
	t.Parallel()

	checked := 0
	var forbidden []string
	for _, dep := range goList(t, `{{join .Imports "\n"}}`) {
		dep = strings.TrimSpace(dep)
		if dep == "" || !strings.HasPrefix(dep, "github.com/RedHuang-0622/seelex") {
			continue // 标准库与第三方：不是本门禁的靶子
		}
		checked++
		allowed := false
		for _, prefix := range sessionUnitAllowedPrefixes {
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
		t.Fatalf("sessionunit 没有 import 任何 seelex 包：本门禁当前为空转")
	}
	if len(forbidden) > 0 {
		t.Fatalf("sessionunit 直接 import 了非领域包 %v：\n"+
			"unit 只许用 contract/* 与 application/hub 的端口；store/backend 的实现层与\n"+
			"传输层都在它之上（board-migration-plan.md §2.2）", forbidden)
	}
}

func TestSessionUnitNeverDependsOnTransport(t *testing.T) {
	t.Parallel()

	deps := 0
	for _, dep := range goList(t, `{{join .Deps "\n"}}`) {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		deps++
		for _, forbidden := range sessionUnitForbiddenDeps {
			if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
				t.Fatalf("sessionunit 的传递依赖里出现了 %s：unit 与传输层的方向只能是\n"+
					"server → unit，反向依赖会让 transport 的判据被 unit 复制成第二份", dep)
			}
		}
	}
	if deps == 0 {
		t.Fatalf("go list -deps 没有给出任何依赖：本门禁不能空转通过")
	}
}
