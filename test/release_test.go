package test

import (
	"flag"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	boot "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	startup "github.com/RedHuang-0622/seelex/internal/startup"
	"testing"
)

func TestParseFrontendMode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		input string
		want  string
	}{
		{input: "tui", want: "tui"},
		{input: " GUI ", want: "gui"},
		{input: "HEADLESS", want: "headless"},
		{input: "BACKEND", want: "backend"},
	} {
		got, err := startup.ParseFrontendMode(test.input)
		if err != nil {
			t.Fatalf("startup.ParseFrontendMode(%q): %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("startup.ParseFrontendMode(%q) = %q, want %q", test.input, got, test.want)
		}
	}
	if _, err := startup.ParseFrontendMode("browser"); err == nil {
		t.Fatal("ParseFrontendMode accepted an unsupported frontend")
	}
}

func TestParsePermissionProfile(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		input string
		want  string
	}{
		// 四模式：唯一产品词表。
		{input: "confirm", want: string(dto.PermissionProfileConfirm)},
		{input: "auto_high", want: string(dto.PermissionProfileAutoHigh)},
		{input: "plan", want: string(dto.PermissionProfilePlan)},
		{input: "full", want: string(dto.PermissionProfileFull)},
		// 旧档位：只留读时映射（manual→confirm / edit,auto→auto_high / full→full）。
		{input: "manual", want: string(dto.PermissionProfileConfirm)},
		{input: "edit", want: string(dto.PermissionProfileAutoHigh)},
		{input: " AUTO ", want: string(dto.PermissionProfileAutoHigh)},
		// 旧别名：full_access → full。
		{input: " FULL_ACCESS ", want: string(dto.PermissionProfileFull)},
		// 空 = 最保守一档。
		{input: "  ", want: string(dto.PermissionProfileConfirm)},
	} {
		got, err := startup.ParsePermissionProfile(test.input)
		if err != nil {
			t.Fatalf("startup.ParsePermissionProfile(%q): %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("startup.ParsePermissionProfile(%q) = %q, want %q", test.input, got, test.want)
		}
	}
	if _, err := startup.ParsePermissionProfile("unsafe"); err == nil {
		t.Fatal("ParsePermissionProfile accepted an unsupported permission profile")
	}
}

func TestReleaseVersionIsNotStale(t *testing.T) {
	t.Parallel()
	// 版本号的权威值是**构建期注入点**（internal/buildinfo）：发布构建用
	// `-X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=<tag>` 覆盖它，
	// 源码里的 dev 必须留得住——否则 ldflags 没接上也能"看起来发布过了"。
	if buildinfo.Version != "dev" {
		t.Fatalf("source version = %q, want dev; releases must inject their tag with ldflags", buildinfo.Version)
	}
}

func TestSafeFlagDefaults(t *testing.T) {
	t.Parallel()
	if got := flag.Lookup("permission").DefValue; got != "confirm" {
		t.Fatalf("permission default = %q, want confirm（最保守一档）", got)
	}
	if got := flag.Lookup("frontend").DefValue; got != "tui" {
		t.Fatalf("frontend default = %q, want tui", got)
	}
}

type permissionRuntimeRecorder struct {
	config             toolspermission.PermissionConfig
	handler            toolspermission.ApprovalHandler
	fullAccess         []bool
	profiles           []string
	worktreeEnabled    bool
	worktreeRetainDays int
}

func (runtime *permissionRuntimeRecorder) SetPermissionConfig(
	config toolspermission.PermissionConfig,
	handler toolspermission.ApprovalHandler,
) {
	runtime.config = config
	runtime.handler = handler
}

func (runtime *permissionRuntimeRecorder) SetFullAccess(on bool) {
	runtime.fullAccess = append(runtime.fullAccess, on)
}

func (runtime *permissionRuntimeRecorder) SetPermissionProfileFor(_ string, profile string) error {
	runtime.profiles = append(runtime.profiles, profile)
	return nil
}

func (runtime *permissionRuntimeRecorder) SetSubagentWorktree(enabled bool, retainDays int) {
	runtime.worktreeEnabled = enabled
	runtime.worktreeRetainDays = retainDays
}

func TestFullAccessStartupKeepsManualPermissionBaseline(t *testing.T) {
	runtime := &permissionRuntimeRecorder{}
	// 档位由调用方显式给出（装配段不再读包级 flag）：M5-S3 之前这里是
	// `launchFlags.PermissionMode = full_access` 再调 setupPermissionGate。
	if err := boot.SetupPermissionGate(
		runtime, limitapproval.NewApprovalBroker(nil), string(toolspermission.ModeFullAccess),
	); err != nil {
		t.Fatal(err)
	}
	if runtime.config.Mode != toolspermission.ModeManual {
		t.Fatalf("baseline permission mode = %q, want manual", runtime.config.Mode)
	}
	if runtime.handler == nil {
		t.Fatal("full-access startup discarded the manual approval bridge")
	}
	// 旧的 -permission full_access 现在落到 full 模式（进程级默认）。
	if len(runtime.profiles) != 1 || runtime.profiles[0] != string(dto.PermissionProfileFull) {
		t.Fatalf("full-access startup profiles = %#v, want [full]", runtime.profiles)
	}
}
