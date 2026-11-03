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
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// residencyGateFiles 是**常驻编排面**里必须保持"不认识业务实现"的文件。
//
// 为什么按文件而不是按包：`boot` 包里有 `app.go` 这种"装配根"，它必须 import
// application/backend/store（那正是它的职责）；而 `boot/residency.go` 是常驻
// 编排（hub/host/frontend 三件事的 Ensure 与级联收尾），它一旦拖进
// application/*，`seelex.exe` 这个启动器就变成"又一个装着引擎的二进制"——
// 启动器要能在没有 store、没有 backend 的机器上起板子与前端。
var residencyGateFiles = []string{
	"boot/residency.go",
	"boot/driver_ports.go",
}

// residencyGateOwnerPrefixes 是常驻编排面不得 import 的层。
var residencyGateOwnerPrefixes = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/backend",
	"github.com/RedHuang-0622/seelex/store",
}

// TestResidencyFilesStayOutOfOwnerLayers 断言常驻编排面的**直接** import 不碰业务实现层。
//
// 与上面那条判据的分工：上面用 `go list -deps` 管**传递闭包**（驱动层），这条管
// **文件级**（`boot` 包没法整包禁止——装配根就在同一个包里）。
func TestResidencyFilesStayOutOfOwnerLayers(t *testing.T) {
	t.Parallel()

	repoRoot, err := exec.Command("go", "env", "GOMOD").CombinedOutput()
	if err != nil {
		t.Fatalf("go env GOMOD: %v\n%s", err, repoRoot)
	}
	moduleRoot := filepath.Dir(strings.TrimSpace(string(repoRoot)))

	checked := 0
	for _, relative := range residencyGateFiles {
		path := filepath.Join(moduleRoot, filepath.FromSlash(relative))
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if parseErr != nil {
			if errors.Is(parseErr, fs.ErrNotExist) {
				// 还没落地的文件不算"通过"：如实留一行，落地后本门禁自动覆盖它。
				t.Logf("%s 尚未创建（P1 落地后本门禁自动覆盖）", relative)
				continue
			}
			t.Fatalf("解析 %s: %v", relative, parseErr)
		}
		checked++
		for _, imported := range file.Imports {
			spec, unquoteErr := strconv.Unquote(imported.Path.Value)
			if unquoteErr != nil {
				t.Fatalf("%s 的 import 字面量 %s 不可解: %v", relative, imported.Path.Value, unquoteErr)
			}
			for _, prefix := range residencyGateOwnerPrefixes {
				if spec == prefix || strings.HasPrefix(spec, prefix+"/") {
					t.Errorf("%s import 了 %q：常驻编排面不得依赖业务实现层（owner 只能由装配根注入）", relative, spec)
				}
			}
		}
	}
	if checked == 0 {
		// 不在这里硬失败：本门禁的靶子（residency.go / driver_ports.go）与判据一起
		// 在 P1 落地。**空转必须出声**——一行都没有的"通过"最容易被当成"查过了"。
		t.Logf("注意：常驻编排面暂时无可检查文件（%v 尚未落地），本门禁当前为空转", residencyGateFiles)
	}
}

// TestSupervisorPackageStaysOutOfOwnerLayers 断言 `infra/supervisor` 的**传递**
// 依赖闭包不碰 application/backend/store（与驱动层同一条尺）。
func TestSupervisorPackageStaysOutOfOwnerLayers(t *testing.T) {
	t.Parallel()

	const target = "github.com/RedHuang-0622/seelex/infra/supervisor"
	// 目录不存在就明确跳过（不用解析 go list 的错误文案判"不存在"——文案会变）。
	// CWD 是仓库根（test/main_test.go 的 TestMain 已经 chdir）。路径不带 ".." ——
	// 旧写法带了 ".."，于是在目录不存在的时候“永远走跳过分支”、
	// 目录真的存在后又“永远找不到”——空转的门禁比没有门禁更坏。
	if info, statErr := os.Stat(filepath.Join("infra", "supervisor")); statErr != nil || !info.IsDir() {
		t.Fatalf("%s 不在：常驻编排面已落地（infra/supervisor），本门禁不得空转", target)
	}
	output, err := exec.Command("go", "list", "-deps", target).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", target, err, output)
	}
	var forbidden []string
	for _, dep := range strings.Fields(string(output)) {
		for _, prefix := range residencyGateOwnerPrefixes {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				forbidden = append(forbidden, dep)
				break
			}
		}
	}
	if len(forbidden) > 0 {
		t.Fatalf("supervisor 依赖了业务实现层 %v：启动器只编排进程（hub/host/frontend），"+
			"引擎与存储在各自进程里（见 docs/2026-11-09-residency-and-startup/README.md §3）", forbidden)
	}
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
