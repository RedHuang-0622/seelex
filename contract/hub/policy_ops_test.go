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
