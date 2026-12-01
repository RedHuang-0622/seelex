package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// prompt_optimize_heal_test.go —— 冷启动后 Dot master 缺索引行时的优化判据。
//
// 现场（GUI QA 2026-12-02）：Dot 处于 bound，但它的 master 会话从未落过转录，
// hub 冷启动的索引重建（sessions-json 扫描）看不见它 → 索引缺行。此时在运维卡
// 点「优化提示词」，prompt.optimize 报 HOST_UNREACHABLE「hub: session not found」。
// 正确判据：bound ⇔ master（store/dot 不变式）是权威事实，索引行只是派生读数；
// 已绑定 Dot 的 master 缺行时必须按绑定幂等补建并唤醒宿主，不得把"索引缺行"
// 伪装成"宿主不可达"。
func TestPromptOptimizeHealsBoundDotMasterIndex(t *testing.T) {
	const dotID = "dot-e0c63ba0b2d1cf22"
	const sessionID = "s-" + dotID
	index := apphub.NewMemoryIndex()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }

	reg := &stubBoundDotRegistry{view: dto.DotView{
		ID:     dotID,
		Name:   "test",
		Status: "bound",
		MasterSessionRef: &dto.ConversationSessionRef{
			Kind:      dto.ConversationMain,
			SessionID: sessionID,
		},
	}}

	launched := make(chan apphub.LaunchRequest, 1)
	var h *harness
	launcher := activationLauncher(func(_ context.Context, request apphub.LaunchRequest) error {
		launched <- request
		go func() {
			host := h.dialAndHello()
			mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))
			frame, err := host.next(5 * time.Second)
			if err != nil {
				return
			}
			var invoke contracthub.HostInvokeParams
			if frame.DecodeParams(&invoke) != nil || invoke.Method != apphub.UnitMethodPromptOptimize {
				return
			}
			result, err := contracthub.NewResultFrame(frame.ID, contracthub.PromptOptimizeResult{
				Original:  "你是 一个用来测试dot功能是否可用的dot",
				Optimized: "你是一个用于验证 Dot 功能的测试 Dot。",
				Rationale: "补全目标与边界",
			})
			if err == nil {
				_ = host.writer.WriteFrame(result)
			}
		}()
		return nil
	})

	h = newHarnessWithOptions(t, Options{
		Index: index, Leases: leases, Dots: reg, Launcher: launcher,
		WakeTimeout: 2 * time.Second,
	})
	// 前置条件：模拟冷启动索引重建没有这行（Dot 从未落过转录）。
	if _, err := index.Get(context.Background(), sessionID); err == nil {
		t.Fatal("前置条件错误：索引里不应已有该会话")
	}

	c := h.dialAndHello()
	resp := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"session_id":  sessionID,
		"target_kind": "dot_system",
		"draft":       "你是 一个用来测试dot功能是否可用的dot",
	})
	if resp.Failed() {
		t.Fatalf("已绑定 Dot 的 master 缺索引行时必须补行并唤醒宿主，不得拒绝: %+v", resp.Error)
	}
	result := decodeResult[contracthub.PromptOptimizeResult](t, resp)
	if result.Optimized != "你是一个用于验证 Dot 功能的测试 Dot。" {
		t.Fatalf("优化稿 = %q", result.Optimized)
	}
	if _, err := index.Get(context.Background(), sessionID); err != nil {
		t.Fatalf("master 会话的索引行应已按绑定补建: %v", err)
	}
	select {
	case request := <-launched:
		if request.SessionID != sessionID {
			t.Fatalf("唤醒的会话 = %q，want %q", request.SessionID, sessionID)
		}
	case <-time.After(time.Second):
		t.Fatal("缺索引行时没有触发 Wake（宿主没有被拉起）")
	}
}

// TestPromptOptimizeUnknownSessionIsSessionNotFound —— 真不存在的会话必须回
// SESSION_NOT_FOUND（不是 HOST_UNREACHABLE）：错把"查无此会话"说成"宿主不可达"
// 会把排查引向进程方向，而会话 ID 写错/索引缺失才是现场事实。
func TestPromptOptimizeUnknownSessionIsSessionNotFound(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	resp := c.request(contracthub.MethodPromptOptimize, map[string]any{
		"session_id": "s-does-not-exist", "target_kind": "user_composer", "draft": "把导出搞快一点",
	})
	if !resp.Failed() || resp.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("未知会话必须回 SESSION_NOT_FOUND: %+v", resp.Error)
	}
	if resp.Error.Remedy == "" {
		t.Fatal("SESSION_NOT_FOUND 必须给可执行的排查建议")
	}
}
