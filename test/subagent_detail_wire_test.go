package test

// subagent_detail_wire_test.go —— v25 的端到端判据：**详情读面过 host.invoke 隧道**。
//
// 立场与 TestDriverReadsOverHostTunnel 同一把尺（那边钉 session.snapshot/history，
// 这里钉 execution.subagent_detail）：
//
//   - 板这一侧没有任何 store 句柄（boardWithoutStore）：详情的三块数据面（会话记录
//     /上下文/功能打点）与 async 作业输出尾只在宿主进程里，回执只能是隧道的答案；
//   - 宿主侧挂一份**回执形状桩**：这里钉的是线上形状与路由，不是详情判据——
//     详情判据（async 状态/字节/末行口径）的唯一 owner 仍是 subagentview；
//     生产注册函数（SessionSubagentDetailInvocations → Coordinator）落地后，
//     sessiondapp 侧有对应的注册表用例；
//   - 宿主没注册该方法时板子原样转述 METHOD_NOT_IMPLEMENTED（能力探测不撒谎）；
//   - 没有宿主时显式 HOST_UNREACHABLE，不折叠成"节点没有详情"。
//
// 红的历史（2026-11-12）：方法上线前本用例的红是"板回 METHOD_NOT_IMPLEMENTED"
// ——这正是 rest_faces.go 台账预告的"第一信号"。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

// subagentDetailHost 起一个带详情 handler 的宿主。返回 handler 的调用计数指针，
// 判据用它证明"详情请求真的到过宿主"。
func subagentDetailHost(t *testing.T, pipePath, stateDir, sessionID, unitMethod string) *int64 {
	t.Helper()
	calls := new(int64)
	invocations := map[string]boot.InvokeHandler{
		unitMethod: func(ctx context.Context, params json.RawMessage) (any, error) {
			*calls++
			var parsed contracthub.SubagentDetailParams
			if err := json.Unmarshal(params, &parsed); err != nil {
				return nil, fmt.Errorf("详情参数解不开: %w", err)
			}
			if parsed.NodeID != "async:bt-2" {
				return nil, fmt.Errorf("桩只认 async:bt-2，收到 %q", parsed.NodeID)
			}
			// 回执形状 = protocol.SubagentDetail 原样（v25 契约：板不拆信封）。
			return protocol.SubagentDetail{
				Running: true,
				Status:  protocol.NodeRunning,
				Goal:    "gofmt check on tracked Go files",
				Async: &protocol.SubagentAsyncRun{
					Handle: "bt-2", Kind: "process", State: "running",
					LogBytes: 146, ExitCode: -1, Found: true,
				},
			}, nil
		},
	}
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		Turn: &scriptedTurn{deltas: []string{"好"}},
		Out:  io.Discard, ErrOut: io.Discard,
		Invocations: invocations,
	})
	if err != nil {
		t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })
	return calls
}

// subagentDetailCall 用调试口 Call 发一次详情读（与 TUI/GUI 同一条拨号路径）。
func subagentDetailCall(t *testing.T, client *hubclient.Client, sessionID, nodeID string) hubclient.Reply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := json.Marshal(contracthub.SubagentDetailParams{SessionID: sessionID, NodeID: nodeID})
	if err != nil {
		t.Fatalf("编参数: %v", err)
	}
	reply, err := client.Call(ctx, contracthub.MethodExecutionSubagentDetail, raw)
	if err != nil {
		t.Fatalf("execution.subagent_detail 传输失败: %v", err)
	}
	return reply
}

// TestSubagentDetailOverHostTunnel 是 v25 的主判据：驱动 → 板 → 隧道 → 宿主 → 原样回执。
func TestSubagentDetailOverHostTunnel(t *testing.T) {
	const sessionID = "sess-subagent-detail"
	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "详情隧道测试")
	detailCalls := subagentDetailHost(t, pipePath, stateDir, sessionID, apphub.UnitMethodSubagentDetail)

	client := dialDriver(t, pipePath, stateDir)

	// 宿主的 host.register 与板侧绑定是异步的：有界重试，不靠固定 sleep。
	var reply hubclient.Reply
	deadline := time.Now().Add(20 * time.Second)
	for {
		reply = subagentDetailCall(t, client, sessionID, "async:bt-2")
		if !reply.Failed() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution.subagent_detail 一直失败（宿主可能没注册上）: code=%q message=%q",
				reply.Error.Code, reply.Error.Message)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// ---- 判据 1：回执就是 protocol.SubagentDetail，板没有加第二层信封 ----
	var detail protocol.SubagentDetail
	if err := json.Unmarshal(reply.Result, &detail); err != nil {
		t.Fatalf("回执解不成 protocol.SubagentDetail: %v（result=%s）", err, reply.Result)
	}
	if !detail.Running || detail.Status != protocol.NodeRunning {
		t.Fatalf("详情状态 = running=%v status=%q，期望在途", detail.Running, detail.Status)
	}
	if detail.Async == nil || !detail.Async.Found || detail.Async.Handle != "bt-2" {
		t.Fatalf("async 读数 = %+v，期望 Found=true handle=bt-2", detail.Async)
	}
	if detail.Goal != "gofmt check on tracked Go files" {
		t.Fatalf("Goal = %q，期望宿主桩的原文", detail.Goal)
	}

	// ---- 判据 2：请求真的到过宿主（板侧没有别的读法）----
	if got := *detailCalls; got < 1 {
		t.Fatalf("宿主侧详情 handler 计数 = %d：读请求没有经过宿主", got)
	}

	// ---- 判据 3：参数缺失是本地 BAD_FRAME，不是"查无此节点" ----
	badReply := subagentDetailCall(t, client, sessionID, "")
	if !badReply.Failed() || badReply.Error.Code != hubsrv.LocalCodeBadFrame {
		t.Fatalf("空 node_id 应被板侧判据拒成 BAD_FRAME：reply=%+v", badReply)
	}
}

// TestSubagentDetailUnregisteredUnitMethodIsTransparent：宿主没注册这个 unit 方法
// 时，板子把宿主的 METHOD_NOT_IMPLEMENTED 原样转述（与 session.snapshot 的
// TestDriverReadsUnregisteredUnitMethodIsTransparent 同一判据——能力探测不许猜）。
func TestSubagentDetailUnregisteredUnitMethodIsTransparent(t *testing.T) {
	const sessionID = "sess-subagent-detail-unreg"
	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "详情隧道-宿主未注册")

	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		Turn: &scriptedTurn{deltas: []string{"好"}},
		Out:  io.Discard, ErrOut: io.Discard,
		Invocations: nil, // 刻意不注册：板子必须转述宿主的"不认识"
	})
	if err != nil {
		t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	client := dialDriver(t, pipePath, stateDir)
	var reply hubclient.Reply
	deadline := time.Now().Add(20 * time.Second)
	for {
		reply = subagentDetailCall(t, client, sessionID, "async:bt-2")
		if reply.Failed() && reply.Error.Code == hubsrv.LocalCodeMethodNotImplemented {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("宿主未注册时期望 METHOD_NOT_IMPLEMENTED，得到 code=%q message=%q",
				replyCode(reply), replyMessage(reply))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestSubagentDetailWithoutHostIsExplicit：没有宿主时显式 HOST_UNREACHABLE，
// 不许折叠成"节点没有详情"（那是假事实——真节点在别的宿主上）。
func TestSubagentDetailWithoutHostIsExplicit(t *testing.T) {
	const sessionID = "sess-subagent-detail-nohost"
	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "详情隧道-无宿主")
	client := dialDriver(t, pipePath, stateDir)

	reply := subagentDetailCall(t, client, sessionID, "async:bt-2")
	if !reply.Failed() {
		t.Fatalf("无宿主时详情读必须显式失败，得到回执 result=%s", reply.Result)
	}
	if code := replyCode(reply); code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("无宿主的错误码 = %q，期望 %s", code, contracthub.ErrCodeHostUnreachable)
	}
}

func replyCode(reply hubclient.Reply) string {
	if reply.Error == nil {
		return ""
	}
	return reply.Error.Code
}

func replyMessage(reply hubclient.Reply) string {
	if reply.Error == nil {
		return ""
	}
	return reply.Error.Message
}
