package gui

// bridge_office_test.go —— 「用 Office 打开」桥面动作的失败面。
//
// 成功面需要真的起本机 office 套件（不可在单测里做），因此这里钉的是**拒绝语义**：
// 没有工作区、路径不被受控读面接受、插件根里没有打开脚本——三者都必须显式报错，
// 不能静默当作"打开了"。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type officeTestSnapshot struct {
	snapshot model.Snapshot
	err      error
}

func (s officeTestSnapshot) Snapshot(context.Context) (model.Snapshot, error) {
	return s.snapshot, s.err
}

type officeTestWorkspace struct {
	fileErr error
	calls   []string
}

func (w *officeTestWorkspace) CreateWorkspace(context.Context, string, string, string) error {
	return nil
}
func (w *officeTestWorkspace) BindWorkspace(context.Context, string) error { return nil }
func (w *officeTestWorkspace) UnbindWorkspace(context.Context) error       { return nil }
func (w *officeTestWorkspace) Tree(context.Context, string, int) (dto.TreeListing, error) {
	return dto.TreeListing{}, nil
}
func (w *officeTestWorkspace) FileCount(context.Context) (dto.TreeCount, error) {
	return dto.TreeCount{}, nil
}
func (w *officeTestWorkspace) FileContent(_ context.Context, relPath string, _ int64) (dto.FileContent, error) {
	w.calls = append(w.calls, relPath)
	if w.fileErr != nil {
		return dto.FileContent{}, w.fileErr
	}
	return dto.FileContent{Path: relPath}, nil
}
func (w *officeTestWorkspace) WriteFile(context.Context, string, string) (dto.FileWriteResult, error) {
	return dto.FileWriteResult{}, nil
}

type officeTestObservations struct{}

func (officeTestObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}
func (officeTestObservations) Ack(context.Context, map[string]uint64) error { return nil }

func newOfficeTestBridge(t *testing.T, snapshot model.Snapshot, fileErr error, pluginRoots []string) (*Bridge, *officeTestWorkspace) {
	t.Helper()
	workspace := &officeTestWorkspace{fileErr: fileErr}
	bridge, err := NewBridge(Dependencies{
		ViewSnapshot:     officeTestSnapshot{snapshot: snapshot},
		WorkspaceActions: workspace,
		Observations:     officeTestObservations{},
	}, Options{Title: "office test", PluginRoots: pluginRoots})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	return bridge, workspace
}

func TestOpenWorkspaceFileRequiresBoundWorkspace(t *testing.T) {
	bridge, _ := newOfficeTestBridge(t, model.Snapshot{}, nil, []string{t.TempDir()})
	if _, err := bridge.OpenWorkspaceFile("报告.docx"); err == nil {
		t.Fatal("没有绑定工作区时必须拒绝")
	}
}

func TestOpenWorkspaceFileUsesControlledReadBeforeLaunching(t *testing.T) {
	bridge, workspace := newOfficeTestBridge(t, model.Snapshot{
		CurrentWorkspace: &model.WorkspaceInfo{RootPath: t.TempDir()},
	}, errors.New("敏感文件"), []string{t.TempDir()})
	_, err := bridge.OpenWorkspaceFile("config/accounts.yaml")
	if err == nil {
		t.Fatal("受控读面拒绝的路径不得进入打开流程")
	}
	if len(workspace.calls) != 1 || workspace.calls[0] != "config/accounts.yaml" {
		t.Fatalf("必须先经受控读面：calls=%v", workspace.calls)
	}
}

func TestOpenWorkspaceFileRejectsMissingPluginScript(t *testing.T) {
	bridge, _ := newOfficeTestBridge(t, model.Snapshot{
		CurrentWorkspace: &model.WorkspaceInfo{RootPath: t.TempDir()},
	}, nil, []string{t.TempDir()})
	_, err := bridge.OpenWorkspaceFile("报告.docx")
	if err == nil {
		t.Fatal("插件根里没有打开脚本时必须显式失败")
	}
	if !strings.Contains(err.Error(), "没有找到打开脚本") {
		t.Fatalf("错误文案应说明脚本缺失，实际：%s", err)
	}
}
