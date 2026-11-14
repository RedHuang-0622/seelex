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
	"strings"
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

// seedTelemetryOrphan 复刻 2026-11-12 定时任务僵尸会话的盘面：会话目录只有
// framework-events.json（执行事实遥测），metadata 缺席——首笔 message commit
// 从未发生，目录由框架事件写手顺手创建，没有身份栏。
func seedTelemetryOrphan(t *testing.T, root, sessionID string, lines ...string) string {
	t.Helper()
	dir := filepath.Join(root, "sessions-json", "project-"+storeroot.Hash(""), "session-"+storeroot.Hash(sessionID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "framework-events.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// telemetryBindLine 是 workspace.changed 绑定事件的线上形状（载荷带 session_id）。
func telemetryBindLine(sessionID string) string {
	return fmt.Sprintf(`{"seq":1,"payload":{"kind":"workspace.changed","at":"2026-11-12T10:41:26Z","payload":{"session_id":%q,"op":"bind","driver_id":"seelex-gui"}}}`, sessionID)
}

// telemetrySummaryLine 是遥测 summary 事件的线上形状（locations[].ids.session_id）。
func telemetrySummaryLine(sessionID string) string {
	return fmt.Sprintf(`{"seq":2,"payload":{"id":"","source":"seelex.telemetry.summary","locations":[{"kind":"agent.runtime","ids":{"session_id":%q}}],"content":{"Kind":"tool","Name":"bash","Status":"completed"}}}`, sessionID)
}

// TestHubSessionDataDeleterDeletesTelemetryOnlyOrphan 是 2026-11-12 事故的
// 红测：只有 framework-events.json 的孤儿目录删不动（READ_FAILED：metadata 里
// 没有 session_id 身份栏）。身份必须能从**内容**读出来——目录名是
// Hash(session_id) 的确定性命名，事件载荷里的 session_id 是同一绑定的另一半。
func TestHubSessionDataDeleterDeletesTelemetryOnlyOrphan(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	root := filepath.Dir(storePath)
	sessionID := "s-16df2f3c756a48b0"
	sessionDir := seedTelemetryOrphan(t, root, sessionID,
		telemetryBindLine(sessionID), telemetrySummaryLine(sessionID))

	deleter, err := newHubSessionDataDeleter(&fakeDeleteRouter{}, storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := deleter.DeleteSessionData(context.Background(), sessionID); err != nil {
		t.Fatalf("只有执行事实的孤儿会话目录必须可删（身份从事件内容核）：%v", err)
	}
	if _, statErr := os.Stat(sessionDir); !os.IsNotExist(statErr) {
		t.Fatalf("孤儿目录仍在：%s", sessionDir)
	}
}

// TestHubSessionDataDeleterDeletesGuideOnlySession：只有 guide.json 的目录
// （首笔提交前就死掉的会话）同样可删——guide 是布局身份权威，删除身份读法
// 必须认它，不能只认 system/message。
func TestHubSessionDataDeleterDeletesGuideOnlySession(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	root := filepath.Dir(storePath)
	sessionID := "s-guide-only"
	base := filepath.Join(root, "sessions-json", "project-"+storeroot.Hash(""), "session-"+storeroot.Hash(sessionID))
	metaDir := filepath.Join(base, "metadata")
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	guide := fmt.Sprintf(`{"layout_version":1,"schema_version":1,"session_id":%q,"created_at":"2026-11-12T03:44:38Z","updated_at":"2026-11-12T03:44:38Z"}`, sessionID)
	if err := os.WriteFile(filepath.Join(metaDir, "guide.json"), []byte(guide), 0o600); err != nil {
		t.Fatal(err)
	}

	deleter, err := newHubSessionDataDeleter(&fakeDeleteRouter{}, storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := deleter.DeleteSessionData(context.Background(), sessionID); err != nil {
		t.Fatalf("只有 guide.json 的会话目录必须可删：%v", err)
	}
	if _, statErr := os.Stat(base); !os.IsNotExist(statErr) {
		t.Fatalf("会话目录仍在：%s", base)
	}
}

// TestHubSessionDataDeleterSkipsForeignTelemetryOrphan：事件内容指向**别的**
// session 时绝不触碰——目录名哈希只是弱绑定，内容身份才是删除的准绳。
func TestHubSessionDataDeleterSkipsForeignTelemetryOrphan(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	root := filepath.Dir(storePath)
	requested := "s-requested"
	foreign := "s-foreign"
	sessionDir := seedTelemetryOrphan(t, root, requested, telemetryBindLine(foreign))

	deleter, err := newHubSessionDataDeleter(&fakeDeleteRouter{}, storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := deleter.DeleteSessionData(context.Background(), requested); err == nil {
		t.Fatal("事件身份指向别家时不得静默成功（身份核验未通过必须上报）")
	}
	if _, statErr := os.Stat(sessionDir); statErr != nil {
		t.Fatalf("别家旅程的目录被删了：%s", sessionDir)
	}
}

// TestHubSessionDataDeleterRefusesAmbiguousTelemetryOrphan：事件库里出现多个
// 不同 session_id = 身份无共识，拒绝删除（fail-closed），目录保留。
func TestHubSessionDataDeleterRefusesAmbiguousTelemetryOrphan(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	root := filepath.Dir(storePath)
	sessionID := "s-ambiguous"
	sessionDir := seedTelemetryOrphan(t, root, sessionID,
		telemetryBindLine(sessionID), telemetryBindLine("s-other"))

	deleter, err := newHubSessionDataDeleter(&fakeDeleteRouter{}, storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := deleter.DeleteSessionData(context.Background(), sessionID); err == nil {
		t.Fatal("身份无共识（多个 session_id）必须拒绝删除")
	}
	if _, statErr := os.Stat(sessionDir); statErr != nil {
		t.Fatalf("无共识目录被删了：%s", sessionDir)
	}
}
