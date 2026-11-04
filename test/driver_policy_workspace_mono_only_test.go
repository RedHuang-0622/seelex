package test

// driver_policy_workspace_mono_only_test.go —— wi-m3-policy-workspace 的机器判据：
// policy（`Switches` / `RoleSettings`）与 workspace（`WorkspaceCatalog` / `WorkspaceActions`）
// 四组面**今天在线上没有方法**，而这条事实必须被证明，而不是被注释声明。
//
// 三处对照（端口声明 / 板侧 handler / 线上方法）在台账里写着（`driver/hubclient/mono_only.go`），
// 这份用例把那三处逐格钉在一条真管道上（真板 `boot.RunHub` + 命名管道 + 真 `hubclient`）：
//
//	①端口声明在、方法数与台账一致（接口悄悄加方法会红）；
//	②`contract/hub` 里没有 plan 给它们留的方法名（C3：本批不新增协议方法）；
//	③客户端**本地**就拒（`*contracthub.UnknownMethodError`，帧不出门）——这同时证明它没摆空壳；
//	④板子的 `hello.implemented` 里没有它们（板侧无 handler，不是"有 handler 但拒绝"）；
//	⑤真发一帧过去，回执是 `UNKNOWN_METHOD` 且连接不死——**不许静默成功**。
//
// 为什么非要用原始帧（而不是 `hubclient.Call`）：契约层在编码前就拒了未知方法，
// 所以第⑤步走不到；"线上拒绝"与"本地拒绝"是两件事，两件都要有证据。
//
// 反向判据（同批的另一半）在 `test/driver_ports_grade_test.go`：那四格记的是
// `portNextBatch` + "未上线"，`boot.DriverPorts` 不许有它们的字段。

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// monoOnlyWire 是**自己写帧**的板连接（同一块板上的第二条驱动连接）。
//
// `hubclient` 是正经客户端：未知方法在本地就被契约拒绝（`NewRequestFrame` → `IsKnownMethod`）。
// 要问板子同一个问题，只能绕开编码器自己写一行——这正是"板侧没有 handler"的唯一实测路径。
type monoOnlyWire struct {
	conn        io.ReadWriteCloser
	writer      *contracthub.FrameWriter
	reader      *contracthub.FrameReader
	implemented []string
}

// dialMonoOnlyWire 连上同一块板并完成 hello，取回板自报的 implemented 方法表。
func dialMonoOnlyWire(t *testing.T, pipePath, stateDir string) *monoOnlyWire {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("第二条驱动连接失败: %v", err)
	}
	wire := &monoOnlyWire{
		conn:   conn,
		writer: contracthub.NewFrameWriter(conn),
		reader: contracthub.NewFrameReader(conn),
	}
	t.Cleanup(func() { _ = conn.Close() })

	hello, err := contracthub.NewRequestFrame("mono-only-hello", contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
	})
	if err != nil {
		t.Fatalf("造 hello 帧: %v", err)
	}
	if err := wire.writer.WriteFrame(hello); err != nil {
		t.Fatalf("写 hello: %v", err)
	}
	reply := wire.read(t)
	if reply.Failed() {
		t.Fatalf("hello 被拒绝: %s（%s）", reply.Error.Message, reply.Error.Remedy)
	}
	var body struct {
		ProtoVersion int      `json:"proto_version"`
		Implemented  []string `json:"implemented"`
	}
	if err := reply.DecodeResult(&body); err != nil {
		t.Fatalf("解 hello 回执: %v", err)
	}
	if body.ProtoVersion != contracthub.ProtoVersion {
		t.Fatalf("板子自报协议 v%d，契约是 v%d（版本漂了就不该继续判）",
			body.ProtoVersion, contracthub.ProtoVersion)
	}
	if len(body.Implemented) == 0 {
		t.Fatalf("hello.implemented 是空的：板子没自报能力表，下文那句「板上没有」就成了空话")
	}
	wire.implemented = body.Implemented
	return wire
}

// sendRaw 绕过编码器直接写一行：构造「本端编码器本来就不会发」的帧。
func (w *monoOnlyWire) sendRaw(t *testing.T, line string) contracthub.Frame {
	t.Helper()
	if _, err := io.WriteString(w.conn, line+"\n"); err != nil {
		t.Fatalf("写原始帧: %v", err)
	}
	return w.read(t)
}

// read 带预算地读一帧（静默丢弃也是一种失败，不能让用例挂在超时上）。
func (w *monoOnlyWire) read(t *testing.T) contracthub.Frame {
	t.Helper()
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		frame, err := w.reader.ReadFrame()
		results <- outcome{frame: frame, err: err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("读帧: %v", result.err)
		}
		return result.frame
	case <-time.After(5 * time.Second):
		t.Fatalf("5s 内没有回帧：静默丢弃与静默成功一样是错")
		return contracthub.Frame{}
	}
}

// TestPolicyWorkspaceFacesAreMonoOnly —— 四组面逐格的三处对照（C3 的机器判据）。
func TestPolicyWorkspaceFacesAreMonoOnly(t *testing.T) {
	client, pipePath, stateDir := startDriverBoard(t)
	ctx := context.Background()

	// 0) 先证明这条管道是活的：下面所有"被拒绝"才有意义（否则可能只是板子没起来）。
	sessions, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("session.list（活管道基线）: %v", err)
	}
	t.Logf("活管道基线：session.list 返回 %d 行；协议 v%d", len(sessions), contracthub.ProtoVersion)

	wire := dialMonoOnlyWire(t, pipePath, stateDir)
	clientType := reflect.TypeOf(client)

	faces := hubclient.MonoOnlyFaces()
	if len(faces) != 4 {
		t.Fatalf("台账应有 4 格（policy 2 + workspace 2），实得 %d 格", len(faces))
	}

	seen := make(map[string]struct{}, len(faces))
	for _, face := range faces {
		face := face
		t.Run(face.Name, func(t *testing.T) {
			if face.Name == "" || strings.TrimSpace(face.Owner) == "" || strings.TrimSpace(face.Unit) == "" {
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

			// ① 端口声明在，而且方法数就是台账那个数（接口加了方法 → 台账必须同批跟）。
			if got := ifaceType.NumMethod(); got != face.PortMethods {
				t.Fatalf("%s 有 %d 个方法，台账记 %d：接口加了方法、台账没跟"+
					"（「要过界多少」是靠这个数字复核的）", face.Name, got, face.PortMethods)
			}

			// ② 不摆空壳：客户端没有实现这一面。真实现了却不加字段，就是"线上了但没人知道"。
			if clientType.Implements(ifaceType) && len(face.Live) == 0 {
				t.Fatalf("*hubclient.Client 已经实现了 %s：线上实现出现了，必须同批加 "+
					"boot.DriverPorts 字段 + 关键/边缘定性 + 改台账（这一步不许默默发生）", face.Name)
			}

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
					found := false
					for _, implemented := range wire.implemented {
						found = found || implemented == method
					}
					if !found {
						t.Fatalf("%s 的已上线方法 %q 不在 hello.implemented 里", face.Name, method)
					}
				}
			}

			if len(face.Planned) == 0 && len(face.Live) == 0 {
				t.Fatalf("%s 的台账没列计划方法名：下文那句「线上没有」就无从证起", face.Name)
			}

			for _, method := range face.Planned {
				// ③ 契约里没有这条方法（C3：不新增协议方法）。
				if contracthub.IsKnownMethod(method) {
					t.Fatalf("%q 已经在 contract/hub 的方法表里了：本批不许新增协议方法，"+
						"出现即说明契约被改过——接线与升版必须同批", method)
				}

				// ④ 客户端本地就拒（帧不出门）。同时证明它没摆空壳：没有"看起来能调"的入口。
				reply, callErr := client.Call(ctx, method, nil)
				var unknownLocal *contracthub.UnknownMethodError
				if !errors.As(callErr, &unknownLocal) {
					t.Fatalf("hubclient.Call(%q) 应被契约层拒绝，实得 reply=%+v err=%v", method, reply, callErr)
				}

				// ⑤ 板侧：真发一帧，回执必须是 UNKNOWN_METHOD，且连接不死。
				frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"mono-only-%s","method":%q,"params":{}}`,
					contracthub.ProtoVersion, method, method))
				if frame.Error == nil {
					t.Fatalf("板上 %q 居然成功了（result=%s）：静默成功比报错更危险——"+
						"驱动会以为这一面接上了", method, string(frame.Result))
				}
				if frame.Error.Code != contracthub.LocalCodeUnknownMethod {
					t.Fatalf("板上 %q 的错误码应为 %q，实得 %q（%s）",
						method, contracthub.LocalCodeUnknownMethod, frame.Error.Code, frame.Error.Message)
				}

				// ⑥ 板子自报的能力表里也没有它：板侧无 handler，不是"有 handler 但拒绝"。
				for _, implemented := range wire.implemented {
					if implemented == method {
						t.Fatalf("hello.implemented 里有 %q：板子说它会做，而契约里没有这条方法", method)
					}
				}
			}

			t.Logf("%s：宽端口（%d 方法，owner=%s，unit=%s）仍未整体过界；已上线=%v，缺=%v",
				face.Name, face.PortMethods, face.Owner, face.Unit, face.Live, face.Planned)
		})
	}

	// 收尾：拒绝没把连接读坏——同一条原始连接继续握手后的命令照常出结果。
	frame := wire.sendRaw(t, fmt.Sprintf(`{"v":%d,"id":"mono-only-after","method":%q,"params":{}}`,
		contracthub.ProtoVersion, contracthub.MethodSessionList))
	if frame.Failed() {
		t.Fatalf("拒绝未知方法之后 session.list 也坏了（%s）：拒绝不该把连接读坏",
			frame.Error.Message)
	}
}

// TestMonoOnlyFacesLeaveTheLivePipeWorking —— 同一块板上的正经往返与负向：
// 那四组面"被拒绝"不能是因为整条管道坏了。
func TestMonoOnlyFacesLeaveTheLivePipeWorking(t *testing.T) {
	client, _, _ := startDriverBoard(t)
	ctx := context.Background()

	// 真往返：create → list（回执里的事实与列表里的事实必须一致）。
	created, err := client.CreateSession(ctx, port.CreateSessionRequest{
		SessionID: "sess-mono-only", Title: "台账探针",
	})
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	if !created.Created || created.Session.SessionID != "sess-mono-only" {
		t.Fatalf("session.create 回执不符: %+v", created)
	}
	sessions, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("session.list: %v", err)
	}
	found := false
	for _, session := range sessions {
		if session.SessionID == created.Session.SessionID {
			found = true
			if session.State != created.Session.State {
				t.Fatalf("回执状态 %q 与列表状态 %q 不一致（两份事实漂了）",
					created.Session.State, session.State)
			}
		}
	}
	if !found {
		t.Fatalf("create 之后列表里没有这条会话: %+v", sessions)
	}
	t.Logf("往返：session.create → %s（state=%s），session.list 里同形", created.Session.SessionID, created.Session.State)

	// 负向：不存在的会话必须明确失败，而不是"当作成功"。
	if _, err := client.ResumeSession(ctx, "sess-mono-only-missing"); err == nil {
		t.Fatalf("resume 不存在的会话应当失败")
	} else if code := hubclient.CodeOf(err); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("错误码应为 %q，实得 %q（%v）", contracthub.ErrCodeSessionNotFound, code, err)
	} else {
		t.Logf("负向：session.resume(未知会话) → %s", code)
	}
}
