package sessiondapp

import (
	"context"
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sessiond_dot_persona_test.go —— 同室多 Dot 人设切换宿主运行时的判据测试
//（v30 M2 尾巴，S02/S05/S06/S07 活体面）。

// TestHostDeliverCarriesDotContextIntoTurnCtx —— A1 结构化输入窄口（S02 前置）：
// host.deliver 投递的 HostInput.Dot（含 DotID/Mentions/SenderName/ChatSessionID/
// WakeDots）必须到达回合执行器 ctx——现状（接线前）turnContext 只透传
// clientMsgID 与附件，Dot 段在宿主链路上被丢弃，人设切换无从判定。
func TestHostDeliverCarriesDotContextIntoTurnCtx(t *testing.T) {
	host := &SessiondHost{opts: HostOptions{}}
	dot := &contracthub.DotTurnContext{
		DotID:         "dot-atlas",
		SenderName:    "Alice",
		ChatSessionID: "cs-group",
		WakeDots:      []string{"dot-atlas", "dot-vesper"},
	}
	ctx, err := host.turnContext(context.Background(), contracthub.HostDeliverParams{
		TurnID: "t1",
		Input:  contracthub.HostInput{Text: "@dot-atlas @dot-vesper 开工", Dot: dot},
	})
	if err != nil {
		t.Fatalf("turnContext: %v", err)
	}
	got := contracthub.TurnDotContextFromContext(ctx)
	if got == nil {
		t.Fatal("Dot 渠道上下文没有到达回合 ctx（宿主链路丢弃 Dot 段——A1 缺口）")
	}
	if got.ChatSessionID != "cs-group" || got.SenderName != "Alice" {
		t.Fatalf("Dot 段字段丢失: %+v", got)
	}
	if strings.Join(got.WakeDots, ",") != "dot-atlas,dot-vesper" {
		t.Fatalf("有序 wake 列表丢失（多 @ 串行接力的判定输入）: %+v", got.WakeDots)
	}
	// 非 Dot 回合（Dot 段缺席）：ctx 读侧必须返回 nil（旧行为逐字不变）。
	plain, err := host.turnContext(context.Background(), contracthub.HostDeliverParams{
		TurnID: "t2", Input: contracthub.HostInput{Text: "普通工程会话回合"},
	})
	if err != nil {
		t.Fatalf("turnContext(plain): %v", err)
	}
	if gotPlain := contracthub.TurnDotContextFromContext(plain); gotPlain != nil {
		t.Fatalf("非 Dot 回合不得注入 Dot 段: %+v", gotPlain)
	}
}
