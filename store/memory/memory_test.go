package memory

import (
	"errors"
	"strings"
	"testing"
)

// memory_test.go — 纯逻辑层：ID 校验、折叠语义、渲染确定性、边界显式报错。
// 落盘行为见 store_test.go，检索见 search_test.go。

func TestNormalizeIDAcceptsStableAnchors(t *testing.T) {
	cases := map[string]string{
		"Build.Cmd":      "build.cmd",
		"  repo-layout ": "repo-layout",
		"a1_b2":          "a1_b2",
	}
	for input, want := range cases {
		got, err := NormalizeID(input)
		if err != nil {
			t.Fatalf("NormalizeID(%q) 报错: %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizeID(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeIDRejectsUnusableShapes(t *testing.T) {
	cases := map[string]string{
		"":                      "不能为空",
		"-lead":                 "首字符",
		"has space":             "非法字符",
		"路径/分隔":                 "非法字符",
		"../escape":             "首字符",
		strings.Repeat("a", 65): "太长",
	}
	for input, wantFragment := range cases {
		_, err := NormalizeID(input)
		if err == nil {
			t.Fatalf("NormalizeID(%q) 应当报错", input)
		}
		if !strings.Contains(err.Error(), wantFragment) {
			t.Fatalf("NormalizeID(%q) 报错文案 = %q, want 含 %q", input, err.Error(), wantFragment)
		}
	}
}

func TestFoldLastWriteWinsAndRemoveHides(t *testing.T) {
	rows := []Row{
		{Seq: 1, ID: "a", Action: ActionAdd, Title: "A1", Body: "body-a1"},
		{Seq: 2, ID: "b", Action: ActionAdd, Title: "B1", Body: "body-b1"},
		{Seq: 3, ID: "a", Action: ActionUpdate, Title: "A2", Body: "body-a2"},
		{Seq: 4, ID: "b", Action: ActionRemove},
	}
	entries, err := Fold(rows)
	if err != nil {
		t.Fatalf("Fold 报错: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("折叠后条目数 = %d, want 1（b 已被 remove）: %+v", len(entries), entries)
	}
	if entries[0].ID != "a" || entries[0].Title != "A2" || entries[0].Body != "body-a2" {
		t.Fatalf("a 未按最后一条改动折叠: %+v", entries[0])
	}
	if entries[0].Seq != 3 {
		t.Fatalf("a 的 Seq = %d, want 3（最后一次改动）", entries[0].Seq)
	}
}

func TestFoldRejectsBrokenRowsInsteadOfSkipping(t *testing.T) {
	if _, err := Fold([]Row{{Seq: 1, ID: "", Action: ActionAdd}}); err == nil {
		t.Fatal("缺 id 的行必须报错（静默跳过会让记忆无声缩水）")
	}
	if _, err := Fold([]Row{{Seq: 1, ID: "a", Action: "sneak"}}); err == nil {
		t.Fatal("词表外的 action 必须报错")
	}
}

func TestFoldIsSortedByIDForEveryFold(t *testing.T) {
	rows := []Row{
		{Seq: 1, ID: "zeta", Action: ActionAdd, Body: "z"},
		{Seq: 2, ID: "alpha", Action: ActionAdd, Body: "a"},
		{Seq: 3, ID: "mid", Action: ActionAdd, Body: "m"},
	}
	entries, err := Fold(rows)
	if err != nil {
		t.Fatalf("Fold 报错: %v", err)
	}
	got := []string{entries[0].ID, entries[1].ID, entries[2].ID}
	want := []string{"alpha", "mid", "zeta"}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("折叠顺序 = %v, want %v", got, want)
		}
	}
}

// TestRenderIsByteStable 是本包的**前缀缓存契约**：同一个折叠状态，
// 无论渲染多少次都必须逐字节相同（不含时间戳、绝对路径、环境信息）。
func TestRenderIsByteStable(t *testing.T) {
	entries := []Entry{
		{ID: "b", Title: "第二条", Body: "正文 b\n", Tags: []string{"tag1", "tag2"}},
		{ID: "a", Title: "第一条", Body: "正文 a"},
	}
	one := Render(ScopeProject, entries)
	two := Render(ScopeProject, entries)
	if one != two {
		t.Fatalf("同一状态两次渲染不一致：\n--- one ---\n%s\n--- two ---\n%s", one, two)
	}
	if strings.Contains(one, "20") && strings.Contains(one, "T") {
		// 时间戳形态（2026-…T…）不许出现；这里只做粗筛，真正的保证是不传时间进渲染。
		t.Logf("渲染件疑似含时间戳，请人工确认:\n%s", one)
	}
	for _, want := range []string{"# 项目记忆 (Project Memory)", "## a — 第一条", "## b — 第二条", "标签: tag1, tag2"} {
		if !strings.Contains(one, want) {
			t.Fatalf("渲染件缺少 %q:\n%s", want, one)
		}
	}
	if !strings.Contains(Render(ScopeGlobal, nil), "# 全局记忆 (Global Memory)") {
		t.Fatal("全局作用域的标题不对")
	}
}

func TestRenderEmptyStateIsExplicit(t *testing.T) {
	if !strings.Contains(Render(ScopeProject, nil), "暂无条目") {
		t.Fatal("空状态应当显式说明（而不是一张空白文件）")
	}
}

func TestChangeValidateRejectsOversizeInsteadOfTruncating(t *testing.T) {
	change := Change{
		Scope: ScopeProject, ID: "big", Action: ActionAdd,
		Title: "标题", Body: strings.Repeat("x", MaxBodyBytes+1),
	}
	err := change.Validate()
	if err == nil {
		t.Fatal("超长正文必须显式报错")
	}
	if !strings.Contains(err.Error(), "太长") {
		t.Fatalf("报错文案 = %q, want 含「太长」", err.Error())
	}
}

func TestChangeValidateNormalizesTagsAndRemove(t *testing.T) {
	change := Change{
		Scope: " Project ", ID: " Tags ", Action: ActionAdd,
		Title: " 标题 ", Body: "正文",
		Tags: []string{" b ", "", "a"},
	}
	if err := change.Validate(); err != nil {
		t.Fatalf("Validate 报错: %v", err)
	}
	if change.Scope != ScopeProject || change.ID != "tags" || change.Title != "标题" {
		t.Fatalf("归一后的字段不对: %+v", change)
	}
	if len(change.Tags) != 2 || change.Tags[0] != "a" || change.Tags[1] != "b" {
		t.Fatalf("标签应去空并排序: %+v", change.Tags)
	}

	remove := Change{Scope: ScopeGlobal, ID: "x", Action: ActionRemove, Body: "不该落盘"}
	if err := remove.Validate(); err != nil {
		t.Fatalf("remove 校验报错: %v", err)
	}
	if remove.Body != "" || remove.Title != "" || len(remove.Tags) != 0 {
		t.Fatalf("remove 不该带正文: %+v", remove)
	}
}

func TestNormalizeScopeRejectsUnknown(t *testing.T) {
	if _, err := NormalizeScope("user"); err == nil {
		t.Fatal("未知 scope 必须报错")
	}
	scope, err := NormalizeScope(" GLOBAL ")
	if err != nil || scope != ScopeGlobal {
		t.Fatalf("NormalizeScope(\" GLOBAL \") = (%q, %v), want (%q, nil)", scope, err, ScopeGlobal)
	}
}

func TestErrNotFoundIsMatchable(t *testing.T) {
	if !errors.Is(errors.Join(ErrNotFound), ErrNotFound) {
		t.Fatal("ErrNotFound 需要能被 errors.Is 命中（工具层据此回显「没有这条记忆」）")
	}
}
