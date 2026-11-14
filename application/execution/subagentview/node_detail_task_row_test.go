package subagentview

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// TestSubagentDetailServesTaskRow 钉住工作表格 task 行的详情数据面。
//
// 回归背景（2026-11-14 现场）：未绑定会话里 task_add 登记了 `task:1`，用户点开
// 详情看到红字 INVOKE_FAILED: `subagent detail: node "task:1" has no conversation`。
// task 行本来就没有会话，这不是读失败；旧判据只把 kind=subagent 当工作行，
// 于是三条查找全落空，末尾用“没有会话”表达“不是会话节点”。
//
// 正确口径：工作行按**节点身份**命中（任意 kind），Goal/状态/归属/打点由它回填，
// 有没有会话由 conversation 判据单独表达（空 = 该节点没有会话记录）。
func TestSubagentDetailServesTaskRow(t *testing.T) {
	core := &state.Core{}
	core.Snapshot.Runtime.WorkTable = []model.WorkItem{
		{
			ID:        "task:1",
			Kind:      "task",
			Phase:     "task",
			Task:      "probe: teamwork scope check",
			Status:    "pending",
			SessionID: "s-8972c25239ec5864",
			Assignee:  "main:s-8972c25239ec5864",
			Elapsed:   "—",
		},
	}
	c := NewCoordinator(Deps{
		Core: core,
		Limits: func() dto.ViewLimits {
			return dto.ViewLimits{PlanNodeEvents: 100, EvidenceChars: 800}
		},
	})

	detail, err := c.SubagentDetail("task:1")
	if err != nil {
		t.Fatalf("task 行必须能打开详情，不能用“没有会话”报错: %v", err)
	}
	if detail == nil {
		t.Fatal("详情不能为 nil")
	}
	if detail.Goal != "probe: teamwork scope check" {
		t.Fatalf("Goal 必须由工作行回填: %q", detail.Goal)
	}
	if detail.Status != model.NodePending {
		t.Fatalf("状态映射 = %v, want pending", detail.Status)
	}
	if detail.Assignee != "main:s-8972c25239ec5864" {
		t.Fatalf("Assignee 必须由工作行回填: %q", detail.Assignee)
	}
	if len(detail.Conversation) != 0 {
		t.Fatalf("task 行没有会话记录，conversation 必须为空: %+v", detail.Conversation)
	}
}

// TestSubagentDetailUnknownNodeStillFails 钉住边界：三条查找全落空（没有工作行、
// 没有树节点、没有会话）时仍返回错误——不能让“任意 id”都变成可打开的空详情。
func TestSubagentDetailUnknownNodeStillFails(t *testing.T) {
	core := &state.Core{}
	c := NewCoordinator(Deps{
		Core: core,
		Limits: func() dto.ViewLimits {
			return dto.ViewLimits{PlanNodeEvents: 100, EvidenceChars: 800}
		},
	})
	if _, err := c.SubagentDetail("task:999"); err == nil {
		t.Fatal("完全查不到的节点必须返回错误")
	}
}
