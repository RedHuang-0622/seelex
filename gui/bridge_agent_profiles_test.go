package gui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type stubSnapshotReader struct{}

func (stubSnapshotReader) Snapshot(context.Context) (protocol.Snapshot, error) {
	return protocol.Snapshot{}, nil
}

func TestBridgeAgentProfileCRUDAndSnapshotProjection(t *testing.T) {
	userDir := filepath.Join(t.TempDir(), "agents")
	reg, err := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userDir, "")
	if err != nil {
		t.Fatalf("agentprofile.NewRegistry: %v", err)
	}
	bridge := &Bridge{
		deps: Dependencies{
			ViewSnapshot:  stubSnapshotReader{},
			AgentProfiles: reg,
		},
	}

	// 1. Snapshot 自动投影完整后端出厂 Role（如 product-manager / general-purpose）。
	snap, err := bridge.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Runtime.AgentProfiles) == 0 {
		t.Fatal("Snapshot Runtime.AgentProfiles must be populated from backend catalog")
	}

	// 2. Save 真实落盘至 <dataRoot>/agents/<id>/agent.md，新建与更新同一入口。
	saved, err := bridge.AgentProfileSave(dto.AgentProfile{
		ID:           "custom-qa-role",
		Name:         "自定义 QA",
		Domain:       "engineering",
		ToolsPolicy:  "readonly",
		Plugins:      []string{"software-engineering"},
		Description:  "只读审查",
		SystemPrompt: "你是只读 QA",
	})
	if err != nil {
		t.Fatalf("AgentProfileSave(create): %v", err)
	}
	if saved.ID != "custom-qa-role" || saved.Origin != agentprofile.OriginUser {
		t.Fatalf("unexpected saved profile: %+v", saved)
	}

	// 3. 重新从磁盘加载验证真实落盘（绝非 localStorage 假保存）。
	reloaded, err := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userDir, "")
	if err != nil {
		t.Fatalf("reload registry: %v", err)
	}
	if got, ok := reloaded.Get("custom-qa-role"); !ok || got.Name != "自定义 QA" {
		t.Fatalf("persisted profile not found on disk: ok=%v got=%+v", ok, got)
	}

	// 4. Delete 真实删除用户自建 Role。
	if err := bridge.AgentProfileDelete("custom-qa-role"); err != nil {
		t.Fatalf("AgentProfileDelete: %v", err)
	}
	if _, ok := reg.Get("custom-qa-role"); ok {
		t.Fatal("deleted profile must be removed from registry")
	}
}
