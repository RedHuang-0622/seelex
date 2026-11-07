package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type activationLauncher func(context.Context, apphub.LaunchRequest) error

func (launch activationLauncher) Launch(ctx context.Context, request apphub.LaunchRequest) error {
	return launch(ctx, request)
}

func TestSessionSnapshotWakesDormantSessiondBeforeReading(t *testing.T) {
	const sessionID = "s-hot-load"
	index := apphub.NewMemoryIndex()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }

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
			if frame.DecodeParams(&invoke) != nil || invoke.Method != apphub.UnitMethodSessionSnapshot {
				return
			}
			result, err := contracthub.NewResultFrame(frame.ID, apphub.SessionContent{
				SessionID: sessionID, Limit: 10,
				Rows: []contracthub.ConversationRow{{RowSeq: 7, Role: "assistant", Content: "from sessiond"}},
			})
			if err == nil {
				_ = host.writer.WriteFrame(result)
			}
		}()
		return nil
	})
	h = newHarnessWithOptions(t, Options{
		Index: index, Leases: leases, Launcher: launcher,
		WakeTimeout: 2 * time.Second, Now: func() time.Time { return fixedNow },
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateDormant,
	})

	content, err := h.server.sessionReads().Snapshot(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(content.Rows) != 1 || content.Rows[0].Content != "from sessiond" {
		t.Fatalf("snapshot content = %+v", content)
	}
	select {
	case request := <-launched:
		if request.SessionID != sessionID || request.Reason != "host.invoke:"+apphub.UnitMethodSessionSnapshot {
			t.Fatalf("launch request = %+v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("dormant sessiond was not launched before the read")
	}
}
