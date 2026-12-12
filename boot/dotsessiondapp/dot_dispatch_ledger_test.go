package dotsessiondapp

// dot_dispatch_ledger_test.go —— B7 判据：dot 管家与 agent 使用同一套作业工具，
// 端口实现换成派工账本（plan §4.9 B7）。
//
//   - TestDotStewardGetsChildSessionTools：dot 角色真实装配后工具面含
//     session_spawn / job_send（与 agent 同一套工具，不是专属替代品）；
//   - TestDotJobOutputReadsWorkerReply：Output 从既有读面取 Worker 回复；拿不到时
//     留空而不是伪造文本；
//   - TestDotJobSendUsesTurnOn：Send 投 turn.on，且绝不带 parents / 会话图字段。

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ledgerFakeLink 是账本适配器的测试上行链：按方法返回预置回执并记录调用。
type ledgerFakeLink struct {
	link    *stewardBoardLink
	methods []string
	bodies  []string
	replies map[string]string
	fail    map[string]error
}

func newLedgerFakeLink(replies map[string]string) *ledgerFakeLink {
	fake := &ledgerFakeLink{replies: replies, fail: map[string]error{}}
	fake.link = &stewardBoardLink{
		callOverride: func(method string, params any) (string, error) {
			fake.methods = append(fake.methods, method)
			raw, _ := json.Marshal(params)
			fake.bodies = append(fake.bodies, string(raw))
			if err := fake.fail[method]; err != nil {
				return "", err
			}
			if reply, ok := fake.replies[method]; ok {
				return reply, nil
			}
			return "{}", nil
		},
	}
	return fake
}

func (f *ledgerFakeLink) called(method string) bool {
	for _, name := range f.methods {
		if name == method {
			return true
		}
	}
	return false
}

func (f *ledgerFakeLink) bodyFor(method string) string {
	for i, name := range f.methods {
		if name == method && i < len(f.bodies) {
			return f.bodies[i]
		}
	}
	return ""
}

// ledgerDispatchReply 造一条派工账本回执：指定 Worker 的状态。
func ledgerDispatchReply(workerID, status string) string {
	view := map[string]any{
		"dispatch_id":         "dsp-1",
		"owner_dot_id":        "dot-1",
		"key_session_id":      "cs-1",
		"key_message_id":      "cm-1",
		"instruction_summary": "把导出提速",
		"workers": []map[string]any{{
			"worker_session_id": workerID,
			"role_id":           "backend",
			"status":            status,
		}},
	}
	raw, _ := json.Marshal(map[string]any{"records": []any{view}})
	return string(raw)
}

// TestDotStewardGetsChildSessionTools 是"同一套工具"的装配判据：dot 角色真实
// 装配后，作业工具面里出现 session_spawn / job_send（再经白名单物理拔手仍在）。
func TestDotStewardGetsChildSessionTools(t *testing.T) {
	table, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("dot-session 角色未登记装配表")
	}
	if !table.RegisterChildSessionTools {
		t.Fatal("dot-session 装配表没有打开 RegisterChildSessionTools")
	}
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	// 真实装配要有一个可加载的插件根（与 sessiondapp 的 role_trim 用例同法）。
	pluginsRoot := filepath.Join(dataRoot, "plugins")
	if err := os.MkdirAll(filepath.Join(pluginsRoot, "default"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "---\nname: default\ndescription: minimal test plugin\n---\n"
	if err := os.WriteFile(filepath.Join(pluginsRoot, "default", "plugin.md"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEELEX_PLUGINS", pluginsRoot)
	ledger := newDotLedgerChildSessions(dotLedgerConfig{
		dotID: "dot-1", sessionID: "s-dot", workspaceID: "proj-a", dataRoot: dataRoot,
		link: newLedgerFakeLink(nil).link,
	})
	assembly, err := sessiondapp.RunRoleAssembly(storePath, "s-dot", shared.SessiondRoleDotSession,
		sessiondapp.DotChildSessionPorts{Children: ledger})
	if err != nil {
		t.Fatalf("dot-session 真实装配失败: %v", err)
	}
	defer assembly.Close()

	registerDotChildSessionTools(assembly.Runtime, ledger)
	sessiondapp.ApplyDotStewardToolWhitelist(assembly, io.Discard)

	visible := map[string]bool{}
	for _, tool := range assembly.Runtime.AllTools() {
		visible[tool.Name] = true
	}
	for _, want := range []string{"session_spawn", "job_send", "job_list", "job_output", "job_kill", "job_close"} {
		if !visible[want] {
			t.Errorf("dot-session 装配后工具面缺 %q（同一套作业工具；visible=%v）", want, visible)
		}
	}
}

// TestDotJobOutputReadsWorkerReply：Output 的状态来自账本，正文来自既有读面
// （session.snapshot）；拿不到正文时留空，不造一句假回复。
func TestDotJobOutputReadsWorkerReply(t *testing.T) {
	replies := map[string]string{
		contracthub.MethodDotDispatchList: ledgerDispatchReply("w-1", "done"),
		contracthub.MethodSessionSnapshot: `{"session_id":"w-1","rows":[` +
			`{"role":"user","content":"把导出提速"},` +
			`{"role":"assistant","content":"导出已改成流式，快了 3 倍"}]}`,
	}
	fake := newLedgerFakeLink(replies)
	adapter := newDotLedgerChildSessions(dotLedgerConfig{dotID: "dot-1", sessionID: "s-dot", link: fake.link})

	out, err := adapter.Output(context.Background(), "w-1", 0)
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	if out.Reply != "导出已改成流式，快了 3 倍" {
		t.Fatalf("Output 必须从既有读面取 Worker 最近回复，实得 %q（methods=%v）", out.Reply, fake.methods)
	}
	if !strings.EqualFold(out.State, "done") {
		t.Fatalf("Output 状态必须来自账本，实得 %q", out.State)
	}

	// 读面不可用：状态照旧来自账本，正文留空（不伪造）。
	failFake := newLedgerFakeLink(replies)
	failFake.fail[contracthub.MethodSessionSnapshot] = io.ErrUnexpectedEOF
	failAdapter := newDotLedgerChildSessions(dotLedgerConfig{dotID: "dot-1", sessionID: "s-dot", link: failFake.link})
	out, err = failAdapter.Output(context.Background(), "w-1", 0)
	if err != nil {
		t.Fatalf("读面失败不应把整个 Output 变成错误（账本状态仍可读）: %v", err)
	}
	if strings.TrimSpace(out.Reply) != "" {
		t.Fatalf("读面拿不到正文时必须留空，不得伪造: %q", out.Reply)
	}

	// 账本里没有这个 Worker：显式报错，不静默成功。
	missing := newDotLedgerChildSessions(dotLedgerConfig{
		dotID: "dot-1", sessionID: "s-dot",
		link: newLedgerFakeLink(map[string]string{
			contracthub.MethodDotDispatchList: ledgerDispatchReply("w-other", "done"),
		}).link,
	})
	if _, err := missing.Output(context.Background(), "w-1", 0); err == nil {
		t.Fatal("账本里没有的 Worker 必须显式报错")
	}
}

// TestDotJobSendUsesTurnOn：Send 走 hub turn.on（Worker 自己跑下一轮），
// 且请求里没有 parents / 会话图字段（裁决 16：dot 关系不并图）。
func TestDotJobSendUsesTurnOn(t *testing.T) {
	fake := newLedgerFakeLink(map[string]string{
		contracthub.MethodDotDispatchList: ledgerDispatchReply("w-1", "running"),
	})
	adapter := newDotLedgerChildSessions(dotLedgerConfig{dotID: "dot-1", sessionID: "s-dot", link: fake.link})

	if err := adapter.Send(context.Background(), "w-1", "再补一条边界用例"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !fake.called(contracthub.MethodTurnOn) {
		t.Fatalf("Send 必须投 turn.on，实际方法=%v", fake.methods)
	}
	body := fake.bodyFor(contracthub.MethodTurnOn)
	var params contracthub.TurnOnParams
	if err := json.Unmarshal([]byte(body), &params); err != nil {
		t.Fatalf("解码 turn.on 参数: %v", err)
	}
	if params.SessionID != "w-1" || params.Input.Text != "再补一条边界用例" {
		t.Fatalf("turn.on 参数不对: %+v", params)
	}
	for _, forbidden := range []string{`"parents"`, `"parent_session_id"`, `"owner_session_id"`} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("dot 的 turn.on 不得带 %s（裁决 16：关系仍走账本）: %s", forbidden, body)
		}
	}

	// 撞权限墙且没有人类同意锚点：拒绝并指回 dot_resume_worker，不私放。
	blocked := newLedgerFakeLink(map[string]string{
		contracthub.MethodDotDispatchList: ledgerDispatchReply("w-2", "blocked_permission"),
	})
	blockedAdapter := newDotLedgerChildSessions(dotLedgerConfig{dotID: "dot-1", sessionID: "s-dot", link: blocked.link})
	err := blockedAdapter.Send(context.Background(), "w-2", "继续")
	if err == nil || !strings.Contains(err.Error(), "同意") {
		t.Fatalf("blocked_permission 的 Worker 必须要求人类同意锚点: %v", err)
	}
	if blocked.called(contracthub.MethodTurnOn) {
		t.Fatal("撞权限墙时不得绕过锚点直接 turn.on")
	}
}
