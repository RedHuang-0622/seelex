package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// fixedNow 让回执里的时间戳可断言（board.state 的 generated_at）。
var fixedNow = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// atPtr 把时刻包成指针：`SubsessionSummary.UpdatedAt` 是 `*time.Time`（nil = 从没更新过，
// 不落键），所以夹具要能显式造出"有"与"没有"两种，不能靠零值冒充"没有"。
func atPtr(at time.Time) *time.Time { return &at }

// testInstallID 是测试用的安装标识：hello 必须带同一个值。
const testInstallID = "seelex-test-install"

func testHubUPID() contracthub.HubUPID {
	return contracthub.HubUPID{
		InstallID:    testInstallID,
		PID:          os.Getpid(),
		StartedAt:    fixedNow.Add(-time.Minute),
		BootID:       "boot-test",
		ProtoVersion: contracthub.ProtoVersion,
	}
}

// harness 是一条真管道上的服务端：判据要打在线上协议上，不是打在 Go 方法调用上。
type harness struct {
	t      *testing.T
	path   string
	index  apphub.SessionIndex
	push   *apphub.Fanout
	server *Server
	done   chan error
	// logs 是这条板上服务端日志的去处（只有给了 Options.Out 的装配才非 nil）：
	// 背压判据要断言"超时留了日志"，光有内存记录不算"没静默吞掉"。
	logs *syncBuffer
}

// newHarness 是 P1 索引类判据的装配：固定时钟 + 内存租约（与持久实现同端口）。
func newHarness(t *testing.T) *harness {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	return newHarnessWith(t, apphub.NewMemoryIndex(), leases, func() time.Time { return fixedNow })
}

// newHarnessWith 允许换索引/租约实现与时钟：租约判据要能打在**真实持久 epoch** 上，
// 也要能把时间推过 TTL 看接管。
func newHarnessWith(t *testing.T, index apphub.SessionIndex, leases apphub.LeaseArbiter, now func() time.Time) *harness {
	t.Helper()
	return newHarnessWithPush(t, index, leases, now, nil)
}

// newHarnessWithPush 额外装配推送面（nil = 未装配，observer.* 会显式回
// METHOD_NOT_IMPLEMENTED）。观察者判据必须打在真管道的帧上，所以扇出器也要能注入。
func newHarnessWithPush(t *testing.T, index apphub.SessionIndex, leases apphub.LeaseArbiter, now func() time.Time, push *apphub.Fanout) *harness {
	t.Helper()
	return newHarnessWithOptions(t, Options{Index: index, Leases: leases, Push: push, Now: now})
}

// newHarnessWithOptions 是底层装配：Options 逐字段透传，只补身份/监听端/时钟。
//
// 需要非默认装配项（例如 `WriteTimeout`）的判据走这里——把参数硬编码在
// 上层 helper 里，背压判据就只能测到默认值，测不到"上界真的生效"。
func newHarnessWithOptions(t *testing.T, opts Options) *harness {
	t.Helper()
	path := uniqueTestPipePath(t)
	listener, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen(%q): %v", path, err)
	}
	opts.Hub = testHubUPID()
	opts.Listener = listener
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve 返回错误: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("Serve 未在 Close 后退出（accept 循环或连接泄漏）")
		}
	})
	return &harness{t: t, path: path, index: opts.Index, push: opts.Push, server: srv, done: done}
}

// client 是驱动侧的最小实现：一个帧读写器 + 超时读。
type client struct {
	t          *testing.T
	conn       io.ReadWriteCloser
	writer     *contracthub.FrameWriter
	reader     *contracthub.FrameReader
	helloReply contracthub.Frame
}

func (h *harness) dial() *client {
	h.t.Helper()
	conn, err := Dial(context.Background(), h.path, 5*time.Second)
	if err != nil {
		h.t.Fatalf("Dial(%q): %v", h.path, err)
	}
	c := &client{t: h.t, conn: conn,
		writer: contracthub.NewFrameWriter(conn), reader: contracthub.NewFrameReader(conn)}
	h.t.Cleanup(func() { _ = conn.Close() })
	return c
}

// dialAndHello 走完整握手，返回已握手的客户端（回执留在 c.helloReply）。
func (h *harness) dialAndHello() *client {
	h.t.Helper()
	c := h.dial()
	c.helloReply = c.mustRequest(contracthub.MethodHello, map[string]any{
		"install_id":   testInstallID,
		"expected_hub": testHubUPID(),
		"driver_id":    "test-driver",
		"kind":         "tui",
	})
	return c
}

func (c *client) request(method string, params any) contracthub.Frame {
	c.t.Helper()
	frame, err := contracthub.NewRequestFrame("c1", method, params)
	if err != nil {
		c.t.Fatalf("NewRequestFrame(%q): %v", method, err)
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		c.t.Fatalf("写 %q: %v", method, err)
	}
	return c.read()
}

func (c *client) mustRequest(method string, params any) contracthub.Frame {
	c.t.Helper()
	reply := c.request(method, params)
	if reply.Failed() {
		c.t.Fatalf("%q 被拒绝: %s", method, reply.Error.Error())
	}
	return reply
}

// writeRaw 绕过编码器直接写一行：判据要能构造「本端编码器本来就不会发」的帧
// （错误的 v、契约外的方法名），否则测不到拒绝路径。
func (c *client) writeRaw(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.conn, line+"\n"); err != nil {
		c.t.Fatalf("写原始帧: %v", err)
	}
}

func (c *client) read() contracthub.Frame {
	c.t.Helper()
	return readFrameWithin(c.t, c.reader, 5*time.Second)
}

func readFrameWithin(t *testing.T, reader *contracthub.FrameReader, budget time.Duration) contracthub.Frame {
	t.Helper()
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		frame, err := reader.ReadFrame()
		results <- outcome{frame, err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("读帧: %v", result.err)
		}
		return result.frame
	case <-time.After(budget):
		t.Fatalf("读帧超时 %s：服务端没有回帧（静默成功与静默丢弃都是错）", budget)
		return contracthub.Frame{}
	}
}

// expectClosed 断言这条连接已经被服务端关掉（读完 EOF）。
func (c *client) expectClosed() {
	c.t.Helper()
	results := make(chan error, 1)
	go func() {
		_, err := c.reader.ReadFrame()
		results <- err
	}()
	select {
	case err := <-results:
		if !errors.Is(err, io.EOF) {
			c.t.Fatalf("期望连接已关闭（io.EOF），实得: %v", err)
		}
	case <-time.After(5 * time.Second):
		c.t.Fatalf("连接未被关闭：错误帧之后还在等下一帧")
	}
}

func decodeResult[T any](t *testing.T, frame contracthub.Frame) T {
	t.Helper()
	var decoded T
	if err := frame.DecodeResult(&decoded); err != nil {
		t.Fatalf("解回执: %v", err)
	}
	return decoded
}

func expectCode(t *testing.T, frame contracthub.Frame, code string) {
	t.Helper()
	if frame.Error == nil {
		t.Fatalf("期望错误码 %s，实得成功回执: %s", code, string(frame.Result))
	}
	if frame.Error.Code != code {
		t.Fatalf("期望错误码 %s，实得 %s（message=%s）", code, frame.Error.Code, frame.Error.Message)
	}
}

// TestHelloRejectsWrongExpectedHub —— 判据 2 之一：expected_hub 不符 → HUB_MISMATCH，
// 且连接被关闭（不会带着「认错的板子」继续收命令）。
func TestHelloRejectsWrongExpectedHub(t *testing.T) {
	h := newHarness(t)
	c := h.dial()
	wrong := testHubUPID()
	wrong.BootID = "boot-after-reboot"
	reply := c.request(contracthub.MethodHello, map[string]any{
		"install_id":   testInstallID,
		"expected_hub": wrong,
	})
	expectCode(t, reply, contracthub.ErrCodeHubMismatch)
	if reply.Error.Remedy == "" {
		t.Errorf("HUB_MISMATCH 必须带 remedy（告诉运维下一步怎么做）")
	}
	t.Logf("HUB_MISMATCH 回执: %s / remedy=%s", reply.Error.Message, reply.Error.Remedy)
	c.expectClosed()
}

// TestHelloRejectsWrongInstallID —— 鉴权边界：install_id 必须与 endpoint 派生的一致。
func TestHelloRejectsWrongInstallID(t *testing.T) {
	h := newHarness(t)
	c := h.dial()
	reply := c.request(contracthub.MethodHello, map[string]any{"install_id": "someone-else"})
	expectCode(t, reply, contracthub.ErrCodeHubMismatch)
	c.expectClosed()
}

// TestHelloRejectsWrongProtoVersion —— 判据 2 之二：帧 v 不符 → VERSION_UNSUPPORTED。
func TestHelloRejectsWrongProtoVersion(t *testing.T) {
	h := newHarness(t)
	c := h.dial()
	c.writeRaw(fmt.Sprintf(`{"v":%d,"id":"c1","method":"hello","params":{"install_id":%q}}`,
		contracthub.ProtoVersion+1, testInstallID))
	reply := c.read()
	expectCode(t, reply, contracthub.ErrCodeVersionUnsupported)
	c.expectClosed()

	// 旧版本客户端（v2，wi-p5-approval-truth 之前的版本）：同样是
	// VERSION_UNSUPPORTED，**不许**因为"新字段可选"就放它进来（那会变成
	// "卡在但没选项"的半懂状态，比直接拒绝更难查）。
	old := h.dial()
	old.writeRaw(fmt.Sprintf(`{"v":2,"id":"c-old","method":"hello","params":{"install_id":%q,"driver_id":"old-driver","kind":"driver"}}`,
		testInstallID))
	oldReply := old.read()
	expectCode(t, oldReply, contracthub.ErrCodeVersionUnsupported)
	old.expectClosed()
	t.Logf("旧客户端(v2) hello → %s；当前协议 v%d", oldReply.Error.Code, contracthub.ProtoVersion)

	// 判据 2 的「连接不泄漏」：拒绝一条连接之后，新连接必须照常握手。
	fresh := h.dialAndHello()
	fresh.mustRequest(contracthub.MethodSessionList, map[string]any{})
}

// TestUnknownMethodIsRejectedWithoutKillingConnection —— 判据 2 之三：
// 契约外方法显式拒绝；帧结构没坏，所以这条连接可以继续用（拒绝不等于断线）。
func TestUnknownMethodIsRejectedWithoutKillingConnection(t *testing.T) {
	h := newHarness(t)
	c := h.dial()
	c.writeRaw(fmt.Sprintf(`{"v":%d,"id":"c9","method":"nope.do","params":{}}`, contracthub.ProtoVersion))
	reply := c.read()
	expectCode(t, reply, contracthub.LocalCodeUnknownMethod)

	// 同一条连接继续握手并取数据：证明是「回错」，不是「把连接读坏」。
	c.mustRequest(contracthub.MethodHello, map[string]any{"install_id": testInstallID})
	c.mustRequest(contracthub.MethodSessionList, map[string]any{})
}

// TestNotImplementedMethodsAreExplicit —— 未实现必须回显式错误码，不得静默成功。
//
// 观察者面（observer.*）已随 wi-p1-push-rpc 接线、驱动命令面（turn.*）与
// host.drained 随 wi-p2-host 接线，因此不在这张表里；它们各自的拒绝语义见
// TestTurnOnWithoutHostIsExplicit 与 TestObserverPushUnassembledStillRefusesExplicitly。
func TestNotImplementedMethodsAreExplicit(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	// wi-p3-lru 之后 session.resume / session.evict 已接线：给空参数会得到
	// SESSION_NOT_FOUND（显式拒绝），所以它们不再属于"未实现"。
	// 仍然未实现的是：交互答复（P5）与板→宿主的下行（驱动不该发）。
	for _, method := range []string{
		contracthub.MethodHostDeliver,
		contracthub.MethodHostInterrupt,
	} {
		reply := c.request(method, map[string]any{})
		expectCode(t, reply, LocalCodeMethodNotImplemented)
		if reply.Error.Remedy == "" {
			t.Errorf("%s: METHOD_NOT_IMPLEMENTED 必须带 remedy", method)
		}
		t.Logf("%s -> %s（%s）", method, reply.Error.Code, reply.Error.Message)
	}
}

// TestFirstFrameMustBeHello —— 没有 hello 就没有 install_id，板子不该替它猜。
func TestFirstFrameMustBeHello(t *testing.T) {
	h := newHarness(t)
	c := h.dial()
	reply := c.request(contracthub.MethodSessionList, map[string]any{})
	expectCode(t, reply, contracthub.ErrCodeHubMismatch)
	c.expectClosed()
}

// TestHelloReportsImplementedMethods —— 握手回执要能回答「这块板会做什么」。
func TestHelloReportsImplementedMethods(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	result := decodeResult[helloResult](t, c.helloReply)
	if result.ProtoVersion != contracthub.ProtoVersion {
		t.Errorf("hello.proto_version=%d want %d", result.ProtoVersion, contracthub.ProtoVersion)
	}
	if !result.Hub.Equal(testHubUPID()) {
		t.Errorf("hello.hub=%+v want %+v", result.Hub, testHubUPID())
	}
	want := []string{
		"board.shutdown",
		"board.state",
		"execution.subagent_list",
		"hello",
		"host.append",
		"host.approval.closed",
		"host.approval.open",
		"host.deregister",
		"host.drained",
		"host.heartbeat",
		"host.register",
		"host.subsession.exited",
		"host.subsession.progress",
		"host.subsession.spawned",
		"interaction.answer",
		"observer.ack",
		"observer.register",
		"observer.unregister",
		"orphan.dispose",
		"orphan.list",
		"session.create",
		"session.evict",
		"session.history",
		"session.list",
		"session.pin",
		"session.resume",
		"session.snapshot",
		"session.unpin",
		"turn.off",
		"turn.on",
	}
	if len(result.Implemented) != len(want) {
		t.Fatalf("implemented=%v want %v", result.Implemented, want)
	}
	for i, method := range want {
		if result.Implemented[i] != method {
			t.Fatalf("implemented=%v want %v", result.Implemented, want)
		}
	}
	t.Logf("hello -> hub=%s implemented=%v", result.Hub.Key(), result.Implemented)
}

// TestSessionListReturnsIndexContent —— 判据 3：经管道返回真实 SessionIndex 内容。
func TestSessionListReturnsIndexContent(t *testing.T) {
	h := newHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-a", State: contracthub.SessionStateActive, Title: "第一条",
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-b", State: contracthub.SessionStateIdle, Title: "被钉住的",
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		PinReasons: []contracthub.PinReason{contracthub.PinReasonUserPinned},
	})
	c := h.dialAndHello()
	result := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 2 || len(result.Sessions) != 2 {
		t.Fatalf("session.list count=%d sessions=%d want 2", result.Count, len(result.Sessions))
	}
	if result.Sessions[0].SessionID != "session-a" || result.Sessions[0].Title != "第一条" {
		t.Errorf("session.list[0]=%+v", result.Sessions[0])
	}
	if result.Sessions[1].SessionID != "session-b" {
		t.Errorf("session.list[1]=%+v", result.Sessions[1])
	}
	t.Logf("session.list -> %s", mustJSON(result))
}

// TestBoardStateReturnsIndexContentAndIdentity —— 判据 3：board.state 同源 + 带板身份。
func TestBoardStateReturnsIndexContentAndIdentity(t *testing.T) {
	h := newHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-a", State: contracthub.SessionStateActive, UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-b", State: contracthub.SessionStateActive, UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		BusyReasons: []contracthub.BusyReason{contracthub.BusyReasonTurnActive},
	})
	c := h.dialAndHello()
	result := decodeResult[boardStateResult](t, c.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if len(result.Sessions) != 2 {
		t.Fatalf("board.state sessions=%d want 2", len(result.Sessions))
	}
	if result.BusyCount != 1 {
		t.Errorf("busy_count=%d want 1", result.BusyCount)
	}
	if !result.Hub.Equal(testHubUPID()) {
		t.Errorf("board.state.hub=%+v", result.Hub)
	}
	if result.GeneratedAt != fixedNow.Format(time.RFC3339Nano) {
		t.Errorf("generated_at=%q want %q", result.GeneratedAt, fixedNow.Format(time.RFC3339Nano))
	}
	t.Logf("board.state -> %s", mustJSON(result))
}

// TestSessionCreateWritesIndexAndRejectsDuplicate —— 索引类方法必须真落索引，
// 重复创建显式拒绝（不做静默 upsert，否则会抹掉别人写的行）。
func TestSessionCreateWritesIndexAndRejectsDuplicate(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	created := decodeResult[contracthub.SessionCreateResult](t, c.mustRequest(contracthub.MethodSessionCreate,
		map[string]any{"session_id": "session-new", "title": "新建"}))
	if !created.Created || created.Session.SessionID != "session-new" {
		t.Fatalf("session.create 回执: %s", mustJSON(created))
	}
	if created.Session.State != contracthub.SessionStateDormant {
		t.Errorf("state=%q want dormant（P1 不起宿主，只落索引行）", created.Session.State)
	}
	stored, err := h.index.Get(context.Background(), "session-new")
	if err != nil || stored.Title != "新建" {
		t.Fatalf("索引里没有这一行: %+v err=%v", stored, err)
	}
	expectCode(t, c.request(contracthub.MethodSessionCreate, map[string]any{"session_id": "session-new"}),
		contracthub.ErrCodeSessionBusy)
}

// TestCloseReleasesConnections —— 关闭时在途连接必须被打断（否则进程退不干净）。
func TestCloseReleasesConnections(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	if err := h.server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	c.expectClosed()
	err := <-h.done
	if err != nil {
		t.Fatalf("Serve 在 Close 后返回错误: %v", err)
	}
	h.done <- err // 让 Cleanup 里的读取仍然成立（Close/Serve 都幂等）
}

func mustPut(t *testing.T, index apphub.SessionIndex, entry contracthub.SessionEntry) {
	t.Helper()
	if err := index.Put(context.Background(), entry); err != nil {
		t.Fatalf("索引 Put %s: %v", entry.SessionID, err)
	}
}

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err.Error()
	}
	return string(encoded)
}
