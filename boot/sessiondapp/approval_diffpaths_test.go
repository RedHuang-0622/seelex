package sessiondapp

import (
	"context"
	"strings"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// approvalDiffPaths 的判据（HITL H1 的路径来源）：从工具参数里认出文件路径，
// 只出形状合法的、去重、有界；认不出就返回 nil（卡片不显示空白的 diff 区）。

func TestApprovalDiffPathsReadsCommonKeys(t *testing.T) {
	cases := []struct {
		name    string
		args    string
		want    []string
		wantNil bool
	}{
		{name: "write_file", args: `{"path":"src/main.go","content":"x"}`, want: []string{"src/main.go"}},
		{name: "snake case", args: `{"file_path":"docs/arch/hitl.md"}`, want: []string{"docs/arch/hitl.md"}},
		{name: "camel case", args: `{"filePath":"gui/bridge.go"}`, want: []string{"gui/bridge.go"}},
		{
			name: "list of strings",
			args: `{"paths":["a.go","b.go"]}`,
			want: []string{"a.go", "b.go"},
		},
		{
			name: "list of objects",
			args: `{"files":[{"path":"a.go"},{"path":"b.go"}]}`,
			want: []string{"a.go", "b.go"},
		},
		{name: "duplicate collapses", args: `{"path":"a.go","file_path":"a.go"}`, want: []string{"a.go"}},
		{name: "no path", args: `{"query":"select 1"}`, wantNil: true},
		{name: "not json", args: `not-json`, wantNil: true},
		{name: "empty args", args: ``, wantNil: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := approvalDiffPaths(testCase.args)
			if testCase.wantNil {
				if got != nil {
					t.Fatalf("want nil, got %+v", got)
				}
				return
			}
			if len(got) != len(testCase.want) {
				t.Fatalf("got %+v, want %+v", got, testCase.want)
			}
			for index, want := range testCase.want {
				if got[index] != want {
					t.Fatalf("got %+v, want %+v", got, testCase.want)
				}
			}
		})
	}
}

func TestApprovalDiffPathsRejectsNonWorkspaceShapes(t *testing.T) {
	// 绝对路径、逃逸根、URL 与超长串都不是"工作区相对路径"：认成路径只会让卡片去
	// 给一条不存在的改动找 diff（可见性判断不在这里做，但形状判断必须有）。
	args := `{"paths":[
		"/etc/passwd",
		"../outside.txt",
		"https://example.com/a.go",
		"C:\\Windows\\win.ini",
		"` + strings.Repeat("x", 600) + `",
		"keep.txt"
	]}`
	got := approvalDiffPaths(args)
	if len(got) != 1 || got[0] != "keep.txt" {
		t.Fatalf("only the workspace-relative path may survive, got %+v", got)
	}
}

func TestApprovalDiffPathsCapsTargets(t *testing.T) {
	payload := `{"paths":[`
	items := make([]string, 0, dto.DiffMaxTargets+5)
	for index := 0; index < dto.DiffMaxTargets+5; index++ {
		items = append(items, `"f`+strings.Repeat("x", index+1)+`.go"`)
	}
	payload += strings.Join(items, ",") + `]}`
	got := approvalDiffPaths(payload)
	if len(got) != dto.DiffMaxTargets {
		t.Fatalf("paths = %d, want the %d cap", len(got), dto.DiffMaxTargets)
	}
}

// TestPermissionBridgeCarriesDiffPaths 验证桥接真的把路径带进审批请求：
// 没有这一跳，前端审批卡拿不到任何路径，"卡片上直接看 diff"就是空话。
func TestPermissionBridgeCarriesDiffPaths(t *testing.T) {
	broker := &diffPathRecordingBroker{}
	handler := NewPermissionBridge(broker)
	request := &toolspermission.ApprovalContext{
		Context: context.Background(),
		Request: toolspermission.ApprovalRequest{
			ID:        "appr-1",
			ToolName:  "write_file",
			Arguments: `{"path":"src/main.go"}`,
			Preview:   `write_file({"path":"src/main.go"})`,
			Risk:      "medium",
		},
	}
	if _, err := handler(request); err != nil {
		t.Fatalf("approval handler: %v", err)
	}
	if len(broker.seen.DiffPaths) != 1 || broker.seen.DiffPaths[0] != "src/main.go" {
		t.Fatalf("DiffPaths must reach the approval request, got %+v", broker.seen.DiffPaths)
	}
}

// diffPathRecordingBroker 只记录最近一次审批请求的桩：本测试关心的是"路径有没有
// 从工具参数走到审批请求"，不是 broker 的其余行为（那些各有自己的判据）。
type diffPathRecordingBroker struct {
	seen application.ApprovalRequest
}

func (broker *diffPathRecordingBroker) SetObserver(func(string, string, *model.Interaction)) {}
func (broker *diffPathRecordingBroker) SetPermissionAutoApproval(bool)                       {}
func (broker *diffPathRecordingBroker) SetPermissionAutoApprovalFor(string, bool)            {}

func (broker *diffPathRecordingBroker) Request(_ context.Context, request application.ApprovalRequest) (application.ApprovalDecision, error) {
	broker.seen = request
	return application.ApprovalDecision{OptionID: "deny"}, nil
}

func (broker *diffPathRecordingBroker) Resolve(string, application.ApprovalDecision) error {
	return nil
}
func (broker *diffPathRecordingBroker) ResolveAll(application.ApprovalDecision) int { return 0 }
func (broker *diffPathRecordingBroker) ResolveAllFor(string, application.ApprovalDecision) int {
	return 0
}
func (broker *diffPathRecordingBroker) Pending() []contract.PendingApproval         { return nil }
func (broker *diffPathRecordingBroker) PendingBySession(string) []model.Interaction { return nil }
func (broker *diffPathRecordingBroker) Shutdown()                                   {}
