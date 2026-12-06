package sessiondapp

import (
	"context"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// recordingSwitches 是 switchOwner 的记录替身：只为钉住「op → 动作」的路由。
type recordingSwitches struct {
	switched string
	reloaded int
	reload   error
}

func (s *recordingSwitches) SetFullAccess(bool) (bool, error) { return false, nil }
func (s *recordingSwitches) SetPermissionProfile(string) (string, string, error) {
	return "", "", nil
}
func (s *recordingSwitches) SetPermissionProfileFor(string, string) (string, string, error) {
	return "", "", nil
}
func (s *recordingSwitches) SetAllowDesktop(bool) (bool, error) { return false, nil }
func (s *recordingSwitches) SetAllowDesktopFor(string, bool) (bool, error) {
	return false, nil
}
func (s *recordingSwitches) EffectivePermissionProfile(string) string { return "" }
func (s *recordingSwitches) SwitchEffort(string) error                { return nil }
func (s *recordingSwitches) SetReasoningEffort(string) error          { return nil }
func (s *recordingSwitches) SetLoopLimit(int) error                   { return nil }
func (s *recordingSwitches) SetSessionReleaseWindow(int) (int, error) { return 0, nil }
func (s *recordingSwitches) SessionReleaseWindow() int                { return 0 }
func (s *recordingSwitches) SwitchPlugin(_ context.Context, name string) error {
	s.switched = name
	return nil
}
func (s *recordingSwitches) ReloadPlugins(context.Context) error {
	s.reloaded++
	return s.reload
}
func (s *recordingSwitches) ReadPluginDocument(_ context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	return dto.PluginDocument{
		Plugin:  pluginName,
		Kind:    kind,
		Skill:   skillName,
		Exists:  true,
		Content: "# doc",
	}, nil
}

// TestPolicyPluginsReloadRoutesToReload 钉住刷新键的线上落点：`plugins.reload`
// 必须走 reload，**不得**被当成 switch.plugin（后者会拿空名字停用插件）。
func TestPolicyPluginsReloadRoutesToReload(t *testing.T) {
	owner := &recordingSwitches{}
	if _, err := applyPolicy(context.Background(), contracthub.PolicyParams{
		SessionID: "s-1", Op: contracthub.PolicyOpPluginsReload,
	}, owner, nil); err != nil {
		t.Fatalf("plugins.reload: %v", err)
	}
	if owner.reloaded != 1 {
		t.Fatalf("ReloadPlugins 调用 %d 次，want 1", owner.reloaded)
	}
	if owner.switched != "" {
		t.Fatalf("plugins.reload 不得触发插件切换（switched=%q）", owner.switched)
	}
}

// TestPolicyPluginsReloadSurfacesHostError 失败必须原样上浮（界面据此提示）。
func TestPolicyPluginsReloadSurfacesHostError(t *testing.T) {
	owner := &recordingSwitches{reload: errors.New("loader is not configured")}
	if _, err := applyPolicy(context.Background(), contracthub.PolicyParams{
		SessionID: "s-1", Op: contracthub.PolicyOpPluginsReload,
	}, owner, nil); err == nil {
		t.Fatal("宿主报错时 policy 必须返回错误")
	}
}

func TestPolicyPluginDocumentRoutesToReadPluginDocument(t *testing.T) {
	owner := &recordingSwitches{}
	res, err := applyPolicy(context.Background(), contracthub.PolicyParams{
		SessionID: "s-1",
		Op:        contracthub.PolicyOpPluginDocument,
		Plugin:    "product",
		DocKind:   dto.PluginDocKindSkillMD,
		Skill:     "feature-forge",
	}, owner, nil)
	if err != nil {
		t.Fatalf("plugins.document: %v", err)
	}
	if res.PluginDocument == nil || res.PluginDocument.Plugin != "product" || res.PluginDocument.Skill != "feature-forge" || !res.PluginDocument.Exists {
		t.Fatalf("unexpected plugin_document result: %+v", res.PluginDocument)
	}
}
