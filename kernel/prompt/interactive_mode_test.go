package prompt_layer_test

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/application/prompt"
	"github.com/RedHuang-0622/seelex/contract"
	pl "github.com/RedHuang-0622/seelex/kernel/prompt"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func TestInteractiveModePromptLayerToggle(t *testing.T) {
	engine := &environmentPromptEngine{}
	core := state.New(contract.Dependencies{Engine: engine, Plugins: environmentPluginStub{}})
	ps := prompt.NewPromptStack()
	coordinator := pl.NewCoordinator(pl.Deps{
		Core:          core,
		PromptStack:   ps,
		Tasks:         catalogTasksStub{},
		EffortManager: prompt.NewEffortManager(ps, engine),
	})

	// 默认关闭：不包含交互模式指导段。
	coordinator.BuildSystemPrompt()
	if coordinator.InteractiveMode() {
		t.Fatal("InteractiveMode 默认应为 false")
	}
	if strings.Contains(engine.prompt, "Interactive visual mode is enabled.") {
		t.Fatalf("默认关闭时不应注入交互模式段：\n%s", engine.prompt)
	}

	// 开启后：注入 seelex-html 可视化指导段并立即同步引擎。
	coordinator.SetInteractiveMode(true)
	if !coordinator.InteractiveMode() {
		t.Fatal("InteractiveMode 开启后应为 true")
	}
	if !strings.Contains(engine.prompt, "Interactive visual mode is enabled.") {
		t.Fatalf("开启交互模式后必须注入指导段：\n%s", engine.prompt)
	}
	if !strings.Contains(engine.prompt, "seelex-html") || !strings.Contains(engine.prompt, "--sx-*") {
		t.Fatalf("交互模式段应包含 seelex-html 与 --sx-* 约束：\n%s", engine.prompt)
	}

	// 再次关闭：移除交互模式指导段。
	coordinator.SetInteractiveMode(false)
	if coordinator.InteractiveMode() {
		t.Fatal("InteractiveMode 关闭后应为 false")
	}
	if strings.Contains(engine.prompt, "Interactive visual mode is enabled.") {
		t.Fatalf("关闭交互模式后应移除指导段：\n%s", engine.prompt)
	}
}

func TestInteractiveModeDoesNotOverridePinnedDotSession(t *testing.T) {
	engine := &environmentPromptEngine{}
	core := state.New(contract.Dependencies{Engine: engine, Plugins: environmentPluginStub{}})
	ps := prompt.NewPromptStack()
	coordinator := pl.NewCoordinator(pl.Deps{
		Core:          core,
		PromptStack:   ps,
		Tasks:         catalogTasksStub{},
		EffortManager: prompt.NewEffortManager(ps, engine),
	})

	const dotPrompt = "You are a Dot IM assistant. Reply in plain markdown only."
	coordinator.PinSessionSystemPrompt("dot-im-1", dotPrompt)
	coordinator.SetInteractiveMode(true)

	got := coordinator.SystemPromptForActiveTaskLockedFor("dot-im-1")
	if got != dotPrompt {
		t.Fatalf("Dot/钉住会话不应被交互模式覆盖: got %q, want %q", got, dotPrompt)
	}
	if strings.Contains(got, "seelex-html") {
		t.Fatalf("Dot/钉住会话不应收到 seelex-html 指导段: %q", got)
	}
}
