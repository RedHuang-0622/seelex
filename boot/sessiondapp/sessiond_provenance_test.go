package sessiondapp

import (
	"reflect"
	"testing"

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
