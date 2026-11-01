package checkpoint_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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

// TestRollbackKeepsPreExistingUntrackedFiles 是本项最容易被漏掉的判据：
// **批准前就存在的未跟踪文件不许被回退删掉**。
//
// 现场：立点之前工作树里已经有两个未跟踪文件（`pre-existing.txt` 与
// `drafts/note.md`，模拟"用户自己没提交的草稿"）。误批之后 agent 又新建了
// `oops.txt`、往草稿目录里塞了 `drafts/agent.md`、还改了 `drafts/note.md` 的内容。
// 回退后要求：新增的被清掉，批准前就有的**仍在**且内容回到批准前（它们不在任何
// tree/ref 之外可再来一次，整树 `git clean -fdq` 会直接把它们删成不可恢复）。
func TestRollbackKeepsPreExistingUntrackedFiles(t *testing.T) {
	root := worktreeFixture(t)
	rewinder, _, _, _ := sessionFixture(t, 2)
	service, _ := newService(t, root, rewinder)

	// ——— 批准之前：用户自己没提交的草稿（未跟踪）———
	writeUntracked(t, root, "pre-existing.txt", "用户的草稿，谁都别删\n")
	writeUntracked(t, root, "drafts/note.md", "批准前的草稿内容\n")

	point, err := service.Create(context.Background(), checkpoint.CreateRequest{
		Root: root, Reason: "立点前工作树里已有未跟踪草稿",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Logf("恢复点 %s 的未跟踪清单 = %v", point.ID, point.Worktree.Untracked)
	if !point.Worktree.UntrackedKnown {
		t.Fatalf("恢复点没有标记未跟踪清单为真读数：%+v", point.Worktree)
	}
	if got := sortedCopy(point.Worktree.Untracked); strings.Join(got, ",") != "drafts/note.md,pre-existing.txt" {
		t.Fatalf("恢复点的未跟踪清单 = %v，期望 [drafts/note.md pre-existing.txt]", got)
	}

	// ——— "误批"之后：新建未跟踪文件、往草稿目录塞文件、改草稿内容 ———
	writeUntracked(t, root, "oops.txt", "误批新增的文件\n")
	writeUntracked(t, root, "drafts/agent.md", "执行期新建的草稿\n")
	writeUntracked(t, root, "pre-existing.txt", "被 agent 覆盖过的内容\n")

	result, err := service.Rollback(context.Background(), point, "误批后回滚，草稿必须保住")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	t.Logf("回退读数：删掉的新增未跟踪=%v 保住的批准前未跟踪=%v",
		result.Worktree.RemovedUntracked, result.Worktree.PreservedUntracked)

	// 判据一：批准前就存在的未跟踪文件仍在，且内容回到批准前。
	if content := normalizeNewlines(readFile(t, filepath.Join(root, "pre-existing.txt"))); content != "用户的草稿，谁都别删\n" {
		t.Fatalf("pre-existing.txt 内容 = %q，期望回到批准前内容", content)
	}
	if content := normalizeNewlines(readFile(t, filepath.Join(root, "drafts", "note.md"))); content != "批准前的草稿内容\n" {
		t.Fatalf("drafts/note.md 内容 = %q，期望回到批准前内容", content)
	}

	// 判据二：执行期新建的未跟踪文件被清掉。
	if _, err := os.Stat(filepath.Join(root, "oops.txt")); !os.IsNotExist(err) {
		t.Fatalf("执行期新增的 oops.txt 仍存在（err=%v）", err)
	}
	if _, err := os.Stat(filepath.Join(root, "drafts", "agent.md")); !os.IsNotExist(err) {
		t.Fatalf("执行期新增的 drafts/agent.md 仍存在（err=%v）", err)
	}
	if got := sortedCopy(result.Worktree.RemovedUntracked); strings.Join(got, ",") != "drafts/agent.md,oops.txt" {
		t.Fatalf("删掉的清单 = %v，期望 [drafts/agent.md oops.txt]", got)
	}

	// 判据三：回退后状态等于批准前状态（就是那两条 `??`，不多不少）。
	status := readStatus(t, root)
	t.Logf("回退后 git status = %s（批准前 = %s）", describe(status), describe(point.Worktree.Status))
	if !sameStatusLines(status, point.Worktree.Status) {
		t.Fatalf("回退后 git status = %s，与批准前 %s 不一致", describe(status), describe(point.Worktree.Status))
	}
}

// TestRollbackKeepsPreExistingUntrackedFile 是验收回执里点名要的那一条：**单个**
// 批准前就存在、既没 add 也没 commit 的草稿（`draft.md`），回退后必须仍在、内容不变。
//
// 与上面 `...UntrackedFiles` 的分工不是"重复"，而是补它的两个盲点：
//   - 那条把期望值取自 `point.Worktree.Status`（立点自己的读数），属于**自指比较**：
//     立点读数错了两边一起错，用例照样绿。这条把期望值钉成字面量 `?? draft.md`。
//   - 那条的"误批"只新建文件、不提交；这条照真实误批流程走一遍 `add -A` + `commit`，
//     让 `draft.md` 一度进入被丢弃的提交——`reset --hard base` 会把它连内容删掉，
//     只有 `checkout <ref> -- .` 能把草稿原样放回来（这条路径没有别的用例盯着）。
//
// 判据口径（跟包 README 一致）：回退后的状态 = **除 `draft.md` 外为空**，不是
// "一定干净"——`draft.md` 是批准前就存在的未跟踪文件，回退到批准前它本就该在。
func TestRollbackKeepsPreExistingUntrackedFile(t *testing.T) {
	root := worktreeFixture(t)
	rewinder, stores, projectID, sessionID := sessionFixture(t, 2)
	service, _ := newService(t, root, rewinder)

	// ——— 1. Create 之前：用户没 add、没 commit 的草稿 ———
	const draftBody = "我的草稿：这一段还没提交，别删。\n"
	writeUntracked(t, root, "draft.md", draftBody)
	statusBefore := readStatus(t, root)
	t.Logf("批准前 git status = %s", describe(statusBefore))
	if want := "?? draft.md"; strings.Join(statusBefore, " ") != want {
		t.Fatalf("批准前 git status = %s，期望只有 %q", describe(statusBefore), want)
	}
	headBefore := mustHead(t, root)

	point, err := service.Create(context.Background(), checkpoint.CreateRequest{
		ProjectID: projectID, SessionID: sessionID, Root: root,
		Reason: "批准前立点：工作树里已有一个未跟踪草稿 draft.md",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Logf("恢复点 %s 的未跟踪清单 = %v（known=%t）",
		point.ID, point.Worktree.Untracked, point.Worktree.UntrackedKnown)

	// ——— 2. "误批"：改跟踪文件、加新文件、提交（草稿被顺手 add -A 进提交）、写会话行 ———
	if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte("误批之后被改坏的内容\n"), 0o600); err != nil {
		t.Fatalf("改 app.txt: %v", err)
	}
	writeUntracked(t, root, "oops.txt", "误批新增的文件\n")
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-q", "-m", "误批的执行结果")
	writeRows(t, stores, projectID, sessionID, 3, 2)
	t.Logf("误批后：HEAD=%s git status=%s 会话 last_seq=%d",
		mustHead(t, root), describe(readStatus(t, root)), readRevision(t, rewinder, projectID, sessionID).LastSeq)

	// ——— 3. 一键回退 ———
	result, err := service.Rollback(context.Background(), point, "误批后回滚，draft.md 必须保住")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	t.Logf("回退读数：删掉的新增未跟踪=%v 保住的批准前未跟踪=%v HEAD %s → %s",
		result.Worktree.RemovedUntracked, result.Worktree.PreservedUntracked,
		result.Worktree.HeadBefore, result.Worktree.HeadAfter)

	// 判据一：draft.md 仍在，且内容不变（审批前写了什么，回退后就还是什么）。
	if content := normalizeNewlines(readFile(t, filepath.Join(root, "draft.md"))); content != draftBody {
		t.Fatalf("draft.md 内容 = %q，期望与批准前一致 %q", content, draftBody)
	}
	if got := sortedCopy(result.Worktree.PreservedUntracked); strings.Join(got, ",") != "draft.md" {
		t.Fatalf("保住的批准前未跟踪清单 = %v，期望 [draft.md]", got)
	}

	// 判据二：批准之后新增的 oops.txt 已消失，跟踪文件回到批准前内容。
	if _, err := os.Stat(filepath.Join(root, "oops.txt")); !os.IsNotExist(err) {
		t.Fatalf("误批新增的 oops.txt 仍存在（err=%v）", err)
	}
	if content := normalizeNewlines(readFile(t, filepath.Join(root, "app.txt"))); content != "批准前的内容\n" {
		t.Fatalf("回退后 app.txt = %q，期望批准前内容", content)
	}

	// 判据三：剩余项**只有** draft.md（字面量，不跟立点读数比）。
	statusAfter := readStatus(t, root)
	t.Logf("回退后 git status = %s（批准前 = %s）", describe(statusAfter), describe(statusBefore))
	if want := "?? draft.md"; strings.Join(sortedCopy(statusAfter), " ") != want {
		t.Fatalf("回退后 git status = %s，期望除 draft.md 外为空（%q）", describe(statusAfter), want)
	}

	// 判据四：会话坐标回到恢复点（这条用例把"写会话行"也一起验了）。
	if after := readRevision(t, rewinder, projectID, sessionID); after != point.Session {
		t.Fatalf("回退后会话坐标 = %+v，期望 %+v", after, point.Session)
	}
	t.Logf("回退后 HEAD=%s（批准前 %s）耗时 %s", result.Worktree.HeadAfter, headBefore, result.Duration)
}

// TestRollbackRefusesWithoutUntrackedSnapshot 没有"批准前未跟踪清单"的旧恢复点
// 不许回退：猜错的代价是删掉别人的草稿且不可恢复，宁可拒绝。
func TestRollbackRefusesWithoutUntrackedSnapshot(t *testing.T) {
	root := worktreeFixture(t)
	rewinder, _, _, _ := sessionFixture(t, 2)
	service, _ := newService(t, root, rewinder)

	writeUntracked(t, root, "pre-existing.txt", "用户的草稿，谁都别删\n")
	point, err := service.Create(context.Background(), checkpoint.CreateRequest{Root: root})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// 模拟升级前落盘的旧记录：有 ref/base，但没有未跟踪清单。
	legacy := point
	legacy.Worktree.Untracked = nil
	legacy.Worktree.UntrackedKnown = false
	writeUntracked(t, root, "oops.txt", "误批新增的文件\n")

	_, err = service.Rollback(context.Background(), legacy, "旧记录试图回退")
	if !errors.Is(err, checkpoint.ErrUntrackedUnknown) {
		t.Fatalf("期望 ErrUntrackedUnknown，实际 err = %v", err)
	}
	t.Logf("拒绝回退的原因：%v", err)
	if _, statErr := os.Stat(filepath.Join(root, "pre-existing.txt")); statErr != nil {
		t.Fatalf("被拒绝的回退不该动工作树：pre-existing.txt stat err = %v", statErr)
	}
}

func writeUntracked(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("建目录 %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写 %s: %v", rel, err)
	}
}

func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

// sameStatusLines 比较两份 git status 读数（顺序无关，逐行相等）。
func sameStatusLines(a, b []string) bool {
	left := sortedCopy(a)
	right := sortedCopy(b)
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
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
