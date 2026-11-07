package sessiondapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	settingsowner "github.com/RedHuang-0622/seelex/application/hub/settings"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

type recordingSubsessionReclaimer struct {
	main, target, reason string
}

func (reclaimer *recordingSubsessionReclaimer) ReclaimSubsession(_ context.Context, mainSessionID, targetSessionID, reason string) error {
	reclaimer.main, reclaimer.target, reclaimer.reason = mainSessionID, targetSessionID, reason
	return nil
}

func TestHubSessionResetterCallsHostReclaimRPC(t *testing.T) {
	stateDir := t.TempDir()
	pipePath := reclaimTestPipePath(t)
	listener, err := hubsrv.Listen(pipePath)
	if err != nil {
		t.Fatal(err)
	}
	reclaimer := &recordingSubsessionReclaimer{}
	now := time.Now().UTC()
	server, err := hubsrv.New(hubsrv.Options{
		Hub: contracthub.HubUPID{
			InstallID: hubwire.InstallID(stateDir), PID: os.Getpid(),
			StartedAt: now.Add(-time.Minute), BootID: "reclaim-test",
			ProtoVersion: contracthub.ProtoVersion,
		},
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		Listener: listener, SubsessionReclaimer: reclaimer,
		SessionResidency:   sessionunit.New(sessionunit.Options{Now: func() time.Time { return now }}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
		Settings:           settingsowner.New(),
		Now:                func() time.Time { return now },
		SweepInterval:      -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("hub server did not stop")
		}
	})

	client, err := dialHub(hostConnOptions{
		PipePath: pipePath, StateDir: stateDir, DriverID: "reclaim-test",
		DialTimeout: 5 * time.Second, CallTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	host := &SessiondHost{client: client}
	result, err := host.ReclaimSubsession(context.Background(), "main", "role", "team_close")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Reclaimed || result.SessionID != "role" ||
		reclaimer.main != "main" || reclaimer.target != "role" || reclaimer.reason != "team_close" {
		t.Fatalf("result=%+v call=%+v", result, reclaimer)
	}
}

func reclaimTestPipePath(t *testing.T) string {
	t.Helper()
	if os.PathSeparator == '\\' {
		return fmt.Sprintf(`\\.\pipe\seelex-reclaim-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), fmt.Sprintf("seelex-reclaim-%d.sock", time.Now().UnixNano()))
}
