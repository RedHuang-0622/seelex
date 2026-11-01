package hub_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

func startedAt(second int) time.Time {
	return time.Date(2026, 11, 1, 9, 0, second, 0, time.UTC)
}

func validUPID() hub.UPID {
	return hub.UPID{SessionID: "sess-0123456789", Epoch: 3, PID: 4242, StartedAt: startedAt(0)}
}

// 判据 1：UPID 四段联合唯一——同 PID 不同 StartedAt 视为不同 UPID。
func TestUPIDUniquenessIsFourSegment(t *testing.T) {
	base := validUPID()

	sameAgain := base
	pIDReused := base
	pIDReused.StartedAt = startedAt(7) // PID 复用：机器重启后 PID 恰好相同
	otherEpoch := base
	otherEpoch.Epoch = 4
	otherSession := base
	otherSession.SessionID = "sess-ffffffff"

	index := map[hub.UPID]string{}
	for name, upid := range map[string]hub.UPID{
		"base":          base,
		"same_again":    sameAgain,
		"pid_reused":    pIDReused,
		"other_epoch":   otherEpoch,
		"other_session": otherSession,
	} {
		index[upid.Normalize()] = name
	}
	if len(index) != 4 {
		t.Fatalf("UPID 索引键 = %d，期望 4（同 PID 不同 StartedAt / epoch / session 各不相同，全等只算一个）", len(index))
	}
	if base.Equal(pIDReused) {
		t.Fatalf("同 PID 不同 StartedAt 被判为同一 UPID：%v", pIDReused)
	}
	if base.Key() == pIDReused.Key() {
		t.Fatalf("Key() 未体现 StartedAt：%q", base.Key())
	}
	if got := base.String(); !strings.HasPrefix(got, "sess-012-e3-p4242-") {
		t.Fatalf("展示格式不符合 <sid8>-e<epoch>-p<pid>-<startedAt>：%q", got)
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("合法 UPID 校验失败：%v", err)
	}
	for _, broken := range []hub.UPID{
		{SessionID: "", Epoch: 1, PID: 1, StartedAt: startedAt(0)},
		{SessionID: "s", Epoch: 1, PID: 0, StartedAt: startedAt(0)},
		{SessionID: "s", Epoch: 1, PID: 1},
	} {
		if err := broken.Validate(); err == nil {
			t.Fatalf("残缺 UPID 未被拒绝：%+v", broken)
		}
	}
}

// 判据 2：HubUPID 缺 BootID 时校验函数返回错误。
func TestHubUPIDValidateRejectsMissingBootID(t *testing.T) {
	full := hub.HubUPID{
		InstallID:    "install-dev",
		PID:          900,
		StartedAt:    startedAt(0),
		BootID:       "boot-abc",
		ProtoVersion: hub.ProtoVersion,
	}
	if err := full.Validate(); err != nil {
		t.Fatalf("完整 HubUPID 校验失败：%v", err)
	}
	missingBoot := full
	missingBoot.BootID = ""
	if err := missingBoot.Validate(); !errors.Is(err, hub.ErrMissingBootID) {
		t.Fatalf("缺 boot_id 的错误 = %v，期望 errors.Is(ErrMissingBootID)", err)
	}
	wrongProto := full
	wrongProto.ProtoVersion = hub.ProtoVersion + 1
	if err := wrongProto.Validate(); !errors.Is(err, hub.ErrProtoVersionMismatch) {
		t.Fatalf("proto_version 不匹配的错误 = %v，期望 ErrProtoVersionMismatch", err)
	}
	noInstall := full
	noInstall.InstallID = ""
	if err := noInstall.Validate(); !errors.Is(err, hub.ErrMissingInstallID) {
		t.Fatalf("缺 install_id 的错误 = %v，期望 ErrMissingInstallID", err)
	}
	if full.Equal(missingBoot) {
		t.Fatalf("BootID 不同却被判为同一 HubUPID")
	}
}

// 判据 3 前半：反序列化未知字段被忽略且不失败。
func TestDecodeFrameIgnoresUnknownFields(t *testing.T) {
	line := []byte(fmt.Sprintf(`{"v":%d,"id":"c1","method":"turn.on","params":{"session_id":"s1"},"future_field":{"x":1},"trace_id":"t-9"}`, hub.ProtoVersion))
	frame, err := hub.DecodeFrame(line)
	if err != nil {
		t.Fatalf("未知字段导致解码失败：%v", err)
	}
	if frame.Method != hub.MethodTurnOn || frame.ID != "c1" || frame.V != hub.ProtoVersion {
		t.Fatalf("已知字段解错：%+v", frame)
	}
	var params struct {
		SessionID string `json:"session_id"`
		Extra     string `json:"not_in_payload"`
	}
	params.Extra = "keep"
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("params 解码失败：%v", err)
	}
	if params.SessionID != "s1" || params.Extra != "keep" {
		t.Fatalf("params 解码结果 = %+v", params)
	}
}

// 判据 3 后半：未知 method 返回显式错误，不得静默成功。
func TestDecodeFrameRejectsUnknownMethod(t *testing.T) {
	line := []byte(fmt.Sprintf(`{"v":%d,"id":"c2","method":"turn.explode","params":{}}`, hub.ProtoVersion))
	frame, err := hub.DecodeFrame(line)
	if err == nil {
		t.Fatalf("未知方法被静默接受：%+v", frame)
	}
	if !hub.IsUnknownMethod(err) || !errors.Is(err, hub.ErrUnknownMethod) {
		t.Fatalf("错误 = %v，期望 ErrUnknownMethod", err)
	}
	var unknown *hub.UnknownMethodError
	if !errors.As(err, &unknown) || unknown.Method != "turn.explode" {
		t.Fatalf("错误未携带方法名：%v", err)
	}
	if code := unknown.ProtocolError().Code; code != hub.LocalCodeUnknownMethod {
		t.Fatalf("未知方法回执 code = %q，期望 %q", code, hub.LocalCodeUnknownMethod)
	}
	if _, err := hub.EncodeFrame(hub.Frame{V: hub.ProtoVersion, Method: "turn.explode"}); !hub.IsUnknownMethod(err) {
		t.Fatalf("编码未知方法未被拒绝：%v", err)
	}
	if _, err := hub.NewRequestFrame("c3", "board.state", nil); err != nil {
		t.Fatalf("已知方法构造失败：%v", err)
	}
	if _, err := hub.DecodeFrame([]byte(`{"v":1,"id":"c4","method":"hello"}`)); !errors.Is(err, hub.ErrVersionMismatch) {
		t.Fatalf("协议版本不匹配未被拒绝：%v", err)
	}
	if _, err := hub.DecodeFrame([]byte("   ")); !errors.Is(err, hub.ErrEmptyFrame) {
		t.Fatalf("空帧未被拒绝：%v", err)
	}
}

// 判据 4：13 个错误码齐全且与 §3 逐字一致（表驱动）。
func TestErrorCodesMatchSpecTable(t *testing.T) {
	want := []string{
		"VERSION_UNSUPPORTED",
		"HUB_MISMATCH",
		"HUB_UNREACHABLE",
		"SESSION_NOT_FOUND",
		"SESSION_BUSY",
		"LEASE_HELD",
		"EPOCH_STALE",
		"SURFACE_MISMATCH",
		"SITE_CONFLICT",
		"SUBSESSION_LIMIT",
		"CAPABILITY_MISSING",
		"QUEUE_FULL",
		"HOST_UNREACHABLE",
	}
	got := hub.ErrorCodes()
	if len(got) != 13 {
		t.Fatalf("错误码数量 = %d，期望 13：%v", len(got), got)
	}
	for i, code := range want {
		if got[i] != code {
			t.Fatalf("第 %d 个错误码 = %q，期望 %q", i+1, got[i], code)
		}
		if !hub.IsKnownErrorCode(code) {
			t.Fatalf("IsKnownErrorCode(%q) = false", code)
		}
	}
	if hub.IsKnownErrorCode(hub.LocalCodeUnknownMethod) {
		t.Fatalf("本地拒绝码不得混入 13 个协议错误码")
	}
	if err := hub.NewProtocolError(hub.ErrCodeLeaseHeld, "会话被他人持有").WithRemedy("先 evict"); err == nil {
		t.Fatal("NewProtocolError 返回 nil")
	}
	wrapped := hub.WrapProtocolError(hub.ErrCodeEpochStale, "你已不是写者", errors.New("epoch 3 < 4"))
	if !hub.IsErrorCode(wrapped, hub.ErrCodeEpochStale) {
		t.Fatalf("包装后的错误丢失 code：%v", wrapped)
	}
	if !strings.Contains(wrapped.Error(), "epoch 3 < 4") {
		t.Fatalf("包装后丢失原因：%v", wrapped)
	}
}

// 判据 5：JSONL 编解码往返一致（含 UTF-8 中文与 64KB 长字段）。
func TestFrameJSONLRoundTrip(t *testing.T) {
	type turnOn struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id"`
		Input       struct {
			Text string `json:"text"`
		} `json:"input"`
	}
	payload := turnOn{SessionID: "sess-中文-01", ClientMsgID: "m-1"}
	payload.Input.Text = "往上滚一点就跳到很早的会话记录——中文往返必须一字不差"
	request, err := hub.NewRequestFrame("c1", hub.MethodTurnOn, payload)
	if err != nil {
		t.Fatalf("构造命令帧失败：%v", err)
	}

	long := turnOn{SessionID: "sess-long", ClientMsgID: "m-2"}
	long.Input.Text = strings.Repeat("a", 64*1024)
	bigRequest, err := hub.NewRequestFrame("c2", hub.MethodSessionCreate, long)
	if err != nil {
		t.Fatalf("构造长字段帧失败：%v", err)
	}
	if len(bigRequest.Params) < 64*1024 {
		t.Fatalf("长字段帧只有 %d 字节，未达 64KB", len(bigRequest.Params))
	}

	result, err := hub.NewResultFrame("c1", map[string]any{"accepted": true, "seq": 12})
	if err != nil {
		t.Fatalf("构造回执失败：%v", err)
	}

	var stream bytes.Buffer
	writer := hub.NewFrameWriter(&stream)
	for _, frame := range []hub.Frame{request, bigRequest, result} {
		if err := writer.WriteFrame(frame); err != nil {
			t.Fatalf("写帧失败：%v", err)
		}
	}
	lines := strings.Split(strings.TrimSuffix(stream.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("JSONL 行数 = %d，期望 3", len(lines))
	}
	for i, line := range lines {
		var probe map[string]any
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			t.Fatalf("第 %d 行不是单条完整 JSON：%v", i+1, err)
		}
		if probe["v"] != float64(hub.ProtoVersion) {
			t.Fatalf("第 %d 行缺少 v=%d：%v", i+1, hub.ProtoVersion, probe)
		}
	}

	reader := hub.NewFrameReader(bytes.NewReader(stream.Bytes()))
	got := make([]hub.Frame, 0, 3)
	for {
		frame, err := reader.ReadFrame()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("读帧失败：%v", err)
		}
		got = append(got, frame)
	}
	if len(got) != 3 {
		t.Fatalf("往返帧数 = %d，期望 3", len(got))
	}
	var decoded turnOn
	if err := got[0].DecodeParams(&decoded); err != nil {
		t.Fatalf("中文 params 解码失败：%v", err)
	}
	if decoded != payload {
		t.Fatalf("中文往返不一致：got %+v want %+v", decoded, payload)
	}
	var decodedLong turnOn
	if err := got[1].DecodeParams(&decodedLong); err != nil {
		t.Fatalf("64KB params 解码失败：%v", err)
	}
	if decodedLong.Input.Text != long.Input.Text {
		t.Fatalf("64KB 字段往返长度 = %d，期望 %d", len(decodedLong.Input.Text), len(long.Input.Text))
	}
	var ack struct {
		Accepted bool `json:"accepted"`
		Seq      int  `json:"seq"`
	}
	if err := got[2].DecodeResult(&ack); err != nil {
		t.Fatalf("回执解码失败：%v", err)
	}
	if !ack.Accepted || ack.Seq != 12 || got[2].ID != "c1" || !got[2].IsResponse() {
		t.Fatalf("回执往返不一致：%+v / %+v", got[2], ack)
	}
	if got[0].IsResponse() || !got[0].IsRequest() {
		t.Fatalf("帧方向判定错误：%+v", got[0])
	}

	// 错误帧往返：code/message/remedy 一字不差。
	errorFrame := hub.NewErrorFrame("c9", hub.NewProtocolError(hub.ErrCodeQueueFull, "观察者队列已满").WithRemedy("重连后 replay"))
	var errorStream bytes.Buffer
	if err := hub.NewFrameWriter(&errorStream).WriteFrame(errorFrame); err != nil {
		t.Fatalf("写错误帧失败：%v", err)
	}
	back, err := hub.NewFrameReader(&errorStream).ReadFrame()
	if err != nil {
		t.Fatalf("读错误帧失败：%v", err)
	}
	if !back.Failed() || back.Error.Code != hub.ErrCodeQueueFull || back.Error.Remedy != "重连后 replay" {
		t.Fatalf("错误帧往返不一致：%+v", back.Error)
	}
}

// 判据 6 的契约侧：方法表逐字对应 §3 的四张表。
func TestMethodTablesMatchSpec(t *testing.T) {
	want := map[hub.MethodDirection][]string{
		hub.DirectionDriverToBoard: {
			"hello", "turn.on", "turn.off", "interaction.answer",
			"session.create", "session.resume", "session.evict", "session.pin", "session.unpin", "session.list",
			"observer.register", "observer.ack", "observer.unregister", "board.state",
			"session.snapshot", "session.history",
			"orphan.list", "orphan.dispose",
		},
		hub.DirectionBoardToDriver: {
			"event", "session_state", "board_event", "gap", "replay", "synced", "error",
		},
		hub.DirectionHostToBoard: {
			"host.register", "host.heartbeat", "host.append",
			"host.approval.open", "host.approval.closed",
			"host.subsession.spawned", "host.subsession.exited",
			"host.drained", "host.deregister",
		},
		hub.DirectionBoardToHost: {
			"host.deliver", "host.interrupt", "host.resolve", "host.drain", "host.kill", "host.lease_revoked",
		},
	}
	seen := map[string]hub.MethodDirection{}
	for direction, methods := range want {
		got := hub.MethodsByDirection(direction)
		if len(got) != len(methods) {
			t.Fatalf("%s 方法数 = %d，期望 %d：%v", direction, len(got), len(methods), got)
		}
		for i, method := range methods {
			if got[i] != method {
				t.Fatalf("%s 第 %d 个方法 = %q，期望 %q", direction, i+1, got[i], method)
			}
			if owner, ok := seen[method]; ok && owner != direction {
				t.Fatalf("方法 %q 同时属于 %s 与 %s", method, owner, direction)
			}
			seen[method] = direction
			if !hub.IsKnownMethod(method) {
				t.Fatalf("IsKnownMethod(%q) = false", method)
			}
			if owner, ok := hub.MethodDirectionOf(method); !ok || owner != direction {
				t.Fatalf("MethodDirectionOf(%q) = %q,%v", method, owner, ok)
			}
		}
	}
	if len(seen) != 40 {
		t.Fatalf("方法总数 = %d，期望 40（v4 新增 orphan.list / orphan.dispose）", len(seen))
	}
	if hub.MethodsByDirection("nope") != nil {
		t.Fatal("未知方向必须返回 nil")
	}
}

// 词表：状态机六态 + 决策 D14 五条 busy 理由。
func TestSessionEntryVocabularyAndValidation(t *testing.T) {
	states := []string{"dormant", "starting", "active", "idle", "crashed", "stopping"}
	if len(hub.SessionStates()) != len(states) {
		t.Fatalf("状态数 = %d，期望 %d", len(hub.SessionStates()), len(states))
	}
	for i, state := range states {
		if string(hub.SessionStates()[i]) != state {
			t.Fatalf("第 %d 个状态 = %q，期望 %q", i+1, hub.SessionStates()[i], state)
		}
	}
	busy := []string{"turn_active", "background_jobs", "awaiting_approval", "subsession_alive", "user_pinned"}
	if len(hub.BusyReasons()) != len(busy) {
		t.Fatalf("busy 理由数 = %d，期望 %d", len(hub.BusyReasons()), len(busy))
	}
	for i, reason := range busy {
		if string(hub.BusyReasons()[i]) != reason {
			t.Fatalf("第 %d 条 busy 理由 = %q，期望 %q", i+1, hub.BusyReasons()[i], reason)
		}
	}

	entry := hub.SessionEntry{
		SessionID:    "sess-1",
		UPID:         validUPID(),
		State:        hub.SessionStateActive,
		Title:        "会话拆分",
		UpdatedAt:    startedAt(30),
		LastActiveAt: startedAt(10),
		BusyReasons:  []hub.BusyReason{hub.BusyReasonAwaitingApproval},
		PinReasons:   []hub.PinReason{hub.PinReasonAwaitingApproval},
	}
	entry.UPID.SessionID = "sess-1"
	if err := entry.Validate(); err != nil {
		t.Fatalf("合法索引行校验失败：%v", err)
	}
	if !entry.Busy() {
		t.Fatal("有 busy/pin 理由却被判为可淘汰")
	}
	copied := entry.Clone()
	copied.BusyReasons[0] = hub.BusyReasonTurnActive
	if entry.BusyReasons[0] != hub.BusyReasonAwaitingApproval {
		t.Fatal("Clone 未深拷贝切片")
	}
	broken := entry
	broken.State = "sleeping"
	if err := broken.Validate(); !errors.Is(err, hub.ErrUnknownSessionState) {
		t.Fatalf("未知状态未被拒绝：%v", err)
	}
	broken = entry
	broken.BusyReasons = []hub.BusyReason{"looks_busy"}
	if err := broken.Validate(); !errors.Is(err, hub.ErrUnknownBusyReason) {
		t.Fatalf("词表外 busy 理由未被拒绝：%v", err)
	}
	broken = entry
	broken.SubsessionCount = -1
	if err := broken.Validate(); !errors.Is(err, hub.ErrInvalidSubsessionCount) {
		t.Fatalf("负 subsession_count 未被拒绝：%v", err)
	}
	if !(hub.ObservationFilter{ProjectRoot: "/w"}).Matches("s", "/w") {
		t.Fatal("filter 未按 project_root 命中")
	}
	if (hub.ObservationFilter{SessionIDs: []string{"s1"}}).Matches("s2", "/w") {
		t.Fatal("filter 未按 session_ids 过滤")
	}
}

// 判据 6 的契约侧：Lease 自身一致（同源、epoch 对齐、到期判定）。
func TestLeaseValidation(t *testing.T) {
	upid := validUPID()
	lease := hub.Lease{SessionID: upid.SessionID, Epoch: upid.Epoch, UPID: upid, ExpiresAt: startedAt(60)}
	if err := lease.Validate(); err != nil {
		t.Fatalf("合法租约校验失败：%v", err)
	}
	if !lease.Holds(upid) || lease.Holds(hub.UPID{SessionID: upid.SessionID, Epoch: 9, PID: upid.PID, StartedAt: upid.StartedAt}) {
		t.Fatal("Holds 判定错误")
	}
	if lease.Expired(startedAt(59)) || !lease.Expired(startedAt(60)) {
		t.Fatal("Expired 边界错误（到期时刻即视为过期）")
	}
	if !(hub.Lease{}).Expired(startedAt(0)) {
		t.Fatal("零值租约必须视为已过期")
	}
	stale := lease
	stale.Epoch = 2
	if err := stale.Validate(); !errors.Is(err, hub.ErrLeaseEpochMismatch) {
		t.Fatalf("epoch 与 UPID 不一致未被拒绝：%v", err)
	}
	noExpiry := lease
	noExpiry.ExpiresAt = time.Time{}
	if err := noExpiry.Validate(); !errors.Is(err, hub.ErrMissingExpiresAt) {
		t.Fatalf("缺到期时间未被拒绝：%v", err)
	}
	observer := hub.Observation{ObserverID: "o1", DriverID: "gui", Kind: "gui", QueueCap: 256}
	if err := observer.Validate(); err != nil {
		t.Fatalf("合法观察者校验失败：%v", err)
	}
	observer.QueueCap = 0
	if err := observer.Validate(); !errors.Is(err, hub.ErrInvalidQueueCap) {
		t.Fatalf("queue_cap=0 未被拒绝：%v", err)
	}
	if err := (hub.Observation{DriverID: "gui", Kind: "gui", QueueCap: 1}).Validate(); !errors.Is(err, hub.ErrMissingObserverID) {
		t.Fatalf("缺 observer_id 未被拒绝：%v", err)
	}
	if !(hub.Observation{QueueCap: 4}).Subscribes("event") {
		t.Fatal("空 Kinds 必须表示订阅全部推送")
	}
	if (hub.Observation{Kinds: []string{"event"}}).Subscribes("board_event") {
		t.Fatal("Kinds 未生效")
	}
}
