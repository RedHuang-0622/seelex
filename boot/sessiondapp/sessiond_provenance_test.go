package sessiondapp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// sessiond_provenance_test.go —— B5：下级首次启动要落盘的溯源形状。

func TestProvenanceFromLaunch(t *testing.T) {
	if _, ok := provenanceFromLaunch(nil, "subagent", "", "", "", "", ""); ok {
		t.Fatal("没有上级的会话不该写溯源")
	}
	provenance, ok := provenanceFromLaunch([]string{" p2 ", "p1", "p2"}, "subagent", "reviewer", "readonly", "ws-1", "ephemeral", "")
	if !ok {
		t.Fatal("有上级时必须给出溯源")
	}
	if !reflect.DeepEqual(provenance.Parents, []string{"p1", "p2"}) {
		t.Fatalf("上级清单应去重升序，实得 %v", provenance.Parents)
	}
	if provenance.Launch == nil {
		t.Fatal("启动信息不可为空")
	}
	want := dto.SessionLaunch{Kind: "subagent", Profile: "reviewer", ToolsPolicy: "readonly", Workspace: "ws-1", Persistence: "ephemeral"}
	if *provenance.Launch != want {
		t.Fatalf("启动信息漂移：%+v", *provenance.Launch)
	}
}

// TestProvenanceKeepsParentCapAcrossRestart 是父子封顶**重启后不丢**的钉子
// （2026-12-07 用户裁决的收口补丁）：
//
//	hub 拉起下级时读的是档案里的 `launch`（lru.go 的 `ChildLaunch = Graph.LaunchOf`），
//	而 `provenanceFromLaunch` 是这份 `launch` 在盘上的唯一写者。漏了 parent_cap，
//	hub 重启 reindex 之后 `Graph.LaunchOf` 拿不到父会话的权限档，封顶就静默失效
//	（fail-open 回"不设上限"）——所以这里钉住"写下去 → 读回来还在"。
func TestProvenanceKeepsParentCapAcrossRestart(t *testing.T) {
	provenance, ok := provenanceFromLaunch([]string{"p1"}, "subagent", "reviewer", "readwrite",
		"ws-1", "bound", " plan ")
	if !ok {
		t.Fatal("有上级时必须给出溯源")
	}
	if provenance.Launch == nil {
		t.Fatal("启动信息不可为空")
	}
	if got := provenance.Launch.ParentCap; got != "plan" {
		t.Fatalf("溯源里的 parent_cap = %q，want %q（父会话的权限档必须跟着落盘）", got, "plan")
	}
	// 序列化一轮再读回：档案就是 JSON，丢字段只会在这一层暴露。
	raw, err := json.Marshal(provenance.Launch)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back dto.SessionLaunch
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.ParentCap != "plan" {
		t.Fatalf("落盘再读回后 parent_cap = %q，want %q：hub 重启后封顶会静默失效", back.ParentCap, "plan")
	}
	// 不设上限时这一格是空串（omitempty）：旧档案/常规路径的形状逐字不变。
	plain, ok := provenanceFromLaunch([]string{"p1"}, "subagent", "reviewer", "readonly", "ws-1", "bound", "")
	if !ok || plain.Launch == nil {
		t.Fatal("有上级时必须给出溯源")
	}
	if plain.Launch.ParentCap != "" {
		t.Fatalf("不设上限时 parent_cap 应为空，实得 %q", plain.Launch.ParentCap)
	}
	plainRaw, err := json.Marshal(plain.Launch)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(plainRaw), "parent_cap") {
		t.Fatalf("不设上限时档案里不该出现 parent_cap 键：%s", plainRaw)
	}
}
