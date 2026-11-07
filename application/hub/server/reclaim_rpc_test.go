package server

import (
	"context"
	"errors"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type recordingSubsessionReclaimer struct {
	main   string
	target string
	reason string
	err    error
}

func (reclaimer *recordingSubsessionReclaimer) ReclaimSubsession(_ context.Context, mainSessionID, targetSessionID, reason string) error {
	reclaimer.main, reclaimer.target, reclaimer.reason = mainSessionID, targetSessionID, reason
	return reclaimer.err
}

func TestHostSubsessionReclaimRPCValidatesAndDelegates(t *testing.T) {
	reclaimer := &recordingSubsessionReclaimer{}
	h := newHarnessWithOptions(t, Options{
		Index:               apphub.NewMemoryIndex(),
		Leases:              apphub.NewMemoryLeases(),
		SubsessionReclaimer: reclaimer,
	})
	client := h.dialAndHello()

	reply := client.mustRequest(contracthub.MethodHostSubsessionReclaim, contracthub.HostSubsessionReclaimParams{
		MainSessionID: "main", SessionID: "role", Reason: "team_close",
	})
	var result contracthub.HostSubsessionReclaimResult
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatal(err)
	}
	if !result.Reclaimed || result.SessionID != "role" ||
		reclaimer.main != "main" || reclaimer.target != "role" || reclaimer.reason != "team_close" {
		t.Fatalf("reclaim result=%+v call=%+v", result, reclaimer)
	}

	if failed := client.request(contracthub.MethodHostSubsessionReclaim, map[string]any{
		"main_session_id": "same", "session_id": "same",
	}); !failed.Failed() || failed.Error.Code != LocalCodeBadFrame {
		t.Fatalf("self reclaim reply = %+v", failed)
	}
}

func TestHostSubsessionReclaimRPCMissingPortIsExplicit(t *testing.T) {
	h := newHarness(t)
	client := h.dialAndHello()
	reply := client.request(contracthub.MethodHostSubsessionReclaim, contracthub.HostSubsessionReclaimParams{
		MainSessionID: "main", SessionID: "role",
	})
	if !reply.Failed() || reply.Error.Code != contracthub.ErrCodeCapabilityMissing {
		t.Fatalf("missing reclaimer reply = %+v", reply)
	}

	reclaimer := &recordingSubsessionReclaimer{err: errors.New("disk unavailable")}
	h2 := newHarnessWithOptions(t, Options{
		Index:               apphub.NewMemoryIndex(),
		Leases:              apphub.NewMemoryLeases(),
		SubsessionReclaimer: reclaimer,
	})
	reply = h2.dialAndHello().request(contracthub.MethodHostSubsessionReclaim, contracthub.HostSubsessionReclaimParams{
		MainSessionID: "main", SessionID: "role",
	})
	if !reply.Failed() || reply.Error.Code != LocalCodeReclaimFailed {
		t.Fatalf("failed reclaim reply = %+v", reply)
	}
}
