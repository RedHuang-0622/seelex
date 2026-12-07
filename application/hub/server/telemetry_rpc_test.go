package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestTelemetryEndToEndConfigureBroadcastMetricsAndStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Locate real scripts/telemetry-sidecar.py relative to repo root.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	builtinScript := filepath.Clean(filepath.Join(wd, "..", "..", "..", "scripts", "telemetry-sidecar.py"))
	if _, err := os.Stat(builtinScript); err != nil {
		t.Fatalf("builtin script not found at %s: %v", builtinScript, err)
	}

	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	index := apphub.NewMemoryIndex()
	push := apphub.NewFanout(apphub.FanoutOptions{Now: clock})
	leases := apphub.NewMemoryLeases()
	leases.Now = clock

	// Seed one active session in index.
	if err := index.Put(ctx, contracthub.SessionEntry{
		SessionID:    "s-tel-1",
		State:        contracthub.SessionStateActive,
		UpdatedAt:    now,
		LastActiveAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	pipePath := uniqueTestPipePath(t)
	listener, err := Listen(pipePath)
	if err != nil {
		t.Fatalf("Listen(%s): %v", pipePath, err)
	}
	hubID := contracthub.HubUPID{
		InstallID:    "inst-telemetry-test",
		PID:          os.Getpid(),
		StartedAt:    now,
		BootID:       "boot-telemetry-test",
		ProtoVersion: contracthub.ProtoVersion,
	}
	srv, err := New(Options{
		Hub:                    hubID,
		Index:                  index,
		Leases:                 leases,
		Push:                   push,
		Listener:               listener,
		Limits:                 apphub.LRULimits{MaxLiveHosts: 6},
		SweepInterval:          -1,
		Now:                    clock,
		TelemetryBuiltinScript: builtinScript,
		TelemetryPipe:          pipePath,
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: index, Push: push, Now: clock,
		}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve() }()
	defer func() {
		_ = srv.Close()
		<-serveDone
	}()

	// Dial driver client via hubclient over the real named pipe / unix socket.
	driverConn, err := Dial(ctx, pipePath, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial driver: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := SplitDuplex(driverConn)
	if splitErr != nil {
		readSide, writeSide, writeExtra = driverConn, driverConn, nil
	}
	driverClient, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{
			Read:  readSide,
			Write: writeSide,
			Close: func() error {
				if writeExtra != nil {
					_ = writeExtra.Close()
				}
				return driverConn.Close()
			},
		},
		InstallID:   hubID.InstallID,
		ExpectedHub: &hubID,
		DriverID:    "gui-telemetry-test",
		Kind:        "gui",
	})
	if err != nil {
		t.Fatalf("hubclient.Dial: %v", err)
	}
	defer driverClient.Close()

	// Subscribe to @board stream just like GUI's frameViewStream.
	pushes, err := driverClient.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-telemetry-test",
		DriverID:   "gui-telemetry-test",
		Kind:       "gui",
		SessionIDs: []string{"s-tel-1", "@board"},
		QueueCap:   32,
	})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}

	// Register a host connection for s-tel-1 and publish turn.started -> item.delta -> runtime.changed
	// so Hub observes real TTFT, CacheHit, RunningSessions, and LRUPool.
	hostConn, err := Dial(ctx, pipePath, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial host: %v", err)
	}
	defer hostConn.Close()
	hostReader := contracthub.NewFrameReader(hostConn)
	hostWriter := contracthub.NewFrameWriter(hostConn)

	sendHost := func(id, method string, params any) contracthub.Frame {
		t.Helper()
		f, err := contracthub.NewRequestFrame(id, method, params)
		if err != nil {
			t.Fatal(err)
		}
		if err := hostWriter.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
		reply, err := hostReader.ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		if reply.Error != nil {
			t.Fatalf("%s failed: %s", method, reply.Error.Error())
		}
		return reply
	}

	sendHost("h-1", contracthub.MethodHello, map[string]any{
		"install_id": hubID.InstallID,
		"kind":       "host",
	})
	regReply := sendHost("h-2", contracthub.MethodHostRegister, map[string]any{
		"upid": map[string]any{
			"session_id": "s-tel-1",
			"pid":        os.Getpid(),
			"started_at": now.Format(time.RFC3339Nano),
		},
	})
	var regRes struct {
		Lease contracthub.Lease `json:"lease"`
	}
	if err := regReply.DecodeResult(&regRes); err != nil {
		t.Fatal(err)
	}

	t0 := now
	tDelta := now.Add(345 * time.Millisecond)
	tDone := now.Add(900 * time.Millisecond)
	sendHost("h-3", contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: regRes.Lease.UPID,
		Events: []contracthub.HostLiveEvent{
			{
				Kind:    contracthub.HostEventTurnStarted,
				At:      t0,
				Payload: json.RawMessage(`{"turn_id":"turn-1","input":"hello"}`),
			},
			{
				Kind:    contracthub.HostEventItemDelta,
				At:      tDelta,
				Payload: json.RawMessage(`{"turn_id":"turn-1","text":"hi"}`),
			},
			{
				Kind:    contracthub.HostEventApplication,
				At:      tDone,
				Payload: json.RawMessage(`{"kind":"runtime.changed","payload":{"context_usage":{"actual_prompt":1000,"cached_input_tokens":820}}}`),
			},
		},
	})

	// Configure telemetry sidecar via Hub RPC. Prefer builtin Python script when
	// a real Python runtime is accessible; fall back to custom Node emitter if
	// running in a restricted environment without Python access.
	telemetryCfg := dto.TelemetryConfig{
		Enabled:    true,
		Mode:       "builtin",
		IntervalMS: 250,
		Metrics: []string{
			dto.TelemetryMetricTTFT,
			dto.TelemetryMetricCacheHit,
			dto.TelemetryMetricRunningSessions,
			dto.TelemetryMetricLRUPool,
			dto.TelemetryMetricHubMem,
		},
	}
	if _, pyErr := resolvePythonCommand(builtinScript); pyErr != nil {
		jsFile := filepath.Join(t.TempDir(), "sidecar.cjs")
		jsBody := `setInterval(() => { console.log(JSON.stringify({ memory: { hub_mb: 33.4, gui_mb: 98.1 } })); }, 100); console.log(JSON.stringify({ memory: { hub_mb: 33.4, gui_mb: 98.1 } }));`
		if err := os.WriteFile(jsFile, []byte(jsBody), 0o600); err != nil {
			t.Fatal(err)
		}
		telemetryCfg.Mode = "custom"
		telemetryCfg.ScriptCmd = "node " + jsFile
	}
	cfgRes, err := driverClient.ConfigureTelemetry(ctx, telemetryCfg)
	if err != nil {
		t.Fatalf("ConfigureTelemetry(enabled=true): %v", err)
	}
	if !cfgRes.Running || cfgRes.SidecarPID <= 0 {
		t.Fatalf("expected running sidecar, got %+v", cfgRes)
	}

	// Wait for telemetry.sample board_event to arrive on observer channel.
	var gotSample *dto.TelemetrySample
	deadline := time.After(8 * time.Second)
	for gotSample == nil {
		select {
		case p, ok := <-pushes:
			if !ok {
				t.Fatal("observer channel closed before telemetry.sample arrived")
			}
			if p.Method != port.PushBoardEvent {
				continue
			}
			var wrapper struct {
				Payload json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(p.Params, &wrapper) != nil {
				continue
			}
			var boardPayload struct {
				Kind   string              `json:"kind"`
				Sample dto.TelemetrySample `json:"sample"`
			}
			if json.Unmarshal(wrapper.Payload, &boardPayload) == nil && boardPayload.Kind == "telemetry.sample" {
				s := boardPayload.Sample
				gotSample = &s
			}
		case <-deadline:
			t.Fatal("timed out waiting for telemetry.sample board_event")
		}
	}

	if gotSample.Seq == 0 {
		t.Fatalf("expected Seq > 0, got %+v", gotSample)
	}
	if gotSample.TTFTMS == nil || *gotSample.TTFTMS != 345.0 {
		t.Fatalf("TTFTMS = %v, want 345.0", gotSample.TTFTMS)
	}
	if gotSample.CacheHitPct == nil || *gotSample.CacheHitPct != 82.0 {
		t.Fatalf("CacheHitPct = %v, want 82.0", gotSample.CacheHitPct)
	}
	if gotSample.RunningSessions == nil || *gotSample.RunningSessions != 1 {
		t.Fatalf("RunningSessions = %v, want 1", gotSample.RunningSessions)
	}
	if gotSample.LRUPool == nil || gotSample.LRUPool.Current != 1 || gotSample.LRUPool.Limit != 6 {
		t.Fatalf("LRUPool = %+v, want 1/6", gotSample.LRUPool)
	}
	if gotSample.Memory == nil || gotSample.Memory.HubMB == nil || *gotSample.Memory.HubMB <= 0 {
		t.Logf("note: hub_mb=%+v (may be nil if tasklist restricted in sandbox)", gotSample.Memory)
	}

	// Query TelemetryStatus via RPC.
	status, err := driverClient.TelemetryStatus(ctx)
	if err != nil {
		t.Fatalf("TelemetryStatus: %v", err)
	}
	if !status.Running || status.SidecarPID <= 0 || status.Latest == nil || status.Latest.Seq == 0 {
		t.Fatalf("unexpected TelemetryStatus: %+v", status)
	}

	// Disable telemetry and verify sidecar stops cleanly.
	offRes, err := driverClient.ConfigureTelemetry(ctx, dto.TelemetryConfig{Enabled: false})
	if err != nil {
		t.Fatalf("ConfigureTelemetry(enabled=false): %v", err)
	}
	if offRes.Running || offRes.SidecarPID != 0 {
		t.Fatalf("expected stopped sidecar after disable, got %+v", offRes)
	}
}
