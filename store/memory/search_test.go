package memory

import (
	"strings"
	"testing"
)

// search_test.go — 词法检索：分词口径（ASCII 词 + CJK 2-gram）、权重、顺序确定性、摘要截断。

func searchState() State {
	return State{Scope: ScopeProject, Entries: []Entry{
		{ID: "build", Title: "构建命令", Body: "用 make release 构建；先跑 go build ./...。", Tags: []string{"go"}},
		{ID: "layout", Title: "目录结构", Body: "kernel/ 是内核，boot/ 是装配根，backend/tool/ 是工具落点。", Tags: []string{"repo"}},
		{ID: "resume", Title: "会话切换", Body: "ResumeSession 是最新切换入口，ActivateSession 别名已淘汰。", Tags: []string{"session"}},
	}}
}

func TestSearchRanksTitleHitsAboveBodyHits(t *testing.T) {
	query := "构建"
	hits, err := Search(searchState(), query, 3)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != "build" {
		t.Fatalf("命中 = %+v, want build", hits)
	}
}

func TestSearchCJKBigramAndASCIIWord(t *testing.T) {
	state := searchState()

	hits, err := Search(state, "工具落点", 5)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(hits) == 0 || hits[0].ID != "layout" {
		t.Fatalf("中文查询命中 = %+v, want layout 首位", hits)
	}

	hits, err = Search(state, "resumesession", 5)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(hits) == 0 || hits[0].ID != "resume" {
		t.Fatalf("ASCII 词查询命中 = %+v, want resume 首位", hits)
	}
}

func TestSearchSingleCJKCharFindsNothing(t *testing.T) {
	hits, err := Search(searchState(), "构", 5)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("单字不构成词项，应当无命中: %+v", hits)
	}
}

func TestSearchOrderIsDeterministicAndLimitClamped(t *testing.T) {
	state := searchState()
	first, err := Search(state, "kernel boot backend 正文 目录 会话", MaxSearchHits)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	second, err := Search(state, "kernel boot backend 正文 目录 会话", MaxSearchHits)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(first) != len(second) {
		t.Fatalf("两次检索条数不同: %d vs %d", len(first), len(second))
	}
	for index := range first {
		if first[index].ID != second[index].ID || first[index].Score != second[index].Score {
			t.Fatalf("第 %d 条顺序不稳定: %+v vs %+v", index, first[index], second[index])
		}
	}
	limited, err := Search(state, "kernel boot backend 正文 目录 会话", 1)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limit=1 返回 %d 条", len(limited))
	}
	clamped, err := Search(state, "kernel boot backend 正文 目录 会话", MaxSearchHits+100)
	if err != nil {
		t.Fatalf("Search 报错: %v", err)
	}
	if len(clamped) > MaxSearchHits {
		t.Fatalf("超上限的 limit 应当被夹到 %d，got %d", MaxSearchHits, len(clamped))
	}
}

func TestSearchEmptyQueryAndOversizeQuery(t *testing.T) {
	if hits, err := Search(searchState(), "   ", 5); err != nil || hits != nil {
		t.Fatalf("空查询应返回 (nil, nil)，got (%+v, %v)", hits, err)
	}
	long := strings.Repeat("a", MaxQueryBytes+1)
	if _, err := Search(searchState(), long, 5); err == nil {
		t.Fatal("超长检索词必须显式报错")
	}
}

func TestSnippetKeepsRunesIntact(t *testing.T) {
	body := "第一句很长很长。第二句也很长很长。第三句。"
	snippet := Snippet(body, 12)
	if !strings.HasSuffix(snippet, "…") {
		t.Fatalf("截断后应带省略号: %q", snippet)
	}
	if strings.Contains(snippet, "\ufffd") {
		t.Fatalf("截断切坏了多字节字符: %q", snippet)
	}
	if strings.Contains(snippet, "\n") {
		t.Fatalf("摘要应当压成一行: %q", snippet)
	}
	if Snippet("短正文", 100) != "短正文" {
		t.Fatal("未超限时不应改写正文")
	}
}
