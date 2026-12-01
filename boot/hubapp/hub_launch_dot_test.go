package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// hub_launch_dot_test.go —— Batch 1 红测：双宿主二进制分流与 ChatSession 冷启动。
//
// 验证：
//  1. ResolveDotSessiondBinary 与 ResolveSessiondBinary 共用同一套探测逻辑；
//  2. s-<dot>、cs-<group>、cs-a2a-<hash> 命中 ChatSessions 或 Dots.BySession 时，
//     必须选用 seelex-dot-sessiond + --role=dot-session + 非空 --spec；
//  3. 普通工程会话维持 seelex-sessiond + --role=session 且无 --spec。

func TestResolveDotSessiondBinary(t *testing.T) {
	dir := t.TempDir()
	dotBin := filepath.Join(dir, "seelex-dot-sessiond"+startup.ExeSuffix())
	if err := os.WriteFile(dotBin, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := startup.ResolveDotSessiondBinary(dotBin)
	if err != nil {
		t.Fatalf("ResolveDotSessiondBinary(explicit): %v", err)
	}
	if got != dotBin {
		t.Fatalf("got %q want %q", got, dotBin)
	}
	t.Setenv("SEELEX_DOT_SESSIOND_BIN", dotBin)
	gotEnv, err := startup.ResolveDotSessiondBinary("")
	if err != nil {
		t.Fatalf("ResolveDotSessiondBinary(env): %v", err)
	}
	if gotEnv != dotBin {
		t.Fatalf("env got %q want %q", gotEnv, dotBin)
	}
}

func TestSessiondLauncherSplitsDotAndEngineeringSessions(t *testing.T) {
	root := t.TempDir()
	storePath := filepath.Join(root, "sessions")
	ctx := context.Background()

	dots := newHubDotRegistry(root, 0)
	fe, err := dots.Create(ctx, dto.DotSpec{Name: "dot-fe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	be, err := dots.Create(ctx, dto.DotSpec{Name: "dot-be"}, "")
	if err != nil {
		t.Fatal(err)
	}
	directID := dto.DotConversationSessionID(fe.ID)
	if _, err := dots.BindMaster(ctx, fe.ID, directID); err != nil {
		t.Fatal(err)
	}

	chat := newHubChatPort(root)
	group, err := chat.Create(ctx, apphub.ChatCreateInput{
		Kind:       "group",
		Title:      "联调群",
		OwnerDotID: fe.ID,
		Members:    []string{fe.ID, be.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	a2a, err := chat.Summon(ctx, fe.ID, be.ID, "请确认接口")
	if err != nil {
		t.Fatal(err)
	}

	engBin := filepath.Join(root, "seelex-sessiond"+startup.ExeSuffix())
	dotBin := filepath.Join(root, "seelex-dot-sessiond"+startup.ExeSuffix())
	if err := os.WriteFile(engBin, []byte("eng"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dotBin, []byte("dot"), 0o600); err != nil {
		t.Fatal(err)
	}

	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:       engBin,
		DotBinary:    dotBin,
		StorePath:    storePath,
		Dots:         dots,
		ChatSessions: chat,
	})
	if err != nil {
		t.Fatalf("NewSessiondLauncher: %v", err)
	}

	for _, tc := range []struct {
		name      string
		sessionID string
	}{
		{name: "direct", sessionID: directID},
		{name: "group", sessionID: group.SessionID},
		{name: "a2a", sessionID: a2a.SessionID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, args, err := launcher.buildLaunchCommand(ctx, apphub.LaunchRequest{SessionID: tc.sessionID})
			if err != nil {
				t.Fatalf("buildLaunchCommand(%s): %v", tc.sessionID, err)
			}
			if bin != dotBin {
				t.Fatalf("Dot 会话 %s 必须用 seelex-dot-sessiond，实得 %q", tc.sessionID, bin)
			}
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "--role="+shared.SessiondRoleDotSession) {
				t.Fatalf("Dot 会话 %s 缺少 --role=%s: %v", tc.sessionID, shared.SessiondRoleDotSession, args)
			}
			var specPath string
			for _, arg := range args {
				if strings.HasPrefix(arg, "--spec=") {
					specPath = strings.TrimPrefix(arg, "--spec=")
				}
			}
			if specPath == "" {
				t.Fatalf("Dot 会话 %s 缺少 --spec: %v", tc.sessionID, args)
			}
			raw, readErr := os.ReadFile(specPath)
			if readErr != nil {
				t.Fatalf("读 spec(%s): %v", specPath, readErr)
			}
			if !strings.Contains(string(raw), fe.ID) {
				t.Fatalf("spec 应包含 Owner DotID %q:\n%s", fe.ID, string(raw))
			}
		})
	}

	// 普通工程会话仍走 seelex-sessiond --role=session 且无 --spec。
	bin, args, err := launcher.buildLaunchCommand(ctx, apphub.LaunchRequest{SessionID: "s-engineering-1"})
	if err != nil {
		t.Fatalf("buildLaunchCommand(eng): %v", err)
	}
	if bin != engBin {
		t.Fatalf("工程会话应使用 seelex-sessiond，实得 %q", bin)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--role="+shared.SessiondRoleSession) {
		t.Fatalf("工程会话应带 --role=%s: %v", shared.SessiondRoleSession, args)
	}
	if strings.Contains(joined, "--spec=") {
		t.Fatalf("工程会话不应带 --spec: %v", args)
	}
}
