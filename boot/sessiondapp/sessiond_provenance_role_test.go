package sessiondapp

// sessiond_provenance_role_test.go —— 溯源里的 profile 只写 Agent Profile id
// （用户裁决 2026-12）。
//
// 这一格是下级会话自己的档案：hub 重启后按它重建会话图，前端再按 role 串算
// identicon seed。写显示名 = hub 重启后头像换人（2026-12 之前的口径就是
// `Launch.Profile = wiring.RoleName`，而 hub 当时往 spec 里写的是 resolved.Name）。
//
// 写入端的判据在 boot/hubapp/hub_child_spec_role_test.go（spec 那一格必须是 id）；
// 这里钉住本进程"照抄不自造"：装配面给什么就写什么，不在这里二次翻译成显示名。

import "testing"

func TestProvenanceFromLaunchWritesProfileVerbatim(t *testing.T) {
	provenance, ok := provenanceFromLaunch([]string{"parent-1"}, "subagent",
		"backend-coding", "readwrite", "ws-1", "bound", "")
	if !ok {
		t.Fatal("有上级的会话必须给出溯源")
	}
	if provenance.Launch == nil {
		t.Fatal("溯源缺 Launch 段")
	}
	if provenance.Launch.Profile != "backend-coding" {
		t.Fatalf("Launch.Profile = %q，必须是 Agent Profile id（backend-coding）；"+
			"显示名只由前端按 id 翻译", provenance.Launch.Profile)
	}
	if provenance.Launch.Kind != "subagent" || provenance.Launch.ToolsPolicy != "readwrite" {
		t.Fatalf("执行面被改动了：%+v", provenance.Launch)
	}
}

func TestProvenanceFromLaunchEmptyParentsWritesNothing(t *testing.T) {
	if _, ok := provenanceFromLaunch(nil, "subagent", "backend-coding", "", "", "", ""); ok {
		t.Fatal("没有上级的会话不该写溯源（顶层会话不写空 parents）")
	}
}
