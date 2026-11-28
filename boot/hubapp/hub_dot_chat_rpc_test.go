package hubapp

import (
	"context"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
)

// hub_dot_chat_rpc_test.go —— dot.chat.* 写面判据（S03/S08 的端口层）：
//   S03 —— 管辖权：owner 可删；member 收 guest_cannot_delete；非成员收
//           not_in_jurisdiction；invite 只有 owner/coordinator 能 manage；
//   S08 —— 传唤同对 Dot 确定性复用同一条 a2a 会话（历史可追溯）。

func newTestChatPort(t *testing.T, dataRoot string) *hubChatPort {
	t.Helper()
	return newHubChatPort(dataRoot)
}

func TestChatDeleteJurisdictionMatrix(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	chat := newTestChatPort(t, dataRoot)

	group, err := chat.Create(ctx, apphub.ChatCreateInput{
		Kind: "group", Title: "全链路群", OwnerDotID: "dot-owner",
		Members: []string{"dot-owner", "dot-member"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 非成员：not_in_jurisdiction。
	if err := chat.Delete(ctx, group.SessionID, "dot-outsider"); err == nil ||
		!strings.Contains(err.Error(), apphub.ChatRefusalNotInJurisdiction) {
		t.Fatalf("非成员删除应收 not_in_jurisdiction: %v", err)
	}
	// member：guest_cannot_delete。
	if err := chat.Delete(ctx, group.SessionID, "dot-member"); err == nil ||
		!strings.Contains(err.Error(), apphub.ChatRefusalGuestCannotDelete) {
		t.Fatalf("member 删除应收 guest_cannot_delete: %v", err)
	}
	// owner：删除成功且幂等面正确（再删不存在显式报错）。
	if err := chat.Delete(ctx, group.SessionID, "dot-owner"); err != nil {
		t.Fatalf("owner 删除应成功: %v", err)
	}
	if _, found, _ := chat.Get(ctx, group.SessionID); found {
		t.Fatal("删除后索引行必须移除")
	}
	if err := chat.Delete(ctx, group.SessionID, "dot-owner"); err == nil {
		t.Fatal("重复删除应显式报错（不存在）")
	}
}

func TestChatSummonDeterministicReuse(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	chat := newTestChatPort(t, dataRoot)

	first, err := chat.Summon(ctx, "dot-a", "dot-b", "咨询一下接口契约")
	if err != nil {
		t.Fatalf("summon: %v", err)
	}
	if first.Kind != "dot_a2a" || first.OwnerDotID != "dot-a" {
		t.Fatalf("a2a 会话形状不符：%+v", first)
	}
	// 反向同对：caller/target 顺序无关，复用同一条会话。
	second, err := chat.Summon(ctx, "dot-b", "dot-a", "")
	if err != nil {
		t.Fatalf("summon 反向: %v", err)
	}
	if second.SessionID != first.SessionID {
		t.Fatalf("同对 Dot 必须复用同一条 a2a 会话：%s vs %s", first.SessionID, second.SessionID)
	}
	// 不能传唤自己。
	if _, err := chat.Summon(ctx, "dot-a", "dot-a", "自言自语"); err == nil {
		t.Fatal("传唤自己应显式拒绝")
	}
}
