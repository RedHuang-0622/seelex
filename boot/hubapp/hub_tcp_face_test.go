package hubapp

// hub_tcp_face_test.go —— 判据：本机 TCP 面能跑**完整驱动命令面**（不只是 debug 的一条方法）。
//
// 为什么要有这条用例：`--debug-endpoint` 这个名字让人以为它只服务 `seelex-hub debug rpc`。
// 事实不是——`RunHub` 把管道端与 TCP 端合成一个 `MultiListener`（`boot/hub.go:222-225`），
// 两端口后面是**同一个 Server、同一套帧协议与方法表**。这条事实决定了"加一个 nginx/L4
// 转发把外部端口转到本地端口"这件事**不需要写新代码**：本地那条 TCP 口今天就有。
//
// 但它是"读代码得出的结论"还是"跑出来的事实"，区别很大（本仓库为此付过代价）：
// 本用例用生产同一套客户端（`hubclient.Dial` + `SplitDuplex`，与 `boot/hub_debug_rpc.go`
// 完全同法）从 TCP 连上去，连打三个不同性质的方法：
//
//	1. `session.list`   —— 读面；
//	2. `board.state`    —— 板级投影面；
//	3. `session.pin`    —— 写面（不可 pin 的会话名 → 期望 SESSION_NOT_FOUND）。
//	   这一条是关键：如果 TCP 端只挂了"debug 允许的方法子集"，它会变成
//	   `LocalCodeUnknownMethod`；拿到 SESSION_NOT_FOUND 才说明请求**真的路由进了业务处理**。
//
// 安全口径（这条用例同时把风险钉成事实，写进 WORK-PLAN）：TCP 面**无鉴权**，
// `hello` 的 install_id 是由状态目录路径派生的确定性值（`boot/hub_endpoint.go` 的
// `DeriveInstallID`），不是凭证。所以它只能绑环回、只能给同机转发器当后端；
// 对外暴露必须由转发器/网关那一层做准入（见 `docs/.../WORK-PLAN.md` 的风险条目）。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

func TestTCPFaceServesFullDriverMethodTable(t *testing.T) {
	stateDir := t.TempDir()
	options := testHubOptions(t, stateDir, nil)
	// 只给 debug 面开 TCP：这是今天唯一能起 TCP 监听的开关（且只接受环回）。
	options.DebugEndpoint = "127.0.0.1:0"
	startTestHub(t, options)

	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint: %v", err)
	}
	address := endpoint.DebugEndpoint
	if address == "" {
		t.Fatalf("endpoint 里没有 debug_endpoint：TCP 监听没起来（%+v）", endpoint)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		t.Fatalf("连 TCP 面 %s: %v", address, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		t.Fatalf("拆双工: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: DeriveInstallID(stateDir),
		DriverID:  "tcp-driver-probe",
		Kind:      "tui",
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("TCP 上握手: %v", err)
	}
	defer func() { _ = client.Close() }()

	// 1) 读面
	if reply, callErr := client.Call(ctx, contracthub.MethodSessionList, json.RawMessage(`{}`)); callErr != nil {
		t.Fatalf("session.list over TCP: %v", callErr)
	} else if reply.Error != nil {
		t.Fatalf("session.list over TCP 被拒: %s %s", reply.Error.Code, reply.Error.Message)
	}

	// 2) 板级投影面
	if reply, callErr := client.Call(ctx, contracthub.MethodBoardState, json.RawMessage(`{}`)); callErr != nil {
		t.Fatalf("board.state over TCP: %v", callErr)
	} else if reply.Error != nil {
		t.Fatalf("board.state over TCP 被拒: %s %s", reply.Error.Code, reply.Error.Message)
	}

	// 3) 写面：必须路由进业务处理（SESSION_NOT_FOUND），而不是被当成未知方法挡在门口。
	pinParams, marshalErr := json.Marshal(map[string]any{
		"session_id": "sess-does-not-exist",
		"reason":     string(contracthub.PinReasonUserPinned),
	})
	if marshalErr != nil {
		t.Fatalf("构造 session.pin 参数: %v", marshalErr)
	}
	reply, callErr := client.Call(ctx, contracthub.MethodSessionPin, pinParams)
	if callErr != nil {
		t.Fatalf("session.pin over TCP 传输失败: %v", callErr)
	}
	if reply.Error == nil {
		t.Fatalf("对不存在的会话 pin 竟然成功了：TCP 面的行为与管道面不一致")
	}
	if reply.Error.Code == contracthub.LocalCodeUnknownMethod {
		t.Fatalf("TCP 面上 session.pin 被当成未知方法：说明这条口只挂了方法子集，不是完整方法表")
	}
	if reply.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("session.pin 拒绝码=%s want %s（要能区分「路到了业务」与「路没通」）",
			reply.Error.Code, contracthub.ErrCodeSessionNotFound)
	}
	t.Logf("TCP 面（%s）跑通读/投影/写三类方法：完整方法表，同一套帧协议", address)
}
