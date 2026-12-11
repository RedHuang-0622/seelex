package subagentview

// subagent_detail_vocabulary_test.go —— 详情页的**状态与身份口径**（缺陷 D8、D9）。
//
// ① D8：中断（interrupted）**不许折成失败**——中断的现场还在、可以重派，失败是
//    彻底没跑成。工作表那一格早就是独立的 interrupted 词，详情与树必须跟它对齐。
// ② D9：详情必须带**权威 role**（Agent Profile id，identicon 的稳定 seed）——
//    唯一来源是子代理树节点那一格，不另造第二份 role 判据。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// stubTreeEngine 是一份**只**实现详情用到的几个读面的引擎替身（其余方法由内嵌
// 接口兜底，用例不碰——调用未实现的方法会 panic，正好暴露"用例偷偷依赖了别的面"）。
type stubTreeEngine struct {
	contract.ChatEngine
	tree []dto.SubAgentTreeNode
}

func (s stubTreeEngine) SubAgentTree() []dto.SubAgentTreeNode { return s.tree }

func (s stubTreeEngine) NodeSessionConversation(string) ([]contract.EngineMessage, bool) {
	return nil, false
}

func (s stubTreeEngine) NodeContextSnapshot(string) (*dto.ContextSnapshot, bool) {
	return nil, false
}

func (s stubTreeEngine) NodeWorktreeInfoFor(string) (dto.NodeWorktreeInfo, bool) {
	return dto.NodeWorktreeInfo{}, false
}

// TestSubagentDetailKeepsInterruptedDistinctFromFailed 钉住详情这一格：
// interrupted 不许折成 failed。
func TestSubagentDetailKeepsInterruptedDistinctFromFailed(t *testing.T) {
	if got := nodeStatusFromSubagentStatus(dto.SubAgentInterrupted); got == model.NodeFailed {
		t.Fatal("interrupted 不许折成 failed（中断的现场还在、可以重派）")
	}
	if got := nodeStatusFromSubagentStatus(dto.SubAgentInterrupted); got != model.NodeInterrupted {
		t.Fatalf("树状态 interrupted → %v，期望 %v", got, model.NodeInterrupted)
	}
	if got := nodeStatusFromTaskStatus(dto.TaskInterrupted.String()); got != model.NodeInterrupted {
		t.Fatalf("任务表 interrupted → %v，期望 %v", got, model.NodeInterrupted)
	}
	if got := nodeStatusFromSubagentStatus(dto.SubAgentFailed); got != model.NodeFailed {
		t.Fatalf("failed → %v，期望 %v", got, model.NodeFailed)
	}
}

// TestSubagentDetailCarriesAuthoritativeRole 钉住详情必须带权威 role。
func TestSubagentDetailCarriesAuthoritativeRole(t *testing.T) {
	core := &state.Core{}
	core.Deps.Engine = stubTreeEngine{tree: []dto.SubAgentTreeNode{{
		ID: "sub-1", Goal: "核实提交", Role: "backend-coding",
		Status: dto.SubAgentRunning, SessionID: "sub-1",
	}}}
	c := NewCoordinator(Deps{
		Core: core,
		Limits: func() dto.ViewLimits {
			return dto.ViewLimits{PlanNodeEvents: 100, EvidenceChars: 800}
		},
	})

	detail, err := c.SubagentDetail("sub-1")
	if err != nil {
		t.Fatalf("树节点必须能打开详情: %v", err)
	}
	if detail.Role != "backend-coding" {
		t.Fatalf("详情 role = %q，期望 %q（唯一来源：子代理树节点）", detail.Role, "backend-coding")
	}
	// wire 上也要带着：副页面读的是 JSON，不是在进程内摸字段。
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	if !strings.Contains(string(raw), `"role":"backend-coding"`) {
		t.Fatalf("详情 wire 必须带 role: %s", raw)
	}
}
