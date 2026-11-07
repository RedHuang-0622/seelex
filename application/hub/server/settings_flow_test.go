package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	settingsowner "github.com/RedHuang-0622/seelex/application/hub/settings"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestSettingsDeltaGapTriggersSnapshotResync(t *testing.T) {
	h := newHarness(t)
	h.server.settings = settingsowner.New()
	const sessionID = "s-settings-resync"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
	})
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	methods := make(chan string, 2)
	go func() {
		for range 2 {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				methods <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			if err := frame.DecodeParams(&invoke); err != nil {
				methods <- "decode:" + err.Error()
				return
			}
			methods <- invoke.Method
			if invoke.Method == apphub.UnitMethodSettingsApply {
				_ = host.writer.WriteFrame(contracthub.NewErrorFrame(frame.ID, &contracthub.ProtocolError{
					Code:    LocalCodeReadFailed,
					Message: "settings version gap",
				}))
				continue
			}
			result, _ := contracthub.NewResultFrame(frame.ID, dto.SettingsSnapshot{Version: 1})
			_ = host.writer.WriteFrame(result)
		}
	}()

	if _, err := h.server.commitSettingsDelta(context.Background(), sessionID,
		dto.SettingsSession, sessionID, map[string]any{"effort": "high"}); err != nil {
		t.Fatalf("commit settings delta: %v", err)
	}
	for _, want := range []string{apphub.UnitMethodSettingsApply, apphub.UnitMethodSettingsSnapshot} {
		select {
		case got := <-methods:
			if got != want {
				t.Fatalf("host.invoke method = %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("did not receive %s", want)
		}
	}
}
