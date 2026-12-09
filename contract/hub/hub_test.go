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

// startedAtPtr 是 `SubsessionSummary.UpdatedAt`（`*time.Time`）的测试夹具：
// 那个字段用指针正是为了"nil 不落键"，所以夹具必须能同时造出非 nil 与 nil 两种。
func startedAtPtr(second int) *time.Time {
	at := startedAt(second)
	return &at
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
//
// 总数 44 = v6 的 43 + v7 新增的 `board.shutdown`（P2 residency-cascade）。
// 这是**只加不删**的一格：既有 43 个名字一个都没动，13 个错误码也没动；
// 升版（6→7）与方法名是同一次提交里的同一件事——旧板子认不出这个名字，必须
// 显式回 UNKNOWN_METHOD，而不是让托盘"退出"看起来点过了、实际一台机器都没收。
func TestMethodTablesMatchSpec(t *testing.T) {
	want := map[hub.MethodDirection][]string{
		hub.DirectionDriverToBoard: {
			"hello", "turn.on", "turn.off", "interaction.answer",
			"session.create", "session.resume", "session.evict", "session.pin", "session.unpin", "session.list",
			"observer.register", "observer.ack", "observer.unregister", "board.state", "board.shutdown",
			"session.snapshot", "session.history", "session.events", "session.attach",
			"frontend.close",
			"orphan.list", "orphan.dispose",
			"execution.subagent_list", "execution.subagent_detail",
			"goal.pause", "goal.continue",
			"tool_record.board", "reference.tool_result", "role_session.read",
			"account.list", "account.select", "account.balance", "workspace.read",
			"queue.reorder", "queue.recall", "session.edit_and_fork", "history.search",
			"conversation.view", "conversation.chat", "conversation.recover",
			"policy.read", "policy.write",
			"workspace.write",
			"media.attach", "media.resolve", "media.read",
			"media.attach_document", "media.resolve_document", "media.read_document",
			"work_item.board", "work_item.write",
			"schedule.list", "schedule.edit",
			"dot.list", "dot.edit",
			"dot.session.list", "dot.session.continue", "dot.session.end", "dot.session.delete",
			"dot.share", "dot.revoke",
			"dot.chat.list", "dot.chat.create", "dot.chat.invite", "dot.chat.summon",
			"dot.chat.leave", "dot.chat.delete", "dot.dispatch.list",
			"dot.dispatch.create", "dot.cancel.dispatch", "dot.resume.worker", "prompt.optimize",
			"account.details", "account.upsert", "account.delete", "account.window",
			"session.fork", "session.delete", "session.archive", "session.meta",
			"session.input_index",
			"telemetry.configure", "telemetry.status",
		},
		hub.DirectionBoardToDriver: {
			"event", "session_state", "board_event", "gap", "replay", "synced", "error", "policy.changed",
		},
		hub.DirectionHostToBoard: {
			"host.register", "host.heartbeat", "host.append", "host.event.publish",
			"host.approval.open", "host.approval.closed",
			"host.subsession.spawned", "host.subsession.exited",
			"host.drained", "host.deregister",
			"host.subsession.progress", "host.subsession.reclaim",
		},
		hub.DirectionBoardToHost: {
			"host.deliver", "host.interrupt", "host.resolve", "host.drain", "host.kill", "host.lease_revoked",
			"host.subsession.spawn", "host.invoke",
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
	if len(seen) != 111 {
		t.Fatalf("方法总数 = %d，期望 111（v32：110 + session.input_index）", len(seen))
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

// —— 阶段 1（subsession 数据流）新增形状的判据 ——

// 判据 A：`host.subsession.spawn`（板→宿主命令）与 `host.subsession.spawned`
// （宿主→板事实）**只差一个字母**，必须同时存在、互不相等、分属相反方向。
//
// m0 文档 §4.3.4 把这一格点名为"最容易写错的地方"：一旦有人按前缀匹配、
// 或者把命令塞进宿主→板表，板子就会把自己的命令当成自己的回执。
func TestSubsessionSpawnCommandDistinctFromSpawned(t *testing.T) {
	command := hub.MethodHostSubsessionSpawnCmd
	fact := hub.MethodHostSubsessionSpawn

	if command == fact {
		t.Fatalf("命令与事实共用一个字符串 %q：一条既下发又上报", command)
	}
	if command != "host.subsession.spawn" {
		t.Fatalf("命令常量 = %q，期望 %q", command, "host.subsession.spawn")
	}
	if fact != "host.subsession.spawned" {
		t.Fatalf("既有事实常量被改动：%q，期望 %q", fact, "host.subsession.spawned")
	}

	commandDir, ok := hub.MethodDirectionOf(command)
	if !ok || commandDir != hub.DirectionBoardToHost {
		t.Fatalf("MethodDirectionOf(%q) = %q,%v，期望 %q", command, commandDir, ok, hub.DirectionBoardToHost)
	}
	factDir, ok := hub.MethodDirectionOf(fact)
	if !ok || factDir != hub.DirectionHostToBoard {
		t.Fatalf("MethodDirectionOf(%q) = %q,%v，期望 %q", fact, factDir, ok, hub.DirectionHostToBoard)
	}
	if commandDir == factDir {
		t.Fatalf("两个名字同属 %q：方向错了不是兼容，是错投", commandDir)
	}

	for _, method := range hub.HostToBoardMethods() {
		if method == command {
			t.Fatalf("板→宿主的命令 %q 出现在宿主→板表里", command)
		}
	}
	for _, method := range hub.BoardToHostMethods() {
		if method == fact {
			t.Fatalf("宿主→板的事实 %q 出现在板→宿主表里", fact)
		}
	}
	if !strings.HasPrefix(fact, command) {
		t.Fatalf("前提变了：%q 不再是 %q 的前缀（本条判据的前提是两者只差一个字母）", fact, command)
	}
}

// 判据 B：另外两个新方法的字符串逐字 + 方向（progress 宿主→板，list 驱动→板）。
func TestSubsessionProgressAndSubagentListDirections(t *testing.T) {
	cases := []struct {
		method    string
		literal   string
		direction hub.MethodDirection
	}{
		{hub.MethodHostSubsessionProgress, "host.subsession.progress", hub.DirectionHostToBoard},
		{hub.MethodExecutionSubagentList, "execution.subagent_list", hub.DirectionDriverToBoard},
		{hub.MethodExecutionSubagentDetail, "execution.subagent_detail", hub.DirectionDriverToBoard},
	}
	for _, one := range cases {
		if one.method != one.literal {
			t.Fatalf("方法名 = %q，期望逐字 %q", one.method, one.literal)
		}
		got, ok := hub.MethodDirectionOf(one.method)
		if !ok {
			t.Fatalf("MethodDirectionOf(%q) 未知方法", one.method)
		}
		if got != one.direction {
			t.Fatalf("MethodDirectionOf(%q) = %q，期望 %q", one.method, got, one.direction)
		}
		if !hub.IsKnownMethod(one.method) {
			t.Fatalf("IsKnownMethod(%q) = false", one.method)
		}
	}
	// progress 不能混进板→宿主的命令面：它是单向事实，没有回执、不进 pending 表。
	for _, method := range hub.BoardToHostMethods() {
		if method == hub.MethodHostSubsessionProgress {
			t.Fatal("progress 是宿主→板的事实，不得出现在板→宿主方法表")
		}
	}
}

// 判据 C：身份段**全空合法**（老宿主只发 sub_id），非法形状显式报错。
func TestSubsessionIdentityValidate(t *testing.T) {
	empty := hub.SubsessionIdentity{}
	if !empty.IsZero() {
		t.Fatal("零值身份 must be IsZero")
	}
	if err := empty.Validate(); err != nil {
		t.Fatalf("身份全空必须合法（老宿主不带身份段）：%v", err)
	}

	full := hub.SubsessionIdentity{
		SubID:      "arch-wi-p4-tui-swap",
		PID:        4242,
		Epoch:      3,
		Role:       "arch",
		Kind:       hub.SubsessionKindTeammate,
		ParentUPID: validUPID().Key(),
		WorkItemID: "wi-p4-tui-swap",
	}
	if err := full.Validate(); err != nil {
		t.Fatalf("完整身份校验失败：%v", err)
	}
	if full.IsZero() {
		t.Fatal("非零身份被判为零值")
	}
	// 老宿主：只有 sub_id 也合法（§3.2「老宿主 → 新板子」那一行）。
	if err := (hub.SubsessionIdentity{SubID: "sub-1"}).Validate(); err != nil {
		t.Fatalf("只带 sub_id 的老形状被拒：%v", err)
	}

	negative := full
	negative.PID = -1
	if err := negative.Validate(); !errors.Is(err, hub.ErrSubsessionPIDNegative) {
		t.Fatalf("PID 负数未被拒绝：%v", err)
	}
	unknownKind := full
	unknownKind.Kind = "teammate "
	if err := unknownKind.Validate(); !errors.Is(err, hub.ErrUnknownSubsessionKind) {
		t.Fatalf("词表外 kind 未被拒绝：%v", err)
	}
	blank := full
	blank.Role = "   "
	if err := blank.Validate(); !errors.Is(err, hub.ErrBlankSubsessionField) {
		t.Fatalf("空白 role 未被拒绝：%v", err)
	}

	if got := hub.SubsessionKinds(); len(got) != 2 || got[0] != "subagent" || got[1] != "teammate" {
		t.Fatalf("kind 词表 = %v，期望 [subagent teammate]", got)
	}
	if hub.IsKnownSubsessionKind("") {
		t.Fatal("空 kind 不是词表取值（空表示未上报，另行放行）")
	}
	states := []string{"queued", "running", "done", "failed"}
	if got := hub.SubsessionStates(); len(got) != len(states) {
		t.Fatalf("运行态词表 = %v，期望 %v", got, states)
	}
	for i, state := range states {
		if hub.SubsessionStates()[i] != state || !hub.IsKnownSubsessionState(state) {
			t.Fatalf("第 %d 个运行态 = %q，期望 %q", i+1, hub.SubsessionStates()[i], state)
		}
	}
}

// 判据 D：`host.subsession.spawned/exited` 的载荷——upid 必填，sub 可整段缺席。
func TestHostSubsessionParamsValidate(t *testing.T) {
	upid := validUPID()
	legacy := hub.HostSubsessionParams{UPID: upid}
	if err := legacy.Validate(); err != nil {
		t.Fatalf("老宿主形状（sub 缺席）被拒：%v", err)
	}
	withIdentity := hub.HostSubsessionParams{UPID: upid, Sub: hub.SubsessionIdentity{SubID: "sub-1", PID: 77}}
	if err := withIdentity.Validate(); err != nil {
		t.Fatalf("带身份的载荷校验失败：%v", err)
	}
	if err := (hub.HostSubsessionParams{Sub: hub.SubsessionIdentity{SubID: "sub-1"}}).Validate(); err == nil {
		t.Fatal("缺 upid 的载荷未被拒绝")
	}
	brokenUPID := hub.HostSubsessionParams{UPID: hub.UPID{SessionID: "s", PID: 0, StartedAt: startedAt(0)}}
	if err := brokenUPID.Validate(); err == nil {
		t.Fatal("upid 四段不全未被拒绝")
	}
	badSub := hub.HostSubsessionParams{UPID: upid, Sub: hub.SubsessionIdentity{SubID: "sub-1", PID: -2}}
	if err := badSub.Validate(); !errors.Is(err, hub.ErrSubsessionPIDNegative) {
		t.Fatalf("身份段里的负数 pid 未被拒绝：%v", err)
	}

	// 线上老载荷（只有 sub_id）解码回来是合法形状；新字段缺席即零值。
	var decoded hub.HostSubsessionParams
	raw := fmt.Sprintf(`{"upid":{"session_id":%q,"epoch":3,"pid":4242,"started_at":"2026-11-01T09:00:00Z"},"sub":{"sub_id":"sub-1"}}`,
		upid.SessionID)
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("老载荷解码失败：%v", err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("老载荷解码后校验失败：%v", err)
	}
	if decoded.Sub.SubID != "sub-1" || decoded.Sub.PID != 0 || decoded.Sub.Kind != "" {
		t.Fatalf("老载荷缺省字段没落成零值：%+v", decoded.Sub)
	}
}

// 判据 E：spawn 参数/回执（板→宿主命令）的非法形状必须显式报错。
func TestHostSubsessionSpawnShapes(t *testing.T) {
	if hub.MaxSubsessionSpecBytes != 256*1024 {
		t.Fatalf("spec 上限 = %d，期望 256KiB", hub.MaxSubsessionSpecBytes)
	}
	spec := json.RawMessage(`{"role_name":"arch","prompt":"把契约层落进 contract/hub"}`)
	params := hub.HostSubsessionSpawnParams{
		SessionID:    "ws_xxx_1",
		WorkItemID:   "wi-p4-tui-swap",
		Kind:         hub.SubsessionKindTeammate,
		RoleName:     "arch",
		SubSessionID: "arch-wi-p4-tui-swap",
		Spec:         spec,
	}
	if err := params.Validate(); err != nil {
		t.Fatalf("合法 spawn 参数校验失败：%v", err)
	}

	noSession := params
	noSession.SessionID = ""
	if err := noSession.Validate(); !errors.Is(err, hub.ErrMissingSessionID) {
		t.Fatalf("缺 session_id 未被拒绝：%v", err)
	}
	noSub := params
	noSub.SubSessionID = " "
	if err := noSub.Validate(); !errors.Is(err, hub.ErrMissingSubSessionID) {
		t.Fatalf("缺 sub_session_id 未被拒绝：%v", err)
	}
	noSpec := params
	noSpec.Spec = nil
	if err := noSpec.Validate(); !errors.Is(err, hub.ErrMissingSpawnSpec) {
		t.Fatalf("缺 spec 未被拒绝：%v", err)
	}
	// 边界：正好 256KiB 合法，再多一个字节就拒。
	atLimit := params
	atLimit.Spec = json.RawMessage(`"` + strings.Repeat("a", hub.MaxSubsessionSpecBytes-2) + `"`)
	if len(atLimit.Spec) != hub.MaxSubsessionSpecBytes {
		t.Fatalf("边界构造失败：%d bytes", len(atLimit.Spec))
	}
	if err := atLimit.Validate(); err != nil {
		t.Fatalf("正好 256KiB 的 spec 被拒：%v", err)
	}
	overLimit := params
	overLimit.Spec = json.RawMessage(`"` + strings.Repeat("a", hub.MaxSubsessionSpecBytes-1) + `"`)
	if err := overLimit.Validate(); !errors.Is(err, hub.ErrSubsessionSpecTooLarge) {
		t.Fatalf("超上限 spec 未被拒绝：%v", err)
	}
	negativeDeadline := params
	negativeDeadline.DeadlineMS = -1
	if err := negativeDeadline.Validate(); !errors.Is(err, hub.ErrInvalidSpawnDeadlineMS) {
		t.Fatalf("负 deadline_ms 未被拒绝：%v", err)
	}
	unknownKind := params
	unknownKind.Kind = "worker"
	if err := unknownKind.Validate(); !errors.Is(err, hub.ErrUnknownSubsessionKind) {
		t.Fatalf("词表外 kind 未被拒绝：%v", err)
	}

	result := hub.HostSubsessionSpawnResult{SessionID: "ws_xxx_1", SubSessionID: "arch-wi-p4-tui-swap", PID: 4242}
	if err := result.Validate(); err != nil {
		t.Fatalf("合法 spawn 回执校验失败：%v", err)
	}
	badPID := result
	badPID.PID = -3
	if err := badPID.Validate(); !errors.Is(err, hub.ErrSubsessionPIDNegative) {
		t.Fatalf("回执里的负数 pid 未被拒绝：%v", err)
	}
	noEcho := result
	noEcho.SubSessionID = ""
	if err := noEcho.Validate(); !errors.Is(err, hub.ErrMissingSubSessionID) {
		t.Fatalf("回执没答回 sub_session_id 却不报错：%v", err)
	}
}

// 判据 F：progress 的幂等键是 (sub_id, seq)；载荷原样重放，hub 不解释。
func TestSubsessionProgressValidateAndKey(t *testing.T) {
	progress := hub.SubsessionProgress{
		SubID:   "arch-wi-p4-tui-swap",
		Seq:     7,
		State:   hub.SubsessionStateRunning,
		Step:    "read contract/hub/methods.go",
		At:      startedAt(20),
		Payload: json.RawMessage(`{"tool":"read","path":"contract/hub/methods.go"}`),
	}
	if err := progress.Validate(); err != nil {
		t.Fatalf("合法 progress 校验失败：%v", err)
	}
	if progress.Key() != progress.SubID+"|s7" {
		t.Fatalf("去重键 = %q", progress.Key())
	}
	if progress.Key() != (hub.SubsessionProgress{SubID: progress.SubID, Seq: 7}).Key() {
		t.Fatal("同 (sub_id, seq) 必须落在同一个去重键上（重投 = 重复事实）")
	}
	if progress.Key() == (hub.SubsessionProgress{SubID: progress.SubID, Seq: 8}).Key() {
		t.Fatal("不同 seq 被并到同一个键：后到的进度会被当旧事实丢掉")
	}

	noSub := progress
	noSub.SubID = "  "
	if err := noSub.Validate(); !errors.Is(err, hub.ErrMissingSubID) {
		t.Fatalf("缺 sub_id 未被拒绝：%v", err)
	}
	zeroSeq := progress
	zeroSeq.Seq = 0
	if err := zeroSeq.Validate(); !errors.Is(err, hub.ErrInvalidProgressSeq) {
		t.Fatalf("seq=0 未被拒绝（与「未赋值」无法区分）：%v", err)
	}
	unknownState := progress
	unknownState.State = "zombie"
	if err := unknownState.Validate(); !errors.Is(err, hub.ErrUnknownSubsessionState) {
		t.Fatalf("词表外 state 未被拒绝：%v", err)
	}

	// 往返：payload 一个字节都不许被解释或改写。
	encoded, err := json.Marshal(progress)
	if err != nil {
		t.Fatalf("progress 编码失败：%v", err)
	}
	var back hub.SubsessionProgress
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatalf("progress 解码失败：%v", err)
	}
	if !bytes.Equal(back.Payload, progress.Payload) || back.Seq != progress.Seq || back.Key() != progress.Key() {
		t.Fatalf("progress 往返不一致：%+v", back)
	}
}

// 判据 G：`execution.subagent_list` 参数/回执——空列表合法，坏摘要显式报错。
func TestSubagentListShapes(t *testing.T) {
	if err := (hub.SubagentListParams{SessionID: "ws_xxx_1"}).Validate(); err != nil {
		t.Fatalf("合法列表参数校验失败：%v", err)
	}
	if err := (hub.SubagentListParams{}).Validate(); !errors.Is(err, hub.ErrMissingSubsessionListID) {
		t.Fatalf("缺 session_id 未被拒绝：%v", err)
	}

	empty := hub.SubagentListResult{SessionID: "ws_xxx_1", Subsessions: []hub.SubsessionSummary{}}
	if err := empty.Validate(); err != nil {
		t.Fatalf("空列表必须合法（该会话没有子进程是常态）：%v", err)
	}
	// 非 nil 空切片编码成 []，不是 null（驱动侧不必为 null 多写一个分支）。
	encoded, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("回执编码失败：%v", err)
	}
	if !strings.Contains(string(encoded), `"subsessions":[]`) {
		t.Fatalf("空列表编码 = %s，期望 subsessions:[]", encoded)
	}

	result := hub.SubagentListResult{
		SessionID: "ws_xxx_1",
		Subsessions: []hub.SubsessionSummary{{
			SubsessionIdentity: hub.SubsessionIdentity{
				SubID: "arch-wi-p4-tui-swap", PID: 4242, Epoch: 3,
				Role: "arch", Kind: hub.SubsessionKindTeammate,
				ParentUPID: validUPID().Key(), WorkItemID: "wi-p4-tui-swap",
			},
			State:     hub.SubsessionStateRunning,
			Seq:       7,
			UpdatedAt: startedAtPtr(20),
		}},
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("合法列表回执校验失败：%v", err)
	}

	noSubID := result
	noSubID.Subsessions = []hub.SubsessionSummary{{State: hub.SubsessionStateRunning}}
	if err := noSubID.Validate(); !errors.Is(err, hub.ErrMissingSubID) {
		t.Fatalf("缺 sub_id 的摘要未被拒绝：%v", err)
	}
	negativePID := result
	negativePID.Subsessions = []hub.SubsessionSummary{{
		SubsessionIdentity: hub.SubsessionIdentity{SubID: "sub-1", PID: -9},
	}}
	if err := negativePID.Validate(); !errors.Is(err, hub.ErrSubsessionPIDNegative) {
		t.Fatalf("摘要里的负数 pid 未被拒绝：%v", err)
	}
	noSession := result
	noSession.SessionID = ""
	if err := noSession.Validate(); !errors.Is(err, hub.ErrMissingSubsessionListID) {
		t.Fatalf("回执缺 session_id 未被拒绝：%v", err)
	}
}

// 判据 H：索引行的 `subsessions` 是可选投影——空 = 老数据必须合法，
// 且身份段在 JSON 里平铺（不与 spawned 上报形成两份嵌套形状）。
func TestSessionEntrySubsessionProjection(t *testing.T) {
	entry := hub.SessionEntry{
		SessionID: "sess-1",
		UPID:      validUPID(),
		State:     hub.SessionStateActive,
		UpdatedAt: startedAt(30),
	}
	entry.UPID.SessionID = "sess-1"
	if err := entry.Validate(); err != nil {
		t.Fatalf("老索引行（无 subsessions）校验失败：%v", err)
	}

	// 盘上的老索引行没有 subsessions 键：解码 → nil → 仍合法。
	var decoded hub.SessionEntry
	if err := json.Unmarshal([]byte(`{"session_id":"sess-1","state":"active","subsession_count":0}`), &decoded); err != nil {
		t.Fatalf("老索引行解码失败：%v", err)
	}
	if len(decoded.Subsessions) != 0 {
		t.Fatalf("老索引行解出 %d 条子会话摘要", len(decoded.Subsessions))
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("老索引行解码后校验失败：%v", err)
	}

	entry.Subsessions = []hub.SubsessionSummary{{
		SubsessionIdentity: hub.SubsessionIdentity{SubID: "sub-1", PID: 4242, Kind: hub.SubsessionKindTeammate},
		State:              hub.SubsessionStateRunning,
		Seq:                3,
		UpdatedAt:          startedAtPtr(25),
	}}
	if err := entry.Validate(); err != nil {
		t.Fatalf("带摘要投影的索引行校验失败：%v", err)
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("索引行编码失败：%v", err)
	}
	if !strings.Contains(string(encoded), `"subsessions":[{"sub_id":"sub-1"`) {
		t.Fatalf("摘要身份段没有平铺：%s", encoded)
	}

	clone := entry.Clone()
	clone.Subsessions[0].SubID = "sub-2"
	if entry.Subsessions[0].SubID != "sub-1" {
		t.Fatal("Clone 未深拷贝 Subsessions")
	}

	broken := entry
	broken.Subsessions = []hub.SubsessionSummary{{State: hub.SubsessionStateRunning}}
	if err := broken.Validate(); !errors.Is(err, hub.ErrMissingSubID) {
		t.Fatalf("缺 sub_id 的摘要未被索引行校验拒绝：%v", err)
	}
	unknownState := entry
	unknownState.Subsessions = []hub.SubsessionSummary{{
		SubsessionIdentity: hub.SubsessionIdentity{SubID: "sub-1"},
		State:              "sleeping",
	}}
	if err := unknownState.Validate(); !errors.Is(err, hub.ErrUnknownSubsessionState) {
		t.Fatalf("摘要里的词表外 state 未被拒绝：%v", err)
	}
}

// 判据 I（v6，`wi-m5-version`）：`SubsessionSummary.UpdatedAt` 是 `*time.Time`——
// nil **不落键**，非 nil 照常落 RFC3339。
//
// 这是阶段 3 实测出来的 API 瑕疵的回归门：老形状是 `time.Time` + `omitempty`，
// 而 `omitempty` 对结构体不生效，零值会序列化成 `"0001-01-01T00:00:00Z"`——读面
// 只能把"从没更新过"画成一个具体时刻（凭空造事实）。改成指针后两条 JSON 必须
// 长得不一样：一条没有 `updated_at` 键，一条有真时刻。
func TestSubsessionSummaryUpdatedAtOmitsNilKey(t *testing.T) {
	summary := hub.SubsessionSummary{
		SubsessionIdentity: hub.SubsessionIdentity{SubID: "sub-1", PID: 4242},
		State:              hub.SubsessionStateRunning,
		Seq:                2,
	}
	absent, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("nil UpdatedAt 编码失败：%v", err)
	}
	t.Logf("UpdatedAt = nil 的 JSON：%s", absent)
	if strings.Contains(string(absent), "updated_at") {
		t.Fatalf("UpdatedAt = nil 却落了键（nil 必须整键缺席）：%s", absent)
	}
	if strings.Contains(string(absent), "0001-01-01") {
		t.Fatalf("UpdatedAt = nil 编码出了零值时刻（老瑕疵回来了）：%s", absent)
	}

	at := startedAt(20)
	summary.UpdatedAt = &at
	present, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("非 nil UpdatedAt 编码失败：%v", err)
	}
	t.Logf("UpdatedAt = %s 的 JSON：%s", at.Format(time.RFC3339), present)
	if !strings.Contains(string(present), `"updated_at":"2026-11-01T09:00:20Z"`) {
		t.Fatalf("非 nil UpdatedAt 没落成 RFC3339：%s", present)
	}

	// 解回来两种状态必须可区分：键不在 = nil（没上报），键在 = 那一刻。
	var missing hub.SubsessionSummary
	if err := json.Unmarshal([]byte(`{"sub_id":"sub-1"}`), &missing); err != nil {
		t.Fatalf("缺 updated_at 的摘要解码失败：%v", err)
	}
	if missing.UpdatedAt != nil {
		t.Fatalf("缺 updated_at 解出 %v，期望 nil（「键不在」与「零值时刻」不许混同）", *missing.UpdatedAt)
	}
	var round hub.SubsessionSummary
	if err := json.Unmarshal(present, &round); err != nil {
		t.Fatalf("带 updated_at 的摘要解码失败：%v", err)
	}
	if round.UpdatedAt == nil || !round.UpdatedAt.Equal(at) {
		t.Fatalf("updated_at 往返不一致：%v → %v", at, round.UpdatedAt)
	}
}

// 判据 J（v6）：`SessionEntry.Clone` 对指针字段也必须是深拷贝——clone 与原行不许
// 共用同一个 `*time.Time`，否则"锁外返回的副本"被就地改时刻时，索引里那份会跟着变。
func TestSessionEntryCloneCopiesSubsessionUpdatedAt(t *testing.T) {
	entry := hub.SessionEntry{
		SessionID: "sess-1",
		UPID:      validUPID(),
		State:     hub.SessionStateActive,
		UpdatedAt: startedAt(30),
	}
	entry.UPID.SessionID = "sess-1"
	entry.Subsessions = []hub.SubsessionSummary{{
		SubsessionIdentity: hub.SubsessionIdentity{SubID: "sub-1"},
		State:              hub.SubsessionStateRunning,
		UpdatedAt:          startedAtPtr(25),
	}}

	clone := entry.Clone()
	if clone.Subsessions[0].UpdatedAt == entry.Subsessions[0].UpdatedAt {
		t.Fatal("Clone 让 clone 与原行共用同一个 *time.Time（指针字段没深拷贝）")
	}
	later := startedAt(40)
	*clone.Subsessions[0].UpdatedAt = later
	if entry.Subsessions[0].UpdatedAt.Equal(later) {
		t.Fatalf("改 clone 的时刻污染了原行：%v", *entry.Subsessions[0].UpdatedAt)
	}
	// 空投影仍是 nil（不是"零长非 nil"）：老索引行 `omitempty` 后的字节不许变。
	empty := hub.SessionEntry{SessionID: "sess-2", UPID: validUPID(), State: hub.SessionStateActive}
	empty.UPID.SessionID = "sess-2"
	if got := empty.Clone().Subsessions; got != nil {
		t.Fatalf("空投影 Clone 出 %#v，期望 nil（老数据形状不许被改）", got)
	}
}
