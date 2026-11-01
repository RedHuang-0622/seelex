package test

// driver_imports_test.go —— 驱动层的分层判据（wi-p4-remote-ports）：
//
//	`go list -deps ./driver/...` 里**不得出现**任何 seelex 实现包
//	（application / store / backend / kernel / middle / boot / infra / gui /
//	tui / headless / console）。驱动二进制只该认识 `contract/hub` 这两个包，
//	引擎装配一旦漏进来，就是"驱动直连 hub 实现"又回来了。
//
// 为什么用 `go list -deps` 而不是解析 import 列表：这是**传递闭包**。直接
// import 只有一行（`contract/hub`），真正的塌方发生在第二三层——`port` 一旦
// 引用 `application.Snapshot`，`store/*`、`backend/engine/*` 会整批跟进来
// （`go list -deps ./tui` 实测就是这样），只看直接 import 永远看不见。

import (
	"os/exec"
	"strings"
	"testing"
)

// driverForbiddenDeps 是驱动层不得依赖的 seelex 包前缀。
var driverForbiddenDeps = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/backend",
	"github.com/RedHuang-0622/seelex/boot",
	"github.com/RedHuang-0622/seelex/console",
	"github.com/RedHuang-0622/seelex/gui",
	"github.com/RedHuang-0622/seelex/headless",
	"github.com/RedHuang-0622/seelex/infra",
	"github.com/RedHuang-0622/seelex/kernel",
	"github.com/RedHuang-0622/seelex/middle",
	"github.com/RedHuang-0622/seelex/store",
	"github.com/RedHuang-0622/seelex/tui",
}

// TestDriverPackagesStayOutOfImplementationLayers 断言驱动层的传递依赖闭包不碰实现包。
func TestDriverPackagesStayOutOfImplementationLayers(t *testing.T) {
	t.Parallel()

	output, err := exec.Command("go", "list", "-deps",
		"github.com/RedHuang-0622/seelex/driver/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./driver/...: %v\n%s", err, output)
	}
	deps := strings.Fields(string(output))
	if len(deps) == 0 {
		t.Fatalf("驱动层没有任何依赖？说明包不存在或路径写错了")
	}

	// 只保留 seelex 自己的包，便于把"允许的那两个"和"禁止的那些"一起打出来。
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
	t.Logf("driver/... 的 seelex 依赖：%v", internal)
	if len(forbidden) > 0 {
		t.Fatalf("驱动层依赖了实现包 %v：驱动只该认识 contract/hub；"+
			"要读进程内对象说明端口又直连了装配（见 docs/2026-11-02-driver-remote-ports/README.md）", forbidden)
	}
	// 正例：协议形状必须在，否则驱动拿什么编解码。
	if !strings.Contains(strings.Join(internal, "\n"), "github.com/RedHuang-0622/seelex/contract/hub") {
		t.Fatalf("驱动层没有 contract/hub，说明它根本没走协议：%v", internal)
	}
}
