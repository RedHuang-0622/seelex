package sessiondapp

// sessiond_assembly_history_handoff_test.go —— 历史交接（D1）与会话本体释放（D6）在
// **生产装配入口**上的门禁。
//
// 缺陷形状：应用层每回合都把「system 行 + 窗口内事件」整份替换进引擎，并期望框架下一次
// ChatStream 的 restore 原样读回它（DurableHistory.PrepareNextLoad 的一次性交接）。
// 交接没接线时框架落到事件尾窗——事件流里没有 system 行——于是每个请求都不带 system
// prompt，只剩工具 schema。

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// TestAssemblyModelRequestCarriesSystemPrompt 钉住：根会话每个请求的首条都是 system
// （identity + 插件人设 + instructions），且两回合之间字节不变（稳定前缀）。
func TestAssemblyModelRequestCarriesSystemPrompt(t *testing.T) {
	recorder := newPromptRecorder(t)
	sessionID := "sess-handoff-root"
	assembly := assembleWithRecorder(t, sessionID, shared.DefaultRoleAssembly(), recorder)
	recorder.setScript(func(int, promptRequest) promptReply { return promptReply{text: "ok"} })

	submitRootTurn(t, assembly, "你好")
	first := recorder.snapshot(0)
	if len(first) == 0 {
		t.Fatal("模型一个请求都没收到")
	}
	assertRequestLeadsWithSystem(t, "回合 1", first[0], []string{"system", "user"})

	submitRootTurn(t, assembly, "再来一轮")
	second := recorder.snapshot(len(first))
	if len(second) == 0 {
		t.Fatal("回合 2 模型一个请求都没收到")
	}
	assertRequestLeadsWithSystem(t, "回合 2", second[0], []string{"system", "user", "assistant", "user"})
	if got, want := systemText(second[0]), systemText(first[0]); got != want {
		t.Fatalf("system 在两回合之间变了（稳定前缀被破坏）：\n回合1=%q\n回合2=%q", want, got)
	}
}

// assertRequestLeadsWithSystem 断言一次请求的角色序列恰为 want，且 system 段带三层基座。
func assertRequestLeadsWithSystem(t *testing.T, label string, request promptRequest, want []string) {
	t.Helper()
	if !reflect.DeepEqual(request.Roles, want) {
		t.Fatalf("%s：请求角色序列 = %v，期望 %v\nsystem=%q", label, request.Roles, want, systemText(request))
	}
	system := systemText(request)
	for _, marker := range []string{"<identity>", `<base name="plugin-default">`, "<instructions>"} {
		if !strings.Contains(system, marker) {
			t.Fatalf("%s：system 缺少 %q\nsystem=%q", label, marker, system)
		}
	}
}

// TestAssemblyReleaseSessionBundleReachesRuntime 钉住：端口的会话本体释放面真的落到
// Runtime（桥侧 bundles 注册表的唯一持有者）。交接没接线时端口恒返回 false——驻留逐出
// 在内存上等于空操作。
func TestAssemblyReleaseSessionBundleReachesRuntime(t *testing.T) {
	recorder := newPromptRecorder(t)
	sessionID := "sess-handoff-release"
	assembly := assembleWithRecorder(t, sessionID, shared.DefaultRoleAssembly(), recorder)
	recorder.setScript(func(int, promptRequest) promptReply { return promptReply{text: "ok"} })
	submitRootTurn(t, assembly, "你好")

	// 本会话仍是桥的活跃别名时按既有守卫拒绝（不是这次要钉的东西）；换一个会话顶上
	// 活跃别名之后，它才可以被放掉。
	if assembly.Engine.ReleaseSessionBundle(sessionID) {
		t.Fatal("活跃别名会话不该被释放（kernel/sessionpolicy/bundle_release.go 的守卫失效）")
	}
	if err := assembly.Engine.ActivateSession("sess-handoff-release-other"); err != nil {
		t.Fatalf("activate other session: %v", err)
	}
	if !assembly.Engine.ReleaseSessionBundle(sessionID) {
		t.Fatal("非活跃会话的本体没有被释放：端口的 ReleaseSessionBundle 没有接到 Runtime")
	}
	if assembly.Engine.ReleaseSessionBundle(sessionID) {
		t.Fatal("重复释放应当幂等返回 false")
	}
}
