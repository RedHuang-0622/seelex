package hubapp

// hub_child_spec_role_test.go —— 「role 一律写 id」这条裁决在**写入端**的判据
// （用户裁决 2026-12）。
//
// 这一格是整条链的源头：hub 拉起下级时写进 spec 的 role_name，会原样流进子进程的
// 装配面 → 溯源 Launch.Profile / register 的 SubsessionIdentity.Role / 首事件
// role_name。它一旦写成显示名（"Backend Coding"），前端按 role 串算 identicon seed
// 就会在 hub 重启或 reindex 之后换一张脸，`agent_get(id)` 也对不上。
//
// 反向验证：把 writeChildSpec 里的 `member.RoleName = resolved.ID` 改回
// `resolved.Name`，本文件的第一个用例立刻红。

import (
	"encoding/json"
	"os"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/hostspec"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func readChildSpec(t *testing.T, request apphub.LaunchRequest) hostspec.Spec {
	t.Helper()
	launcher := newChildLauncher(t)
	path, err := launcher.writeChildSpec(request, "ws-1")
	if err != nil {
		t.Fatalf("writeChildSpec: %v", err)
	}
	if path == "" {
		t.Fatal("写了 spec 却没给路径")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 spec（%s）: %v", path, err)
	}
	var spec hostspec.Spec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("解析 spec: %v", err)
	}
	return spec
}

func TestChildSpecRoleNameIsProfileIDNotDisplayName(t *testing.T) {
	spec := readChildSpec(t, apphub.LaunchRequest{
		SessionID: "child-1",
		ChildLaunch: &dto.SessionLaunch{
			Kind:    "subagent",
			Profile: "backend-coding",
		},
	})
	if spec.TeamMember.RoleName != "backend-coding" {
		t.Fatalf("spec 的 role_name = %q，必须是 Agent Profile id（backend-coding）；"+
			"显示名（Backend Coding）只由前端按 id 翻译", spec.TeamMember.RoleName)
	}
	// profile 确实解析到了（不是"id 抄进去但没装配"）：插件与提示词从目录带下来。
	if len(spec.TeamMember.Plugins) == 0 || spec.TeamMember.SystemPrompt == "" {
		t.Fatalf("profile 没装配进 spec：plugins=%v prompt_bytes=%d",
			spec.TeamMember.Plugins, len(spec.TeamMember.SystemPrompt))
	}
}

func TestChildSpecHealsLegacyDisplayNameToID(t *testing.T) {
	// 历史兼容：老档案里存的是显示名（2026-12 之前 hub 写 resolved.Name）。
	// 不迁移数据，但重新拉起时要认回同一个 profile，并且写进 spec 的是它的 id——
	// 子会话下一次启动就把自己的溯源改写成 id（自愈）。
	spec := readChildSpec(t, apphub.LaunchRequest{
		SessionID: "child-legacy",
		ChildLaunch: &dto.SessionLaunch{
			Kind:    "subagent",
			Profile: "Backend Coding",
		},
	})
	if spec.TeamMember.RoleName != "backend-coding" {
		t.Fatalf("老档案的显示名没被归一成 id：role_name = %q", spec.TeamMember.RoleName)
	}
}

func TestChildSpecUnknownProfileStillFails(t *testing.T) {
	launcher := newChildLauncher(t)
	if _, err := launcher.writeChildSpec(apphub.LaunchRequest{
		SessionID:   "child-bad",
		ChildLaunch: &dto.SessionLaunch{Profile: "no-such-profile"},
	}, "ws-1"); err == nil {
		t.Fatal("查不到的 profile 必须显式失败（不能因为「认名字」那条兜底就放行）")
	}
}
