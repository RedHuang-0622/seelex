package test

// driver_rest_faces_test.go —— wi-m4-rest-faces 的机器判据：account / local / subagent / goal /
// media / ssh 六面（十格）的**三处对照**（端口声明 / 板侧 handler / 线上方法）必须与事实同源。
//
// 台账在 `driver/hubclient/rest_faces.go`（带类型，不给判据留散文），这份用例把台账逐格钉在
// 一条真管道上（真板 `boot.RunHub` + 命名管道 + 真 `hubclient`），**三个方向都判**：
//
//	线上有的（`Subagents`）  → 契约里有方法、板子 `hello.implemented` 自报会做、客户端真有承载
//	                          实现（`(*Client).SubagentList`），少一处就红；真往返与负向在下一条用例；
//	mono 专有的（Accounts / Goals / ComposerMedia / SessionSSH）→ 契约里没有、客户端本地就拒
//	                          （帧不出门 = 没摆空壳）、板子自报能力表里没有、原始帧真发过去被
//	                          UNKNOWN_METHOD 明确拒绝且连接不死；
//	永不过界的（local 四格 + SubagentInspector）→ 与上一类同一套五件事，但**结论不同**：
//	                          它们不是"还没接"，而是"不该接"（前端本地状态 / 本机读数 /
//	                          私有前缀 / 本进程记录）。
//
// 只判一个方向不够：前一种漏判会留下"线上接了但没人知道"，后一种漏判会留下"空壳让驱动以为
// 能调"。两种都出现过，所以两种都钉。
//
// 为什么非要原始帧：契约层在编码前就拒了未知方法，`hubclient.Call` 走不到板子；
// "本地拒绝"与"线上拒绝"是两件事，两件都要有证据。
//
// 反向判据（同一事实的另一半）在 `test/driver_ports_grade_test.go`：这十格在那里逐格有定性
// （`portWired` / `portNextBatch` / `portNeverBound`）+ unit，本文件逐格与那份台账对账。

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

// restFaceGradeStatus 把台账里的 Grade 字符串翻成 D17 台账的枚举（两处必须同名同义）。
func restFaceGradeStatus(t *testing.T, grade string) portWireStatus {
	t.Helper()
	switch grade {
	case "portWired":
		return portWired
	case "portNextBatch":
		return portNextBatch
	case "portNeverBound":
		return portNeverBound
	default:
		t.Fatalf("台账 grade=%q 不是 D17 台账的三种定性之一", grade)
		return portNeverBound
	}
}

// restFaceGradeRows 按接口类型索引 D17 台账（`test/driver_ports_grade_test.go` 的 portLedger）。
func restFaceGradeRows(t *testing.T) map[reflect.Type]portLedgerRow {
	t.Helper()
	rows := make(map[reflect.Type]portLedgerRow)
	for _, row := range portLedger() {
		rows[reflect.TypeOf(row.iface)] = row
	}
	return rows
}

// TestRestFacesThreePlaces —— 六面十格逐格的三处对照。
func TestRestFacesThreePlaces(t *testing.T) {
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

	faces := hubclient.RestFaces()
	if len(faces) != 10 {
		t.Fatalf("台账应有 10 格（account 1 + local 4 + subagent 2 + goal 1 + media 1 + ssh 1），实得 %d 格", len(faces))
	}

	grades := restFaceGradeRows(t)
	areaCount := make(map[string]int, 6)
	stateCount := make(map[hubclient.RestFaceState]int, 3)

	seen := make(map[string]struct{}, len(faces))
	for _, face := range faces {
		face := face
		// 台账这一格要能被别人复核：名字 / 面 / owner / unit 缺一个都红。
		//
		// 这几条在**父层**判：面数与每面格数是台账自身的事实，不该随 `-run` 过滤而变——
		// 否则单跑某一格时"六面都入账了吗"会因为别的格没跑而假红。
		if face.Name == "" || face.Area == "" || strings.TrimSpace(face.Owner) == "" ||
			strings.TrimSpace(face.Unit) == "" {
			t.Fatalf("台账这一格没写全（接口名/面/owner/unit 都要能被人复核）: %+v", face)
		}
		if _, duplicated := seen[face.Name]; duplicated {
			t.Fatalf("%s 在台账里出现了两次（一格一行，重复行会让另一行静默失效）", face.Name)
		}
		seen[face.Name] = struct{}{}
		areaCount[face.Area]++
		stateCount[face.State]++

		t.Run(face.Name, func(t *testing.T) {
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

			// ② 与 D17 台账（`portLedger`）逐格对账：unit 与定性两处都不许漂。
			row, graded := grades[reflect.TypeOf(face.Iface)]
			if !graded {
				t.Fatalf("%s 不在 D17 台账（test/driver_ports_grade_test.go 的 portLedger）里："+
					"客户端台账多出一格，等于给一个「没人定性」的面发了证书", face.Name)
			}
			if row.unit != face.Unit {
				t.Fatalf("%s 的 unit：D17 台账记 %q，本台账记 %q", face.Name, row.unit, face.Unit)
			}
			if want := restFaceGradeStatus(t, face.Grade); row.status != want {
				t.Fatalf("%s 的定性：D17 台账记 %v，本台账记 %q——两处漂了，先定哪一处是事实",
					face.Name, row.status, face.Grade)
			}

			implements := clientType.Implements(ifaceType)

			if len(face.Live) > 0 {
				if face.LiveIface == nil {
					t.Fatalf("%s 有已上线子集但没有 LiveIface：无法证明窄动作接口真的由客户端实现", face.Name)
				}
				liveType := reflect.TypeOf(face.LiveIface).Elem()
				if !clientType.Implements(liveType) {
					t.Fatalf("*hubclient.Client 没有实现 %s 的已上线子集 %s", face.Name, liveType.Name())
				}
				for _, method := range face.Live {
					if !contracthub.IsKnownMethod(method) {
						t.Fatalf("%s 的已上线方法 %q 不在契约里", face.Name, method)
					}
					if !slices.Contains(wire.implemented, method) {
						t.Fatalf("%s 的已上线方法 %q 不在 hello.implemented 里", face.Name, method)
					}
				}
			}

			switch face.State {
			case hubclient.RestFaceOnline:
				if len(face.Online) == 0 {
					t.Fatalf("%s 记成线上有，却没列方法名", face.Name)
				}
				if len(face.Planned) != 0 {
					t.Fatalf("%s 记成线上有，却又列了「计划方法名」：一格只能属于一类", face.Name)
				}
				// ③ 客户端真有承载实现（不是"板子有方法、驱动这边空着"）。
				if !implements {
					t.Fatalf("*hubclient.Client 没有实现 %s：板子有方法而驱动没有承载，这一面等于没接上",
						face.Name)
				}
				for _, method := range face.Online {
					// ④ 契约里有这条方法（C3 的反面：已上线的方法不许悄悄消失）。
					if !contracthub.IsKnownMethod(method) {
						t.Fatalf("%q 不在 contract/hub 的方法表里：台账说它已上线，契约里却查不到", method)
					}
					// ⑤ 板子自报会做（hello.implemented）——与板侧 handler 同源。
					if !slices.Contains(wire.implemented, method) {
						t.Fatalf("hello.implemented 里没有 %q：板子不认这条方法，线上那一格是空的", method)
					}
				}
				t.Logf("%s（%s）：端口在（%d 方法，unit=%s），契约 + 板侧 handler + 客户端承载三处都在：%v",
					face.Name, face.Area, face.PortMethods, face.Unit, face.Online)

			case hubclient.RestFaceMonoOnly, hubclient.RestFaceEdge:
				// ⑥ 不摆空壳：客户端没有实现这一面。
				if implements {
					t.Fatalf("*hubclient.Client 已经实现了 %s：线上实现出现了，必须同批加 "+
						"boot.DriverPorts 字段 + 关键/边缘定性 + 改台账（这一步不许默默发生）", face.Name)
				}
				if len(face.Planned) == 0 && len(face.Live) == 0 {
					t.Fatalf("%s 没列方法名：下文那句「线上没有」就无从证起", face.Name)
				}
				for _, method := range face.Planned {
					// ⑦ 契约里没有这条方法（C3：不新增协议方法）。
					if contracthub.IsKnownMethod(method) {
						t.Fatalf("%q 已经在 contract/hub 的方法表里了：本批不许新增协议方法，"+
							"出现即说明契约被改过——接线与升版必须同批", method)
					}
					// ⑧ 客户端本地就拒（帧不出门）。同时证明没有"看起来能调"的入口。
					reply, callErr := client.Call(ctx, method, nil)
					var unknownLocal *contracthub.UnknownMethodError
					if !errors.As(callErr, &unknownLocal) {
						t.Fatalf("hubclient.Call(%q) 应被契约层拒绝，实得 reply=%+v err=%v", method, reply, callErr)
					}
					// ⑨ 板子自报的能力表里也没有它：板侧无 handler，不是"有 handler 但拒绝"。
					if slices.Contains(wire.implemented, method) {
						t.Fatalf("hello.implemented 里有 %q：板子说它会做，而契约里没有这条方法", method)
					}
					// ⑩ 真发一帧过去，回执必须是 UNKNOWN_METHOD，且连接不死。
					frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"rest-face-%s","method":%q,"params":{}}`,
						contracthub.ProtoVersion, method, method))
					if frame.Error == nil {
						t.Fatalf("板上 %q 居然成功了（result=%s）：静默成功比报错更危险——"+
							"驱动会以为这一面接上了", method, string(frame.Result))
					}
					if frame.Error.Code != contracthub.LocalCodeUnknownMethod {
						t.Fatalf("板上 %q 的错误码应为 %q，实得 %q（%s）",
							method, contracthub.LocalCodeUnknownMethod, frame.Error.Code, frame.Error.Message)
					}
				}
				t.Logf("%s（%s）：宽端口（%d 方法，unit=%s）仍未整体过界；已上线=%v，缺=%v → %s",
					face.Name, face.Area, face.PortMethods, face.Unit, face.Live, face.Planned, face.State)

			default:
				t.Fatalf("台账 state=%q 不认识（三类之外不许有第四类）", face.State)
			}
		})
	}

	// 六面一个都不许漏：面数、每面格数、三类各几格，全部逐条报出来（复核按这行对账）。
	wantAreas := map[string]int{
		"account": 1, "local": 4, "subagent": 2, "goal": 1, "media": 1, "ssh": 1,
	}
	for area, want := range wantAreas {
		if got := areaCount[area]; got != want {
			t.Fatalf("面 %q 应有 %d 格，台账里有 %d 格", area, want, got)
		}
	}
	if len(areaCount) != len(wantAreas) {
		t.Fatalf("台账出现了 %d 个面（%v），工作项只有 6 面", len(areaCount), areaCount)
	}
	t.Logf("六面十格：online=%d / mono_only=%d / edge=%d；按面 %v",
		stateCount[hubclient.RestFaceOnline], stateCount[hubclient.RestFaceMonoOnly],
		stateCount[hubclient.RestFaceEdge], areaCount)

	// 收尾：拒绝没把连接读坏——同一条原始连接上，已知方法照常出结果。
	frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"rest-faces-after","method":%q,"params":{}}`,
		contracthub.ProtoVersion, contracthub.MethodSessionList))
	if frame.Failed() {
		t.Fatalf("拒绝未知方法之后 session.list 也坏了（%s）：拒绝不该把连接读坏",
			frame.Error.Message)
	}
}

// TestSubagentFaceRoundTripAndNegative —— 线上那一格（`Subagents`）的真管道往返与两条负向：
// 上面「板上确实有这条方法」不能只靠能力表自报，还要真发一次命令并拿到符合契约的回执。
//
// 面板要的两份事实一条通道就够：`execution.subagent_list` 回的摘要里同时带着身份 + state + seq +
// updated_at，而 state/seq 是 `host.subsession.progress` 维护进同一份索引投影的——所以"进度"
// 不是第二条驱动方法（它的方向是 host → board）。这里把这条进度通道也在板上核一遍。
func TestSubagentFaceRoundTripAndNegative(t *testing.T) {
	client, pipePath, stateDir := startDriverBoard(t)
	ctx := context.Background()

	// 面板的"进度"通道（host → board）必须在契约与板侧都存在：驱动侧没有承载实现是**设计如此**。
	const progress = "host.subsession.progress"
	if !contracthub.IsKnownMethod(progress) {
		t.Fatalf("%q 不在契约里：子代理列表的 state/seq 就没有来源", progress)
	}
	wire := dialMonoOnlyWire(t, pipePath, stateDir)
	if !slices.Contains(wire.implemented, progress) {
		t.Fatalf("hello.implemented 里没有 %q：板子不认进度帧，面板只能显示一行不动的摘要", progress)
	}

	// 真往返：`startDriverBoard` 用真实写入路径种了 sess-one，它没有子代理（合法常态）。
	result, err := client.SubagentList(ctx, "sess-one")
	if err != nil {
		t.Fatalf("execution.subagent_list(sess-one): %v", err)
	}
	if result.SessionID != "sess-one" {
		t.Fatalf("回执 session_id=%q，请求的是 sess-one（板子认错了会话）", result.SessionID)
	}
	if len(result.Subsessions) != 0 {
		t.Fatalf("sess-one 没有子代理，回执却有 %d 条", len(result.Subsessions))
	}
	if result.Subsessions == nil {
		t.Fatalf("空列表被回成了 null：调用方分不出「没有子代理」与「字段缺失」")
	}
	t.Logf("往返：execution.subagent_list(sess-one) → session_id=%s，subsessions=[]（空列表是合法常态）",
		result.SessionID)

	// 负向 1：未知会话由**板子**明确拒绝，且错误码原样上传（不压平成普通 error）。
	if _, err := client.SubagentList(ctx, "sess-rest-faces-ghost"); err == nil {
		t.Fatalf("读一个不存在的会话应当失败")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("错误码应为 %q，实得 %q（%v）", contracthub.ErrCodeSessionNotFound, code, err)
	} else {
		t.Logf("负向：execution.subagent_list(未知会话) → %s", code)
	}

	// 负向 2：空 session_id 在**客户端**就拒（帧不出门），不换成板子的 BAD_FRAME 冒充"板子坏了"。
	if _, err := client.SubagentList(ctx, "   "); err == nil {
		t.Fatalf("空 session_id 应当被客户端先拒")
	} else {
		var protocol *contracthub.ProtocolError
		if errors.As(err, &protocol) {
			t.Fatalf("空 session_id 应报本地参数错误，实得板子的协议错误 %q", protocol.Code)
		}
		if code := hubclient.CodeOf(err); code != "" {
			t.Fatalf("本地拒绝不该带协议错误码，实得 %q", code)
		}
		t.Logf("负向：execution.subagent_list(空 session_id) 客户端本地就拒：%v", err)
	}

	// 收尾：这条客户端连接仍可用（两条负向都没把连接用坏）。
	if _, err := client.ListSessions(ctx); err != nil {
		t.Fatalf("负向之后 session.list: %v", err)
	}
}
