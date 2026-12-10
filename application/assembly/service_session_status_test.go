package assembly

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 目录行必须带上账本里的两格事实：未读与模型原因失败分类。装配没接上 EnrichRows 时
// 这条会失败（结构门禁：投影点只有一处装饰层）。
func TestEnrichSessionStatusFactsProjectsUnreadAndFailure(t *testing.T) {
	service := &Service{components: serviceComponents{sessionStatus: SessionStatusPorts{
		Facts: func(sessionID string) (bool, string, bool) {
			switch sessionID {
			case "s-unread":
				return true, "", true
			case "s-failed":
				return false, "context_exhausted", true
			case "s-idle":
				return false, "", true
			}
			return false, "", false
		},
	}}}
	rows := []model.SessionInfo{
		{ID: "s-unread"}, {ID: "s-failed"}, {ID: "s-idle"}, {ID: "s-unknown"},
	}
	got := service.enrichSessionStatusFacts(rows)
	if !got[0].Unread {
		t.Fatalf("s-unread 应带未读标记：%+v", got[0])
	}
	if got[1].FailureKind != "context_exhausted" {
		t.Fatalf("s-failed 应带失败分类：%+v", got[1])
	}
	if got[2].Unread || got[2].FailureKind != "" {
		t.Fatalf("s-idle 不该带事实：%+v", got[2])
	}
	if got[3].Unread || got[3].FailureKind != "" {
		t.Fatalf("账本里没有的会话不该被伪造事实：%+v", got[3])
	}
}

// 未装配（nil 函数组）= 能力缺省：目录行原样返回，不报错、不伪造。
func TestEnrichSessionStatusFactsWithoutPortsIsPassthrough(t *testing.T) {
	service := &Service{}
	rows := []model.SessionInfo{{ID: "s-1", Name: "n"}}
	got := service.enrichSessionStatusFacts(rows)
	if len(got) != 1 || got[0].ID != "s-1" || got[0].Unread || got[0].FailureKind != "" {
		t.Fatalf("未装配时目录行应原样返回：%+v", got)
	}
	if got := (*Service)(nil).enrichSessionStatusFacts(rows); len(got) != 1 {
		t.Fatal("nil Service 不该 panic 也不该丢行")
	}
}

// 写入点唯一：`syncSessionStatus` 只允许从 `publishChatStateFor`（chat 状态发布）进入。
// 第二条写入点 = 未读/失败事实会分叉（AGENTS §8：判据只此一份）。
func TestSessionStatusHasSingleWritePoint(t *testing.T) {
	entries, err := os.ReadDir(packageDir(t))
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	hits := map[string]int{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(packageDir(t), name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if count := strings.Count(string(raw), "service.syncSessionStatus("); count > 0 {
			hits[name] = count
		}
	}
	if len(hits) != 1 || hits["session_scope.go"] != 1 {
		t.Fatalf("syncSessionStatus 必须只有一处调用且落在 session_scope.go，实际：%v", hits)
	}
}

func packageDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return dir
}
