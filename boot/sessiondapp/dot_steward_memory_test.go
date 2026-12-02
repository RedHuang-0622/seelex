package sessiondapp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// dot_steward_memory_test.go —— D1 的判据（docs/arch/dots-v2-session-centric-im.md
// §3.2 D1）：Dot 回合的执行 ctx 必须注入 `WithDotConversation`，使 memory_* 落进
// `dots/<dot_id>/dots_memory/`（Dot 独占记忆），而不是报越权或误写项目目录。
//
// 事实源：backend/tool/memory/scope_dot.go 的判定链（Dot 对话 → 只允许 ScopeDot），
// 缺陷是 boot/sessiondapp 全仓零调用 WithDotConversation——判定函数在，注入面缺失。

// capturingTurnRunner 记下到达内层执行器的 ctx（注入面观测桩）。
type capturingTurnRunner struct{ ctx context.Context }

func (r *capturingTurnRunner) RunTurn(ctx context.Context, _, _, _ string, _ func(contracthub.HostEvent)) error {
	r.ctx = ctx
	return nil
}

func TestDotTurnInjectsDotMemoryScopeEndToEnd(t *testing.T) {
	// ① Dot master 回合执行器（Serve 按 wiring.Dot.ID 构造的同款形状）必须把
	//    Dot 对话标记放进回合 ctx。
	runner := &MasterTurnRunner{Inner: &capturingTurnRunner{}, DotID: "dot-1"}
	if err := runner.RunTurn(context.Background(), "s-dot-1", "t-1", "记一条事", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if runner.Inner.(*capturingTurnRunner).ctx == nil {
		t.Fatal("内层执行器未收到 ctx")
	}
	if dotID := toolmemory.DotIDFromContext(runner.Inner.(*capturingTurnRunner).ctx); dotID != "dot-1" {
		t.Fatalf("Dot 回合 ctx 未注入 Dot 对话标记（D1）：DotIDFromContext=%q", dotID)
	}

	// ② 端到端：带标记的 ctx 让记忆改动解析到 Dot 专属作用域并落进
	//    dots/<dot_id>/dots_memory/。
	dataRoot := t.TempDir()
	port := memoryToolPort{dataRoot: dataRoot}
	receipt, err := port.Apply(runner.Inner.(*capturingTurnRunner).ctx, storememory.Change{
		Scope:  storememory.ScopeDot,
		ID:     "fact-1",
		Action: "add",
		Title:  "用户偏好",
		Body:   "回复保持简短",
		Source: "dot-turn",
	})
	if err != nil {
		t.Fatalf("Dot 对话内的 memory_write 不应越权失败: %v", err)
	}
	wantLedger := filepath.ToSlash(filepath.Join(
		storememory.DotBaseDir(dataRoot, "dot-1"), storememory.DotDirName, storememory.LedgerFile))
	if !strings.HasSuffix(filepath.ToSlash(receipt.Ledger), wantLedger) {
		t.Fatalf("Dot 记忆落点不在 dots/<id>/dots_memory/（D1）：got=%s want 前缀=%s", receipt.Ledger, wantLedger)
	}
}

func TestDotTurnContextInjectsConversationAndRoleDot(t *testing.T) {
	ctx := dotTurnContext(context.Background(), "dot-e0c63ba0b2d1cf22", "s-dot-e0c63ba0b2d1cf22", nil, nil)
	if got := toolmemory.DotIDFromContext(ctx); got != "dot-e0c63ba0b2d1cf22" {
		t.Fatalf("DotIDFromContext=%q want dot-e0c63ba0b2d1cf22", got)
	}
	scope, ok := dto.SceneScopeFromContext(ctx)
	if !ok || scope.Role != dto.RoleDot || scope.SceneID != "dot:dot-e0c63ba0b2d1cf22" {
		t.Fatalf("SceneScope=%+v ok=%v want RoleDot", scope, ok)
	}
}

func TestFormatDotRoutingSummaryIncludesProjectMap(t *testing.T) {
	got := dto.FormatDotRoutingSummary("只管路由", []dto.ProjectRouteEntry{
		{WorkspaceID: "ws-feed", ProjectName: "seelex_feed", ResponsibilityNote: "消息流服务"},
	})
	if !strings.Contains(got, "seelex_feed (workspace_id=ws-feed): 消息流服务") {
		t.Fatalf("FormatDotRoutingSummary 缺少管辖工作区清单: %q", got)
	}
	if !strings.Contains(got, "只管路由") {
		t.Fatalf("FormatDotRoutingSummary 丢失总路由说明: %q", got)
	}
}
