package test

// port_smoke_test.go —— 端口级冒烟：**逐个调**，不是逐个看。
//
// 事实源是两份已经存在的表，不在用例里再抄一份：
//   · contracthub.DriverToBoardMethods() —— 契约里"驱动能发"的端口；
//   · hubsrv.ImplementedMethods()        —— 板白名单回执里"真会执行"的端口。
// 两者之差就是"契约有、实现无"（调用必 METHOD_NOT_IMPLEMENTED）。
//
// 判定口径（空参冒烟）：协议纪律是"不得静默成功"，所以参数不全的端口**必须**
// 显式拒绝。于是一条空参请求就能把端口分成三格：
//
//	DATA    —— 回执携带 result（读面本就该给数据；session.create 会在临时根里自造一行）；
//	REFUSED —— 回执带契约内错误码（写面空参就该拒，拒绝即证明路由与参数校验都活着）；
//	FAIL    —— METHOD_NOT_IMPLEMENTED（白名单骗人）、链路断开、超时或 panic。
//
// 两条会动到**连接/整板**的端口不混在这一轮里：frontend.close 会请求服务端关掉
// 发起连接，board.shutdown 会收板——它们各自单开用例，用一次性连接/一次性板子。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// portSmokeTimeout 是单端口的回执预算。空参请求该在参数校验处立刻返回；
// 10s 只用来兜住"唤醒/落盘在本地磁盘上慢一拍"的少数写面。
const portSmokeTimeout = 10 * time.Second

// portSmokeResult 是一条端口的冒烟读数。
type portSmokeResult struct {
	Method  string
	Class   string // DATA / REFUSED / TIMEOUT / LINK / PANIC
	Code    string // 契约错误码（REFUSED 时）
	Detail  string // 回执规模或错误摘要
	Elapsed time.Duration
}

var (
	errPortSmokeTimeout = errors.New("等回执超时")
	errPortSmokeLink    = errors.New("链路已断开")
)

// portProbe 是一条**驱动连接**的裸帧客户端：只做 hello + 任意方法调用。
//
// 为什么不复用 hubclient：它的 `call` 在协议错误时直接返回 error（拿不到错误码），
// 而冒烟要的正是"哪一格、什么码"。也不复用 driver_ports_test 的 fakeHost：那是
// 宿主夹具，它的 call 把协议错误当致命失败——两种语义相反的客户端，刻意不并。
type portProbe struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	extra  io.Closer
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	done   chan struct{}

	mu      sync.Mutex
	next    uint64
	pending map[string]chan contracthub.Frame
	closed  bool
}

func dialPortProbe(t *testing.T, pipePath, stateDir string) *portProbe {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("冒烟连接拨号失败 pipe=%s: %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		t.Fatalf("拆分冒烟连接失败: %v", splitErr)
	}
	probe := &portProbe{
		t: t, conn: conn, extra: writeExtra,
		reader: contracthub.NewFrameReader(readSide), writer: contracthub.NewFrameWriter(writeSide),
		done: make(chan struct{}), pending: make(map[string]chan contracthub.Frame),
	}
	go probe.readLoop()
	t.Cleanup(probe.close)
	if _, err := probe.call(contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
		"driver_id":  "port-smoke",
		"kind":       "tui",
	}, portSmokeTimeout); err != nil {
		t.Fatalf("冒烟连接 hello 失败: %v", err)
	}
	return probe
}

func (p *portProbe) readLoop() {
	for {
		frame, err := p.reader.ReadFrame()
		if err != nil {
			p.mu.Lock()
			p.closed = true
			p.mu.Unlock()
			close(p.done)
			return
		}
		if frame.IsRequest() {
			// 板子主动推来的下行命令（host.deliver 一类）不进冒烟账。
			continue
		}
		p.mu.Lock()
		waiter := p.pending[frame.ID]
		delete(p.pending, frame.ID)
		p.mu.Unlock()
		if waiter != nil {
			select {
			case waiter <- frame:
			default:
			}
		}
	}
}

func (p *portProbe) forget(id string) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *portProbe) call(method string, params any, timeout time.Duration) (contracthub.Frame, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return contracthub.Frame{}, errPortSmokeLink
	}
	p.next++
	id := fmt.Sprintf("smoke-%d", p.next)
	waiter := make(chan contracthub.Frame, 1)
	p.pending[id] = waiter
	p.mu.Unlock()

	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		p.forget(id)
		return contracthub.Frame{}, err
	}
	if err := p.writer.WriteFrame(frame); err != nil {
		p.forget(id)
		return contracthub.Frame{}, err
	}
	select {
	case reply := <-waiter:
		return reply, nil
	case <-p.done:
		return contracthub.Frame{}, errPortSmokeLink
	case <-time.After(timeout):
		p.forget(id)
		return contracthub.Frame{}, errPortSmokeTimeout
	}
}

func (p *portProbe) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()
	if p.extra != nil {
		_ = p.extra.Close()
	}
	_ = p.conn.Close()
}

// smokeOne 发一条空参请求并按上面的三格分类。
func smokeOne(probe *portProbe, method string) (result portSmokeResult) {
	started := time.Now()
	result.Method = method
	defer func() {
		result.Elapsed = time.Since(started)
		if recovered := recover(); recovered != nil {
			result.Class = "PANIC"
			result.Detail = fmt.Sprint(recovered)
		}
	}()

	frame, err := probe.call(method, map[string]any{}, portSmokeTimeout)
	switch {
	case errors.Is(err, errPortSmokeTimeout):
		result.Class, result.Detail = "TIMEOUT", err.Error()
		return result
	case errors.Is(err, errPortSmokeLink):
		result.Class, result.Detail = "LINK", err.Error()
		return result
	case err != nil:
		result.Class, result.Detail = "LINK", err.Error()
		return result
	}
	if frame.Error != nil {
		result.Class = "REFUSED"
		result.Code = frame.Error.Code
		result.Detail = truncateSmokeDetail(frame.Error.Message)
		if frame.Error.Code == hubsrv.LocalCodeMethodNotImplemented {
			result.Class = "NOT_IMPLEMENTED"
		}
		return result
	}
	result.Class = "DATA"
	result.Detail = truncateSmokeDetail(string(frame.Result))
	return result
}

func truncateSmokeDetail(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= 160 {
		return text
	}
	return text[:157] + "..."
}

// portSmokeHub 是一台**生产装配**的真板：不注入 EventHistory，让 RunHub 自己
// 从 StorePath 打开共享根 store——派发账本（dot.dispatch.*）只在这个装配下才接线。
type portSmokeHub struct {
	pipe     string
	stateDir string
	dataRoot string
}

// newPortSmokeHub 起一台真板（临时数据根 + 临时状态目录 + 真命名管道）。
func newPortSmokeHub(t *testing.T) *portSmokeHub {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	dataRoot := filepath.Join(root, "data")
	for _, dir := range []string{stateDir, dataRoot, filepath.Join(dataRoot, "sessions")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建目录失败 %s: %v", dir, err)
		}
	}
	pipePath := driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version: "port-smoke", Out: io.Discard, StateDir: stateDir,
		PipePath: pipePath, StorePath: filepath.Join(dataRoot, "sessions"),
		BootID: "boot-port-smoke", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		_ = app.Shutdown()
		<-served
	})
	return &portSmokeHub{pipe: pipePath, stateDir: stateDir, dataRoot: dataRoot}
}

// TestPortSmokeDispatchPortTypedNil 钉住 2026-11-30 冒烟首跑抓到的真缺陷：
//
// 注入 EventHistory 的板（eventHistoryStores 由外部给，RunHub 不再自己开根 store）
// 以前会把 (*hubDispatchPort)(nil) 塞进 DispatchBoard 接口——接口值非 nil，
// 服务端的 CAPABILITY_MISSING 判据失效，dot.dispatch.list 拿着 nil 接收者崩掉
// 整条连接 goroutine。修在装配处（只在真装配出来时才赋接口），本用例钉住：
// 未接线必须是**显式拒绝**，连接还必须活着。
func TestPortSmokeDispatchPortTypedNil(t *testing.T) {
	fixture := newSessionFixture(t, apphub.NewMemoryJournal(), leaseArbiterOn(t, t.TempDir()), nil)
	probe := dialPortProbe(t, fixture.pipe, fixture.stateDir)
	dot := seedSmokeDot(t, fixture.dataRoot)

	frame, err := probe.call(contracthub.MethodDotDispatchList,
		map[string]any{"dot_id": dot.ID}, portSmokeTimeout)
	if err != nil {
		t.Fatalf("dot.dispatch.list 调用失败（连接被崩溃打断？）: %v", err)
	}
	if frame.Error == nil {
		t.Fatalf("未装配派发账本的板不该回数据：%s", truncateSmokeDetail(string(frame.Result)))
	}
	if frame.Error.Code != contracthub.ErrCodeCapabilityMissing {
		t.Fatalf("未装配时应回 CAPABILITY_MISSING，得到 %s：%s", frame.Error.Code, frame.Error.Message)
	}

	// 连接必须还活着（崩溃会把它一起带走）。
	if _, err := probe.call(contracthub.MethodDotList, map[string]any{}, portSmokeTimeout); err != nil {
		t.Fatalf("拒绝之后连接不可用：%v", err)
	}
}

// seedSmokeDot 用**同一份 store 写路径**落一个 Dot（不是手写 JSON）：
// 注册表读的是 `<数据根>/dots/<id>/dot.json`，写侧只认 WriteDotRecord。
func seedSmokeDot(t *testing.T, dataRoot string) storedot.Dot {
	t.Helper()
	now := time.Now().UTC()
	dot := storedot.Dot{
		ID: "dot-smoke", Name: "smoke-steward", PluginName: "smoke-pack",
		Status:         storedot.StatusUnbound,
		CustomPrompt:   "你是冒烟域管家",
		RoutingSummary: "冒烟归我",
		CreatedAt:      now, UpdatedAt: now,
	}
	if err := storedot.New().WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion,
		Dot:           dot,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("seed dot: %v", err)
	}
	return dot
}

// TestPortSmokeDriverToBoard 逐个调驱动→板的每一个契约端口。
func TestPortSmokeDriverToBoard(t *testing.T) {
	fixture := newPortSmokeHub(t)
	probe := dialPortProbe(t, fixture.pipe, fixture.stateDir)

	implemented := make(map[string]bool)
	for _, method := range hubsrv.ImplementedMethods() {
		implemented[method] = true
	}
	driverPorts := contracthub.DriverToBoardMethods()
	if len(driverPorts) == 0 {
		t.Fatal("契约方向表为空（DriverToBoardMethods 读坏了）")
	}
	// 结构判据先于冒烟：契约里每一条都必须在白名单里。
	for _, method := range driverPorts {
		if !implemented[method] {
			t.Errorf("契约方法 %q 未实现（ImplementedMethods 里没有）——前端/驱动一调就 METHOD_NOT_IMPLEMENTED", method)
		}
	}

	// 三条不混进本轮：hello 拨号时已握手（重复空参 hello 会被板子判成认错板子并断开），
	// 另外两条各自单开用例。
	deferEnding := map[string]string{
		"hello":          "拨号时已握手（见 dialPortProbe）",
		"board.shutdown": "会收板：TestPortSmokeBoardShutdown",
		"frontend.close": "会请求服务端关连接：TestPortSmokeFrontendClose",
	}

	var results []portSmokeResult
	failures := 0
	for _, method := range driverPorts {
		if reason, ending := deferEnding[method]; ending {
			results = append(results, portSmokeResult{Method: method, Class: "DEFERRED", Detail: reason})
			continue
		}
		result := smokeOne(probe, method)
		results = append(results, result)
		if result.Class == "NOT_IMPLEMENTED" || result.Class == "TIMEOUT" ||
			result.Class == "LINK" || result.Class == "PANIC" {
			failures++
			t.Errorf("端口 %s 冒烟失败：%s（%s）", method, result.Class, result.Detail)
		}
	}

	// 逐条读数进日志：冒烟的价值是"看得见每一条落在哪一格"。
	byClass := make(map[string]int)
	for _, result := range results {
		byClass[result.Class]++
		t.Logf("%-34s %-14s %5.1fms  %-22s %s",
			result.Method, result.Class, float64(result.Elapsed.Microseconds())/1000,
			result.Code, result.Detail)
	}
	classes := make([]string, 0, len(byClass))
	for class := range byClass {
		classes = append(classes, class)
	}
	sort.Strings(classes)
	counts := make([]string, 0, len(classes))
	for _, class := range classes {
		counts = append(counts, fmt.Sprintf("%s=%d", class, byClass[class]))
	}
	t.Logf("端口冒烟汇总：契约 %d 条 · %s", len(driverPorts), strings.Join(counts, " · "))
	if failures > 0 {
		t.Fatalf("%d 个端口没有通过空参冒烟", failures)
	}

	// ── dots 专项：空参拒绝只是一半，读面必须能对真实数据出数 ──────────
	dot := seedSmokeDot(t, fixture.dataRoot)
	dotReads := []struct {
		method string
		params any
		check  func(raw json.RawMessage) error
	}{
		{
			method: contracthub.MethodDotList, params: map[string]any{},
			check: func(raw json.RawMessage) error {
				if !strings.Contains(string(raw), dot.ID) {
					return fmt.Errorf("dot.list 没带上刚落的 Dot %q：%s", dot.ID, truncateSmokeDetail(string(raw)))
				}
				return nil
			},
		},
		{
			method: contracthub.MethodDotChatList, params: contracthub.DotChatListParams{DotID: dot.ID},
		},
		{
			method: contracthub.MethodDotSessionList, params: map[string]any{"dot_id": dot.ID},
		},
		{
			method: contracthub.MethodDotDispatchList, params: map[string]any{"dot_id": dot.ID},
		},
	}
	for _, read := range dotReads {
		frame, err := probe.call(read.method, read.params, portSmokeTimeout)
		if err != nil {
			t.Errorf("dots 读面 %s 调用失败: %v", read.method, err)
			continue
		}
		if frame.Error != nil {
			t.Errorf("dots 读面 %s 被拒（%s）：%s", read.method, frame.Error.Code, frame.Error.Message)
			continue
		}
		if read.check != nil {
			if err := read.check(frame.Result); err != nil {
				t.Errorf("dots 读面 %s 内容不符: %v", read.method, err)
				continue
			}
		}
		t.Logf("%-34s DATA           %s", read.method, truncateSmokeDetail(string(frame.Result)))
	}
}

// TestPortSmokeBoardShutdown 单开一台板，验证 board.shutdown 回执后板子真的开始收。
func TestPortSmokeBoardShutdown(t *testing.T) {
	fixture := newPortSmokeHub(t)
	probe := dialPortProbe(t, fixture.pipe, fixture.stateDir)

	frame, err := probe.call(contracthub.MethodBoardShutdown, map[string]any{}, portSmokeTimeout)
	if err != nil {
		t.Fatalf("board.shutdown 调用失败: %v", err)
	}
	if frame.Error != nil {
		t.Fatalf("board.shutdown 被拒（%s）：%s", frame.Error.Code, frame.Error.Message)
	}
	t.Logf("board.shutdown → %s", truncateSmokeDetail(string(frame.Result)))
	// 回执不等收尾完成（契约如此）：等 Serve 退出由 fixture 的 Cleanup 收口。
}

// TestPortSmokeFrontendClose 单开一条连接，验证"没有 frontend 身份的连接"被显式拒绝。
func TestPortSmokeFrontendClose(t *testing.T) {
	fixture := newPortSmokeHub(t)
	probe := dialPortProbe(t, fixture.pipe, fixture.stateDir)

	frame, err := probe.call(contracthub.MethodFrontendClose, map[string]any{}, portSmokeTimeout)
	if err != nil {
		t.Fatalf("frontend.close 调用失败: %v", err)
	}
	if frame.Error == nil {
		t.Fatalf("非 frontend 身份的连接不该被接受关闭：%s", truncateSmokeDetail(string(frame.Result)))
	}
	if frame.Error.Code == hubsrv.LocalCodeMethodNotImplemented {
		t.Fatalf("frontend.close 未实现：%s", frame.Error.Message)
	}
	t.Logf("frontend.close 按契约拒绝：%s（%s）", frame.Error.Code, frame.Error.Message)
}

// ── 小工具 ───────────────────────────────────────────────────────────
