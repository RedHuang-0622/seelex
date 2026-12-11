package pointer_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/store/dot"
	"github.com/RedHuang-0622/seelex/store/internal/layout"
	"github.com/RedHuang-0622/seelex/store/pointer"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// consistency_test.go —— 跨实现一致性（AGENTS §8.6；plan §4.4 B2-2）：
// 同一份指针输入分别经 **Dot 会话指针语义**（store/dot 的追加式账本）与
// **会话拓扑表语义**（store/sessiontopology 的指针行）跑判定链，结论必须相同。
//
// 两侧各自用自己的落盘形态到达同一个指针状态，再各自调唯一判定链
// pointer.AuthorizePointerOp——这里比对的是拒绝码，不是错误文本。

// consistencyInput 是一份与持有方无关的指针输入。
type consistencyInput struct {
	name   string
	owner  string
	guest  string
	grants []string
	ended  bool
}

var consistencyInputs = []consistencyInput{
	{name: "owner 独占", owner: "owner-a"},
	{name: "owner 加 continue 授权", owner: "owner-a", guest: "guest-b", grants: []string{pointer.GrantContinue}},
	{name: "owner 加 end 授权", owner: "owner-a", guest: "guest-b", grants: []string{pointer.GrantEnd}},
	{name: "已结束的指针", owner: "owner-a", ended: true},
	{name: "已结束且带授权", owner: "owner-a", guest: "guest-b", grants: []string{pointer.GrantContinue, pointer.GrantEnd}, ended: true},
}

// dotPointer 走 Dot 指针语义：按输入在追加式账本上真实执行 Register / Share / End，
// 返回反查出来的指针行（账本折叠后的最新记录）。
func dotPointer(t *testing.T, input consistencyInput) pointer.Pointer {
	t.Helper()
	dataRoot := filepath.Join(t.TempDir(), "dots")
	const sessionID = "sess-1"
	store := dot.NewPointerStore()
	if _, _, err := store.Register(dataRoot, sessionID, "ws-1", input.owner); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if input.granted() {
		if _, err := store.Share(dataRoot, input.owner, sessionID, input.guest, input.grants); err != nil {
			t.Fatalf("Share: %v", err)
		}
	}
	if input.ended {
		if _, err := store.End(dataRoot, input.owner, sessionID); err != nil {
			t.Fatalf("End: %v", err)
		}
	}
	folded, ok, err := store.FindBySession(dataRoot, sessionID)
	if err != nil || !ok {
		t.Fatalf("FindBySession: ok=%v err=%v", ok, err)
	}
	return folded
}

// sessionPointer 走会话指针语义：同一份输入写成上级拓扑表里的指针行并落盘，
// 返回读回的拓扑表（会话侧进入判定链的入口挂在它上面）。
func sessionPointer(t *testing.T, input consistencyInput) sessiontopology.Topology {
	t.Helper()
	scope := layout.Scope{ProjectID: "proj-1", SessionID: "parent-1"}
	store := sessiontopology.New(layout.New(t.TempDir()), func(string) (string, bool) { return scope.ProjectID, true })
	grants := map[string][]string{}
	if input.granted() {
		grants[input.guest] = input.grants
	}
	state := pointer.PointerStateActive
	if input.ended {
		state = pointer.PointerStateEnd
	}
	topology := sessiontopology.Topology{Rows: []sessiontopology.Row{{
		Pointer: pointer.Pointer{
			ID: "ptr-1", SessionID: "child-1", Owner: input.owner, Grants: grants, State: state,
		},
	}}}
	if err := store.Write(context.Background(), scope, topology); err != nil {
		t.Fatalf("Write: %v", err)
	}
	stored, err := store.Read(scope)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return stored
}

func (input consistencyInput) granted() bool { return len(input.grants) > 0 }

// TestDotAndSessionPointersReachTheSameVerdict 逐格比对两种持有方语义下的判定链结论。
func TestDotAndSessionPointersReachTheSameVerdict(t *testing.T) {
	callers := []string{"", "owner-a", "guest-b", "stranger-c"}
	ops := []string{
		pointer.PointerOpStart, pointer.PointerOpContinue, pointer.PointerOpEnd,
		pointer.PointerOpDelete, pointer.PointerOpShare, pointer.PointerOpRevoke, "unknown-op",
	}
	cells := 0
	for _, input := range consistencyInputs {
		dotRow := dotPointer(t, input)
		sessionTable := sessionPointer(t, input)
		for _, caller := range callers {
			for _, op := range ops {
				dotCode := pointer.JurisdictionCodeOf(pointer.AuthorizePointerOp(caller, &dotRow, op))
				sessionCode := pointer.JurisdictionCodeOf(sessionTable.Authorize(caller, "child-1", op))
				cells++
				if dotCode != sessionCode {
					t.Errorf("判定链结论漂移（输入 %q，caller=%q，op=%q）：Dot=%q 会话=%q",
						input.name, caller, op, dotCode, sessionCode)
				}
			}
		}
	}
	if want := len(consistencyInputs) * len(callers) * len(ops); cells != want {
		t.Fatalf("比对格数 = %d，want %d", cells, want)
	}
	t.Logf("比对 %d 格，结论全部一致", cells)
}

// TestSessionPointerAuthorizeUsesTheKernelRefusals 钉住会话侧入口不另造拒绝：
// 无指针与越权都返回指针核的 *JurisdictionError 及其拒绝码。
func TestSessionPointerAuthorizeUsesTheKernelRefusals(t *testing.T) {
	topology := sessiontopology.Topology{Rows: []sessiontopology.Row{{
		Pointer: pointer.Pointer{ID: "ptr-1", SessionID: "child-1", Owner: "parent-1", State: pointer.PointerStateActive},
	}}}
	err := topology.Authorize("stranger", "child-1", pointer.PointerOpStart)
	var refusal *pointer.JurisdictionError
	if !errors.As(err, &refusal) || refusal.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("越权 = %v，want 指针核的 not_in_jurisdiction", err)
	}
	err = topology.Authorize("parent-1", "no-such-child", pointer.PointerOpStart)
	if !errors.As(err, &refusal) || refusal.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("无指针 = %v，want 指针核的 not_in_jurisdiction", err)
	}
	if err := topology.Authorize("parent-1", "child-1", pointer.PointerOpContinue); err != nil {
		t.Fatalf("owner 续跑应放行：%v", err)
	}
}
