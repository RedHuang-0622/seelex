package sessiondapp

import (
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// sessiond_provenance_test.go —— B5：下级首次启动要落盘的溯源形状。

func TestProvenanceFromLaunch(t *testing.T) {
	if _, ok := provenanceFromLaunch(nil, "subagent", "", "", "", ""); ok {
		t.Fatal("没有上级的会话不该写溯源")
	}
	provenance, ok := provenanceFromLaunch([]string{" p2 ", "p1", "p2"}, "subagent", "reviewer", "readonly", "ws-1", "ephemeral")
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

// TestShouldWatchParent —— B5/D24：hub 拉起（带 --parents）的下级不盯父进程；
// 旧派工路径（无 --parents 的 subsession）与顶层会话的取舍逐字不变。
func TestShouldWatchParent(t *testing.T) {
	watcher := shared.RoleAssembly{WatchesParentProcess: true}
	plain := shared.RoleAssembly{WatchesParentProcess: false}
	if shouldWatchParent(watcher, nil) != true {
		t.Fatal("旧派工路径的 subsession 仍要盯父进程（强杀兜底）")
	}
	if shouldWatchParent(watcher, []string{"parent-1"}) != false {
		t.Fatal("hub 拉起的下级（带 --parents）不许盯父进程：父被淘汰时它必须继续跑")
	}
	if shouldWatchParent(watcher, []string{"  "}) != true {
		t.Fatal("空白 --parents 视为没有上级")
	}
	if shouldWatchParent(plain, nil) != false {
		t.Fatal("顶层会话不盯父进程")
	}
}
