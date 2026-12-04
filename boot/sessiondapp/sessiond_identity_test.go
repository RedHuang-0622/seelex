package sessiondapp

import (
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"os"
	"path/filepath"
	"testing"
)

func TestRunSessionAssemblyKeepsHostSessionIdentity(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	const sessionID = "s-host-identity"
	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()
	if got := assembly.Application.Core.Snapshot.Session.ID; got != sessionID {
		t.Fatalf("Application initial session = %q, want host --session-id %q; a mismatch routes conversation.chat to a missing record", got, sessionID)
	}
	if !assembly.Application.Core.Snapshot.Session.Draft {
		t.Fatal("new host session with no history must stay a draft so first submit materializes and binds it")
	}
}
