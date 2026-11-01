package hub_test

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

// versionEntry 是 `version.go` 版本史里的一条 `//   - vN：<理由>`。
type versionEntry struct {
	Version int
	Line    int
}

// versionEntryRe 只认版本史条目的**起首行**：`//   - vN` 之后必须紧跟冒号或空白。
// 条目的续行（`//     （P4 ...`）不以 `- v` 开头，自然不会被吃进来。
var versionEntryRe = regexp.MustCompile(`^//\s+- v(\d+)[:：\s]`)

// parseVersionHistory 从 version.go 的注释里抽出全部 `- vN` 条目（按出现顺序）。
//
// 刻意只读源文件而不是反射/常量表：这份门禁要守的正是"版本史这份**人读的**
// 唯一真相"与"机器读的 `ProtoVersion`"不许各说各话——两处都在 version.go，
// 都在这个测试的视野里。
func parseVersionHistory(t *testing.T, src string) []versionEntry {
	t.Helper()
	var entries []versionEntry
	for i, line := range strings.Split(src, "\n") {
		m := versionEntryRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("version.go:%d 的版本号 %q 不是整数：%v", i+1, m[1], err)
		}
		entries = append(entries, versionEntry{Version: n, Line: i + 1})
	}
	return entries
}

// TestVersionHistoryIsSingleTruth 钉住"协议版本只有一个版本事实"，三条一起：
//
//	(a) 版本史里每个版本号只出现一次（两个 Work Item 并发都写 v4 就是这么漏出去的）；
//	(b) `ProtoVersion` 等于版本史里的最大版本号；
//	(c) 版本号从 1 开始连续、无跳号（跳号 = 版本史漏记了一次升版）。
//
// 为什么值得一条测试：`ProtoVersion` 是跨进程事实（帧头 v / HubUPID / endpoint
// 文件的 proto_version），而"为什么升到这一版"只写在注释里。注释与常量一旦分叉，
// 后果不是文档难看，而是**两件不同扩展共用一个版本号**：只到 proposal 的板子会
// 接受 orphan 驱动的帧（版本号相同、校验通过），然后对 `orphan.list` 回
// UNKNOWN_METHOD —— 这正是 D25 明令禁止的"猜/降级"。
func TestVersionHistoryIsSingleTruth(t *testing.T) {
	src, err := os.ReadFile("version.go")
	if err != nil {
		t.Fatalf("读 version.go 失败（本门禁须与契约包同目录运行）：%v", err)
	}
	entries := parseVersionHistory(t, string(src))
	if len(entries) == 0 {
		t.Fatal("version.go 的注释里找不到任何 `//   - vN` 条目：版本史被删光了？")
	}

	// (a) 每个版本号只一条。
	seen := make(map[int]int, len(entries))
	var dupes []string
	for _, e := range entries {
		if first, ok := seen[e.Version]; ok {
			dupes = append(dupes, fmt.Sprintf("v%d 出现在 version.go:%d 与 :%d", e.Version, first, e.Line))
			continue
		}
		seen[e.Version] = e.Line
	}
	if len(dupes) > 0 {
		t.Errorf("版本史里有重复的版本号（每个版本号必须只一条）：\n  %s", strings.Join(dupes, "\n  "))
	}

	// (b) 常量等于最大版本号。
	maxVersion := 0
	for _, e := range entries {
		if e.Version > maxVersion {
			maxVersion = e.Version
		}
	}
	if hub.ProtoVersion != maxVersion {
		t.Errorf("ProtoVersion = %d，版本史里最大的版本号是 v%d：常量与版本史分叉了"+
			"（新增方法名/字段的升版要么没写进版本史，要么写了却没升常量）",
			hub.ProtoVersion, maxVersion)
	}

	// (c) 从 1 开始连续、无跳号。
	next := 1
	for _, e := range entries {
		if e.Version != next {
			t.Errorf("版本史不连续：version.go:%d 是 v%d，这里应为 v%d（从 1 起连续、不跳号）",
				e.Line, e.Version, next)
			next = e.Version
		}
		next++
	}
	if len(entries) != maxVersion {
		t.Errorf("版本史条目数 %d 与最大版本号 v%d 不一致：有跳号或重复", len(entries), maxVersion)
	}
}
