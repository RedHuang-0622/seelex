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

	// 五产物 + 服务端入口（v30 D8：seelex-dot-sessiond 是 Dot 纯管家的独立进程名产物）。
	for _, token := range []string{
		`dist/bin`,
		`seelex_tui.exe`,
		`seelex_gui.exe`,
		`seelex-hub.exe`,
		`seelex-sessiond.exe`,
		`seelex-dot-sessiond.exe`,
		`./infra/hub`,
		`./infra/sessiond`,
		`./infra/dot-sessiond`,
	} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少产物构建令牌 %q（见实施规格 §4 wi-p4-build / v30 D8）", token)
		}
	}

	// 增量构建：post-commit 通过 SEELEX_BUILD_PARTS 指定只重建哪几块，缺省 = all。
	//
	// 这里断言的是**语义不变量**（有 parts 开关、缺省走 all、非法值报错），不是某一版
	// 脚本的措辞——旧用例钉的是字面串 `tui | services | gui` / `want services`，脚本在
	// e1162c8b 改成 `parse_parts` 机制后用例就红了，而它红的原因跟"构建行为错了"无关。
	// 钉子换成行为面的记号，措辞再改也不会误报。
	for _, token := range []string{`SEELEX_BUILD_PARTS`, `parse_parts`, `PARTS=`, `want `} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少增量构建记号 %q", token)
		}
	}

	// 半成品防线：暂存 → 全部成功 → 统一发布。
	for _, token := range []string{`.new.$$`, `publish_all`, `LDFLAGS_GUI`, `internal/buildinfo.Version`} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少失败保护/版本注入令牌 %q", token)
		}
	}

	// D18 薄启动器：旧路径是**转发壳**，不是产物的字节副本（复制出来的旧二进制
	// "看着完全合法"，过渡期一删就集体爆）。
	for _, token := range []string{`./infra/legacy-launcher`, `main.targetName`, `install_launcher`} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少 D18 薄启动器令牌 %q", token)
		}
	}

	// linked worktree 判据：`[[ -d .git ]]` 在 worktree 里恒为假（.git 是**文件**），
	// 于是跳过从没生效、子代理每次提交都重打四个 30MB+ 产物（2026-11-02 修正）。
	// 判据必须落在 git 的目录事实上，并且保留一个能强制构建的旋钮。
	for _, token := range []string{`--git-common-dir`, `--git-dir`, `is_linked_worktree`, `SEELEX_BUILD_IN_WORKTREE`} {
		if !strings.Contains(script, token) {
			t.Errorf("scripts/build-dev.sh 缺少 linked worktree 判据令牌 %q", token)
		}
	}
	if strings.Contains(script, "if [[ -d .git ]]") {
		t.Error("scripts/build-dev.sh 又用回了 `if [[ -d .git ]]` 判 linked worktree：worktree 里 .git 是文件，这条判断永远不成立")
	}
}

// TestSplitStartupItemsAreEXE 锁住用户可见的 split 启动项形态：guidev 根目录
// 交付两个正式 exe，而不是运行时生成 .bat。构建脚本必须把编译模式和目标名
// 都交给同一个 infra/startup-launcher，避免再抄一份进程启动逻辑。
func TestSplitStartupItemsAreEXE(t *testing.T) {
	t.Parallel()
	buildDev := readRepoFile(t, "scripts/build-dev.sh")
	buildJobs := readRepoFile(t, "scripts/build-jobs.sh")

	for _, token := range []string{
		`./infra/startup-launcher`,
		`seelex_gui_split.exe`,
		`seelex_tui_split.exe`,
		`main.startupMode=gui`,
		`main.startupMode=tui`,
		`Seelex GUI (Split).exe`,
		`Seelex TUI (Split).exe`,
	} {
		if !strings.Contains(buildDev, token) {
			t.Errorf("scripts/build-dev.sh 缺少 split exe 启动项令牌 %q", token)
		}
	}
	for _, token := range []string{`seelex_gui_split`, `seelex_tui_split`, `Seelex GUI (Split).exe`, `Seelex TUI (Split).exe`} {
		if !strings.Contains(buildJobs, token) {
			t.Errorf("scripts/build-jobs.sh 缺少 split exe 同步令牌 %q", token)
		}
	}
	if strings.Contains(buildJobs, `启动 GUI.bat`) || strings.Contains(buildJobs, `启动 TUI.bat`) {
		t.Error("scripts/build-jobs.sh 仍在生成 .bat 启动项；guidev 交付面应使用 exe")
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
