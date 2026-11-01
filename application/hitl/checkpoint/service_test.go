package checkpoint_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/hitl/checkpoint"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 wi-p5-checkpoint 的四条判据的**现场**：
//
//  1. 造"误批 → 执行 → 回退"现场：批准后改文件、加文件、写会话行，然后一键回退，
//     10s 内回到批准前；回退后 `git status` 与批准前一致（此现场为干净）；
//  2. 会话 revision 与盘上内容对得上：回退前后贴 `last_seq/total_rows`；
//  3. 回退本身进账本：贴账本行（kind=checkpoint.rollback，rollback_of=恢复点 ID）；
//  4. 回退后会话可继续（分片/坐标不留空洞），工作树 HEAD 回到批准前的提交。

// worktreeFixture 造一个真实 git 仓库（一次提交 + 一个跟踪文件）。
func worktreeFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	runGit(t, root, "config", "user.email", "checkpoint@test.local")
	runGit(t, root, "config", "user.name", "checkpoint-test")
	if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte("批准前的内容\n"), 0o600); err != nil {
		t.Fatalf("写 app.txt: %v", err)
	}
	// `.seelex/` 是本仓库自己的数据根口径（根 .gitignore）：决策账本就落在那儿，
	// 现场的忽略面必须与真实仓库一致——否则「回退后 git status 干净」会被账本
	// 自己弄脏，判据就变成「因为忽略配错了所以永远红」。
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".seelex/\n"), 0o600); err != nil {
		t.Fatalf("写 .gitignore: %v", err)
	}
	runGit(t, root, "add", "app.txt", ".gitignore")
	runGit(t, root, "commit", "-q", "-m", "基线")
	return root
}

// sessionFixture 用真实写入路径造一个有 rows 行的会话，返回它的修订面与存储句柄。
func sessionFixture(t *testing.T, rows int) (*store.SessionRewinder, *store.Stores, string, string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(t.TempDir(), storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	const projectID = "project-hitl"
	const sessionID = "sess-hitl"
	writeRows(t, stores, projectID, sessionID, 1, rows)
	return store.NewSessionRewinder(stores.Router), stores, projectID, sessionID
}

// writeRows 从 first 起连续写 count 行（与生产同一写路径：CommitWriter）。
func writeRows(t *testing.T, stores *store.Stores, projectID, sessionID string, first, count int) {
	t.Helper()
	events := make([]store.Event, 0, count)
	for index := 0; index < count; index++ {
		seq := uint64(first + index)
		events = append(events, store.Event{
			Seq: seq, Role: "user", Kind: store.EventKindUserInput,
			MessageID: fmt.Sprintf("msg-%d", seq),
			Content:   fmt.Sprintf("第 %d 轮", seq),
			CreatedAt: time.Now().UTC(),
		})
	}
	if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), projectID, sessionID, events); err != nil {
		t.Fatalf("写会话行: %v", err)
	}
}

func newService(t *testing.T, root string, sessions checkpoint.SessionStore) (*checkpoint.Service, *checkpoint.LedgerFile) {
	t.Helper()
	git := &checkpoint.Git{}
	ledger := checkpoint.NewLedgerFile(root)
	return &checkpoint.Service{
		Worktree: git,
		Sessions: sessions,
		Points:   checkpoint.PointFiles{},
		Recorder: ledger,
		GitDir:   git.GitDir,
		Actor:    "driver/wi-p5-checkpoint",
	}, ledger
}

// TestRollbackReturnsToPreApproval 是主判据：误批 → 执行 → 一键回退。
func TestRollbackReturnsToPreApproval(t *testing.T) {
	root := worktreeFixture(t)
	rewinder, stores, projectID, sessionID := sessionFixture(t, 6)
	service, ledger := newService(t, root, rewinder)
	git := &checkpoint.Git{}

	head, err := git.Head(root)
	if err != nil {
		t.Fatalf("读 HEAD: %v", err)
	}
	point, err := service.Create(context.Background(), checkpoint.CreateRequest{
		ProjectID: projectID, SessionID: sessionID, Root: root, Reason: "批准写操作前立恢复点",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Logf("恢复点 id=%s ref=%s commit=%s base=%s 会话 revision last_seq=%d total_rows=%d",
		point.ID, point.Worktree.Ref, point.Worktree.Commit, point.Worktree.Base,
		point.Session.LastSeq, point.Session.TotalRows)
	if point.Session.LastSeq != 6 || point.Session.TotalRows != 6 {
		t.Fatalf("恢复点会话坐标 = %+v，期望 last_seq=6 total_rows=6", point.Session)
	}

	// ——— "误批"之后发生的事：改文件、加文件、提交、写会话 ———
	if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte("误批之后被改坏的内容\n"), 0o600); err != nil {
		t.Fatalf("改 app.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "oops.txt"), []byte("误批新增的文件\n"), 0o600); err != nil {
		t.Fatalf("写 oops.txt: %v", err)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-q", "-m", "误批的执行结果")
	writeRows(t, stores, projectID, sessionID, 7, 2)
	afterBad := readRevision(t, rewinder, projectID, sessionID)
	t.Logf("误批后：HEAD=%s 会话 last_seq=%d total_rows=%d", mustHead(t, root), afterBad.LastSeq, afterBad.TotalRows)

	// ——— 一键回退 ———
	result, err := service.Rollback(context.Background(), point, "误批后回滚到批准前")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	t.Logf("回退耗时 %s（判据上限 10s）", result.Duration)
	if result.Duration > 10*time.Second {
		t.Fatalf("回退耗时 %s 超过 10s 判据", result.Duration)
	}
	status := readStatus(t, root)
	t.Logf("回退后 HEAD=%s（批准前 HEAD=%s）git status=%s",
		result.Worktree.HeadAfter, head, describe(status))
	if result.Worktree.HeadAfter != head {
		t.Fatalf("回退后 HEAD=%s，期望回到批准前 %s", result.Worktree.HeadAfter, head)
	}
	if len(status) != 0 {
		t.Fatalf("回退后 git status 必须干净，实际：%s", describe(status))
	}
	if result.Worktree.DiscardedCommits != 1 {
		t.Fatalf("被丢弃的提交数 = %d，期望 1", result.Worktree.DiscardedCommits)
	}
	// 换行口径归平台（Windows 上 git 检出会把 LF 写成 CRLF）：判据是"内容回到
	// 批准前"，不是"字节逐字等于"。
	if content := normalizeNewlines(readFile(t, filepath.Join(root, "app.txt"))); content != "批准前的内容\n" {
		t.Fatalf("回退后 app.txt = %q，期望批准前内容", content)
	}
	if _, err := os.Stat(filepath.Join(root, "oops.txt")); !os.IsNotExist(err) {
		t.Fatalf("误批新增的 oops.txt 仍存在（err=%v）", err)
	}

	// ——— 会话 revision 与盘上内容对得上 ———
	afterRewind := readRevision(t, rewinder, projectID, sessionID)
	t.Logf("回退后会话 revision last_seq=%d total_rows=%d（回退前 last_seq=%d total_rows=%d，丢弃 %d 行）",
		afterRewind.LastSeq, afterRewind.TotalRows, result.SessionBefore.LastSeq, result.SessionBefore.TotalRows, result.DiscardedRows)
	if afterRewind != point.Session {
		t.Fatalf("回退后会话坐标 = %+v，与恢复点 %+v 不一致", afterRewind, point.Session)
	}

	// ——— 回退本身进账本 ———
	entry := readLastLedgerEntry(t, ledger.Path)
	t.Logf("账本行：%s", entry)
	if entry["kind"] != "checkpoint.rollback" || entry["rollback_of"] != point.ID {
		t.Fatalf("账本行没记这次回退：%s", entry)
	}
	if entry["outcome"] != "restored" || entry["decision_id"] == "" {
		t.Fatalf("账本行缺少裁决结果/身份：%s", entry)
	}
}

// TestRollbackWithoutLedgerIsRefused 没有账本就不许回退（回退必须留账）。
func TestRollbackWithoutLedgerIsRefused(t *testing.T) {
	root := worktreeFixture(t)
	service, _ := newService(t, root, nil)
	service.Sessions = nil
	_, err := service.Rollback(context.Background(), checkpoint.Point{ID: "cp-x"}, "")
	if err == nil {
		t.Fatalf("缺装配时应报错")
	}
}

// TestLatestPointIsTheRollbackTarget 让"一键回滚"不必记 ID。
func TestLatestPointIsTheRollbackTarget(t *testing.T) {
	root := worktreeFixture(t)
	rewinder, _, _, _ := sessionFixture(t, 2)
	service, _ := newService(t, root, rewinder)
	point, err := service.Create(context.Background(), checkpoint.CreateRequest{Root: root})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	latest, err := service.LatestPoint(root)
	if err != nil {
		t.Fatalf("LatestPoint: %v", err)
	}
	if latest.ID != point.ID {
		t.Fatalf("LatestPoint=%s，期望 %s", latest.ID, point.ID)
	}
	if latest.Session.SessionID != "" {
		t.Fatalf("没绑定会话的恢复点不应带会话坐标：%+v", latest.Session)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, string(out))
	}
}

func mustHead(t *testing.T, dir string) string {
	t.Helper()
	head, err := (&checkpoint.Git{}).Head(dir)
	if err != nil {
		t.Fatalf("读 HEAD: %v", err)
	}
	return head
}

func readStatus(t *testing.T, dir string) []string {
	t.Helper()
	status, err := (&checkpoint.Git{}).Status(dir)
	if err != nil {
		t.Fatalf("读 status: %v", err)
	}
	return status
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return string(data)
}

// normalizeNewlines 把 CRLF 归一成 LF（跨平台判据用，不改文件本身）。
func normalizeNewlines(value string) string {
	return strings.ReplaceAll(value, "\r\n", "\n")
}

func describe(lines []string) string {
	if len(lines) == 0 {
		return "(clean)"
	}
	return strings.Join(lines, " | ")
}

func readRevision(t *testing.T, rewinder *store.SessionRewinder, projectID, sessionID string) checkpoint.Revision {
	t.Helper()
	revision, err := rewinder.Capture(projectID, sessionID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	return checkpoint.Revision{
		ProjectID: revision.ProjectID, SessionID: revision.SessionID,
		LastSeq: revision.LastSeq, TotalRows: revision.TotalRows,
		WatermarkSeq: revision.WatermarkSeq, LastMessageID: revision.LastMessageID,
	}
}

func readLastLedgerEntry(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读账本 %s: %v", path, err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
		t.Fatalf("解析账本行: %v", err)
	}
	return entry
}
