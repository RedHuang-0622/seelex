package dot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestEffectiveWorkerPluginEmptyIsDefault 在存储层钉住共享默认化 helper。
func TestEffectiveWorkerPluginEmptyIsDefault(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"", "default"},
		{"   ", "default"},
		{" software-engineering ", "software-engineering"},
	} {
		if got := dto.EffectiveWorkerPlugin(tc.raw); got != tc.want {
			t.Fatalf("EffectiveWorkerPlugin(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestDispatchLedgerPersistsWorkerPlugin 钉住账本字段：
//   - 显式 plugin 原样保存；
//   - 空/全空白 plugin 落账为生效值 default；
//   - 读回（Dispatch / FindDispatchByWorker）保留同一值。
func TestDispatchLedgerPersistsWorkerPlugin(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	rec := dispatchRecord("dsp-plugin", "dot-atlas",
		WorkerAssignment{
			WorkerSessionID: "w-explicit", RoleID: "backend-coding",
			TargetWorkspaceID: "proj-a", Plugin: "software-engineering",
			Status: WorkerRunning, DeliveryReadState: ReadStateNone,
		},
		WorkerAssignment{
			WorkerSessionID: "w-empty", RoleID: "backend-coding",
			TargetWorkspaceID: "proj-b", Plugin: "   ",
			Status: WorkerRunning, DeliveryReadState: ReadStateNone,
		},
	)
	if err := store.AppendDispatch(dataRoot, rec); err != nil {
		t.Fatalf("AppendDispatch: %v", err)
	}
	got, ok, err := store.Dispatch(dataRoot, "dot-atlas", "dsp-plugin")
	if err != nil || !ok {
		t.Fatalf("Dispatch: ok=%v err=%v", ok, err)
	}
	if len(got.Workers) != 2 {
		t.Fatalf("workers=%+v", got.Workers)
	}
	if got.Workers[0].Plugin != "software-engineering" {
		t.Fatalf("显式 plugin 未持久化：%+v", got.Workers[0])
	}
	if got.Workers[1].Plugin != "default" {
		t.Fatalf("空 plugin 必须落账为 default：%+v", got.Workers[1])
	}
	lookup, ok, err := store.FindDispatchByWorker(dataRoot, "w-explicit")
	if err != nil || !ok || lookup.Worker.Plugin != "software-engineering" {
		t.Fatalf("反向索引丢 plugin：ok=%v err=%v worker=%+v", ok, err, lookup.Worker)
	}
}

// TestWorkerPluginDefaultsToDefaultForLegacyLedger 钉住旧账本兼容：旧 JSONL 行不含
// plugin 字段时，读面必须把它当 default（不失败、不回退到别的插件）。
func TestWorkerPluginDefaultsToDefaultForLegacyLedger(t *testing.T) {
	dataRoot := t.TempDir()
	ledgerPath := DispatchLedgerPath(dataRoot, "dot-legacy")
	if err := os.MkdirAll(filepath.Dir(ledgerPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"dispatch_id":  "dsp-legacy",
		"owner_dot_id": "dot-legacy",
		"key":          map[string]any{"session_id": "cs-1", "message_id": "m-1"},
		"workers": []map[string]any{{
			"worker_session_id": "w-old", "role_id": "backend",
			"target_workspace_id": "proj-a", "status": WorkerRunning,
			"delivery_read_state": ReadStateNone,
		}},
		"board_read_state": ReadStateNone,
	}
	line, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerPath, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	store := New()
	rec, ok, err := store.Dispatch(dataRoot, "dot-legacy", "dsp-legacy")
	if err != nil || !ok {
		t.Fatalf("读旧账本: ok=%v err=%v", ok, err)
	}
	if got := rec.Workers[0].Plugin; got != "default" {
		t.Fatalf("旧账本缺 plugin 应读成 default，实得 %q", got)
	}
	lookup, ok, err := store.FindDispatchByWorker(dataRoot, "w-old")
	if err != nil || !ok || lookup.Worker.Plugin != "default" {
		t.Fatalf("旧账本反向索引应读成 default：ok=%v err=%v worker=%+v", ok, err, lookup.Worker)
	}
}
