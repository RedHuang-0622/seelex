package hubclient

// wake_budget_units_test.go —— 权限切换 / 会话 Attach / 提示词优化的**回执预算**
// 判定用例（2026-12-04）。
//
// 背景（现场症状）：权限切换与 Session Attach 都会在 **15s** 处失败，看着像
// "后端很慢"，其实是驱动用缺省 `CallTimeout`（15s）去等一个"板子正在唤醒
// sessiond"的调用，而板侧 waitBind 预算是 20s —— 预算比被调用方的合法窗口还短，
// 于是**正常的唤醒被判成 RPC 失败**。这一组用例把三条链路的预算判据钉住：
//   · policy.*：必须走唤醒预算（前端权限切换的 15s 就是它）；
//   · session.attach：前台（noWake=false）走唤醒预算，后台书签轮询（noWake=true）
//     保持缺省预算（后台不该挂 35s）；
//   · prompt.optimize：走模型调用预算（它的实质是等一次模型改写）。
//
// 用例不真等 35s：把 `CallTimeout` 压到 100ms，板子把回执推迟 300ms。走唤醒/模型
// 预算的调用应当在推迟后拿到回执；按缺省预算的调用会在 100ms 超时。

import (
	"context"
	"encoding/json"
	"net"
	"sort"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// unitReplyHub 是一台内存板子：hello 即回；其余方法按 replyDelay 推迟回执，
// 用来模拟"板子正忙着唤醒 sessiond，还没到能回答的时候"。
type unitReplyHub struct {
	reader     *contracthub.FrameReader
	writer     *contracthub.FrameWriter
	replyDelay time.Duration
}

func newUnitReplyRig(t *testing.T, replyDelay time.Duration, handle func(*unitReplyHub, contracthub.Frame) bool) *Client {
	t.Helper()
	hubConn, clientConn := net.Pipe()
	hub := &unitReplyHub{
		reader:     contracthub.NewFrameReader(hubConn),
		writer:     contracthub.NewFrameWriter(hubConn),
		replyDelay: replyDelay,
	}
	go func() {
		for {
			frame, err := hub.reader.ReadFrame()
			if err != nil {
				return
			}
			if frame.Method == contracthub.MethodHello {
				// hello 即回（握手不等唤醒）：延迟只模拟"板子还在唤醒宿主"。
				payload, _ := json.Marshal(map[string]any{
					"hub":           contracthub.HubUPID{},
					"proto_version": contracthub.ProtoVersion,
					"server_time":   time.Now().UTC().Format(time.RFC3339),
				})
				_ = hub.writer.WriteFrame(contracthub.Frame{ID: frame.ID, Result: payload})
				continue
			}
			if handle != nil && handle(hub, frame) {
				continue
			}
			return
		}
	}()
	client, err := Dial(Options{
		Link:        Link{Read: clientConn, Write: clientConn, Close: func() error { return clientConn.Close() }},
		InstallID:   "unit-budget-test",
		Kind:        "gui",
		CallTimeout: 100 * time.Millisecond,
	})
	if err != nil {
		_ = hubConn.Close()
		_ = clientConn.Close()
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = hubConn.Close()
	})
	return client
}

func (hub *unitReplyHub) reply(frameID string, result any) {
	if hub.replyDelay > 0 {
		time.Sleep(hub.replyDelay)
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return
	}
	_ = hub.writer.WriteFrame(contracthub.Frame{ID: frameID, Result: payload})
}

// TestPolicyWriteUsesWakeBudget —— 权限切换走唤醒预算：回执晚于缺省 CallTimeout
// 到达时调用仍然成功（这正是"权限切换 15s 失败"的那一格）。
func TestPolicyWriteUsesWakeBudget(t *testing.T) {
	client := newUnitReplyRig(t, 300*time.Millisecond, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		switch frame.Method {
		case contracthub.MethodPolicyWrite, contracthub.MethodPolicyRead:
			value := "full"
			hub.reply(frame.ID, contracthub.PolicyResult{StringValue: value})
			return true
		default:
			return false
		}
	})
	started := time.Now()
	effective, err := client.SetPermissionProfileFor(context.Background(), "sess-policy", "full")
	if err != nil {
		t.Fatalf("policy.write 应在唤醒预算（%s）内等到回执，而不是按缺省 CallTimeout 放弃: %v", LifecycleWakeBudget, err)
	}
	if effective != "full" {
		t.Fatalf("回执里的生效模式 = %q，期望 full", effective)
	}
	// 只断言"晚于缺省预算仍然成功"，不比较具体耗时（机器快慢不同）。
	if elapsed := time.Since(started); elapsed < 300*time.Millisecond {
		t.Fatalf("回执应当确实晚于缺省预算才到达（实测 %s）——否则这条用例没有测到预算", elapsed)
	}
}

// TestForegroundAttachUsesWakeBudget —— 前台 Attach（noWake=false）走唤醒预算。
func TestForegroundAttachUsesWakeBudget(t *testing.T) {
	client := newUnitReplyRig(t, 300*time.Millisecond, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		if frame.Method != contracthub.MethodSessionAttach {
			return false
		}
		hub.reply(frame.ID, contracthub.SessionAttachResult{
			SessionID: "sess-attach",
		})
		return true
	})
	if _, err := client.Attach(context.Background(), "sess-attach", 0, 0, 0, false); err != nil {
		t.Fatalf("前台 attach 应在唤醒预算内等到回执: %v", err)
	}
}

// TestBackgroundAttachKeepsDefaultBudget —— 后台书签轮询（noWake=true）不拉起宿主，
// 回执本就是即时的，因此**保持**缺省预算：后台不该在一条卡住的 RPC 上挂 35s。
func TestBackgroundAttachKeepsDefaultBudget(t *testing.T) {
	client := newUnitReplyRig(t, 300*time.Millisecond, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		if frame.Method != contracthub.MethodSessionAttach {
			return false
		}
		hub.reply(frame.ID, contracthub.SessionAttachResult{SessionID: "sess-attach"})
		return true
	})
	_, err := client.Attach(context.Background(), "sess-attach", 0, 0, 0, true)
	if err == nil {
		t.Fatal("后台 attach 应按缺省预算（100ms）超时，而不是等 35s——否则后台同步会被一条慢 RPC 拖住")
	}
}

// TestPromptOptimizeUsesModelCallBudget —— prompt.optimize 走模型调用预算：
// 一次正常的模型改写（远长于 15s 的缺省预算）不得被判成"回执超时"。
func TestPromptOptimizeUsesModelCallBudget(t *testing.T) {
	client := newUnitReplyRig(t, 300*time.Millisecond, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		if frame.Method != contracthub.MethodPromptOptimize {
			return false
		}
		hub.reply(frame.ID, contracthub.PromptOptimizeResult{
			Original: "原文", Optimized: "改写后", Rationale: "理由",
		})
		return true
	})
	result, err := client.OptimizePrompt(context.Background(), "sess-prompt", dto.PromptOptimizeRequest{
		TargetKind: dto.PromptOptimizeTargetKind("user_composer"),
		Draft:      "原文",
	})
	if err != nil {
		t.Fatalf("prompt.optimize 应在模型预算（%s）内等到回执: %v", ModelCallBudget, err)
	}
	if result.Optimized != "改写后" {
		t.Fatalf("回执正文 = %q，期望 改写后", result.Optimized)
	}
}

// TestPolicySwitchDriverLatencyPercentiles 是权限切换在**驱动 + wire** 这一段的
// 批量计时（1000 次），输出 P50/P95/P99/Max 与成功率。
//
// 边界必须说清（不把局部当整体）：它量的是"GUI 发出 policy.write → 收到回执"
// 这一段在进程内的编解码与等待开销；不包含 sessiond 装配、落盘与快照发布，
// 也不包含前端渲染。那几段要真机 E2E（见 docs/2026-12-04-gui-perf-e2e/report.md
// 的口径与未达标项）。这一段的判据是"它不该成为 1s 预算的消耗项"。
func TestPolicySwitchDriverLatencyPercentiles(t *testing.T) {
	const iterations = 1000
	client := newUnitReplyRig(t, 0, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		switch frame.Method {
		case contracthub.MethodPolicyWrite, contracthub.MethodPolicyRead:
			hub.reply(frame.ID, contracthub.PolicyResult{StringValue: "auto_high"})
			return true
		default:
			return false
		}
	})
	durations := make([]time.Duration, 0, iterations)
	profiles := []string{"confirm", "auto_high", "plan", "full"}
	failures := 0
	for index := 0; index < iterations; index++ {
		started := time.Now()
		value, err := client.SetPermissionProfileFor(context.Background(), "sess-lat", profiles[index%len(profiles)])
		durations = append(durations, time.Since(started))
		if err != nil || value == "" {
			failures++
		}
	}
	sort.Slice(durations, func(left, right int) bool { return durations[left] < durations[right] })
	at := func(q float64) time.Duration {
		index := int(float64(len(durations))*q+0.999999) - 1
		if index < 0 {
			index = 0
		}
		if index >= len(durations) {
			index = len(durations) - 1
		}
		return durations[index]
	}
	t.Logf("policy.write 驱动段：n=%d p50=%s p95=%s p99=%s max=%s 失败=%d",
		iterations, at(0.50), at(0.95), at(0.99), durations[len(durations)-1], failures)
	if failures != 0 {
		t.Fatalf("批量切换出现 %d 次失败（超过 0 就是真实缺陷，不许排除慢请求美化结果）", failures)
	}
	if p99 := at(0.99); p99 > time.Second {
		t.Fatalf("驱动段 p99 = %s，超过权限切换总预算 1s——这一段就不该吃掉这么多", p99)
	}
}

// TestWorkspaceWriteUsesWakeBudget —— workspace.write 可能触发休眠会话唤醒（20s）
// 与宿主写盘，必须走唤醒预算（LifecycleWakeBudget=35s），不能按缺省 15s 超时放弃。
func TestWorkspaceWriteUsesWakeBudget(t *testing.T) {
	client := newUnitReplyRig(t, 300*time.Millisecond, func(hub *unitReplyHub, frame contracthub.Frame) bool {
		if frame.Method != contracthub.MethodWorkspaceWrite {
			return false
		}
		hub.reply(frame.ID, contracthub.WorkspaceWriteResult{WorkspaceID: "ws-wake"})
		return true
	})
	if err := client.BindWorkspaceFor(context.Background(), "sess-ws-wake", "ws-wake"); err != nil {
		t.Fatalf("workspace.write 应在唤醒预算（%s）内等到回执，而不是按缺省 CallTimeout 放弃: %v",
			LifecycleWakeBudget, err)
	}
}
