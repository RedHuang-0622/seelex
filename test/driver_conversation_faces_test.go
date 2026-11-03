package test

// driver_conversation_faces_test.go —— wi-m3-conversation 的机器判据：
// conversationunit 五组面（History / MessageEdit / Queue / ConversationSessions /
// HistorySearch）的**三处对照**（端口声明 / 板侧 handler / 线上方法）必须与事实同源。
//
// 台账在 `driver/hubclient/conversation_faces.go`（带类型，不给判据留散文），这份用例把
// 台账逐格钉在一条真管道上（真板 `boot.RunHub` + 命名管道 + 真 `hubclient`），并且
// **两个方向都判**：
//
//	线上有的（History 那一半）→ 契约里有方法、板子 `hello.implemented` 自报会做、客户端
//	                            真有承载实现（`port.Reads`），少一处就红；
//	线上没有的（其余四组）   → 契约里没有、客户端本地就拒（帧不出门 = 没摆空壳）、
//	                            板子自报能力表里没有、原始帧真发过去被 UNKNOWN_METHOD
//	                            明确拒绝且连接不死。
//
// 只判一个方向是不够的：前一种漏判会留下"线上接了但没人知道"，后一种漏判会留下
// "空壳让驱动以为能调"。两种都出现过，所以两种都钉。
//
// 为什么非要原始帧：契约层在编码前就拒了未知方法，`hubclient.Call` 走不到板子；
// "本地拒绝"与"线上拒绝"是两件事，两件都要有证据。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// TestConversationFacesThreePlaces —— 五组面逐格的三处对照。
func TestConversationFacesThreePlaces(t *testing.T) {
	client, pipePath, stateDir := startDriverBoard(t)
	ctx := context.Background()

	// 0) 先证明这条管道是活的：下文所有"被拒绝"才有意义。
	sessions, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("session.list（活管道基线）: %v", err)
	}
	t.Logf("活管道基线：session.list 返回 %d 行；协议 v%d", len(sessions), contracthub.ProtoVersion)

	wire := dialMonoOnlyWire(t, pipePath, stateDir)
	clientType := reflect.TypeOf(client)

	faces := hubclient.ConversationFaces()
	if len(faces) != 5 {
		t.Fatalf("台账应有 5 格（History/MessageEdit/Queue/ConversationSessions/HistorySearch），实得 %d 格", len(faces))
	}

	seen := make(map[string]struct{}, len(faces))
	for _, face := range faces {
		face := face
		t.Run(face.Name, func(t *testing.T) {
			if face.Name == "" || face.Owner == "" || face.Unit != "conversationunit" {
				t.Fatalf("台账这一格没写全（接口名/owner/unit 都要能被人复核）: %+v", face)
			}
			if _, duplicated := seen[face.Name]; duplicated {
				t.Fatalf("%s 在台账里出现了两次（一格一行，重复行会让另一行静默失效）", face.Name)
			}
			seen[face.Name] = struct{}{}

			ifaceType := reflect.TypeOf(face.Iface).Elem()
			if ifaceType.Kind() != reflect.Interface {
				t.Fatalf("台账里的 %s 不是接口类型（举证材料本身错了）", face.Name)
			}
			if ifaceType.Name() != face.Name {
				t.Fatalf("台账名 %q 与接口真实名字 %q 不一致", face.Name, ifaceType.Name())
			}
			// ① 端口声明在，方法数就是台账那个数（接口加了方法 → 台账必须同批跟）。
			if got := ifaceType.NumMethod(); got != face.PortMethods {
				t.Fatalf("%s 有 %d 个方法，台账记 %d：接口加了方法、台账没跟"+
					"（「这一面要过界多少」是靠这个数字复核的）", face.Name, got, face.PortMethods)
			}
			// ② 不摆空壳：客户端没有实现这一面的本形。
			if clientType.Implements(ifaceType) {
				t.Fatalf("*hubclient.Client 已经实现了 %s：线上实现出现了，必须同批加 "+
					"boot.DriverPorts 字段 + 关键/边缘定性 + 改台账（这一步不许默默发生）", face.Name)
			}

			// ③ 台账自己的状态要自洽：三类状态各有各的必填项。
			switch face.State {
			case hubclient.FaceMonoOnly:
				if len(face.Online) != 0 || face.Carrier != nil {
					t.Fatalf("%s 记成 mono 专有，却填了 Online/Carrier: %+v", face.Name, face)
				}
				if len(face.Planned) == 0 {
					t.Fatalf("%s 没列计划方法名：下文那句「线上没有」就无从证起", face.Name)
				}
			case hubclient.FaceServedByCarrier:
				if len(face.Online) == 0 || face.Carrier == nil {
					t.Fatalf("%s 记成「已上线」，却缺 Online 或 Carrier: %+v", face.Name, face)
				}
			default:
				t.Fatalf("%s 的状态 %q 不认识（台账不许留半成品状态）", face.Name, face.State)
			}

			// ④ 线上有的那一半：契约 / 板子自述 / 客户端实现，三处必须同时在。
			for _, method := range face.Online {
				direction, known := contracthub.MethodDirectionOf(method)
				if !known {
					t.Fatalf("台账说 %q 在线上，契约里却没有（台账与事实漂了）", method)
				}
				if direction != contracthub.DirectionDriverToBoard {
					t.Fatalf("%q 的方向是 %q，期望 driver_to_board（驱动才问得到它）", method, direction)
				}
				if !slices.Contains(wire.implemented, method) {
					t.Fatalf("板子的 hello.implemented 里没有 %q：线上声明了但板侧无 handler", method)
				}
			}
			if face.Carrier != nil {
				carrierType := reflect.TypeOf(face.Carrier).Elem()
				if !clientType.Implements(carrierType) {
					t.Fatalf("%s 的承载接口 %s 客户端没有实现：数据面其实没接上", face.Name, carrierType.Name())
				}
				history, ok := carrierType.MethodByName("History")
				if !ok {
					t.Fatalf("承载接口 %s 里没有 History 方法（台账指的承载者不对）", carrierType.Name())
				}
				if _, implemented := clientType.MethodByName(history.Name); !implemented {
					t.Fatalf("%s 的承载方法 %s.%s 客户端没有实现", face.Name, carrierType.Name(), history.Name)
				}
			}

			// ⑤ 线上没有的那一半：契约 / 客户端 / 板子三处都不许有它。
			for _, method := range face.Planned {
				if contracthub.IsKnownMethod(method) {
					t.Fatalf("%q 已经在 contract/hub 的方法表里了：本批不许新增协议方法，"+
						"出现即说明契约被改过——接线与升版必须同批", method)
				}
				reply, callErr := client.Call(ctx, method, nil)
				var unknownLocal *contracthub.UnknownMethodError
				if !errors.As(callErr, &unknownLocal) {
					t.Fatalf("hubclient.Call(%q) 应被契约层拒绝，实得 reply=%+v err=%v", method, reply, callErr)
				}
				for _, implemented := range wire.implemented {
					if implemented == method {
						t.Fatalf("hello.implemented 里有 %q：板子说它会做，而契约里没有这条方法", method)
					}
				}
				frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"conversation-%s","method":%q,"params":{}}`,
					contracthub.ProtoVersion, method, method))
				if frame.Error == nil {
					t.Fatalf("板上 %q 居然成功了（result=%s）：静默成功比报错更危险——"+
						"驱动会以为这一面接上了", method, string(frame.Result))
				}
				if frame.Error.Code != contracthub.LocalCodeUnknownMethod {
					t.Fatalf("板上 %q 的错误码应为 %q，实得 %q（%s）",
						method, contracthub.LocalCodeUnknownMethod, frame.Error.Code, frame.Error.Message)
				}
				t.Logf("往返：原始帧 %q → %s（连接仍活，见收尾）", method, frame.Error.Code)
			}

			t.Logf("%s：端口在（%d 方法，owner=%s）；线上 %v；计划 %v；状态 %s",
				face.Name, face.PortMethods, face.Owner, face.Online, face.Planned, face.State)
		})
	}

	// 收尾：拒绝没把连接读坏——同一条原始连接继续握手后的命令照常出结果。
	frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"conversation-after","method":%q,"params":{}}`,
		contracthub.ProtoVersion, contracthub.MethodSessionList))
	if frame.Failed() {
		t.Fatalf("拒绝未知方法之后 session.list 也坏了（%s）：拒绝不该把连接读坏",
			frame.Error.Message)
	}
}

// TestConversationHistoryCarrierRoundTrip —— History 那一半（唯一已上线的）走真管道：
// 两次真往返（最新一页 + 接缝翻页）与两条负向（宿主没认领 → 明确失败；会话不存在 → 明确失败）。
//
// 这条用例的存在理由：`TestConversationFacesThreePlaces` 只证明"线上有 session.history"，
// 它证明不了"驱动真的能拿到内容"。而"能拿到内容"恰恰是这一面唯一有价值的结论。
func TestConversationHistoryCarrierRoundTrip(t *testing.T) {
	const sessionID = "sess-conversation"
	const total = 60

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "盘上会话", total)

	// 板侧：**不注入 Index、不注入 Reads**。索引靠冷启动重建、行由宿主经 host.invoke 读出（W4）；
	// 之所以给 `StorePath`，是因为 epoch 由 store 侧的租约仲裁分配——没有它 `host.register`
	// 只会拿到 epoch=0（内存租约表不分配 epoch，见 `application/hub/memory.go`）。
	pipePath := driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version: "conversation-faces-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		HistoryWindow: limit.Get().HistoryWindow,
		BootID:        "boot-conversation-faces-test", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	host := dialFakeHost(t, pipePath, stateDir)
	host.register(sessionID)

	client := dialDriver(t, pipePath, stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 第三处（客户端实现）必须是从聚合体折出来的那一格，不是"包里有这个方法"就算。
	ports := boot.DriverPortsFromClient(client)
	if ports.Reads == nil {
		t.Fatalf("boot.DriverPorts.Reads 是 nil：History 的承载端口没接进聚合体")
	}

	// ---- 负向 1：宿主在册但没认领这个方法 → 明确失败，不许折叠成"空页" ----
	if _, err := ports.Reads.History(ctx, sessionID, 0, 20); err == nil {
		t.Fatalf("宿主没注册 session.history 时必须失败，却拿到了内容（空页也是假事实）")
	} else if code := hubclient.CodeOf(err); code != hubsrv.LocalCodeMethodNotImplemented {
		t.Fatalf("宿主未认领时的错误码 = %q，期望 %q（板子转述宿主结论，不替它改口径）: %v",
			code, hubsrv.LocalCodeMethodNotImplemented, err)
	} else {
		t.Logf("负向：宿主未认领 → %s（读确实到过宿主，而不是板子自己编了空页）", code)
	}

	// ---- 换成生产那一个注册函数（seelex-sessiond 用的同一个）----
	host.serveInvocations(hostReadInvocations(t, dataRoot, storePath))

	// ---- 往返 1：最新一页 ----
	const pageSize = 20
	tail, err := ports.Reads.History(ctx, sessionID, 0, pageSize)
	if err != nil {
		t.Fatalf("session.history(tail): %v", err)
	}
	if len(tail.Rows) != pageSize {
		t.Fatalf("尾页 %d 行，期望 %d 行", len(tail.Rows), pageSize)
	}
	if last := tail.Rows[len(tail.Rows)-1]; last.Seq != total || last.Content != fmt.Sprintf("第 %d 行", total) {
		t.Fatalf("尾页末行 seq=%d content=%q，期望 seq=%d（盘上最后一行）", last.Seq, last.Content, total)
	}
	if !tail.Window.HasMore {
		t.Fatalf("盘上 %d 行取 %d 行之后必须 has_more=true", total, pageSize)
	}
	t.Logf("往返：session.history(tail) → %d 行，末行 seq=%d，has_more=%v",
		len(tail.Rows), tail.Rows[len(tail.Rows)-1].Seq, tail.Window.HasMore)

	// ---- 往返 2：接缝翻页（相邻页重叠一行，这是协议保证）----
	seam := tail.Rows[0].Seq
	previous, err := ports.Reads.History(ctx, sessionID, seam, pageSize)
	if err != nil {
		t.Fatalf("session.history(seam=%d): %v", seam, err)
	}
	if !previous.Window.SeamFound {
		t.Fatalf("接缝行 %d 不存在（seam_found=false）", seam)
	}
	if got := previous.Rows[len(previous.Rows)-1].Seq; got != seam {
		t.Fatalf("上一页末行 seq=%d，期望等于接缝行 %d（相邻页必须重叠）", got, seam)
	}
	t.Logf("往返：session.history(before_seq=%d) → %d 行，末行 seq=%d（与接缝行重叠）",
		seam, len(previous.Rows), previous.Rows[len(previous.Rows)-1].Seq)

	// ---- 负向 2：会话不存在 → SESSION_NOT_FOUND（不是空页，也不是 HOST_UNREACHABLE）----
	if _, err := ports.Reads.History(ctx, "sess-conversation-missing", 0, pageSize); err == nil {
		t.Fatalf("读不存在的会话应当失败")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("未知会话的错误码 = %q，期望 %q: %v", code, contracthub.ErrCodeSessionNotFound, err)
	} else {
		t.Logf("负向：未知会话 → %s", code)
	}
}
