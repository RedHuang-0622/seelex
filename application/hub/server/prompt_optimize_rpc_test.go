package server

import (
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// prompt_optimize_rpc_test.go —— prompt.optimize 的板侧判据（v30 M4/D11）：
// 板是纯 host.invoke 隧道：参数非法在板侧就拒（不打宿主）；没有活宿主时
// 回 HOST_UNREACHABLE 并给出"先唤醒会话"的可执行建议——绝不静默返回空稿。
func TestPromptOptimizeValidatesAndRequiresLiveHost(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()

	// ① 未知目标词表：BAD_FRAME（词表封闭，判据在 dto）。
	unknown := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"session_id": "s-1", "target_kind": "role_prompt", "draft": "草稿",
	})
	if !unknown.Failed() || unknown.Error.Code != LocalCodeBadFrame {
		t.Fatalf("未知目标必须被板侧拒绝: %+v", unknown.Error)
	}

	// ② 缺 session_id：BAD_FRAME（板需要知道把 QuickChat 发到哪台宿主）。
	missing := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"target_kind": "user_composer", "draft": "草稿",
	})
	if !missing.Failed() || missing.Error.Code != LocalCodeBadFrame {
		t.Fatalf("缺 session_id 必须被拒: %+v", missing.Error)
	}

	// ③ 空草稿：BAD_FRAME。
	empty := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"session_id": "s-1", "target_kind": "user_composer", "draft": "   ",
	})
	if !empty.Failed() || empty.Error.Code != LocalCodeBadFrame {
		t.Fatalf("空草稿必须被拒: %+v", empty.Error)
	}

	// ④ 参数合法但没有活宿主：HOST_UNREACHABLE + 唤醒建议。
	unbound := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"session_id": "s-no-host", "target_kind": "user_composer", "draft": "把导出搞快一点",
	})
	if !unbound.Failed() || unbound.Error.Code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("无活宿主必须回 HOST_UNREACHABLE: %+v", unbound.Error)
	}
	if !strings.Contains(unbound.Error.Message+unbound.Error.Remedy, "宿主") {
		t.Fatalf("错误必须说清是宿主不可达: %+v", unbound.Error)
	}
}
