package test

// driver_session_turn_faces_test.go —— wi-m2-session-turn（D25）的判据。
//
// 「三处」指的是同一个方法必须在三个地方都成立、且**只有这三种落法**：
//
//	① 板侧：`contract/hub` 的方法常量 + `application/hub/server` 的 handler 表；
//	② 驱动 wire：`driver/hubclient` 的实现（端口包不认识线上类型）；
//	③ 端口：`driver/port` 的接口方法 + `boot.DriverPorts` 的字段。
//
// 本文件两半，对应交付物的两条判据：
//
//	TestSessionTurnMethodFacesArePinned  把对照表变成机器判据（契约 / 板两处必须
//	   **同时**有或同时没有；方向错投与"端口先声明着"都会红）。
//	TestDriverTurnFacesOverHubPipe       真管道往返：turn.on（含 client_msg_id 幂等
//	   重投）、turn.off → host.interrupt，以及两条负向错误码。
//
// 为什么这些不属于"重复覆盖"：`driver_ports_test.go` 只走到 turn.on 的
// host.deliver；`driver_read_ports_test.go` 只走 session.snapshot / history /
// interaction.answer。**turn.off 与幂等重投此前一条真管道用例都没有**——
// 端口上声明了、线上却没人验过，正是 D17 说的那种装饰。

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// methodFace 是"三处对照表"的一行。
//
// board=true 表示板上**今天就有** handler：这一格会同时要求契约常量存在、方向是
// 驱动→板、并且真的在 `ImplementedMethods()` 里（板用这张表回 hello，驱动据此
// 判断能力，两者漂了就是"驱动以为有、按下去是 METHOD_NOT_IMPLEMENTED"）。
//
// board=false 表示这一格**板上没有**：它只能是 mono 专有端口，契约与板必须**同缺**
// （只补一半 = 驱动打一条板上不存在的帧，回 METHOD_NOT_IMPLEMENTED，还是在运行时
// 才炸）。要补就先在 §2 台账记账 + 升 ProtoVersion（C3），不许在驱动侧先声明着。
type methodFace struct {
	method string // 线上方法名
	port   string // 端口那一格（哪个接口的哪个方法）
	wire   string // 驱动 wire 实现（`driver/hubclient`）
	board  bool   // 板上今天是否真有 handler
}

// sessionTurnFaces 就是交付物里那张表，一行一格（顺序照 GUI 按键链：列表 →
// 一屏 → 翻页 → 生命周期 → 回合 → 裁决）。
func sessionTurnFaces() []methodFace {
	return []methodFace{
		{contracthub.MethodSessionList, "port.Catalog.ListSessions", "Client.ListSessions", true},
		{contracthub.MethodSessionSnapshot, "port.Reads.Snapshot", "Client.Snapshot", true},
		{contracthub.MethodSessionHistory, "port.Reads.History", "Client.History", true},
		{contracthub.MethodSessionCreate, "port.SessionLifecycle.CreateSession", "Client.CreateSession", true},
		{contracthub.MethodSessionResume, "port.SessionLifecycle.ResumeSession", "Client.ResumeSession", true},
		{contracthub.MethodSessionEvict, "port.SessionLifecycle.EvictSession", "Client.EvictSession", true},
		{contracthub.MethodSessionPin, "port.SessionLifecycle.SetSessionPinned(true)", "Client.SetSessionPinned", true},
		{contracthub.MethodSessionUnpin, "port.SessionLifecycle.SetSessionPinned(false)", "Client.SetSessionPinned", true},
		{contracthub.MethodTurnOn, "port.Turns.StartTurn", "Client.StartTurn", true},
		{contracthub.MethodTurnOff, "port.Turns.StopTurn", "Client.StopTurn", true},
		{contracthub.MethodInteractionAnswer, "port.Answers.AnswerInteraction", "Client.AnswerInteraction", true},
		// 这一行是"端口有声明、板上没有"的唯一一格：mono 专有（别名/排序位）。
		// 置顶在线上由 session.pin/unpin 承载，所以驱动面**不需要**它。
		{"session.meta", "port.SessionMetaWriter.SetSessionMeta", "（无：mono 专有）", false},
	}
}

// TestSessionTurnMethodFacesArePinned 钉住三处一致性里机器能判的那两处（契约 + 板），
// 以及"表里每一格都点名了自己的端口与 wire 实现"这件事（第三处由真管道用例覆盖）。
func TestSessionTurnMethodFacesArePinned(t *testing.T) {
	implemented := make(map[string]struct{}, 32)
	for _, method := range hubsrv.ImplementedMethods() {
		implemented[method] = struct{}{}
	}
	for _, face := range sessionTurnFaces() {
		if face.port == "" || face.wire == "" {
			t.Errorf("%s: 对照表这一格没有点名端口/wire 实现（表本身不许有空列）", face.method)
		}
		direction, known := contracthub.MethodDirectionOf(face.method)
		_, onBoard := implemented[face.method]
		if !face.board {
			// 契约与板必须**同缺**；只补一半会在运行时才炸。
			if known {
				t.Errorf("%s: 契约里有这个方法常量，但板上没有 handler（只补了一半）", face.method)
			}
			if onBoard {
				t.Errorf("%s: 板上有 handler，但契约里没有方法常量（线上没人叫得出这个名字）", face.method)
			}
			t.Logf("%s: 契约✗ 板✗ → mono 专有端口 %s；要接驱动面先记账 + 升 ProtoVersion（C3）",
				face.method, face.port)
			continue
		}
		if !known {
			t.Errorf("%s: 板上有 handler 但契约里没有方法常量（%s 就无从点名它）", face.method, face.port)
			continue
		}
		if direction != contracthub.DirectionDriverToBoard {
			t.Errorf("%s: 方向是 %q，期望 %q（错投比不投更难查）",
				face.method, direction, contracthub.DirectionDriverToBoard)
		}
		if !onBoard {
			t.Errorf("%s: 契约里有、板上没有 handler（驱动会收到 METHOD_NOT_IMPLEMENTED）", face.method)
		}
		t.Logf("%s: 契约✓ 板✓（%s ⇄ %s）", face.method, face.port, face.wire)
	}
}

// TestSessionTurnFacesResolveToWireAndPortMethods 把对照表的**两列点名变成 reflect 判据**：
// `port` 列点的端口方法必须真的在 `driver/port` 的接口上，`wire` 列点的实现必须真的在
// `*hubclient.Client` 上，而且**两边形状逐位一致**（参数与返回值，跳过 receiver）。
//
// 为什么原来的判据不够：`TestSessionTurnMethodFacesArePinned` 只断言这两列"非空串"——
// 把 `Client.StartTurn` 改成 `Client.StartTurnOld`、或者把 `port.Turns.StartTurn` 改名，
// 它照样绿：表还是写着话了，只是写的话已经不是事实。这条用例让"改名"当场变红。
//
// 名字**从表里解析**，不在断言里硬编码（硬编码的名字自己也会过期，且与表分成两份真相）：
//   - wire 列 "Client.<方法>" → 解析出方法名交给 reflect 找；
//   - 端口列 "port.<接口>.<方法>" → 解析出接口名（登记在 facePortTypes）与方法名，
//     方法名后面允许带实参说明（`SetSessionPinned(true)`/`(false)`：同一个方法承载
//     pin 与 unpin 两条线上方法，两行指同一格）。
//   - `board=false` 的格子（mono 专有）反过来钉：端口有声明、**线上必须没有**同名方法——
//     驱动侧多一个 wire 方法就是打一条板上不存在的帧（METHOD_NOT_IMPLEMENTED）。
func TestSessionTurnFacesResolveToWireAndPortMethods(t *testing.T) {
	clientType := reflect.TypeOf((*hubclient.Client)(nil))
	interfaces := facePortTypes()
	pinned := 0
	for _, face := range sessionTurnFaces() {
		ifaceName, portMethod := facePortTarget(t, face)
		ifaceType, known := interfaces[ifaceName]
		if !known {
			t.Fatalf("%s: 对照表点名了端口接口 %s，但 facePortTypes 里没登记它（"+
				"要么补登记，要么表里写错了接口名）", face.method, ifaceName)
		}
		if ifaceType.Kind() != reflect.Interface {
			t.Fatalf("facePortTypes[%s] 不是接口类型（举证材料本身错了）", ifaceName)
		}
		ifaceMethod, onPort := ifaceType.MethodByName(portMethod)
		if !onPort {
			t.Errorf("%s: port.%s 上没有方法 %s——端口列点了一个不存在的方法"+
				"（改名/删方法就红这里）", face.method, ifaceName, portMethod)
			continue
		}

		wireMethod, hasWire := faceWireTarget(t, face)
		if !hasWire {
			if _, exists := clientType.MethodByName(portMethod); exists {
				t.Errorf("%s: 这一格记的是 mono 专有（端口 %s.%s 有声明、板上没有 handler），"+
					"但 *hubclient.Client 已经有同名方法 %s：要么台账与 wire 列该改，"+
					"要么这条帧会打到不存在的 handler 上", face.method, ifaceName, portMethod, portMethod)
			}
			t.Logf("%s: 端口 ✓（%s.%s）/ wire 无 → mono 专有，线上不许有同名方法",
				face.method, ifaceName, portMethod)
			continue
		}
		wireFace, found := clientType.MethodByName(wireMethod)
		if !found {
			t.Errorf("%s: *hubclient.Client 上没有 wire 方法 %s（wire 列与实现漂了："+
				"改名或删方法先红这里）", face.method, wireMethod)
			continue
		}
		faceCompareSignature(t, face, ifaceName, ifaceMethod, wireMethod, wireFace)
		pinned++
	}
	t.Logf("对照表 %d 行：%d 行在 *hubclient.Client 上解析到同名 wire 方法且形状一致",
		len(sessionTurnFaces()), pinned)
}

// facePortTarget 把 `port.<接口>.<方法>`（方法名后允许带实参说明）拆成接口名与方法名。
func facePortTarget(t *testing.T, face methodFace) (string, string) {
	t.Helper()
	parts := strings.Split(strings.TrimSpace(face.port), ".")
	if len(parts) != 3 || parts[0] != "port" {
		t.Fatalf("%s: 端口列 %q 不是 port.<接口>.<方法> 的点名形状（表本身不许写含糊话）",
			face.method, face.port)
	}
	method := parts[2]
	if cut := strings.IndexByte(method, '('); cut >= 0 {
		method = method[:cut]
	}
	if strings.TrimSpace(method) == "" {
		t.Fatalf("%s: 端口列 %q 没点名方法", face.method, face.port)
	}
	return parts[1], strings.TrimSpace(method)
}

// faceWireTarget 把 `Client.<方法>` 解析成 wire 方法名；`（无：mono 专有）` 这种格返回 false。
func faceWireTarget(t *testing.T, face methodFace) (string, bool) {
	t.Helper()
	wire := strings.TrimSpace(face.wire)
	const prefix = "Client."
	if !strings.HasPrefix(wire, prefix) {
		return "", false
	}
	method := strings.TrimSpace(strings.TrimPrefix(wire, prefix))
	if method == "" {
		t.Fatalf("%s: wire 列 %q 没点名方法", face.method, face.wire)
	}
	return method, true
}

// facePortTypes 是"接口名 → reflect 类型"的登记处：对照表的端口列只能点名这里已有的接口。
// 用 typed nil 取类型（与 `test/driver_ports_grade_test.go` 同一套做法）。
func facePortTypes() map[string]reflect.Type {
	return map[string]reflect.Type{
		"Catalog":           reflect.TypeOf((*port.Catalog)(nil)).Elem(),
		"Reads":             reflect.TypeOf((*port.Reads)(nil)).Elem(),
		"SessionLifecycle":  reflect.TypeOf((*port.SessionLifecycle)(nil)).Elem(),
		"Turns":             reflect.TypeOf((*port.Turns)(nil)).Elem(),
		"Answers":           reflect.TypeOf((*port.Answers)(nil)).Elem(),
		"SessionMetaWriter": reflect.TypeOf((*port.SessionMetaWriter)(nil)).Elem(),
	}
}

// faceCompareSignature 比"端口接口方法的形状"与"wire 实现的形状"：参数与返回值逐位一致。
// wire 方法比接口方法多一个 receiver，所以比之前先跳掉第 0 个入参。
//
// 为什么这比"名字存在"更硬：同名不同形是真实发生过的漂法（线上加了 ctx / 改了 limit 的类型，
// 端口那边却还是老签名），编译期断言只钉"实现了这个接口"，钉不住"这一格对的是哪个方法"。
func faceCompareSignature(t *testing.T, face methodFace, ifaceName string, ifaceMethod reflect.Method,
	wireName string, wireMethod reflect.Method) {
	t.Helper()
	portIn := ifaceMethod.Type.NumIn()
	wireIn := wireMethod.Type.NumIn() - 1
	if portIn != wireIn {
		t.Errorf("%s: %s.%s 有 %d 个参数，Client.%s 有 %d 个（端口与 wire 形状必须逐位一致）",
			face.method, ifaceName, ifaceMethod.Name, portIn, wireName, wireIn)
		return
	}
	for index := 0; index < portIn; index++ {
		portParam := ifaceMethod.Type.In(index)
		wireParam := wireMethod.Type.In(index + 1)
		if portParam != wireParam {
			t.Errorf("%s: 第 %d 个参数不一致：%s.%s 是 %v，Client.%s 是 %v",
				face.method, index+1, ifaceName, ifaceMethod.Name, portParam, wireName, wireParam)
		}
	}
	if ifaceMethod.Type.NumOut() != wireMethod.Type.NumOut() {
		t.Errorf("%s: %s.%s 有 %d 个返回值，Client.%s 有 %d 个",
			face.method, ifaceName, ifaceMethod.Name, ifaceMethod.Type.NumOut(),
			wireName, wireMethod.Type.NumOut())
		return
	}
	for index := 0; index < ifaceMethod.Type.NumOut(); index++ {
		portOut := ifaceMethod.Type.Out(index)
		wireOut := wireMethod.Type.Out(index)
		if portOut != wireOut {
			t.Errorf("%s: 第 %d 个返回值不一致：%s.%s 是 %v，Client.%s 是 %v",
				face.method, index+1, ifaceName, ifaceMethod.Name, portOut, wireName, wireOut)
		}
	}
}

// TestDriverTurnFacesOverHubPipe 是 turn 面的真管道往返（真 hub + 真驱动连接 + 一条
// 假宿主连接）。四条判据：
//
//  1. turn.on 的回执只表示受理（D16），宿主收到 host.deliver 且输入与 turn_id 逐字一致；
//  2. 同一个 client_msg_id 重投 → **同一个** turn_id，且宿主**不再**收到第二条 deliver
//     （幂等在板上做，驱动可以放心重试）；
//  3. turn.off 翻成 host.interrupt：turn_id 与 clear_queue 逐字一致，回执同样只表示受理；
//  4. 两条负向路径的错误码经帧回来、且 `hubclient.CodeOf` 解得出来（驱动要按码分支）。
func TestDriverTurnFacesOverHubPipe(t *testing.T) {
	client, pipePath, stateDir := startDriverBoard(t)
	ctx := context.Background()

	// 端口聚合体今天交出的关键五格必须齐（D7）：缺一格是装配错误，不是降级。
	ports := boot.DriverPortsFromClient(client)
	if missing := ports.Critical(); len(missing) != 0 {
		t.Fatalf("DriverPorts 关键端口缺失: %v", missing)
	}
	// 会话生命周期的命令面在 hubclient 上确实成立，而且**已经接进聚合体**（D17）：
	// 编译期钉实现类型，运行期钉折出来的那一格不是 nil（字段即装饰的反面）。
	var lifecycle port.SessionLifecycle = client
	if ports.Lifecycle == nil {
		t.Fatalf("boot.DriverPorts.Lifecycle 是 nil：会话生命周期命令面没接进聚合体（%T 已实现该端口）", lifecycle)
	}

	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register("sess-one")
	t.Logf("host.register → session=%s epoch=%d", upid.SessionID, upid.Epoch)

	// ---- 1) turn.on：受理 + host.deliver ----
	receipt, err := client.StartTurn(ctx, port.TurnRequest{
		SessionID: "sess-one", ClientMsgID: "face-msg-1", Text: "三处一致的一条输入",
	})
	if err != nil {
		t.Fatalf("turn.on: %v", err)
	}
	if !receipt.Accepted || receipt.TurnID == "" || receipt.Seq == 0 {
		t.Fatalf("turn.on 回执不符（accepted/turn_id/seq 都要有）: %+v", receipt)
	}
	delivered, ok := host.nextInbound(5 * time.Second)
	if !ok || delivered.Method != contracthub.MethodHostDeliver {
		t.Fatalf("宿主没有收到 host.deliver（got %q ok=%v）", delivered.Method, ok)
	}
	var deliver contracthub.HostDeliverParams
	if err := delivered.DecodeParams(&deliver); err != nil {
		t.Fatalf("host.deliver 参数无法解析: %v", err)
	}
	if deliver.Input.Text != "三处一致的一条输入" || deliver.TurnID != receipt.TurnID {
		t.Fatalf("投递内容被改了：text=%q turn_id=%q（回执 %q）",
			deliver.Input.Text, deliver.TurnID, receipt.TurnID)
	}
	if deliver.ClientMsgID != "face-msg-1" {
		t.Fatalf("幂等键没有随投递下去：client_msg_id=%q", deliver.ClientMsgID)
	}
	t.Logf("turn.on → accepted turn_id=%s seq=%d，宿主收到 host.deliver", receipt.TurnID, receipt.Seq)

	// ---- 2) 同 client_msg_id 重投：同一个 turn_id，且不再下发 ----
	again, err := client.StartTurn(ctx, port.TurnRequest{
		SessionID: "sess-one", ClientMsgID: "face-msg-1", Text: "三处一致的一条输入",
	})
	if err != nil {
		t.Fatalf("turn.on 重投: %v", err)
	}
	if again.TurnID != receipt.TurnID {
		t.Fatalf("重投换了 turn_id：%q vs %q（幂等键没起作用，宿主会跑两遍）",
			again.TurnID, receipt.TurnID)
	}
	if duplicate, ok := host.nextInbound(300 * time.Millisecond); ok {
		t.Fatalf("重投又下发了一条 %q（幂等键只在回执上生效、投递仍然重复）", duplicate.Method)
	}
	t.Logf("turn.on 重投 → 同一个 turn_id=%s，宿主没有收到第二条命令", again.TurnID)

	// ---- 3) turn.off → host.interrupt ----
	stopped, err := client.StopTurn(ctx, port.StopRequest{
		SessionID: "sess-one", ClientMsgID: "face-stop-1",
		TurnID: receipt.TurnID, Mode: port.TurnOffInterruptAndClear,
	})
	if err != nil {
		t.Fatalf("turn.off: %v", err)
	}
	if !stopped.Accepted || stopped.Seq == 0 {
		t.Fatalf("turn.off 回执不符: %+v", stopped)
	}
	interrupted, ok := host.nextInbound(5 * time.Second)
	if !ok || interrupted.Method != contracthub.MethodHostInterrupt {
		t.Fatalf("宿主没有收到 host.interrupt（got %q ok=%v）", interrupted.Method, ok)
	}
	var interrupt contracthub.HostInterruptParams
	if err := interrupted.DecodeParams(&interrupt); err != nil {
		t.Fatalf("host.interrupt 参数无法解析: %v", err)
	}
	if interrupt.TurnID != receipt.TurnID || !interrupt.ClearQueue {
		t.Fatalf("中断参数不符：turn_id=%q clear_queue=%v（期望 %q / true）",
			interrupt.TurnID, interrupt.ClearQueue, receipt.TurnID)
	}
	t.Logf("turn.off(mode=%s) → accepted seq=%d，宿主收到 host.interrupt{turn_id=%s clear_queue=true}",
		port.TurnOffInterruptAndClear, stopped.Seq, interrupt.TurnID)

	// ---- 4) 负向：错误码必须经帧回来且可分段 ----
	if _, err := client.StartTurn(ctx, port.TurnRequest{SessionID: "sess-one", Text: "  "}); err == nil {
		t.Fatalf("空回合应当被显式拒绝")
	} else if code := hubclient.CodeOf(err); code != hubsrv.LocalCodeBadFrame {
		t.Fatalf("空回合的错误码 = %q，期望 %q（%v）", code, hubsrv.LocalCodeBadFrame, err)
	}
	if _, err := client.StartTurn(ctx, port.TurnRequest{SessionID: "sess-missing", Text: "在吗"}); err == nil {
		t.Fatalf("不存在的会话应当被显式拒绝")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("不存在会话的错误码 = %q，期望 %q（%v）",
			code, contracthub.ErrCodeSessionNotFound, err)
	}
	// 未知 mode 由板显式拒绝（静默按 interrupt 处理会让驱动以为队列被清空了）。
	if _, err := client.StopTurn(ctx, port.StopRequest{
		SessionID: "sess-one", TurnID: receipt.TurnID, Mode: "kill_everything",
	}); err == nil {
		t.Fatalf("词表外的 mode 应当被显式拒绝")
	} else if code := hubclient.CodeOf(err); code != hubsrv.LocalCodeBadFrame {
		t.Fatalf("未知 mode 的错误码 = %q，期望 %q（%v）", code, hubsrv.LocalCodeBadFrame, err)
	}
	// session.snapshot 的负向：不存在的会话回 SESSION_NOT_FOUND（驱动要据此重读列表）。
	if _, err := client.Snapshot(ctx, "sess-missing", 0); err == nil {
		t.Fatalf("不存在会话的快照应当被显式拒绝")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("快照负向的错误码 = %q，期望 %q（%v）",
			code, contracthub.ErrCodeSessionNotFound, err)
	}
	t.Logf("负向：空回合=%s，未知会话=%s，未知 mode=%s，未知会话快照=%s",
		hubsrv.LocalCodeBadFrame, contracthub.ErrCodeSessionNotFound,
		hubsrv.LocalCodeBadFrame, contracthub.ErrCodeSessionNotFound)
}
