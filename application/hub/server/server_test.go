package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	settingsowner "github.com/RedHuang-0622/seelex/application/hub/settings"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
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
	if opts.BoardPresence == nil {
		opts.BoardPresence = &boardunit.Presence{}
	}
	if opts.SessionResidency == nil {
		opts.SessionResidency = sessionunit.New(sessionunit.Options{
			Index: opts.Index, EventHistory: opts.EventHistory, Push: opts.Push, Now: opts.Now,
		})
	}
	if opts.SubagentProjection == nil {
		opts.SubagentProjection = subagentunit.Projection{}
	}
	if opts.Settings == nil {
		opts.Settings = settingsowner.New()
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	h := &harness{t: t, path: path, index: opts.Index, push: opts.Push, server: srv, done: done}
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
		// 红点时把服务端的日志带出来：没有它，一条「hello 等不到回帧」只剩客户端
		// 一句话，看不出服务端到底有没有收这条连接（本工作项就是靠它定位的）。
		if t.Failed() && h.logs != nil {
			t.Logf("服务端日志:\n%s", h.logs.String())
		}
	})
	return h
}

// client 是驱动侧的最小实现：一个帧读写器 + **同一时刻只有一次读在飞** + 超时取帧。
//
// 为什么要"单飞读"：判据有两类读法——「等一帧」与「这段时间不该有帧」。早先每种
// 读法各起一个 goroutine 直接揍 c.reader，预算到点后那个 goroutine 还活着并继续
// 阻塞在 ReadFrame 上：下一次读就是两条协程同时读同一个 bufio.Reader（`-race`
// 直接红，verifier 实测 5 条里 4 条是它），而且它会**偷走**下一帧，让"没有帧"
// 这条判据本身不可信。
//
// 现在 FrameReader 只有一个主人，且一次只有一个在飞的读：超时的语义只是"这一轮
// 不等了"，那次读**留在飞**，下一次取帧复用它的结果（不另起第二个读者、不丢帧）。
// 也刻意**不**预读：不读的连接必须真的没人读（"观察者故意不读 → 管道写满 →
// 写超时摘掉它"那条判据靠的就是这个）。
type client struct {
	t          *testing.T
	conn       io.ReadWriteCloser
	writer     *contracthub.FrameWriter
	reader     *contracthub.FrameReader
	helloReply contracthub.Frame

	// raw 是"绕过编码器直接写一行"用的写侧（writeRaw 专用）：它与 reader 分属
	// 两份句柄，否则"边读边写原始帧"就是同一个 poll.FD 上的并发读写。
	raw io.Writer
	// writeExtra 是拆分出来的写句柄（Windows 上有；没有就是 nil）：
	// 断开连接必须两份都关，只关一侧对端看不到 EOF（真管道不会松手）。
	writeExtra io.Closer

	readMu  sync.Mutex
	pending chan frameRead
}

// frameRead 是读协程交出的一份读数（帧或错误，二选一）。
type frameRead struct {
	frame contracthub.Frame
	err   error
}

// errReadBudget 表示"预算内没有帧"（不是连接出错，调用方自己决定算过还是算错）。
var errReadBudget = errors.New("读帧预算内没有帧")

// inFlight 返回"正在飞的那次读"的结果通道；没有就起一个。
//
// 关键不变量：c.reader 上永远不会有两个同时进行的 ReadFrame —— 发起新读的唯一入口
// 就是这里，而这里在上一份结果被取走之前不会再造第二份。
func (c *client) inFlight() chan frameRead {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.pending == nil {
		result := make(chan frameRead, 1)
		c.pending = result
		go func() {
			frame, err := c.reader.ReadFrame()
			result <- frameRead{frame: frame, err: err}
		}()
	}
	return c.pending
}

// release 放行下一次读（结果已经被取走了）。
func (c *client) release(result chan frameRead) {
	c.readMu.Lock()
	if c.pending == result {
		c.pending = nil
	}
	c.readMu.Unlock()
}

// next 在预算内取下一帧；不碰 testing.T（后台收帧也用得上）。
//
// 预算到点只表示"这一轮不等了"：那次读留在飞，下一次 next 复用它 —— 这正是
// "超时之后不许留第二个读者"的实现。
func (c *client) next(budget time.Duration) (contracthub.Frame, error) {
	result := c.inFlight()
	select {
	case read := <-result:
		c.release(result)
		return read.frame, read.err
	case <-time.After(budget):
		return contracthub.Frame{}, errReadBudget
	}
}

// nextBlocking 等下一帧直到连接给出结果（后台收帧协程用：它只随连接结束退出）。
func (c *client) nextBlocking() (contracthub.Frame, error) {
	result := c.inFlight()
	read := <-result
	c.release(result)
	return read.frame, read.err
}

func (h *harness) dial() *client {
	h.t.Helper()
	conn, err := Dial(context.Background(), h.path, 5*time.Second)
	if err != nil {
		h.t.Fatalf("Dial(%q): %v", h.path, err)
	}
	// 读写分用两份句柄，理由与服务端 serveConn 逐字相同（duplex_windows.go）：
	// Windows 上同一个 poll.FD 并发读+写是数据竞争。读是在自己的 goroutine 上飞的
	// （见 client 的单飞读），而写请求在主 goroutine 上，所以驱动侧也要拆。
	readSide, writeSide, writeExtra, splitErr := SplitDuplex(conn)
	if splitErr != nil {
		h.t.Logf("Dial(%q): 读写句柄拆分失败（读与写共用同一份句柄）: %v", h.path, splitErr)
		readSide, writeSide, writeExtra = conn, conn, nil
	}
	c := &client{t: h.t, conn: conn, raw: writeSide, writeExtra: writeExtra,
		writer: contracthub.NewFrameWriter(writeSide), reader: contracthub.NewFrameReader(readSide)}
	h.t.Cleanup(func() { c.close() })
	return c
}

// close 断开这条连接：拆开的两份句柄都要关。
//
// 只关一侧时对端看不到 EOF（真管道不会因为一半句柄关闭就松手），观察者也就不会被
// 摘掉 —— 这正是"关了连接观察者必须掉"那几条判据要的语义。
func (c *client) close() {
	if c.writeExtra != nil {
		_ = c.writeExtra.Close()
	}
	_ = c.conn.Close()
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
	if _, err := io.WriteString(c.raw, line+"\n"); err != nil {
		c.t.Fatalf("写原始帧: %v", err)
	}
}

func (c *client) read() contracthub.Frame {
	c.t.Helper()
	frame, err := c.next(5 * time.Second)
	if err != nil {
		if errors.Is(err, errReadBudget) {
			// 超时这一支把全部协程栈打出来：服务端有没有在收这条连接（serveConn 在不在、
			// Accept 卡在哪）是「hello 等不到回帧」唯一能区分开的证据。
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			c.t.Logf("全栈:\n%s", buf[:n])
			c.t.Fatalf("读帧超时 %s：服务端没有回帧（静默成功与静默丢弃都是错）", 5*time.Second)
		}
		c.t.Fatalf("读帧: %v", err)
	}
	return frame
}

// expectClosed 断言这条连接已经被服务端关掉（读完 EOF）。
func (c *client) expectClosed() {
	c.t.Helper()
	_, err := c.next(5 * time.Second)
	switch {
	case errors.Is(err, io.EOF):
		// 正是期望：服务端把这条连接关掉了。
	case errors.Is(err, errReadBudget):
		c.t.Fatalf("连接未被关闭：错误帧之后还在等下一帧")
	case err == nil:
		c.t.Fatalf("期望连接已关闭（读帧必得 io.EOF），实得还有一帧")
	default:
		c.t.Fatalf("期望连接已关闭（io.EOF），实得: %v", err)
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
		"account.balance",
		"account.delete",
		"account.details",
		"account.list",
		"account.select",
		"account.upsert",
		"account.window",
		"board.shutdown",
		"board.state",
		"browser.action",
		"conversation.chat",
		"conversation.recover",
		"conversation.view",
		"cursor.ack",
		"dot.cancel.dispatch",
		"dot.chat.create",
		"dot.chat.delete",
		"dot.chat.invite",
		"dot.chat.leave",
		"dot.chat.list",
		"dot.chat.summon",
		"dot.dispatch.create",
		"dot.dispatch.list",
		"dot.edit",
		"dot.list",
		"dot.resume.worker",
		"dot.revoke",
		"dot.session.continue",
		"dot.session.delete",
		"dot.session.end",
		"dot.session.list",
		"dot.share",
		"execution.subagent_list",
		"frontend.close",
		"goal.continue",
		"goal.pause",
		"hello",
		"history.search",
		"host.append",
		"host.approval.closed",
		"host.approval.open",
		"host.deregister",
		"host.drained",
		"host.event.publish",
		"host.heartbeat",
		"host.register",
		"host.subsession.exited",
		"interaction.answer",
		"media.attach",
		"media.attach_document",
		"media.read",
		"media.read_document",
		"media.resolve",
		"media.resolve_document",
		"memory.enqueue",
		"memory.pause",
		"memory.resume",
		"memory.rollback",
		"memory.status",
		"observer.ack",
		"observer.register",
		"observer.unregister",
		"orphan.dispose",
		"orphan.list",
		"policy.read",
		"policy.write",
		"prompt.optimize",
		"queue.commit",
		"queue.recall",
		"queue.reorder",
		"reference.tool_result",
		"role_session.read",
		"runtime.tool_capabilities",
		"runtime.tool_capabilities.set",
		"schedule.edit",
		"schedule.list",
		"session.archive",
		"session.attach",
		"session.composer_activity",
		"session.create",
		"session.delete",
		"session.edit_and_fork",
		"session.events",
		"session.evict",
		"session.fork",
		"session.history",
		"session.input_index",
		"session.list",
		"session.meta",
		"session.pin",
		"session.resume",
		"session.snapshot",
		"session.unpin",
		"telemetry.configure",
		"telemetry.status",
		"tool_record.board",
		"topology.domain.breakthrough",
		"topology.domain.upsert",
		"topology.edge.remove",
		"topology.edge.upsert",
		"topology.ego",
		"topology.log.read",
		"topology.notify",
		"turn.off",
		"turn.on",
		"view.attach",
		"view.detach",
		"work_item.board",
		"work_item.write",
		"workspace.read",
		"workspace.write",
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

func TestSessionListHidesTeamworkExecutionSessions(t *testing.T) {
	h := newHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "sess_1", State: contracthub.SessionStateActive, Title: "main",
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "sess_1-team-exec", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "sess_1-team-exec-wi-wi-a", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})

	c := h.dialAndHello()
	result := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 1 || len(result.Sessions) != 1 || result.Sessions[0].SessionID != "sess_1" {
		t.Fatalf("session.list exposed teamwork execution sessions: %+v", result)
	}
}

func TestSessionListKeepsRegisteredSubsessionWithArbitraryID(t *testing.T) {
	// v34/B4（E11/D21）反转了旧口径：hub 不再剔除下级会话——subagent 对 hub 是需要
	// 管理的会话，显示由客户端按 `is_subsession` 自己过滤。这里钉住"两行都在、下级行
	// 带着标记"，防止有人把过滤重新塞回服务端的列表投影。
	h := newHarness(t)
	parentClient := h.dialAndHello()
	parentUPID := contracthub.UPID{SessionID: "s-cbd3d3b074108b2e", PID: 1001, StartedAt: fixedNow}
	parentReg := decodeResult[contracthub.HostRegisterResult](t, parentClient.mustRequest(
		contracthub.MethodHostRegister, map[string]any{"upid": parentUPID},
	))

	childClient := h.dialAndHello()
	childUPID := contracthub.UPID{SessionID: "pyproject-read", PID: 1002, StartedAt: fixedNow}
	childClient.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": childUPID,
		"parent": map[string]any{
			"parent_upid": parentReg.Lease.UPID.Key(),
			"sub_id":      "pyproject-read",
			"pid":         1002,
			"kind":        "subagent",
		},
	})

	client := h.dialAndHello()
	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	if result.Count != 2 || len(result.Sessions) != 2 {
		t.Fatalf("session.list 应保留上级与下级两行：%+v", result)
	}
	flags := map[string]bool{}
	for _, entry := range result.Sessions {
		flags[entry.SessionID] = entry.IsSubsession
	}
	if flags["pyproject-read"] != true {
		t.Fatalf("下级行必须带 is_subsession 标记：%+v", result.Sessions)
	}
	if flags["s-cbd3d3b074108b2e"] != false {
		t.Fatalf("上级行不得被标成下级：%+v", result.Sessions)
	}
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
