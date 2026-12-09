package table

import (
	"testing"

	"github.com/RedHuang-0622/seelex/backend/tool/task"
	"github.com/RedHuang-0622/seelex/contract/dto"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

// 端到端：同一条子代理在 subagent_tree 与 work_table 两处必须显示同一个角色名。
// 前端头像用 Role 当 identicon seed，两边读到的值不一致就是"同一条子代理两张脸"。
//
// 链路（每一跳都是生产代码，不是用例自己拼的）：
// 树节点 DTO（dto.SubAgentTreeNode.Role）
//
//	→ syncSubagentTask 的 spec 构造（subagentTaskSpecFor）
//	→ task 注册表的 spec→record 转换（backend/tool/task 的 Add）
//	→ 工作表格行投影（WorkItemForRecord → kernel/worktable.TaskRecordToWorkItem）。
func TestSubagentRoleTravelsFromTreeNodeToWorkTableRow(t *testing.T) {
	node := dto.SubAgentTreeNode{
		ID: "n1", Goal: "review", Status: dto.SubAgentQueued, Role: "code-reviewer",
	}

	spec := subagentTaskSpecFor(node, "")
	if spec.Role != node.Role {
		t.Fatalf("TaskSpec.Role = %q, want %q（sync 路径必须带上树节点的角色名）", spec.Role, node.Role)
	}

	registry := task.NewTaskRegistry()
	t.Cleanup(func() { registry.Close() })
	record, created, err := registry.Add(spec)
	if err != nil || !created {
		t.Fatalf("registry add: created=%v err=%v", created, err)
	}
	if record.Role != node.Role {
		t.Fatalf("TaskRecord.Role = %q, want %q（注册表转换必须透传 Role）", record.Role, node.Role)
	}

	row := WorkItemForRecord(record, nil, worktable.Limits{})
	if row.Role != node.Role {
		t.Fatalf("WorkItem.Role = %q, want %q（表格行必须与树同 seed）", row.Role, node.Role)
	}
}
