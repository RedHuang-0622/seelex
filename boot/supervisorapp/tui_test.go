package supervisorapp

// tui_test.go —— ServeTUI 的**校验面**判据（镜像 gui 侧的产品门语义）。
//
// 为什么只测校验面：ServeTUI 的职责是"不该进这个产物的东西在装配前挡回去"
// （前端非 tui、拓扑非 split），装配与拉起行为全部在 `SplitServe` 的调用链里，
// 那里已有自己的行为判据（boot 包的 TestSplitServe* 与 entry 包的标签判据），
// 这里不复述装配行为，也不真起板子。

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/startup"
)

func TestServeTUIRejectsNilFlags(t *testing.T) {
	if err := ServeTUI(context.Background(), nil, "test", false, io.Discard); err == nil {
		t.Fatalf("ServeTUI 接了空启动项：校验面必须先挡住")
	}
}

func TestServeTUIRejectsNonTUIFrontend(t *testing.T) {
	// 显式给别的形态 = 明确拒绝（D7：说清拿到什么 + 能跑的那条命令）。
	for _, frontend := range []string{"gui", "headless", "backend"} {
		err := ServeTUI(context.Background(),
			&startup.Flags{Topology: "split", FrontendMode: frontend}, "test", true, io.Discard)
		if err == nil {
			t.Fatalf("ServeTUI 接了前端 %q：tui 产物只装 TUI", frontend)
		}
		message := err.Error()
		if !strings.Contains(message, "TUI") {
			t.Fatalf("拒绝文案没说本产物只包含 TUI：%v", err)
		}
		if !strings.Contains(message, frontend) {
			t.Fatalf("拒绝文案没点名拿到的形态 %s：%v", frontend, err)
		}
		// gui → 能跑的命令（gui 产物）；headless/backend → 如实说明随 mono 产物
		// 退役（2026-11-21）已无对应产物。
		if !strings.Contains(message, "gui 产物") && !strings.Contains(message, "已无对应产物") {
			t.Fatalf("拒绝文案没给出能跑的那条命令或如实说明无产物：%v", err)
		}
	}
}

func TestServeTUIRejectsNonSplitTopology(t *testing.T) {
	err := ServeTUI(context.Background(),
		&startup.Flags{Topology: "mono", FrontendMode: "tui"}, "test", true, io.Discard)
	if err == nil {
		t.Fatalf("ServeTUI 接了 mono 形态：mono 产物已退役（2026-11-21），tui 产物只服务 split")
	}
	message := err.Error()
	if !strings.Contains(message, "split") {
		t.Fatalf("拒绝文案没说清只接 split：%v", err)
	}
	if !strings.Contains(message, "mono") {
		t.Fatalf("拒绝文案没点名 mono 的去处：%v", err)
	}
}

// TestServeTUIPlacesFlagsBeforeSplitServe 钉住"flags 归位发生在 SplitServe 之前"：
// 空前端按 tui 缺省、空拓扑按 tui 的 split 缺省归位后再交给 SplitServe。
//
// 环境护栏：SEELEX_HUB_STATE_DIR 指向空临时目录（读不到 endpoint）、SEELEX_HUB_BIN
// 指向一个不可执行的空文件（exec.Start 当场失败）——校验通过后 SplitServe 在装配面
// 快速失败，本测试不真起板子、不碰真实 state dir。
func TestServeTUIPlacesFlagsBeforeSplitServe(t *testing.T) {
	t.Setenv("SEELEX_HUB_STATE_DIR", t.TempDir())
	bogusHubBinary := filepath.Join(t.TempDir(), "not-a-hub")
	if err := os.WriteFile(bogusHubBinary, nil, 0o644); err != nil {
		t.Fatalf("准备不可执行的假 hub 二进制: %v", err)
	}
	t.Setenv("SEELEX_HUB_BIN", bogusHubBinary)

	flags := &startup.Flags{FrontendMode: "  TUI  "}
	err := ServeTUI(context.Background(), flags, "test", false, io.Discard)
	if err == nil {
		t.Fatalf("校验通过后应继续走到 SplitServe 并在装配面失败；nil 说明 SplitServe 被跳过")
	}
	if message := err.Error(); strings.Contains(message, "本产物只包含") || strings.Contains(message, "只服务") {
		t.Fatalf("错误仍是 ServeTUI 的产品校验文案，说明 flags 没有归位就进了装配面：%v", err)
	}
	if flags.FrontendMode != "tui" {
		t.Fatalf("FrontendMode 没按 tui 缺省归位（含去空格/小写）：%q", flags.FrontendMode)
	}
	if flags.Topology != "split" {
		t.Fatalf("Topology 没按 tui 的 split 缺省归位：%q", flags.Topology)
	}
}

func TestServeTUIRejectsInvalidPermissionBeforeSplitServe(t *testing.T) {
	t.Setenv("SEELEX_HUB_STATE_DIR", t.TempDir())
	flags := &startup.Flags{
		FrontendMode:   "tui",
		Topology:       "split",
		PermissionMode: "bogus",
	}
	err := ServeTUI(context.Background(), flags, "test", true, io.Discard)
	if err == nil {
		t.Fatalf("expected ServeTUI to reject invalid -permission=bogus")
	}
	msg := err.Error()
	if !strings.Contains(msg, "permission") && !strings.Contains(msg, "confirm") {
		t.Fatalf("expected clear invalid permission error, got: %v", err)
	}
}
