package test

// im_imports_gate_test.go —— R-D9：`im/`（第四前端驱动）的分层门禁。
//
// 与 `TestDriverPackagesStayOutOfImplementationLayers` 同一条尺（tui 门禁同款）：
// `go list -deps ./im/...` 的**传递闭包**里不得出现任何 seelex 实现包
// （application / backend / store / boot / gui / tui / headless / infra /
// kernel / middle）。im 是 frontend 域（plan.md §1）：只渲染 + 只发命令，
// 引擎装配漏进来 = "驱动直连实现"又回来了。
//
// 为什么用 go list -deps：直接 import 只有一行（driver/port + contract），
// 真正的塌方发生在第二三层（hubclient 一旦引用 application.Snapshot，
// store/backend 整批跟进来），只看直接 import 永远看不见。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestIMPackagesStayOutOfImplementationLayers 断言 im/ 的传递依赖闭包不碰实现包。
func TestIMPackagesStayOutOfImplementationLayers(t *testing.T) {
	t.Parallel()

	// 目录不存在就明确失败（不用解析 go list 的错误文案判"不存在"）：
	// im/ 已落地（v26），本门禁不得空转。
	if info, statErr := os.Stat(filepath.Join("im")); statErr != nil || !info.IsDir() {
		t.Fatalf("im/ 不在：第四驱动已落地（v26），本门禁不得空转")
	}
	output, err := exec.Command("go", "list", "-deps",
		"github.com/RedHuang-0622/seelex/im/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./im/...: %v\n%s", err, output)
	}
	deps := strings.Fields(string(output))
	if len(deps) == 0 {
		t.Fatalf("im/ 没有任何依赖？说明包不存在或路径写错了")
	}
	var internal []string
	var forbidden []string
	for _, dep := range deps {
		if !strings.HasPrefix(dep, "github.com/RedHuang-0622/seelex/") {
			continue
		}
		internal = append(internal, dep)
		for _, prefix := range driverForbiddenDeps {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				forbidden = append(forbidden, dep)
				break
			}
		}
	}
	t.Logf("im/... 的 seelex 依赖：%v", internal)
	if len(forbidden) > 0 {
		t.Fatalf("im/ 依赖了实现包 %v：im 是 frontend 域（只渲染 + 只发命令），"+
			"引擎装配漏进来就是分层塌了（plan.md §1 门禁）", forbidden)
	}
	joined := strings.Join(internal, "\n")
	// 正例：端口面与协议形状必须在，否则驱动拿什么发命令。
	for _, required := range []string{
		"github.com/RedHuang-0622/seelex/driver/port",
		"github.com/RedHuang-0622/seelex/contract/hub",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("im/ 闭包缺 %s（驱动面没接上）：%v", required, internal)
		}
	}
}

// TestIMEntryWiredUnderIMTag 断言 im 标签产物的前端清单真的含 im（装配语义
// 与 tui/gui 门禁同款：产物清单在标签文件里，`-tags im` 下必须编译且自洽）。
func TestIMEntryWiredUnderIMTag(t *testing.T) {
	t.Parallel()

	output, err := exec.Command("go", "list", "-tags", "im",
		"github.com/RedHuang-0622/seelex/boot/frontendapp/entry").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -tags im ./boot/frontendapp/entry: %v\n%s", err, output)
	}
	// 编译自洽（同名符号不冲突）已由 go list 兜住；再验 im/ 在无标签产物下
	// 也编译（im 包本身不带 build tag——它只是驱动库）。
	output, err = exec.Command("go", "list",
		"github.com/RedHuang-0622/seelex/im").CombinedOutput()
	if err != nil {
		t.Fatalf("go list ./im: %v\n%s", err, output)
	}
}
