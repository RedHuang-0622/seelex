package e2e

// session_status_single_writer_test.go —— F4 结构门禁：展示状态事实账本只有一个写者。
//
// 判据（docs/2026-12-10-session-status-facts/plan.md §4-3）：
//   - 生产代码里 `sessionstatus.NewTable(` 只允许出现在 `boot/hubapp/`（hub 装配点）；
//   - `boot/sessiondapp/` 不得 import `store/sessionstatus`——sessiond 只上报观察，
//     账本与判据由 hub 托管。
//
// 为什么必须是门禁而不是约定：旧实现让每个 sessiond 进程各开一份账本写同一个
// JSONL（同一件事 N 份写者）。这种回归不会让任何行为用例立刻变红（单进程测试
// 永远只看到自己那份），只有结构判据能钉住"写者唯一"。
//
// 扫描口径是 `git ls-files`（已跟踪文件）：与 semantic_file_naming_gate 同一套
// 助手，未跟踪的新文件在 git add 之后立即进入判据。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	sessionStatusLedgerOwnerDir = "boot/hubapp/"
	sessionStatusLedgerUnique   = "sessionstatus.NewTable("
	sessionStatusLedgerStoreDep = "store/sessionstatus"
)

// TestSessionStatusLedgerHasSingleWriter 钉住账本的唯一装配/写入点。
func TestSessionStatusLedgerHasSingleWriter(t *testing.T) {
	root := repoRoot()
	var offenders []string
	owners := 0
	// 扫描口径：已跟踪 + 未跟踪但未被 ignore 的 .go 文件。CI 检出的全部是已跟踪
	// 文件；本机在提交前也能看见新建文件（否则"刚加的第二写者"要等 git add 才红）。
	for _, relative := range runGit(t, "ls-files", "--cached", "--others", "--exclude-standard", "*.go") {
		if strings.HasSuffix(relative, "_test.go") {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(relative))
		// 单写者改造里被删掉的生产文件（如旧 sessiond_topology.go）会留在 git index 直到提交：
		// 盘上已不存在就无代码可扫，跳过；未跟踪的新文件仍按 --others 进判据。
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		text := readText(t, path)
		if strings.HasPrefix(relative, sessionStatusLedgerOwnerDir) &&
			strings.Contains(text, sessionStatusLedgerUnique) {
			owners++
		}
		if strings.HasPrefix(relative, sessionStatusLedgerOwnerDir) {
			continue
		}
		if strings.Contains(text, sessionStatusLedgerUnique) {
			offenders = append(offenders, relative+" 构造了账本（只允许 hub 装配）")
		}
		if strings.HasPrefix(relative, "boot/sessiondapp/") &&
			strings.Contains(text, `"github.com/RedHuang-0622/seelex/`+sessionStatusLedgerStoreDep+`"`) {
			offenders = append(offenders, relative+" import 了 "+sessionStatusLedgerStoreDep+"（sessiond 只上报）")
		}
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Errorf("展示状态事实账本出现第二个写者（AGENTS §8：同一件事不许有第二份实现）：\n  %s",
			strings.Join(offenders, "\n  "))
	}
	if owners == 0 {
		t.Errorf("没有任何文件在 %s 装配账本：唯一 owner 消失时状态事实会静默退化成灰点", sessionStatusLedgerOwnerDir)
	}
}
