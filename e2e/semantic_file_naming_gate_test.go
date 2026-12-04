package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// semantic_file_naming_gate_test.go —— 文件与目录命名门禁（2026-12-04）。
//
// 判据（AGENTS.md §13）：路径上不得用里程碑 / 阶段 / 切片编号做标识（m10、s9、p3、t7、d21…），
// 必须用说清「这段代码 / 文档管什么」的语义化名字。编号只许出现在**文件内容**里
// （注释、文档正文、commit message、测试函数名），不许出现在路径上——
// `p4_rpc.go` 说明不了它是哪一版协议面，`sessiond_p3.go` 也说明不了它管什么；
// 里程碑一旦改名、拆分或合并，路径上的编号就变成无法自解释的噪声。
//
// 门禁形态（与 M10 import 棘轮、门面闭包棘轮同一套）：
//   - 违规路径登记在 testdata/milestone_named_paths.json（台账）；2026-12-04 首批 133 条
//     已按内容改成语义名（映射见 docs/2026-12-04-semantic-file-renames/rename-map.json），
//     台账归零——现在这条门禁是「一个都不许有」；
//   - **新增**违规路径不在台账里 → 红；
//   - 台账条目已不存在（迁移完成）却没删 → 红（陈旧条目）；
//   - 台账条数超过上限常量 → 红（只许收缩）。
//
// 扫描口径是 `git ls-files`（**已跟踪**路径）：CI 检出的就是这一份，因此这是硬约束；
// 未跟踪的新文件在 `git add` 之后立刻进入判据（本机想提前暴露用 `git add -N`）。
//
// 迁移一条的完整动作：改名 → 修所有引用（README 索引、文档链接、CI、脚本）→ 删台账条目。

// milestoneTokenPattern 匹配「里程碑风格」的路径段：一个字母紧跟一到两个数字，两侧必须是
// 非字母数字边界；数字后只允许 a/b/c（里程碑子切片，如 m3a / p1b）。这样 p2p、base64、
// sha256、utf8、h264、x86_64 这类正常名字不会被误判（自检见
// TestMilestoneTokenPatternMatchesOnlyMilestoneStyleNames）。
var milestoneTokenPattern = regexp.MustCompile("(?i)(^|[^a-z0-9])[msptd][0-9]{1,2}[abc]?([^a-z0-9]|$)")

// milestoneNamedPathCap 是台账条数上限。2026-12-04 首批 133 条已全部改成语义名，台账归零；
// 之后任何新增的里程碑编号路径都会让这条门禁直接红。
const milestoneNamedPathCap = 0

// TestFileNamesCarryNoMilestoneNumbers 钉判据：路径上不得新增里程碑编号命名。
func TestFileNamesCarryNoMilestoneNumbers(t *testing.T) {
	ledgerPath := filepath.Join(repoRoot(), "e2e", "testdata", "milestone_named_paths.json")
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("读取 %s: %v", ledgerPath, err)
	}
	var manifest struct {
		Count int      `json:"count"`
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("解析 %s: %v", ledgerPath, err)
	}
	if manifest.Count != len(manifest.Paths) {
		t.Errorf("台账 count=%d，但条目数=%d（重复条目不计数）", manifest.Count, len(manifest.Paths))
	}
	if len(manifest.Paths) > milestoneNamedPathCap {
		t.Errorf("台账有 %d 条，超过上限 %d：这张表只许收缩——迁移一条就把条目与上限一起下调",
			len(manifest.Paths), milestoneNamedPathCap)
	}

	ledger := stringSet(manifest.Paths)
	actual := make(map[string]struct{}, len(manifest.Paths))
	var unexpected []string
	for _, path := range trackedPaths(t) {
		if !milestoneTokenPattern.MatchString(lastSegment(path)) {
			continue
		}
		actual[path] = struct{}{}
		if _, registered := ledger[path]; !registered {
			unexpected = append(unexpected, path)
		}
	}
	sort.Strings(unexpected)
	for _, path := range unexpected {
		t.Errorf("路径 %s 用了里程碑编号命名：改成说清它管什么的语义化名字（AGENTS.md §13）；"+
			"确需保留时在台账里登记并写明理由与删除里程碑（登记是例外，不是常态）", path)
	}
	for path := range ledger {
		if _, stillThere := actual[path]; !stillThere {
			t.Errorf("台账含陈旧条目 %s：它已不存在或已改名，请从台账删除（迁移已完成）", path)
		}
	}
}

// TestMilestoneTokenPatternMatchesOnlyMilestoneStyleNames 是判据自检（先红后绿里的「红」）：
// 里程碑风格必须命中、正常名字必须不命中。判据写错时这条先红，门禁才不会变成噪声或漏网。
func TestMilestoneTokenPatternMatchesOnlyMilestoneStyleNames(t *testing.T) {
	mustMatch := []string{
		"m10", "s9", "p3.go", "sessiond_p3.go", "M1-external-deps.md",
		"m3a", "p1b_reads.go", "d21-six-error-decisions.md", "t7-host-adapters.md",
		"r10-r11-p13-contract.md", "store_ddd_m10_facade_gate_test.go", "2026-11-02-p6-accept",
	}
	mustNotMatch := []string{
		"README.md", "base64.go", "sha256.go", "utf8.go", "p2p.go", "x86_64.go",
		"h264.go", "session_pollution.go", "semantic_file_naming_gate_test.go",
		"application_budget.json", "2026-11-02-store-root-shrink", "agent.md",
	}
	for _, name := range mustMatch {
		if !milestoneTokenPattern.MatchString(name) {
			t.Errorf("判据漏了里程碑风格名字 %q：门禁会放过它", name)
		}
	}
	for _, name := range mustNotMatch {
		if milestoneTokenPattern.MatchString(name) {
			t.Errorf("判据误伤了正常名字 %q：门禁会把它当违规", name)
		}
	}
}

// trackedPaths 返回 git 已跟踪的文件路径，以及由它们推导出的每一级目录（目录名同样受规则管）。
func trackedPaths(t *testing.T) []string {
	t.Helper()
	seen := make(map[string]struct{})
	var paths []string
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		if _, duplicate := seen[path]; duplicate {
			return
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
	}
	for _, file := range runGit(t, "ls-files") {
		add(file)
		parts := strings.Split(file, "/")
		for index := 1; index < len(parts); index++ {
			add(strings.Join(parts[:index], "/"))
		}
	}
	return paths
}

// lastSegment 取路径最后一段（文件名或目录名）。路径统一用 / 分隔，不依赖平台分隔符。
func lastSegment(path string) string {
	if index := strings.LastIndex(path, "/"); index >= 0 {
		return path[index+1:]
	}
	return path
}

// runGit 在仓库根执行 git 并把 stdout 按行返回（与 runGoList 同一形状）。
//
// core.quotepath=false：非 ASCII 路径默认会被 git 加引号并转成八进制，转义后的名字会让
// 命名判据读到一段不存在的文本。
func runGit(t *testing.T, args ...string) []string {
	t.Helper()
	command := exec.Command("git", append([]string{"-c", "core.quotepath=false"}, args...)...)
	command.Dir = repoRoot()
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败: %v\n%s", strings.Join(args, " "), err, output)
	}
	var lines []string
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
