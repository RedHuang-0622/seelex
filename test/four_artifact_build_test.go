package test

import (
	"strings"
	"testing"
)

// wi-p4-build（实施规格 §4 P4，D6/D18）的可执行护栏。
//
// 这里钉的不是"脚本长什么样"，而是三条很容易被后人无意拆掉的性质：
//  1. 四个产物真身都在 dist/bin/（产物分区只有一处，不再"今天一个文件夹"）；
//  2. 一次调用能只建一组（post-commit 靠它把 hub/sessiond 与 GUI 分开触发，
//     否则"只改了 hub"也去重打 30MB 的 GUI，长任务分支上一天几十次）；
//  3. 构建失败不许留下半成品：先编译到暂存文件，全部成功后才发布。

func TestFourArtifactBuildScript(t *testing.T) {
	t.Parallel()
	script := readRepoFile(t, "scripts/build-dev.sh")

	// 四产物 + 两个服务端入口。
	for _, token := range []string{
		`dist/bin`,
		`seelex_tui.exe`,
		`seelex_gui.exe`,
		`seelex-hub.exe`,
		`seelex-sessiond.exe`,
		`./infra/hub`,
		`./infra/sessiond`,
	} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少四产物构建令牌 %q（见实施规格 §4 wi-p4-build）", token)
		}
	}

	// 产物组：post-commit 通过 SEELEX_BUILD_PARTS 传组名。
	for _, token := range []string{`SEELEX_BUILD_PARTS`, `tui | services | gui`, `want services`} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少产物组令牌 %q", token)
		}
	}

	// 半成品防线：暂存 → 全部成功 → 统一发布。
	for _, token := range []string{`.new.$$`, `publish_all`, `LDFLAGS_GUI`, `internal/buildinfo.Version`} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少失败保护/版本注入令牌 %q", token)
		}
	}
}

func TestPostCommitBuildGroups(t *testing.T) {
	t.Parallel()
	hook := readRepoFile(t, ".githooks/post-commit")

	// 钩子必须按路径分组，并把组名传给构建脚本（只说不传 = 等于没分）。
	for _, token := range []string{
		`SEELEX_BUILD_PARTS="$parts"`,
		`infra/hub/* | infra/sessiond/*`,
		`gui/*`,
		`has_shared`,
		`parts="services"`,
	} {
		if !strings.Contains(hook, token) {
			t.Errorf(".githooks/post-commit 缺少分组令牌 %q（wi-p4-build：hub/sessiond 与 GUI 分开触发）", token)
		}
	}

	// 纯文档/纯用例仍然要跳过：别为了分组把"不该建"的判断弄丢。
	if !strings.Contains(hook, `_test\.go$`) || !strings.Contains(hook, "SEELEX_POST_COMMIT_BUILD=0") {
		t.Errorf(".githooks/post-commit 丢了跳过判据（纯用例/强制关闭）")
	}
}
