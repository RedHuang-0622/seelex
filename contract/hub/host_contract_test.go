package hub_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

func TestHostRegisterContractRoundTripAndValidation(t *testing.T) {
	upid := testHostUPID()
	params := hub.HostRegisterParams{
		UPID: upid,
		Parent: &hub.SubsessionIdentity{
			SubID:      "child-1",
			Role:       "impl",
			Kind:       hub.SubsessionKindTeammate,
			ParentUPID: upid.Key(),
			WorkItemID: "wi-1",
		},
	}
	if err := params.Validate(); err != nil {
		t.Fatalf("HostRegisterParams.Validate: %v", err)
	}
	roundTripJSON(t, params, &hub.HostRegisterParams{}, func(got *hub.HostRegisterParams) {
		if !reflect.DeepEqual(*got, params) {
			t.Fatalf("register params round-trip = %+v, want %+v", *got, params)
		}
	})

	result := hub.HostRegisterResult{
		Lease:               testHostLease(upid, 1),
		Registered:          true,
		EpochAssigned:       true,
		PreviousEpoch:       2,
		Takeover:            true,
		InterruptedTurns:    []string{"turn-1"},
		LeaseTTLMS:          hub.LeaseTTL.Milliseconds(),
		HeartbeatIntervalMS: hub.HeartbeatInterval.Milliseconds(),
		ServerTime:          "2026-11-04T01:02:03Z",
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("HostRegisterResult.Validate: %v", err)
	}
	roundTripJSON(t, result, &hub.HostRegisterResult{}, func(got *hub.HostRegisterResult) {
		if !reflect.DeepEqual(*got, result) {
			t.Fatalf("register result round-trip = %+v, want %+v", *got, result)
		}
	})

	broken := params
	broken.UPID.PID = 0
	if err := broken.Validate(); !errors.Is(err, hub.ErrInvalidPID) {
		t.Fatalf("register params 缺 PID = %v, want ErrInvalidPID", err)
	}
	notRegistered := hub.HostRegisterResult{}
	if err := notRegistered.Validate(); err != nil {
		t.Fatalf("未授予注册回执应允许空租约: %v", err)
	}
}

func TestHostHeartbeatContractRoundTripAndValidation(t *testing.T) {
	upid := testHostUPID()
	params := hub.HostHeartbeatParams{
		UPID:        upid,
		BusyReasons: []string{string(hub.BusyReasonBackgroundJobs)},
		Phase:       hub.HostPhaseBusy,
	}
	if err := params.Validate(); err != nil {
		t.Fatalf("HostHeartbeatParams.Validate: %v", err)
	}
	roundTripJSON(t, params, &hub.HostHeartbeatParams{}, func(got *hub.HostHeartbeatParams) {
		if !reflect.DeepEqual(*got, params) {
			t.Fatalf("heartbeat params round-trip = %+v, want %+v", *got, params)
		}
	})

	result := hub.HostHeartbeatResult{
		Lease:               testHostLease(upid, 1),
		LeaseTTLMS:          hub.LeaseTTL.Milliseconds(),
		HeartbeatIntervalMS: hub.HeartbeatInterval.Milliseconds(),
		ServerTime:          "2026-11-04T01:02:03Z",
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("HostHeartbeatResult.Validate: %v", err)
	}
	roundTripJSON(t, result, &hub.HostHeartbeatResult{}, func(got *hub.HostHeartbeatResult) {
		if !reflect.DeepEqual(*got, result) {
			t.Fatalf("heartbeat result round-trip = %+v, want %+v", *got, result)
		}
	})

	broken := params
	broken.Phase = "unknown"
	if err := broken.Validate(); err == nil {
		t.Fatal("未知 heartbeat phase 必须显式拒绝")
	}
}

func TestUPIDParseKey(t *testing.T) {
	want := testHostUPID()
	key := want.Key()
	got, err := hub.ParseKey(key)
	if err != nil {
		t.Fatalf("ParseKey(%q): %v", key, err)
	}
	if !got.Equal(want) {
		t.Fatalf("ParseKey = %+v, want %+v", got, want)
	}
	if root, ok := hub.SessionIDFromKey("  " + key + "  "); !ok || root != want.SessionID {
		t.Fatalf("SessionIDFromKey = %q,%v, want %q,true", root, ok, want.SessionID)
	}

	for _, tc := range []struct {
		name string
		key  string
	}{
		{name: "empty", key: ""},
		{name: "three segments", key: "sid|e1|p2"},
		{name: "five segments", key: "sid|e1|p2|2026-11-04T01:02:03Z|extra"},
		{name: "empty segment", key: "sid|e1||2026-11-04T01:02:03Z"},
		{name: "bad epoch", key: "sid|e-x|p2|2026-11-04T01:02:03Z"},
		{name: "bad pid", key: "sid|e1|p0|2026-11-04T01:02:03Z"},
		{name: "bad time", key: "sid|e1|p2|not-a-time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := hub.ParseKey(tc.key); err == nil {
				t.Fatalf("ParseKey(%q) 必须拒绝", tc.key)
			}
			if got, ok := hub.SessionIDFromKey(tc.key); ok || got != "" {
				t.Fatalf("SessionIDFromKey(%q) = %q,%v，want empty,false", tc.key, got, ok)
			}
		})
	}
}

func roundTripJSON[T any](t *testing.T, value T, target *T, check func(*T)) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("unmarshal %T: %v\n%s", value, err, raw)
	}
	check(target)
}

func testHostUPID() hub.UPID {
	return hub.UPID{
		SessionID: "session-1",
		Epoch:     3,
		PID:       4242,
		StartedAt: time.Date(2026, 11, 4, 1, 2, 3, 456000000, time.UTC),
	}
}

func testHostLease(upid hub.UPID, expiresSeconds int) hub.Lease {
	return hub.Lease{
		SessionID: upid.SessionID,
		Epoch:     upid.Epoch,
		UPID:      upid,
		ExpiresAt: upid.StartedAt.Add(time.Duration(expiresSeconds) * time.Second),
	}
}

func TestHostContractJSONTagsStayStable(t *testing.T) {
	raw, err := json.Marshal(hub.HostRegisterParams{UPID: testHostUPID()})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"upid"`, `"session_id"`, `"epoch"`, `"pid"`, `"started_at"`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("register JSON 缺少稳定字段 %s: %s", field, raw)
		}
	}
	if strings.Contains(string(raw), `"parent"`) {
		t.Fatalf("nil parent 不应落键: %s", raw)
	}
}
