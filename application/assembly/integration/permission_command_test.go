package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/input"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 运行期 CLI/TUI 切模式（权限 v2 M3）：命令存在、带描述、无参回显当前模式 + 四模式
// 目录、带参走 SetPermissionProfile 单一路径（含写入侧校验、大小写宽容与旧档位折算
// 回执）。

func permissionCommandFor(t *testing.T, service *legacyTestService) interface {
	Description() string
	Execute(context.Context, []string) (input_router.CommandResult, error)
} {
	t.Helper()
	command, ok := service.commands.Get("permission")
	if !ok {
		t.Fatal("/permission 未注册（CLI/TUI 运行期无法切模式）")
	}
	if strings.TrimSpace(command.Description()) == "" {
		t.Fatal("/permission 缺少描述（不会出现在 /help 里）")
	}
	return command
}

// TestPermissionCommandRegisteredInHelp：命令在册，且 /help 能列出来。
func TestPermissionCommandRegisteredInHelp(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	permissionCommandFor(t, service)

	help, ok := service.commands.Get("help")
	if !ok {
		t.Fatal("/help 未注册")
	}
	result, err := help.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("/help: %v", err)
	}
	if !strings.Contains(result.Notice, "/permission") {
		t.Fatalf("/help 未列出 /permission：%q", result.Notice)
	}
}

// TestPermissionCommandWithoutArgsShowsCurrentAndCatalog：无参回显当前模式 + 四模式目录
// （用户不知道有哪些模式时，不该只给一句"参数错误"）。
func TestPermissionCommandWithoutArgsShowsCurrentAndCatalog(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	command := permissionCommandFor(t, service)

	result, err := command.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("/permission（无参）: %v", err)
	}
	if !strings.Contains(result.Notice, string(dto.PermissionProfileConfirm)) {
		t.Fatalf("无参提示未回显当前模式：%q", result.Notice)
	}
	for _, profile := range dto.PermissionProfileIDs() {
		if !strings.Contains(result.Notice, profile) {
			t.Fatalf("无参提示缺少模式 %q：%q", profile, result.Notice)
		}
	}
}

// TestPermissionCommandSwitchesProfile：带参切模式走 SetPermissionProfile（会话槽 + 快照），
// 未识别值显式失败且**不改**模式；旧档位值折算并在回执里报告。
func TestPermissionCommandSwitchesProfile(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	command := permissionCommandFor(t, service)
	ctx := context.Background()

	result, err := command.Execute(ctx, []string{"full"})
	if err != nil {
		t.Fatalf("/permission full: %v", err)
	}
	if !strings.Contains(result.Notice, string(dto.PermissionProfileFull)) {
		t.Fatalf("切模式提示未回显生效模式：%q", result.Notice)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileFull) {
		t.Fatalf("快照模式 = %q, want full", got)
	}
	viewSessionID := service.currentViewSessionID()
	if got := service.permissionProfileForSession(viewSessionID); got != string(dto.PermissionProfileFull) {
		t.Fatalf("会话槽模式 = %q, want full", got)
	}

	// 大小写/空白宽容（终端输入常常不规整）。
	if _, err := command.Execute(ctx, []string{"AUTO_HIGH"}); err != nil {
		t.Fatalf("/permission AUTO_HIGH: %v", err)
	}
	if got := service.permissionProfileForSession(viewSessionID); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("会话槽模式 = %q, want auto_high", got)
	}

	// 旧档位值：折算成模式，回执必须报告折算（旧值只留读时映射）。
	result, err = command.Execute(ctx, []string{"edit"})
	if err != nil {
		t.Fatalf("/permission edit（旧档位）: %v", err)
	}
	if got := service.permissionProfileForSession(viewSessionID); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("旧档位 edit 应折成 auto_high，got %q", got)
	}
	if !strings.Contains(result.Notice, "edit") || !strings.Contains(result.Notice, "折算") {
		t.Fatalf("旧档位回执必须报告折算：%q", result.Notice)
	}

	// 未识别值：显式失败，模式保持不变。
	if _, err := command.Execute(ctx, []string{"sudo"}); err == nil {
		t.Fatal("/permission sudo 必须显式失败")
	}
	if got := service.permissionProfileForSession(viewSessionID); got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("非法值不得改变会话模式：%q", got)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.PermissionProfile; got != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("非法值不得改变快照模式：%q", got)
	}
}
