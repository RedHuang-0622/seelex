package hubapp

// hub_session_delete_test.go —— WP-5 步骤 1 的红测：休眠且未绑定项目的会话
// 必须能按 session_id 定位并删除（用户定案顺序的第 2 步：绑定只作归属展示，
// 不作定位依据）。现状实现按绑定定位 → 未绑定即拒绝，本用例先红。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// fakeDeleteRouter 捕获 DeleteWorkspace 调用（绑定路径才走它）。
type fakeDeleteRouter struct {
	calls [][2]string
}

func (r *fakeDeleteRouter) DeleteWorkspace(projectID, sessionID string) error {
	r.calls = append(r.calls, [2]string{projectID, sessionID})
	return nil
}

// seedUnboundSession 在数据根摆一个"只有目录、没有绑定"的休眠会话
// （冒烟现场的复刻：metadata 在、workspace_index 无条目）。
func seedUnboundSession(t *testing.T, root, sessionID string) string {
	t.Helper()
	dir := filepath.Join(root, "sessions-json", fmt.Sprintf("project-%s", storeroot.Hash("proj-x")), "session-"+storeroot.Hash(sessionID), "metadata")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"session_id":%q,"title":"休眠未绑定"}`, sessionID)
	if err := os.WriteFile(filepath.Join(dir, "system.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(dir)
}

func TestHubSessionDataDeleterDeletesUnboundSessionByLocation(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	root := filepath.Dir(storePath)
	sessionID := "s-unbound-dormant"
	sessionDir := seedUnboundSession(t, root, sessionID)

	router := &fakeDeleteRouter{}
	deleter, err := newHubSessionDataDeleter(router, storePath)
	if err != nil {
		t.Fatal(err)
	}

	if err := deleter.DeleteSessionData(context.Background(), sessionID); err != nil {
		t.Fatalf("未绑定休眠会话删除被拒（WP-5 步骤 1 的缺口）：%v", err)
	}
	if _, statErr := os.Stat(sessionDir); !os.IsNotExist(statErr) {
		t.Fatalf("会话目录仍在：%s", sessionDir)
	}
	if len(router.calls) != 0 {
		t.Fatalf("未绑定会话不该走绑定作用域删除：%v", router.calls)
	}
}

// TestHubSessionDataDeleterReportsAbsentData 把"无持久数据"与读盘/身份错误
// 分开报。index-only 会话是合法现场，上层据此继续删索引；真正的 I/O 错必须
// 保持失败，不能把索引行删成"假成功"。
func TestHubSessionDataDeleterReportsAbsentData(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	deleter, err := newHubSessionDataDeleter(&fakeDeleteRouter{}, storePath)
	if err != nil {
		t.Fatal(err)
	}
	err = deleter.DeleteSessionData(context.Background(), "s-index-only")
	if !errors.Is(err, apphub.ErrSessionDataNotFound) {
		t.Fatalf("无持久数据应回 ErrSessionDataNotFound，实际 %v", err)
	}
}
