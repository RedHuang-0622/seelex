package sessiondapp

// sessiond_assembly_role_prompt_test.go —— 会话钉住提示词（D4）在**生产装配入口**上的门禁。
//
// 缺陷形状：角色 wiring / Dot master wiring 把「角色提示词 + Available Skills」
// 直接写进引擎槽（SetSystemPromptFor），而应用层每回合起步经
// prompt.Coordinator.ApplyActiveTaskSystemPromptFor + context.Coordinator 的装配
// 无条件把会话 system 改写成进程默认合成（identity + 默认插件 base + instructions），
// 钉住的角色提示词在一回合里头就被覆盖。修法：钉住归提示词协调器所有，默认合成
// 永不覆盖钉住的会话。

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/shared"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestAssemblySubsessionRequestCarriesRolePrompt 钉住：子会话（生产装配 + 生产 wiring
// 函数 applyTeammateWiring + 生产回合执行链 TeammateTurnRunner）每回合发给模型的
// system 都是角色提示词（agent.md 正文 + 装配技能目录），两回合之间不被覆盖、字节不变。
func TestAssemblySubsessionRequestCarriesRolePrompt(t *testing.T) {
	recorder := newPromptRecorder(t)
	sessionID := "sess-role-prompt"
	table, ok := shared.RoleAssemblyFor(shared.SessiondRoleSubsession)
	if !ok {
		t.Fatal("subsession 角色表缺席")
	}
	assembly := assembleWithRecorder(t, sessionID, table, recorder)
	body := rolePromptBody(t, "paper-writing")
	wiring := TeammateWiring{
		RoleName: "paper-writing", ToolsPolicy: "readwrite",
		Plugins: []string{"academic-writing"}, SystemPrompt: body,
	}
	app := &SessiondApp{
		opts:   SessiondOptions{SessionID: sessionID, Out: io.Discard, ErrOut: io.Discard},
		wiring: wiring,
	}
	if err := app.applyTeammateWiring(assembly); err != nil {
		t.Fatalf("applyTeammateWiring: %v", err)
	}

	recorder.setScript(func(int, promptRequest) promptReply { return promptReply{text: "ok"} })
	turn := &TeammateTurnRunner{Inner: hostTurnRunner(assembly), Wiring: wiring, Runtime: assembly.Runtime}
	runTurn := func(turnID, input string) promptRequest {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		if err := turn.RunTurn(ctx, sessionID, turnID, input, func(contracthub.HostEvent) {}); err != nil {
			t.Fatalf("RunTurn(%s): %v", turnID, err)
		}
		requests := recorder.snapshot(0)
		if len(requests) == 0 {
			t.Fatalf("%s：模型一个请求都没收到", turnID)
		}
		return requests[len(requests)-1]
	}

	first := runTurn("turn-1", "画论文图")
	assertRolePromptRequest(t, "回合 1", first, body)
	n := recorder.count()
	second := runTurn("turn-2", "继续")
	if recorder.count() <= n {
		t.Fatal("回合 2 模型一个请求都没收到")
	}
	assertRolePromptRequest(t, "回合 2", second, body)
	if systemText(second) != systemText(first) {
		t.Fatalf("角色提示词两回合之间变了（稳定前缀被破坏）")
	}
}

// assertRolePromptRequest 断言请求首条是 system、带角色正文与装配技能目录，
// 且不夹带进程默认合成的 identity/instructions（钉住优先于默认合成）。
func assertRolePromptRequest(t *testing.T, label string, request promptRequest, roleBody string) {
	t.Helper()
	if len(request.Roles) == 0 || request.Roles[0] != "system" {
		t.Fatalf("%s：请求首条不是 system：roles=%v", label, request.Roles)
	}
	system := systemText(request)
	for _, marker := range []string{strings.TrimSpace(roleBody), "Available Skills", "vivid-illustration", "plugin assembly"} {
		if !strings.Contains(system, marker) {
			t.Fatalf("%s：system 缺少 %q\nsystem=%q", label, marker, system)
		}
	}
	for _, forbidden := range []string{"<identity>", `<base name="plugin-default">`} {
		if strings.Contains(system, forbidden) {
			t.Fatalf("%s：钉住的角色提示词被默认合成覆盖（出现 %q）\nsystem=%q", label, forbidden, system)
		}
	}
}

// TestAssemblyDotMasterRequestCarriesStewardPrompt 钉住同一机制的 Dot master 分支：
// applyTeammateWiring 合成的「身份包 + Dot 自定义提示词」必须原样进入每回合请求。
func TestAssemblyDotMasterRequestCarriesStewardPrompt(t *testing.T) {
	recorder := newPromptRecorder(t)
	sessionID := "sess-dot-master-prompt"
	table, ok := shared.RoleAssemblyFor(shared.SessiondRoleSession)
	if !ok {
		t.Fatal("session 角色表缺席")
	}
	assembly := assembleWithRecorder(t, sessionID, table, recorder)
	wiring := TeammateWiring{
		RoleName: "Dot 管家", ToolsPolicy: "readwrite", Plugins: []string{"default"},
		SystemPrompt: "你是软件工程管家。",
		Dot: DotIdentity{
			ID: "dot-eng", Name: "管家",
			CustomPrompt:   "专属口径：先结论后细节",
			RoutingSummary: "工程类任务归本管家",
		},
	}
	app := &SessiondApp{
		opts:   SessiondOptions{SessionID: sessionID, Out: io.Discard, ErrOut: io.Discard},
		wiring: wiring,
	}
	if err := app.applyTeammateWiring(assembly); err != nil {
		t.Fatalf("applyTeammateWiring: %v", err)
	}
	recorder.setScript(func(int, promptRequest) promptReply { return promptReply{text: "ok"} })
	turn := &MasterTurnRunner{Inner: hostTurnRunner(assembly), Plugins: wiring.Plugins, Runtime: assembly.Runtime, DotID: wiring.Dot.ID}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := turn.RunTurn(ctx, sessionID, "turn-1", "你好", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	requests := recorder.snapshot(0)
	if len(requests) == 0 {
		t.Fatal("模型一个请求都没收到")
	}
	system := systemText(requests[0])
	for _, marker := range []string{"你是软件工程管家。", "专属口径：先结论后细节", "工程类任务归本管家"} {
		if !strings.Contains(system, marker) {
			t.Fatalf("Dot master 的 system 缺少 %q\nsystem=%q", marker, system)
		}
	}
	if strings.Contains(system, "<identity>") {
		t.Fatalf("Dot master 人设被默认合成覆盖：\nsystem=%q", system)
	}
}
