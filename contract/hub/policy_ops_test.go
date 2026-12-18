package hub_test

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

// TestPolicyParamsAcceptsPluginsReload 钉住新 op 的**线上可见性**：
// `plugins.reload` 是 GUI「插件 Skill」页刷新键的唯一线上落点，必须能被
// Validate 放行；写错一个字母（或旧板不认识它）必须显式回错，
// 不能静默被当成 switch.plugin（那会拿空 StringValue 去切插件）。
func TestPolicyParamsAcceptsPluginsReload(t *testing.T) {
	params := hub.PolicyParams{SessionID: "s-reload", Op: hub.PolicyOpPluginsReload}
	if err := params.Validate(); err != nil {
		t.Fatalf("plugins.reload 必须被接受：%v", err)
	}

	typo := hub.PolicyParams{SessionID: "s-reload", Op: "plugins.relaod"}
	if err := typo.Validate(); err == nil {
		t.Fatal("拼错的 op 必须显式拒绝（unknown policy op）")
	}
}

// TestPolicyOpSetAllowNetIsAccepted 钉住「允许联网」的线上 op：
// 它是**新增** op（旧驱动不发它），必须能被 Validate 放行；拼错必须显式回错，
// 不能静默被当成别的开关（那会让用户以为联网开了，其实没开）。
//
// 事实源：docs/2026-12-18-allow-net-switch/plan.md §4.3（下游影响矩阵）。
func TestPolicyOpSetAllowNetIsAccepted(t *testing.T) {
	params := hub.PolicyParams{SessionID: "s-net", Op: hub.PolicyOpSetAllowNet, BoolValue: true}
	if err := params.Validate(); err != nil {
		t.Fatalf("switch.allow_net 必须被接受：%v", err)
	}
	if hub.PolicyOpSetAllowNet == hub.PolicyOpSetAllowDesktop {
		t.Fatal("switch.allow_net 不得与 switch.allow_desktop 同值（那是两份实现）")
	}

	typo := hub.PolicyParams{SessionID: "s-net", Op: "switch.allow_nett"}
	if err := typo.Validate(); err == nil {
		t.Fatal("拼错的 op 必须显式拒绝（unknown policy op）")
	}
	// 缺 session_id 同样显式失败：会话级开关必须有归属会话。
	if err := (hub.PolicyParams{Op: hub.PolicyOpSetAllowNet}).Validate(); err == nil {
		t.Fatal("缺 session_id 必须显式拒绝")
	}
}
