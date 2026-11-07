package hubapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveGUIBinaryUsesExplicitPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seelex-gui.exe")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := resolveGUIBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("resolveGUIBinary = %q, want %q", got, path)
	}
}

func TestResolveGUIBinaryNamesTheInjectionPointWhenMissing(t *testing.T) {
	t.Setenv("SEELEX_GUI_BIN", "")
	if _, err := resolveGUIBinary(""); err == nil {
		t.Fatal("missing GUI should fail explicitly")
	}
}

func TestGUITrayLaunchKeepsHubWorkingDirectoryForConfigChain(t *testing.T) {
	tray := &HubTray{
		stateDir:  `G:\data\state`,
		storePath: `G:\data\sessions`,
		plugins:   `G:\plugins`,
	}
	command := tray.guiCommand(`G:\bin\seelex-gui.exe`, `G:\bin\seelex-hub.exe`, `G:\bin\seelex-sessiond.exe`)
	if command.Dir != "" {
		t.Fatalf("GUI command inherited explicit Dir %q; hub CWD must remain the config-chain first root", command.Dir)
	}
	joined := strings.Join(command.Args, " ")
	for _, want := range []string{"-topology=split", `G:\data\sessions`, `-plugins G:\plugins`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("GUI command args %q missing %q", joined, want)
		}
	}
}
