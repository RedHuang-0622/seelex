package gui

import (
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

func TestPermissionRoleGroupsUseExplicitAccountRole(t *testing.T) {
	accounts := []model.AccountInfo{
		{Name: "credential-for-teammate", Role: "teammate"},
		{Name: "agent-1", Role: "agent"},
		{Name: "subagent-2"},
	}
	order, groups := permissionRoleGroups(accounts)
	wantOrder := []string{"agent", "subagent", "goalplan", "teammate", "dot"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("order = %v", order)
	}
	if len(groups["teammate"]) != 1 || groups["teammate"][0].Name != "credential-for-teammate" {
		t.Fatalf("teammate group = %+v", groups["teammate"])
	}
	if len(groups["goalplan"]) != 0 {
		t.Fatalf("没有账号的标准角色也必须保留空组，goalplan = %+v", groups["goalplan"])
	}
}

func TestBridgeSetRoleAccountRejectsCrossRoleAccount(t *testing.T) {
	base := newFakeApplication()
	base.snapshot.Session.ID = "sess-role-account"
	base.snapshot.Runtime.Accounts = []model.AccountInfo{
		{Name: "agent-1", Role: "agent"},
		{Name: "teammate-1", Role: "teammate"},
	}
	settings := &fakeRoleSettings{}
	deps := base.deps()
	deps.RoleSettings = settings
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SetRoleAccount("teammate", "agent-1"); err == nil {
		t.Fatal("跨角色账号必须被拒绝")
	}
	info, err := bridge.SetRoleAccount("teammate", "teammate-1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(info.Accounts, []string{"teammate-1"}) || info.Account != "teammate-1" {
		t.Fatalf("角色账号回执 = %+v", info)
	}
}

func TestBridgeRoleAccountsReturnsAllRolesAndSelectedAccount(t *testing.T) {
	base := newFakeApplication()
	base.snapshot.Session.ID = "sess-role-list"
	base.snapshot.Runtime.Account = "agent-1"
	base.snapshot.Runtime.Accounts = []model.AccountInfo{
		{Name: "agent-1", Role: "agent", Provider: "openai", Model: "gpt-5"},
		{Name: "subagent-1", Role: "subagent", Provider: "deepseek", Model: "deepseek-chat"},
		{Name: "dot-1", Role: "dot", Provider: "openai", Model: "gpt-5-mini"},
	}
	settings := &fakeRoleSettings{account: "subagent-1"}
	deps := base.deps()
	deps.RoleSettings = settings
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	roles, err := bridge.RoleAccounts()
	if err != nil {
		t.Fatalf("RoleAccounts: %v", err)
	}
	if len(roles) != 5 {
		t.Fatalf("want 5 standard roles, got %d: %+v", len(roles), roles)
	}
	byRole := map[string]model.AccountInfo{}
	_ = byRole
	got := map[string]struct {
		account string
		count   int
	}{}
	for _, r := range roles {
		got[r.Role] = struct {
			account string
			count   int
		}{account: r.Account, count: len(r.Accounts)}
	}
	if got["agent"].count != 1 || got["subagent"].account != "subagent-1" || got["goalplan"].count != 0 || got["dot"].count != 1 {
		t.Fatalf("unexpected RoleAccounts projection: %+v", roles)
	}
}
