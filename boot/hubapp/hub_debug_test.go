package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 P6 wi-p6-headless 的自动判据（`go test` 可稳定跑，不靠手敲）：
//
//	监听 → 地址回写 endpoint → 一次成功 RPC → 一次被板子拒绝 → 一次未知方法
//
// 全部走**真监听 + 真帧**：没有假端口、没有直接调 application/hub 函数。

// TestListenDebugFaceAddressAndNotes 判 debug 面的三条装配语义（不开 / 开着 / 拒绝非环回）。
func TestListenDebugFaceAddressAndNotes(t *testing.T) {
	// 1) 不给开关：不起监听、不写地址，说明里明确写"未开启"。
	off, err := listenDebugFace("")
	if err != nil {
		t.Fatalf("空地址该被当成「未开启」而不是错误：%v", err)
	}
	if off.Listener != nil || off.Address != "" {
		t.Fatalf("没给开关却起了 debug 面: %+v", off)
	}
	if !strings.Contains(off.Note, "未开启") {
		t.Fatalf("未开启的说明没写清楚: %q", off.Note)
	}

	// 2) 127.0.0.1:0：真实端口由系统分配，地址必须与 :0 不同。
	on, err := listenDebugFace("127.0.0.1:0")
	if err != nil {
		t.Fatalf("listenDebugFace(127.0.0.1:0): %v", err)
	}
	if on.Listener == nil {
		t.Fatalf("给了环回地址却没起监听: %+v", on)
	}
	defer func() { _ = on.Listener.Close() }()
	host, port, splitErr := net.SplitHostPort(on.Address)
	if splitErr != nil {
		t.Fatalf("监听地址不是 host:port: %q (%v)", on.Address, splitErr)
	}
	if host != "127.0.0.1" {
		t.Fatalf("debug 面绑到了 %q，只允许 127.0.0.1", host)
	}
	if port == "" || port == "0" {
		t.Fatalf("端口没被系统分配（还是 %q）: 端点文件里的地址必须是实际地址", port)
	}
	if !strings.Contains(on.Note, "监听中") {
		t.Fatalf("开了却没在说明里写「监听中」: %q", on.Note)
	}

	// 3) 非环回地址是装配错误（不许静默降级成"没开"）。
	for _, address := range []string{"0.0.0.0:7700", "192.168.1.5:7700", "localhost:7700", "127.0.0.1"} {
		if _, err := listenDebugFace(address); err == nil {
			t.Fatalf("%q 该被拒绝（只允许环回 host:port）", address)
		}
	}
}

// TestHubDebugFaceServesRealRPC 判"真在运行"的板子能拿到真实 JSON 回执。
func TestHubDebugFaceServesRealRPC(t *testing.T) {
	stateDir := t.TempDir()
	options := testHubOptions(t, stateDir, nil)
	options.DebugEndpoint = "127.0.0.1:0"
	app, err := RunHub(options)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	defer func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve 返回错误: %v", err)
		}
	}()

	// 判据 1：从板子自己写出的端点文件里读**实际**地址（不是配置值 :0）。
	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint: %v", err)
	}
	address := strings.TrimSpace(endpoint.DebugEndpoint)
	if address == "" {
		t.Fatal("开了 debug 面，endpoint 里却没有 debug_endpoint")
	}
	if _, port, splitErr := net.SplitHostPort(address); splitErr != nil || port == "0" {
		t.Fatalf("endpoint 里的 debug_endpoint 不是实际地址: %q (%v)", address, splitErr)
	}
	t.Logf("debug 端点实际地址: %s", address)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 判据 2：一次成功 RPC，回执必须是合法 JSON 且身份对得上。
	reply, err := HubDebugRPC(ctx, DebugRPCOptions{StateDir: stateDir, Method: contracthub.MethodBoardState})
	if err != nil {
		t.Fatalf("board.state: %v", err)
	}
	if reply.Failed() {
		t.Fatalf("board.state 被拒: %s", reply.Describe())
	}
	var board struct {
		Hub contracthub.HubUPID `json:"hub"`
	}
	if err := json.Unmarshal(reply.Result, &board); err != nil {
		t.Fatalf("回执不是合法 JSON: %v（原文 %.200s）", err, string(reply.Result))
	}
	if !board.Hub.Equal(endpoint.HubUPID(DeriveInstallID(stateDir))) {
		t.Fatalf("board.state.hub=%+v 与 endpoint 身份不一致（连错板子）", board.Hub)
	}
	if reply.Hub.PID != endpoint.PID {
		t.Fatalf("握手自报 pid=%d，endpoint pid=%d", reply.Hub.PID, endpoint.PID)
	}
	t.Logf("board.state 回执 %.120s", string(reply.Result))

	// 判据 3a：名字打错 → 未知方法（在拨号前就能判，绝不许挂住）。
	badCtx, badCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer badCancel()
	if _, err := HubDebugRPC(badCtx, DebugRPCOptions{StateDir: stateDir, Method: "board.stat"}); !contracthub.IsUnknownMethod(err) {
		t.Fatalf("错方法名该报未知方法，实际: %v", err)
	}

	// 判据 3b：方法在表内、但板子拒绝（pin 一个不存在的会话）→ 错误帧，不是超时。
	rejected, err := HubDebugRPC(ctx, DebugRPCOptions{
		StateDir: stateDir,
		Method:   contracthub.MethodSessionPin,
		Params:   json.RawMessage(`{"session_id":"no-such-session"}`),
	})
	if err != nil {
		t.Fatalf("session.pin 该拿到错误帧而不是传输错误: %v", err)
	}
	if !rejected.Failed() {
		t.Fatalf("不存在的会话却 pin 成功了: %s", string(rejected.Result))
	}
	if rejected.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("拒绝码=%q want %s（message=%s）", rejected.Error.Code, contracthub.ErrCodeSessionNotFound, rejected.Error.Message)
	}
	t.Logf("session.pin 不存在的会话被拒: %s", rejected.Describe())
}

// TestHubDebugFaceOffByDefault 判"默认不开"：端点文件里没有 debug_endpoint，
// 且 debug rpc 报「未开启」而不是超时。
func TestHubDebugFaceOffByDefault(t *testing.T) {
	stateDir := t.TempDir()
	app, err := RunHub(testHubOptions(t, stateDir, nil))
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	defer func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		<-served
	}()

	raw, err := os.ReadFile(HubEndpointPath(stateDir))
	if err != nil {
		t.Fatalf("读 endpoint 原文: %v", err)
	}
	if strings.Contains(string(raw), "debug_endpoint") {
		t.Fatalf("没开 debug 面却写了 debug_endpoint:\n%s", raw)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	_, err = HubDebugRPC(ctx, DebugRPCOptions{StateDir: stateDir, Method: contracthub.MethodBoardState})
	if !errors.Is(err, ErrDebugEndpointOff) {
		t.Fatalf("未开启该报 ErrDebugEndpointOff，实际: %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("未开启的判定花了 %s：这不是「未开启」，是超时", elapsed)
	}
}
