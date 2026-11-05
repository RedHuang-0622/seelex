package integration

import (
	"context"
	applicationinput "github.com/RedHuang-0622/seelex/application/input"
	"github.com/RedHuang-0622/seelex/backend/engine/input"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"strings"
	"testing"
)

func TestNewAssemblesInputRouter(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	if _, ok := service.components.input.(*input_router.Router); !ok {
		t.Fatalf("input dispatcher = %T, want *input_router.Router", service.components.input)
	}
}

// 未知命令 / 帮助文案的服务发现一致性。
//
// 两个真实来路（用户直接踩到）：
//   - `/` 建议面板是"全量入口"，把**工具**也列成候选（completion.go 的
//     Suggestions），但提交路径只认命令与 Skill（input.go 的 submitCommand）
//     ——照着面板打 `/compact_context` 只会得到"未知命令"，且不提示该怎么办；
//   - `/help` 的提示行只写 "/=命令"，与面板口径（命令 + 工具 + Skill）不一致。

func TestUnknownCommandNoticeSeparatesToolsFromCommands(t *testing.T) {
	runtime := &fakeRuntime{visibleTools: []model.Tool{
		{Name: "compact_context", Description: "fold the transcript now"},
		{Name: "bash", Description: "run a command"},
	}}
	service := newLegacyTestService(t, &fakeEngine{}, withTestRuntime(runtime))

	cases := []struct {
		name      string
		wantHints []string
	}{
		// 工具名 → 指出显式执行语法（实际执行仍由 InputRouter 先行拦截）。
		{name: "compact_context", wantHints: []string{"当前会话可见工具", "/compact_context <JSON参数>"}},
		{name: "bash", wantHints: []string{"当前会话可见工具", "/bash <JSON参数>"}},
		// 拼写错（相邻换位）→ 直接给出正确写法。
		{name: "comapct", wantHints: []string{"你是想用 /compact 吗"}},
		// 完全无关 → 只说未知 + 指向 /help，不硬凑提示。
		{name: "nonsense_xyz", wantHints: []string{"未知命令: nonsense_xyz", "/help"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			notice := service.components.completionApplication.UnknownCommandNotice(testCase.name)
			for _, want := range testCase.wantHints {
				if !strings.Contains(notice, want) {
					t.Fatalf("提示 %q 缺少 %q", notice, want)
				}
			}
			if testCase.name == "bash" && strings.Contains(notice, "你是想用") {
				t.Fatalf("纯工具名不该被映射到命令：%q", notice)
			}
			if testCase.name == "nonsense_xyz" {
				if strings.Contains(notice, "当前会话可见工具") || strings.Contains(notice, "你是想用") {
					t.Fatalf("无关名字不该硬凑提示：%q", notice)
				}
			}
		})
	}
}

// TestUnknownSlashSubmitReturnsExplicitError：未知名称不得降级成普通聊天。
func TestUnknownSlashSubmitReturnsExplicitError(t *testing.T) {
	runtime := &fakeRuntime{visibleTools: []model.Tool{{Name: "compact_context"}}}
	engine := &fakeEngine{}
	service := newLegacyTestService(t, engine, withTestRuntime(runtime))
	err := service.components.submitApplication.SubmitToSession(
		context.Background(), "session-a", "/not_registered {}",
	)
	if err == nil {
		t.Fatal("unknown slash name must return an explicit error")
	}
	if !strings.Contains(err.Error(), "not_registered") {
		t.Fatalf("error must name the unknown input: %v", err)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.chatInputs) != 0 {
		t.Fatalf("unknown slash name degraded to chat: %v", engine.chatInputs)
	}
}

// TestHelpStatesPanelListsOnlyExecutableEntries：`/help` 的口径必须与建议面板一致——
// 面板只列能从输入框直接提交的入口（命令 + Skill），工具压根不列出（2026-09-23 口径
// 修订：旧句式"面板同时列出命令、工具与 Skill 候选"已随 toolSuggestions 一起撤销）。
func TestHelpStatesPanelListsOnlyExecutableEntries(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	command, ok := service.commands.Get("help")
	if !ok {
		t.Fatal("/help 未注册")
	}
	result, err := command.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("/help: %v", err)
	}
	notice := result.Notice
	if !strings.Contains(notice, "可用命令:") || !strings.Contains(notice, "/compact") {
		t.Fatalf("/help 应列出已注册命令：%q", notice)
	}
	for _, want := range []string{
		"面板只列命令与 Skill",
		"当前会话可见工具也可用",
		"/<tool> <JSON参数>",
		applicationinput.SigilSkill + "<name>",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("/help 文案缺少 %q：%q", want, notice)
		}
	}
}
