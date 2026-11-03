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
	"github.com/RedHuang-0622/seelex/application/hub",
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
		allowed := false
		for _, prefix := range hubServerAllowedPrefixes {
			// `application/hub` 自身与 `application/hub/units/...` 都算板侧；
			// 但 `application/hub/server` 自引用不算违规（同包拆分时的子包依赖）。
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

// mustWorkingDir 只用于失败信息：让"找不到路径"能被人一眼定位。
func mustWorkingDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		return "unknown"
	}
	return dir
}
