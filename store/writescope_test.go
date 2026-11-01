package store

import (
	"context"
	"errors"
	"fmt"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"strings"
	"sync"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// writescope_test.go — P3 `wi-p3-store` 的判据（规格 §4 P3 + §3.5 的存储锚点）。
//
//  1) 两个宿主（各自只写自己的会话）并发写**不同**会话各 1000 条：无错误、无交叉污染；
//  2) 宿主删/淘汰别人的会话 → 显式拒绝（`storesession.ErrCrossSessionWrite`，不是静默失败/成功）；
//  3) 多进程降级为诊断态（D11）后，同会话双写仍被 lease + epoch 拦住（D12）。
//
// 注意这里的"两个进程"用**同一进程内的两个 Stores 句柄**模拟：数据根锁在同一进程内
// 按引用计数共享（否则测不了），而写权边界与 epoch 行都是**按数据根**读写的真实文件，
// 所以边界与 fencing 的判据与真多进程一致。

// multiProcessSettings 返回"多进程放行"的存储参数（数据根锁退化为诊断）。
func multiProcessSettings() storeroot.Settings {
	allow := true
	return storeroot.Settings{AllowMultiProcess: &allow}
}

// appendScoped 并发追加 rows 条事件到 sid（每条一趟提交，模拟真实回合节奏）。
func appendScoped(t *testing.T, stores *Stores, projectID, sid string, rows int, group *sync.WaitGroup) {
	t.Helper()
	defer group.Done()
	for index := 1; index <= rows; index++ {
		marker := fmt.Sprintf("%s-%d", sid, index)
		if err := stores.Router.SaveCommitWorkspace(projectID, sid, Commit{
			Events: []Event{{
				Seq: uint64(index), Role: "user", Content: marker, MessageID: marker,
			}},
		}); err != nil {
			t.Errorf("%s 第 %d 条追加失败: %v", sid, index, err)
			return
		}
	}
}

// TestScopedHostsConcurrentDifferentSessionsNoContamination 是判据 1（全额 1000 条）。
//
// 这条跑完约 3–4 分钟（每趟提交都要重写分片 + fsync，2000 趟），因此 -short 下跳过；
// 常规 `-race` 由下面的 Small 版本保住同一条判据的形状（100 条逐条校验）。
func TestScopedHostsConcurrentDifferentSessionsNoContamination(t *testing.T) {
	if testing.Short() {
		t.Skip("判据 1 全额版（2×1000 趟提交）耗时数分钟，-short 下跳过；请用不带 -short 的一轮作为证据")
	}
	runScopedHostsConcurrentWrite(t, 1000)
}

// TestScopedHostsConcurrentDifferentSessionsNoContaminationSmall 是判据 1 的常驻版：
// 行数缩小，判据（并发、无错误、逐条落点、seq 严格递增、无交叉污染）一条不少。
func TestScopedHostsConcurrentDifferentSessionsNoContaminationSmall(t *testing.T) {
	runScopedHostsConcurrentWrite(t, 100)
}

func runScopedHostsConcurrentWrite(t *testing.T, rows int) {
	t.Helper()
	root := t.TempDir()
	settings := multiProcessSettings()
	hostA, err := OpenStoresScoped(root, storesession.SessionScope("sess-a"), settings)
	if err != nil {
		t.Fatalf("open sess-a host: %v", err)
	}
	defer func() { _ = hostA.Router.Close() }()
	hostB, err := OpenStoresScoped(root, storesession.SessionScope("sess-b"), settings)
	if err != nil {
		t.Fatalf("open sess-b host: %v", err)
	}
	defer func() { _ = hostB.Router.Close() }()

	const projectID = "project-p3"
	var group sync.WaitGroup
	group.Add(2)
	go appendScoped(t, hostA, projectID, "sess-a", rows, &group)
	go appendScoped(t, hostB, projectID, "sess-b", rows, &group)
	group.Wait()
	if t.Failed() {
		t.Fatal("并发追加失败，后面的落点校验已无意义")
	}

	// 逐条校验落点：每个会话读回的 1000 条都必须带自己的前缀，且 seq 严格递增。
	for _, tc := range []struct {
		stores *Stores
		sid    string
	}{{hostA, "sess-a"}, {hostB, "sess-b"}} {
		got, err := tc.stores.Router.LoadEventRangeWorkspace(projectID, tc.sid, 1, uint64(rows))
		if err != nil {
			t.Fatalf("%s 读回失败: %v", tc.sid, err)
		}
		if len(got) != rows {
			t.Fatalf("%s 读回 %d 条, want %d", tc.sid, len(got), rows)
		}
		previous := uint64(0)
		for index, row := range got {
			want := fmt.Sprintf("%s-%d", tc.sid, index+1)
			if row.Content != want {
				t.Fatalf("%s 第 %d 条落点 = %q, want %q（跨会话污染）", tc.sid, index+1, row.Content, want)
			}
			if row.Seq <= previous {
				t.Fatalf("%s 第 %d 条 seq = %d，不严格大于前一条 %d", tc.sid, index+1, row.Seq, previous)
			}
			previous = row.Seq
		}
	}

	// 交叉污染的第二面：A 的目录里不得出现 B 的内容（按物理文件再核一次，
	// 防止"读投影串了而落盘没错"这种假通过）。
	payload, err := readSessionMessagesForTest(hostA, projectID, "sess-a")
	if err != nil {
		t.Fatalf("物理读 sess-a: %v", err)
	}
	if strings.Contains(payload, "sess-b-") {
		t.Fatal("sess-a 的落盘里出现了 sess-b 的内容（交叉污染）")
	}
}

// readSessionMessagesForTest 把某会话 message 通道的原始行拼成一个字符串，
// 供"物理落点"断言使用（只读，不发布任何 head）。
func readSessionMessagesForTest(stores *Stores, projectID, sessionID string) (string, error) {
	repository, ok := stores.Router.jsonRepository()
	if !ok {
		return "", errors.New("no json repository")
	}
	rows, err := repository.layout.readRows(Key{ProjectID: projectID, SessionID: sessionID}, 1, 0)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	for _, row := range rows {
		builder.WriteString(row.Content)
		builder.WriteString("\n")
	}
	return builder.String(), nil
}

// TestScopedHostRefusesForeignDestructiveOps 是判据 2：删/淘汰别人的会话必须
// **显式拒绝**（错误可 `errors.Is` 判定），自己的会话照常可以。
func TestScopedHostRefusesForeignDestructiveOps(t *testing.T) {
	root := t.TempDir()
	settings := multiProcessSettings()
	hostA, err := OpenStoresScoped(root, storesession.SessionScope("sess-a"), settings)
	if err != nil {
		t.Fatalf("open sess-a host: %v", err)
	}
	defer func() { _ = hostA.Router.Close() }()
	hostB, err := OpenStoresScoped(root, storesession.SessionScope("sess-b"), settings)
	if err != nil {
		t.Fatalf("open sess-b host: %v", err)
	}
	defer func() { _ = hostB.Router.Close() }()

	const projectID = "project-p3"
	if err := hostA.Router.SaveCommitWorkspace(projectID, "sess-a", Commit{
		Events: []Event{{Seq: 1, Role: "user", Content: "seed", MessageID: "seed-a"}},
	}); err != nil {
		t.Fatalf("seed sess-a: %v", err)
	}
	if err := hostB.Router.SaveCommitWorkspace(projectID, "sess-b", Commit{
		Events: []Event{{Seq: 1, Role: "user", Content: "seed", MessageID: "seed-b"}},
	}); err != nil {
		t.Fatalf("seed sess-b: %v", err)
	}

	// ① 删别人的会话：显式拒绝，且原会话仍在盘上。
	err = hostA.Router.DeleteWorkspace(projectID, "sess-b")
	if !errors.Is(err, storesession.ErrCrossSessionWrite) {
		t.Fatalf("宿主删别人的会话 err = %v, want storesession.ErrCrossSessionWrite（不得静默成功）", err)
	}
	if !strings.Contains(err.Error(), "sess-b") || !strings.Contains(err.Error(), "hub") {
		t.Fatalf("拒绝文案必须点出目标会话与该由谁做：%v", err)
	}
	if _, loadErr := hostB.Router.LoadEventRangeWorkspace(projectID, "sess-b", 1, 1); loadErr != nil {
		t.Fatalf("被拒绝的删除不得动到 sess-b 的数据: %v", loadErr)
	}

	// ② 保留策略淘汰别人的会话前缀：同样显式拒绝（不靠"没配对参数"躲过去）。
	repository, ok := hostA.Router.jsonRepository()
	if !ok {
		t.Fatal("no json repository")
	}
	if _, err := repository.layout.lRUDelete(Key{ProjectID: projectID, SessionID: "sess-b"}, 1, true); !errors.Is(err, storesession.ErrCrossSessionWrite) {
		t.Fatalf("宿主淘汰别人的会话 err = %v, want storesession.ErrCrossSessionWrite", err)
	}
	// ③ 写别人的会话：也越界（"只写自己那一个会话"）。
	err = hostA.Router.SaveCommitWorkspace(projectID, "sess-b", Commit{
		Events: []Event{{Seq: 2, Role: "user", Content: "intrude", MessageID: "intrude"}},
	})
	if !errors.Is(err, storesession.ErrCrossSessionWrite) {
		t.Fatalf("宿主写别人的会话 err = %v, want storesession.ErrCrossSessionWrite", err)
	}

	// ④ 自己的会话照常：写、保留策略、删除都成功。
	if err := hostA.Router.SaveCommitWorkspace(projectID, "sess-a", Commit{
		Events: []Event{{Seq: 2, Role: "user", Content: "own", MessageID: "own-2"}},
	}); err != nil {
		t.Fatalf("宿主写自己的会话必须成功: %v", err)
	}
	if _, err := repository.layout.lRUDelete(Key{ProjectID: projectID, SessionID: "sess-a"}, 1, true); err != nil {
		t.Fatalf("宿主淘汰自己的会话必须成功: %v", err)
	}
	if err := hostA.Router.DeleteWorkspace(projectID, "sess-a"); err != nil {
		t.Fatalf("宿主删自己的会话必须成功: %v", err)
	}

	// ⑤ hub（全权）能删任意会话——拒绝只针对越界的宿主，不是把删除能力关掉。
	hub := storesession.HubScope()
	if err := hub.Allows("sess-b", "删除"); err != nil {
		t.Fatalf("hub 全权被拒: %v", err)
	}
}

// TestMultiProcessDegradedKeepsEpochFencing 是判据 4（最关键的一条）：
// 数据根锁退化为诊断（allow_multi_process=true）之后，"同会话双写"仍然只能靠
// lease + epoch 拦住，且必须真的拦住（D12：不靠文件锁）。
func TestMultiProcessDegradedKeepsEpochFencing(t *testing.T) {
	root := t.TempDir()
	settings := multiProcessSettings()
	// 两个句柄 = 两个宿主共用同一数据根，锁已退化为诊断（不持锁、不串行化）。
	first, err := OpenStoresScoped(root, storesession.SessionScope("sess-shared"), settings)
	if err != nil {
		t.Fatalf("open first host: %v", err)
	}
	defer func() { _ = first.Router.Close() }()
	second, err := OpenStoresScoped(root, storesession.SessionScope("sess-shared"), settings)
	if err != nil {
		t.Fatalf("open second host: %v", err)
	}
	defer func() { _ = second.Router.Close() }()

	base := time.Now().UTC()
	clock := base
	arbiter := first.Leases.WithClock(func() time.Time { return clock })
	sessionID := "sess-shared"

	firstUPID := leaseTestUPID(sessionID, 0, 7101, base)
	firstLease, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, firstUPID, base.Add(30*time.Second)))
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if firstLease.Epoch != 1 {
		t.Fatalf("first epoch = %d, want 1", firstLease.Epoch)
	}

	// 第二个宿主在租约有效期内注册同一会话：LEASE_HELD（不是"抢到就双写"）。
	secondUPID := leaseTestUPID(sessionID, 0, 7202, base.Add(time.Second))
	if _, err := second.Leases.WithClock(func() time.Time { return clock }).
		Acquire(context.Background(), leaseTestCandidate(sessionID, secondUPID, base.Add(90*time.Second))); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("第二个宿主在租约有效期内 acquire = %v, want ErrLeaseHeld", err)
	}

	// 租约到期后接管：epoch+1（旧宿主还活着也拿不回写权）。
	clock = base.Add(31 * time.Second)
	taken, err := second.Leases.WithClock(func() time.Time { return clock }).
		Acquire(context.Background(), leaseTestCandidate(sessionID, secondUPID, base.Add(120*time.Second)))
	if err != nil {
		t.Fatalf("takeover acquire: %v", err)
	}
	if want := firstLease.Epoch + 1; taken.Epoch != want {
		t.Fatalf("takeover epoch = %d, want %d", taken.Epoch, want)
	}

	// 旧宿主带着旧 epoch 回来写：EPOCH_STALE，绝不覆盖。
	revived := leaseTestUPID(sessionID, firstLease.Epoch, firstUPID.PID, firstUPID.StartedAt)
	_, err = arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, revived, base.Add(180*time.Second)))
	if !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("旧 epoch 复活 = %v, want ErrLeaseStale", err)
	}
	if !contracthub.IsErrorCode(err, contracthub.ErrCodeEpochStale) {
		t.Fatalf("旧 epoch 复活的线上码 = %q, want EPOCH_STALE", contracthub.ErrorCodeOf(err))
	}
}

// TestWriteScopeAllowsMatrix 钉住边界判据本身的三臂（全权 / 自己的 / 别人的），
// 免得以后有人把"nil = 全权"改成"nil = 全拒"而先崩在别处。
func TestWriteScopeAllowsMatrix(t *testing.T) {
	var unrestricted *storesession.WriteScope
	if err := unrestricted.Allows("any", "写"); err != nil {
		t.Fatalf("nil scope 必须全权: %v", err)
	}
	if err := storesession.HubScope().Allows("any", "删除"); err != nil {
		t.Fatalf("hub scope 必须全权: %v", err)
	}
	scoped := storesession.SessionScope("sess-a")
	if err := scoped.Allows("sess-a", "写"); err != nil {
		t.Fatalf("自己的会话必须允许: %v", err)
	}
	err := scoped.Allows("sess-b", "删除")
	if !errors.Is(err, storesession.ErrCrossSessionWrite) {
		t.Fatalf("别人的会话 err = %v, want storesession.ErrCrossSessionWrite", err)
	}
	for _, want := range []string{"sessiond", "sess-a", "sess-b", "hub"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝文案缺少 %q：%v", want, err)
		}
	}
}
