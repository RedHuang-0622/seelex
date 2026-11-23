package hubapp

import (
	"context"
	"errors"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// hub_dot_sessions_test.go —— D2 / D3（docs/arch/dots-storage-jurisdiction.md §6）：
// 管辖权是结构性的：越权直接返回 not_in_jurisdiction / guest_cannot_delete，零审批卡。

func refusalCodeOf(err error) string {
	var refusal apphub.DotJurisdictionRefusal
	if errors.As(err, &refusal) && refusal != nil {
		return refusal.JurisdictionCode()
	}
	return ""
}

// TestDotCannotOperateForeignSession —— D2：无指针会话一律返回 not_in_jurisdiction，
// 绝不产生审批卡。
func TestDotCannotOperateForeignSession(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	registry := newHubDotRegistry(dataRoot, 0)
	pointers := newHubDotSessionPointers(dataRoot)

	dotA, err := registry.Create(ctx, dto.DotSpec{Name: "alpha"}, "")
	if err != nil {
		t.Fatalf("Create alpha: %v", err)
	}
	dotB, err := registry.Create(ctx, dto.DotSpec{Name: "beta"}, "")
	if err != nil {
		t.Fatalf("Create beta: %v", err)
	}

	// 1. 陌生会话（完全没有指针）：任何操作都返回 not_in_jurisdiction。
	for _, op := range []string{"continue", "end", "delete", "share", "revoke"} {
		_, err := pointers.Authorize(ctx, dotA.ID, "sess-foreign-unowned", op)
		if got := refusalCodeOf(err); got != contracthub.DotRefusalNotInJurisdiction {
			t.Fatalf("unowned session op=%s code=%q (err=%v), want %q",
				op, got, err, contracthub.DotRefusalNotInJurisdiction)
		}
	}

	// 2. 属于 dotA 的会话，未分享给 dotB：dotB 的 continue/end/share 返回 not_in_jurisdiction，
	//    delete 返回 guest_cannot_delete（绝不放行、绝不弹审批卡）。
	if _, err := pointers.Register(ctx, dotA.ID, "sess-owned-by-a", "ws-1"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for _, op := range []string{"continue", "end", "share", "revoke"} {
		_, err := pointers.Authorize(ctx, dotB.ID, "sess-owned-by-a", op)
		if got := refusalCodeOf(err); got != contracthub.DotRefusalNotInJurisdiction {
			t.Fatalf("foreign dotB op=%s code=%q (err=%v), want %q",
				op, got, err, contracthub.DotRefusalNotInJurisdiction)
		}
	}
	if _, err := pointers.Authorize(ctx, dotB.ID, "sess-owned-by-a", "delete"); refusalCodeOf(err) != contracthub.DotRefusalGuestCannotDelete {
		t.Fatalf("foreign dotB delete code=%q (err=%v), want %q",
			refusalCodeOf(err), err, contracthub.DotRefusalGuestCannotDelete)
	}
}

// TestSharedPointerGuestCanContinueButNotDelete —— D3：被分享的 guest 只能 continue / end，
// 不能 delete；revoke 后回到 not_in_jurisdiction；owner 可以 delete。
func TestSharedPointerGuestCanContinueButNotDelete(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	registry := newHubDotRegistry(dataRoot, 0)
	pointers := newHubDotSessionPointers(dataRoot)

	owner, err := registry.Create(ctx, dto.DotSpec{Name: "owner-dot"}, "")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := registry.Create(ctx, dto.DotSpec{Name: "guest-dot"}, "")
	if err != nil {
		t.Fatal(err)
	}

	ptr, err := pointers.Register(ctx, owner.ID, "sess-shared-1", "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if ptr.Role != "owner" {
		t.Fatalf("owner role = %q, want owner", ptr.Role)
	}

	// 尝试把 delete 分享出去：结构性拒绝。
	if _, err := pointers.Share(ctx, owner.ID, "sess-shared-1", guest.ID, []string{"continue", "delete"}); err == nil {
		t.Fatal("Share 不得允许授出 delete 权限")
	}

	// 正常分享 continue + end 给 guest。
	if _, err := pointers.Share(ctx, owner.ID, "sess-shared-1", guest.ID, []string{"continue", "end"}); err != nil {
		t.Fatalf("Share: %v", err)
	}

	// guest 列表里看得到该指针且 role=guest。
	guestList, err := pointers.List(ctx, guest.ID)
	if err != nil || len(guestList) != 1 || guestList[0].Role != "guest" {
		t.Fatalf("guest List = %+v err=%v, want 1 guest pointer", guestList, err)
	}

	// guest 可以 continue，不能 delete，不能再转手 share。
	if _, err := pointers.Authorize(ctx, guest.ID, "sess-shared-1", "continue"); err != nil {
		t.Fatalf("guest continue 应放行：%v", err)
	}
	if _, err := pointers.Authorize(ctx, guest.ID, "sess-shared-1", "delete"); refusalCodeOf(err) != contracthub.DotRefusalGuestCannotDelete {
		t.Fatalf("guest delete code=%q (err=%v), want %q",
			refusalCodeOf(err), err, contracthub.DotRefusalGuestCannotDelete)
	}
	if _, err := pointers.Share(ctx, guest.ID, "sess-shared-1", "dot-third", []string{"continue"}); refusalCodeOf(err) != contracthub.DotRefusalNotInJurisdiction {
		t.Fatalf("guest share code=%q (err=%v), want %q",
			refusalCodeOf(err), err, contracthub.DotRefusalNotInJurisdiction)
	}

	// guest 可以 end；end 之后不可再 continue。
	ended, err := pointers.End(ctx, guest.ID, "sess-shared-1")
	if err != nil || ended.State != "end" {
		t.Fatalf("guest End = %+v err=%v", ended, err)
	}
	if _, err := pointers.Authorize(ctx, guest.ID, "sess-shared-1", "continue"); refusalCodeOf(err) != contracthub.DotRefusalPointerNotActive {
		t.Fatalf("continue after end code=%q, want %q", refusalCodeOf(err), contracthub.DotRefusalPointerNotActive)
	}

	// owner 仍可 delete；guest 仍不可 delete。
	if _, err := pointers.Authorize(ctx, guest.ID, "sess-shared-1", "delete"); refusalCodeOf(err) != contracthub.DotRefusalGuestCannotDelete {
		t.Fatalf("guest delete after end code=%q, want %q", refusalCodeOf(err), contracthub.DotRefusalGuestCannotDelete)
	}
	if _, err := pointers.Authorize(ctx, owner.ID, "sess-shared-1", "delete"); err != nil {
		t.Fatalf("owner delete 应放行：%v", err)
	}

	// 另起一条会话测 Revoke：撤销后 guest 失去 continue 权限。
	if _, err := pointers.Register(ctx, owner.ID, "sess-shared-2", "ws-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := pointers.Share(ctx, owner.ID, "sess-shared-2", guest.ID, []string{"continue"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pointers.Revoke(ctx, owner.ID, "sess-shared-2", guest.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := pointers.Authorize(ctx, guest.ID, "sess-shared-2", "continue"); refusalCodeOf(err) != contracthub.DotRefusalNotInJurisdiction {
		t.Fatalf("continue after revoke code=%q, want %q", refusalCodeOf(err), contracthub.DotRefusalNotInJurisdiction)
	}
}

func TestHelloImplementedIncludesDotSessionMethods(t *testing.T) {
	implemented := hubsrv.ImplementedMethods()
	set := make(map[string]struct{}, len(implemented))
	for _, m := range implemented {
		set[m] = struct{}{}
	}
	for _, want := range []string{
		contracthub.MethodDotSessionList,
		contracthub.MethodDotSessionContinue,
		contracthub.MethodDotSessionEnd,
		contracthub.MethodDotSessionDelete,
		contracthub.MethodDotShare,
		contracthub.MethodDotRevoke,
	} {
		if _, ok := set[want]; !ok {
			t.Fatalf("hello.implemented 缺少 %s", want)
		}
	}
}
