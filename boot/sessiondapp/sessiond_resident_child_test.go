package sessiondapp

// sessiond_resident_child_test.go —— B5：hub 拉起的下级是**常驻**会话宿主。
//
// E6 / D16 的判据：同一个下级会话可以被多次 host.deliver，每次由它自己接着跑；
// 不存在"一进程一活"。这里打在宿主受理面（beginTurn）上：两轮先后投递都受理、
// 都跑完，且没有任何"跑完就退"的判定。

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// countingTurn 记录跑了多少轮，每轮立刻成功返回。
type countingTurn struct {
	runs atomic.Int64
}

func (turn *countingTurn) RunTurn(context.Context, string, string, string, func(contracthub.HostEvent)) error {
	turn.runs.Add(1)
	return nil
}

func TestResidentChildAcceptsTwoDeliveries(t *testing.T) {
	turn := &countingTurn{}
	host := &SessiondHost{
		opts: HostOptions{
			SessionID: "child-resident", Out: io.Discard, ErrOut: io.Discard,
			Now:  func() time.Time { return time.Now().UTC() },
			Turn: turn,
		},
		upid: contracthub.UPID{SessionID: "child-resident"},
		// 不拉传输：只钉受理面（事件发布走既有短路）。
		stale: true,
	}

	for index, turnID := range []string{"turn-1", "turn-2"} {
		done, accepted := host.beginTurn(contracthub.HostDeliverParams{
			TurnID: turnID, Input: contracthub.HostInput{Text: "继续"},
		})
		if !accepted {
			t.Fatalf("第 %d 次投递没被受理：常驻宿主必须接受多次 host.deliver", index+1)
		}
		select {
		case <-done:
			// 本用例把宿主标成 stale 来隔离"受理面"（事件发布走短路，返回
			// ErrLeaseRevoked）——那一格与常驻性无关，只看回合是否真的跑完。
		case <-time.After(5 * time.Second):
			t.Fatalf("第 %d 轮没有结束：常驻宿主的受理面不得卡住", index+1)
		}
	}
	if runs := turn.runs.Load(); runs != 2 {
		t.Fatalf("两轮投递应各跑一次，实跑 %d 次", runs)
	}
}
