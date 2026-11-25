package sessiondapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// TestHostFactWriterResolvesBoundProjectDynamically 钉住：sessiond 在未绑定工作区时
// 创建的 hostFactWriter，在会话后续绑定项目后，workspace.changed 等 host fact 必须
// 落进绑定后的真实项目目录，不得继续写进空项目哈希目录（project-e3b0c44298fc1c14）。
func TestHostFactWriterResolvesBoundProjectDynamically(t *testing.T) {
	dataRoot := t.TempDir()
	st, err := InitStore(filepath.Join(dataRoot, "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	assembly := &SessionAssembly{Store: st}
	const sessionID = "s-dynamic-project"
	writer := assembly.NewHostFactWriter(sessionID)
	if writer == nil {
		t.Fatalf("NewHostFactWriter returned nil")
	}

	const boundWorkspaceID = "ws-bound-project"
	st.Router.SetWorkspace(boundWorkspaceID)

	raw, _ := json.Marshal(map[string]string{"session_id": sessionID, "workspace_id": boundWorkspaceID})
	if _, err := writer.Append(contracthub.HostEvent{
		Kind:    "workspace.changed",
		At:      time.Now().UTC(),
		Payload: raw,
	}); err != nil {
		t.Fatalf("Append host fact: %v", err)
	}

	sessionsJSON := filepath.Join(dataRoot, "sessions-json")
	wantPath := filepath.Join(sessionsJSON, "project-"+storeroot.Hash(boundWorkspaceID), "session-"+storeroot.Hash(sessionID), "framework-events.json")
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected framework-events.json under bound project %s: %v", wantPath, err)
	}
	emptyProjectPath := filepath.Join(sessionsJSON, "project-"+storeroot.Hash(""), "session-"+storeroot.Hash(sessionID), "framework-events.json")
	if _, err := os.Stat(emptyProjectPath); !os.IsNotExist(err) {
		t.Fatalf("framework-events.json must not be written under empty project dir %s (err=%v)", emptyProjectPath, err)
	}
}
