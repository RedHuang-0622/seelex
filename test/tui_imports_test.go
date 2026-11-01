package test

// tui_imports_test.go — TUI 的分层判据（wi-p4-tui-wire，判据 1）。
//
// 判据：`go list -deps ./tui` 的**传递闭包**里，`application` / `store` /
// `backend` 包数 = 0。允许的是契约层（`contract/protocol`、`contract/dto`）与
// `kernel/event`——它们只有形状与判定，没有任何装配。
//
// 为什么用 `go list -deps` 而不是读 import 列表：塌方总在第二三层。改之前
// `tui/dependencies.go` 只写了一个 `application` import，闭包里却跟进来 54 个
// 实现包（应用装配、store 分片、引擎上下文压缩…）。
import (
	"os/exec"
	"strings"
	"testing"
)

// tuiForbiddenDeps 是 TUI 不得依赖的实现层包前缀。
var tuiForbiddenDeps = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/backend",
	"github.com/RedHuang-0622/seelex/store",
}

// tuiRequiredDeps 是 TUI 必须依赖的契约层包：少了它说明视图不再读协议投影。
var tuiRequiredDeps = []string{
	"github.com/RedHuang-0622/seelex/contract/protocol",
}

func TestTUIDependsOnlyOnContractLayers(t *testing.T) {
	t.Parallel()

	output, err := exec.Command("go", "list", "-deps",
		"github.com/RedHuang-0622/seelex/tui").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./tui: %v\n%s", err, output)
	}
	deps := strings.Fields(string(output))
	if len(deps) == 0 {
		t.Fatal("tui 没有任何依赖？说明包路径写错了")
	}

	var internal []string
	var forbidden []string
	for _, dep := range deps {
		if !strings.HasPrefix(dep, "github.com/RedHuang-0622/seelex/") {
			continue
		}
		internal = append(internal, dep)
		for _, prefix := range tuiForbiddenDeps {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				forbidden = append(forbidden, dep)
				break
			}
		}
	}
	t.Logf("tui 的 seelex 依赖面（判据 1 读数）=%v", internal)
	if len(forbidden) > 0 {
		t.Fatalf("tui 仍依赖实现层（判据 1 = 0 不成立）%d 个包：%v\n"+
			"驱动只能认契约：视图状态改由端口给出（见 docs/2026-11-03-tui-driver-ports/README.md）",
			len(forbidden), forbidden)
	}
	for _, required := range tuiRequiredDeps {
		found := false
		for _, dep := range internal {
			if dep == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tui 没有依赖 %s：视图读的应该是协议投影，不是别的东西：%v", required, internal)
		}
	}
}
