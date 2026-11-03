package test

// host_invoke_test.go —— W4 前置的判据：板 → 宿主的单元调用隧道（`host.invoke`，v8）。
//
// 为什么这条判据必须先有：105 个前端方法里 89 个要落到 owner，而 owner 在 sessiond 进程里。
// 板今天没有"把调用送进去并取回结果"的通路——先铺 26 条方法表只会得到一批恒回
// METHOD_NOT_IMPLEMENTED 的 handler（实测见 docs/.../w1-contract-census.md §11）。
//
// 这条用例走**真管道**：板起 hub、宿主起 sessiond，板侧 `InvokeHost` 发一条 host.invoke，
// 宿主按注册表认领、执行、回执，板侧拿到结果。同时钉住两条边界：
//   1. 宿主没注册的方法 → 明确报错（METHOD_NOT_IMPLEMENTED），不是空结果；
//   2. 回执里的错误原样上抛，不被翻译成"成功但没数据"。

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot"
)

// startInvokeHost 起一个带 unit 注册表的宿主（与 startHost 同形，只多 Invocations）。
func (f *sessionFixture) startInvokeHost(sessionID string, invocations map[string]boot.InvokeHandler) *boot.SessiondHost {
	f.t.Helper()
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: f.pipe, StateDir: f.stateDir, SessionID: sessionID,
		DataRoot: f.dataRoot, Turn: &scriptedTurn{deltas: []string{"好"}},
		Out: io.Discard, ErrOut: io.Discard,
		Invocations: invocations,
	})
	if err != nil {
		f.t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	f.t.Cleanup(func() { _ = host.Shutdown("测试结束") })
	return host
}

// TestHostInvokeTunnelRoundTrip 是隧道的存在性判据。
func TestHostInvokeTunnelRoundTrip(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	fixture := newSessionFixture(t, journal, leaseArbiterOn(t, t.TempDir()), nil)
	const sessionID = "s-invoke"
	fixture.startInvokeHost(sessionID, map[string]boot.InvokeHandler{
		"demo.echo": func(_ context.Context, params json.RawMessage) (any, error) {
			return map[string]any{"echo": string(params)}, nil
		},
		"demo.fail": func(context.Context, json.RawMessage) (any, error) {
			return nil, &invokeFailure{}
		},
	})

	// 宿主的 host.register 与板侧的宿主绑定是异步的：有界重试，不靠固定 sleep。
	var result json.RawMessage
	var err error
	deadline := time.Now().Add(10 * time.Second)
	for {
		result, err = fixture.hub.Server().InvokeHost(context.Background(), sessionID, "demo.echo",
			map[string]any{"hello": "world"})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host.invoke 一直失败（宿主可能没注册上）：%v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var decoded map[string]string
	if decodeErr := json.Unmarshal(result, &decoded); decodeErr != nil {
		t.Fatalf("回执不是约定的 JSON：%v（原文 %s）", decodeErr, result)
	}
	if !strings.Contains(decoded["echo"], "world") {
		t.Fatalf("宿主没有收到调用方参数：%+v", decoded)
	}

	// 边界 1：没注册的方法必须明确报错，不许回空结果。
	if _, err := fixture.hub.Server().InvokeHost(context.Background(), sessionID, "demo.absent", nil); err == nil {
		t.Fatal("未注册的方法必须报错（隧道不是任意透传）")
	} else if !strings.Contains(err.Error(), "METHOD_NOT_IMPLEMENTED") {
		t.Fatalf("未注册方法的错误码应为 METHOD_NOT_IMPLEMENTED，得到 %v", err)
	}

	// 边界 2：宿主侧执行失败 → 板侧拿到的必须是失败，而不是"成功且无数据"。
	if _, err := fixture.hub.Server().InvokeHost(context.Background(), sessionID, "demo.fail", nil); err == nil {
		t.Fatal("宿主侧失败必须上抛到调用方")
	} else if !strings.Contains(err.Error(), "INVOKE_FAILED") {
		t.Fatalf("宿主侧失败的错误码应为 INVOKE_FAILED，得到 %v", err)
	}
}

// invokeFailure 是判据 2 用的失败。
type invokeFailure struct{}

func (*invokeFailure) Error() string { return "判据：宿主侧执行失败" }
