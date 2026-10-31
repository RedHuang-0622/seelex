package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// store_test.go — 落盘层：追加式账本 + 确定性渲染件 + 显式报错的边界。
// 每个用例都用 t.TempDir() 当 `.seelex` 这一层，绝不碰真实项目/数据根。

func addChange(id, title, body string) Change {
	return Change{Scope: ScopeProject, ID: id, Action: ActionAdd, Title: title, Body: body, Tags: []string{"t"}}
}

func TestApplyAddUpdateRemoveRoundTrip(t *testing.T) {
	base := t.TempDir()

	receipt, err := Apply(base, addChange("layout", "仓库布局", "内核在 kernel/，装配在 boot/。"))
	if err != nil {
		t.Fatalf("add 报错: %v", err)
	}
	if receipt.Action != ActionAdd || receipt.Seq != 1 || receipt.Entries != 1 {
		t.Fatalf("add 回执不对: %+v", receipt)
	}
	if receipt.Ledger != LedgerPath(base, ScopeProject) || receipt.Markdown != MarkdownPath(base, ScopeProject) {
		t.Fatalf("回执路径不对: %+v", receipt)
	}
	rendered, err := os.ReadFile(MarkdownPath(base, ScopeProject))
	if err != nil {
		t.Fatalf("渲染件未落盘: %v", err)
	}
	if !strings.Contains(string(rendered), "## layout — 仓库布局") {
		t.Fatalf("渲染件正文不对:\n%s", rendered)
	}

	update := addChange("layout", "仓库布局（改）", "内核在 kernel/，装配在 boot/，工具在 backend/tool/。")
	update.Action = ActionUpdate
	if _, err := Apply(base, update); err != nil {
		t.Fatalf("update 报错: %v", err)
	}
	state, err := Load(base, ScopeProject)
	if err != nil {
		t.Fatalf("Load 报错: %v", err)
	}
	if len(state.Entries) != 1 || state.Entries[0].Title != "仓库布局（改）" {
		t.Fatalf("update 未生效: %+v", state.Entries)
	}
	if state.Rows != 2 {
		t.Fatalf("账本行数 = %d, want 2（旧行必须留着）", state.Rows)
	}

	remove := Change{Scope: ScopeProject, ID: "layout", Action: ActionRemove}
	if _, err := Apply(base, remove); err != nil {
		t.Fatalf("remove 报错: %v", err)
	}
	state, err = Load(base, ScopeProject)
	if err != nil {
		t.Fatalf("Load 报错: %v", err)
	}
	if len(state.Entries) != 0 {
		t.Fatalf("remove 后仍有条目: %+v", state.Entries)
	}
	if state.Rows != 3 {
		t.Fatalf("账本行数 = %d, want 3（remove 是追加一行，不是删行）", state.Rows)
	}
}

func TestApplyRefusesDuplicateAddAndMissingTarget(t *testing.T) {
	base := t.TempDir()
	if _, err := Apply(base, addChange("dup", "标题", "正文")); err != nil {
		t.Fatalf("首次 add 报错: %v", err)
	}
	if _, err := Apply(base, addChange("dup", "标题", "正文")); err == nil {
		t.Fatal("同 ID 重复 add 必须报错（要求显式 update，避免静默覆盖）")
	}

	update := addChange("ghost", "标题", "正文")
	update.Action = ActionUpdate
	if _, err := Apply(base, update); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update 不存在的条目应返回 ErrNotFound，got %v", err)
	}
	remove := Change{Scope: ScopeProject, ID: "ghost", Action: ActionRemove}
	if _, err := Apply(base, remove); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove 不存在的条目应返回 ErrNotFound，got %v", err)
	}
}

func TestApplyRefusesBeyondEntryCeiling(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(Dir(base, ScopeProject), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	// 直接预铺账本（而不是循环调 Apply 200 次）：要验的是"满额后拒绝写入"，
	// 不是"写 200 次要多久"。
	var builder strings.Builder
	for index := 0; index < MaxEntries; index++ {
		builder.WriteString(fmt.Sprintf(
			`{"seq":%d,"id":"e%03d","action":"add","title":"标题","body":"正文"}`+"\n", index+1, index))
	}
	if err := os.WriteFile(LedgerPath(base, ScopeProject), []byte(builder.String()), 0o600); err != nil {
		t.Fatalf("预铺账本失败: %v", err)
	}
	_, err := Apply(base, addChange("overflow", "标题", "正文"))
	if err == nil {
		t.Fatalf("超过 %d 条上限必须显式报错", MaxEntries)
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Fatalf("报错文案 = %q, want 含「上限」", err.Error())
	}
}

func TestLoadMissingLedgerIsEmpty(t *testing.T) {
	state, err := Load(filepath.Join(t.TempDir(), "nope"), ScopeGlobal)
	if err != nil {
		t.Fatalf("账本不存在不应报错: %v", err)
	}
	if len(state.Entries) != 0 || state.Rows != 0 || state.Scope != ScopeGlobal {
		t.Fatalf("空账本状态不对: %+v", state)
	}
}

// TestCrashTailIsIgnoredThenTruncated：末行解析失败 = 崩溃残尾（未提交），
// 读的时候当没有；下一次追加会先把它截掉，不会拼出坏 JSON。
func TestCrashTailIsIgnoredThenTruncated(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(Dir(base, ScopeProject), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	ledger := LedgerPath(base, ScopeProject)
	content := `{"seq":1,"id":"kept","action":"add","title":"留着","body":"正文"}` + "\n" + `{"seq":2,"id":"tor`
	if err := os.WriteFile(ledger, []byte(content), 0o600); err != nil {
		t.Fatalf("写账本失败: %v", err)
	}
	state, err := Load(base, ScopeProject)
	if err != nil {
		t.Fatalf("残尾不应让读失败: %v", err)
	}
	if len(state.Entries) != 1 || state.Entries[0].ID != "kept" {
		t.Fatalf("残尾前那行应当读到: %+v", state.Entries)
	}
	if _, err := Apply(base, addChange("fresh", "新条目", "正文")); err != nil {
		t.Fatalf("残尾后追加失败: %v", err)
	}
	state, err = Load(base, ScopeProject)
	if err != nil {
		t.Fatalf("追加后读失败: %v", err)
	}
	if len(state.Entries) != 2 {
		t.Fatalf("追加后条目数 = %d, want 2: %+v", len(state.Entries), state.Entries)
	}
}

// TestScopesDoNotCollideInSharedSeelexDir 钉住"同一份 `.seelex` 里两个作用域互不覆盖"：
// 从仓库根直接跑 seelex 时，项目根与 agent 数据根就是同一个 `.seelex`——
// 若不分目录，两边会写同一份账本、互相覆盖渲染件。
func TestScopesDoNotCollideInSharedSeelexDir(t *testing.T) {
	base := t.TempDir()
	if _, err := Apply(base, Change{Scope: ScopeProject, ID: "same", Action: ActionAdd, Title: "项目版", Body: "项目正文"}); err != nil {
		t.Fatalf("project add 报错: %v", err)
	}
	if _, err := Apply(base, Change{Scope: ScopeGlobal, ID: "same", Action: ActionAdd, Title: "全局版", Body: "全局正文"}); err != nil {
		t.Fatalf("global add 报错: %v", err)
	}
	project, err := Load(base, ScopeProject)
	if err != nil {
		t.Fatalf("Load project 报错: %v", err)
	}
	global, err := Load(base, ScopeGlobal)
	if err != nil {
		t.Fatalf("Load global 报错: %v", err)
	}
	if len(project.Entries) != 1 || project.Entries[0].Title != "项目版" {
		t.Fatalf("项目作用域被串了: %+v", project.Entries)
	}
	if len(global.Entries) != 1 || global.Entries[0].Title != "全局版" {
		t.Fatalf("全局作用域被串了: %+v", global.Entries)
	}
	projectMarkdown, err := os.ReadFile(MarkdownPath(base, ScopeProject))
	if err != nil {
		t.Fatalf("读项目渲染件失败: %v", err)
	}
	if !strings.Contains(string(projectMarkdown), "项目记忆") {
		t.Fatalf("项目渲染件标题不对:\n%s", projectMarkdown)
	}
	globalMarkdown, err := os.ReadFile(MarkdownPath(base, ScopeGlobal))
	if err != nil {
		t.Fatalf("读全局渲染件失败: %v", err)
	}
	if !strings.Contains(string(globalMarkdown), "全局记忆") {
		t.Fatalf("全局渲染件标题不对:\n%s", globalMarkdown)
	}
}

// TestApplyIsDeterministic 钉住"同一串改动 → 同一份渲染字节"：
// 两次独立的运行（两个临时目录）落在同一状态，渲染件必须逐字节相同。
func TestApplyIsDeterministic(t *testing.T) {
	run := func() []byte {
		base := t.TempDir()
		for _, change := range []Change{
			{Scope: ScopeProject, ID: "b", Action: ActionAdd, Title: "乙", Body: "正文乙", Tags: []string{"z"}},
			{Scope: ScopeProject, ID: "a", Action: ActionAdd, Title: "甲", Body: "正文甲"},
			{Scope: ScopeProject, ID: "b", Action: ActionUpdate, Title: "乙改", Body: "正文乙改", Tags: []string{"z", "y"}},
		} {
			if _, err := Apply(base, change); err != nil {
				t.Fatalf("Apply 报错: %v", err)
			}
		}
		rendered, err := os.ReadFile(MarkdownPath(base, ScopeProject))
		if err != nil {
			t.Fatalf("读渲染件失败: %v", err)
		}
		return rendered
	}
	one, two := run(), run()
	if string(one) != string(two) {
		t.Fatalf("两次运行渲染件不一致（前缀缓存契约被破坏）:\n--- one ---\n%s\n--- two ---\n%s", one, two)
	}
}
