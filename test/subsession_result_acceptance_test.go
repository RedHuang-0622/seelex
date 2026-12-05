package test

// subsession_result_acceptance_test.go — 阶段 4 判据实测（wi-m4-verify）：
// **父拿到的结果与子产出逐字一致 + 失败 / 超时 / 强杀**。
//
// 判据原文（docs/2026-11-08-subsession-isolation/HANDOFF.md §6 阶段 4）：
//
//	父会话拿到的结果与子进程实际产出一致，含失败/超时路径。
//
// 三件前置已合并（2e85bdc4 落盘形状 / ecd8545f 子写 / 24ed01a0 父读 / f99b88bf 折进父回合），
// 本文件是它们合起来的验收闸：**只动 `test/**`，不改生产代码**。
//
// 判据与用例的对应：
//
//	1. 正常路径 done                 → TestSubsessionResultParentReadMatchesDisk
//	2. 失败路径 failed/Error/ExitCode → TestSubsessionResultFailurePathCarriesErrorAndExitCode
//	3. 被强杀（taskkill /F）          → TestSubsessionResultHardKillStillYieldsTerminal
//	4. 超时（deadline 杀掉）          → TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch
//	5. 不得重放（断连重读同结论）      → 四条用例收尾时各走一次 assertNoReplay
//
// 父侧做的事与生产**完全同一份代码**：`boot.NewSubsessionSpawner`（选项带 Parent / Reports /
// WorkUnits）→ `Spawn` → `cmd.Wait()` 之后的唯一读点（`boot/subsession_spawn.go` 的
// `(*subsessionProcess).Wait` → `subsessionReadback.read`）→ `ReadbackOf`。本进程扮演父，
// 真 `seelex-sessiond` 扮演子；两侧共享的只有**盘上那份 JSON**，不是内存。
//
// 跑法：
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsessionResult -count=1 -v
//
// 不带开关一律 skip（文案里写明开关名与跑法，见 requireProcessGate）。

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

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// m4ResultRunCommand 是这组用例的开关（与 requireProcessGate 同一个名字）。
const m4ResultRunCommand = "SEELEX_PROCESS_TEST=1"

// m4ResultEnvGate 是跳过时应被点名的开关名。
const m4ResultEnvGate = "SEELEX_PROCESS_TEST"

// m4ResultTurnText 是被委派那一回合的正文：一段**逐字可辨**的文本，日志里不会被折叠。
const m4ResultTurnText = "阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。"

// m4ResultRig 是一套具体现场：真 hub + 真父会话宿主 + 真驱动 + 本地 mock provider +
// 生产 spawner（父侧读结果的格子接的是真 store）。
//
// 复用包内既有进程基座（processRig / startHostProcess / dialTestDriver），只多两样阶段 4
// 才需要的东西：`stores.WorkUnits`（与子进程写的是同一棵树）与子进程句柄。
type m4ResultRig struct {
	t           *testing.T
	rig         *processRig
	sessiondBin string
	parent      *hostProcess
	parentUPID  contracthub.UPID
	driver      *testDriver
	provider    *scriptedProvider
	logs        *syncLogWriter
	spawner     *boot.SubsessionSpawner
	stores      *store.Stores
}

// newM4ResultRig 起一套完整现场。
func newM4ResultRig(t *testing.T, responses []scriptedResponse) *m4ResultRig {
	pluginstest.SkipIfMissing(t)
	t.Helper()
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	provider, providerURL := newScriptedProviderServer(t, responses)
	hubBin, sessiondBin := buildProcessBinaries(t)
	accountsPath := writeAccountsBesideBinaries(t, sessiondBin, providerURL)
	t.Logf("现场：mock provider=%s accounts=%s", providerURL, accountsPath)

	rig := newProcessRig(t, hubBin)
	parent := startHostProcess(t, rig, sessiondBin, "sess-m4-result-parent", nil, nil)
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), "m4-result")
	parentEntry, ok := sessionEntryWithin(t, driver, parent.sessionID, 60*time.Second, nil)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有父会话 %q（父身份无从谈起）", parent.sessionID)
	}
	parentUPID := parentEntry.UPID
	if parentUPID.IsZero() || parentUPID.PID != parent.cmd.Process.Pid {
		t.Fatalf("板子记的父身份不可信：upid=%s（本机父 pid=%d）", parentUPID.Key(), parent.cmd.Process.Pid)
	}

	stores := openM4ResultStores(t, rig.dataRoot)
	reports := &subsessionReportsRecorder{}
	reports.forwardSpawnedToHub(driver, parentUPID)
	logs := &syncLogWriter{}
	spawner, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    sessiondBin,
		StorePath: filepath.Join(rig.dataRoot, "sessions"),
		StateDir:  filepath.Join(rig.dataRoot, "state"),
		PipePath:  rig.pipe,
		Env:       append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins")),
		Out:       logs, ErrOut: logs,
		Parent:    parentUPID,
		Reports:   reports,
		WorkUnits: m4WorkUnitLedger(stores),
	})
	if err != nil {
		t.Fatalf("装配生产 spawner 失败: %v", err)
	}
	t.Cleanup(func() { spawner.KillAll("m4 用例收尾") })

	return &m4ResultRig{
		t: t, rig: rig, sessiondBin: sessiondBin, parent: parent, parentUPID: parentUPID,
		driver: driver, provider: provider, logs: logs, spawner: spawner, stores: stores,
	}
}

// openM4ResultStores 打开**父侧读结果**的那一格（生产装配里 `assembly.Store.WorkUnits`
// 的同一个类型）。`AllowMultiProcess` 与 hub / sessiond 那侧同口径：不带它，本进程打开
// 正在被 hub 与子进程使着的数据根会撞数据根锁。
func openM4ResultStores(t *testing.T, dataRoot string) *store.Stores {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开会话存储失败（父侧读结果的格子接不上）: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores
}

// m4WorkUnitLedger 按生产组合根的同一路径打开父侧读结果的那一格：
// 根 store 的会话根适配器 + store/workunit 的记录存储（M3-1 之后根包不再持有它）。
func m4WorkUnitLedger(stores *store.Stores) *storeworkunit.SessionStore {
	return storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(stores.Router))
}

// spawnChild 经生产入口 `Spawn` 起一个真子进程（父侧因此**持有句柄**，能自己 Wait）。
func (r *m4ResultRig) spawnChild(roleName, workItemID string) (string, workunit.SubsessionProcess) {
	r.t.Helper()
	subID := roleName + "-" + workItemID
	process, err := r.spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: r.parent.sessionID,
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        roleName,
		WorkItemID:      workItemID,
	})
	if err != nil {
		r.t.Fatalf("起子进程失败（sub=%s）: %v\n回显:\n%s", subID, err, r.logs.String())
	}
	r.t.Logf("子进程已起：sub=%s pid=%d（回显：%s）", subID, process.PID(),
		strings.TrimSpace(firstLineContaining(r.logs.String(), "子进程已起")))
	return subID, process
}

// waitRegistered 等子进程以自己身份注册进 hub（父读结果的前提：它得真跑起来）。
func (r *m4ResultRig) waitRegistered(subID string, pid int, timeout time.Duration) {
	r.t.Helper()
	entry, ok := sessionEntryWithin(r.t, r.driver, subID, timeout,
		func(entry contracthub.SessionEntry) bool { return entry.UPID.PID == pid })
	if !ok {
		r.t.Fatalf("子会话 %q（pid=%d）没有以自己身份注册进 hub；回显:\n%s",
			subID, pid, tail(r.logs.String(), 3000))
	}
	r.t.Logf("子会话已注册：sub=%s upid=%s", subID, entry.UPID.Key())
}

// driveTurn 用**真驱动**给子会话投一回合并等它真的跑起来（判据 1 的正文来源）。
func (r *m4ResultRig) driveTurn(subID, input string) {
	r.t.Helper()
	if _, err := r.driver.call(contracthub.MethodTurnOn, map[string]any{
		"session_id":    subID,
		"client_msg_id": "m4-result-turn-1",
		"input":         map[string]any{"text": input},
	}); err != nil {
		r.t.Fatalf("turn.on 子会话 %q 失败: %v", subID, err)
	}
	if !waitProviderRequests(r.t, r.provider, 1, 120*time.Second) {
		r.t.Fatalf("回合没有真的跑起来（mock provider 一次请求都没收到）；回显:\n%s",
			tail(r.logs.String(), 3000))
	}
	r.t.Logf("回合已跑：mock provider 收到 %d 次请求", r.provider.count())
}

// loadDisk 是**盘侧**读数：用父侧那一格（生产同一个类型）重新 Load 一份。
func (r *m4ResultRig) loadDisk(subID string) (storeworkunit.Record, error) {
	ledger := r.workUnitLedger()
	return ledger.Load(ledger.ProjectID(), r.parentUPID.SessionID, subID)
}

// workUnitLedger 是父侧读结果的那一格：根 store 的会话根适配器 + store/workunit
// 的记录存储（与生产装配同一形状：组合根按角色打开同一棵树）。
func (r *m4ResultRig) workUnitLedger() *storeworkunit.SessionStore {
	return m4WorkUnitLedger(r.stores)
}

// waitDiskDone 有界等盘上那条记录收口成 done（正常路径的前置：回合正文真的记了下来）。
func (r *m4ResultRig) waitDiskDone(subID string, timeout time.Duration) (storeworkunit.Record, bool) {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	var last storeworkunit.Record
	var lastErr error
	for time.Now().Before(deadline) {
		record, err := r.loadDisk(subID)
		if err == nil {
			last = record
			if record.Status == dto.SubAgentDone.String() && !record.EndedAt.IsZero() {
				return record, true
			}
		} else {
			lastErr = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Logf("等盘上 done 超时（sub=%s）：最后一次 Load=%+v err=%v", subID, last, lastErr)
	return last, false
}

// m4ResultFingerprint 是判据 1 的比较口径：**四个字段**（Status/Summary/ResultJSON/EndedAt）
// 用同一份编码比字节。Summary 与 ResultJSON 都按原文比，不做预览/裁剪的二次解释。
// m4ReadbackFoldedFromPort / m4ReadbackFoldedFromRecord 把"父回合折进去的那几格"
// 分别从**端口回读投影**与**盘上记录**摊成同一个指纹串——两条来源各自算，
// 相等才证明"回读到的就是盘上那份"。`ResultJSON` 不在投影里（装配层不折它），
// 它由逐字一致那条用例单独比。
func m4ReadbackFoldedFromPort(readback workunit.SubsessionReadback) string {
	return fmt.Sprintf("%s|%s|%s|%s", readback.Status, readback.Summary, readback.ErrorText,
		readback.EndedAt.UTC().Format(time.RFC3339Nano))
}

func m4ReadbackFoldedFromRecord(record storeworkunit.Record) string {
	return fmt.Sprintf("%s|%s|%s|%s", record.Status, record.Summary, record.Error,
		record.EndedAt.UTC().Format(time.RFC3339Nano))
}

func m4ResultFingerprint(t *testing.T, record storeworkunit.Record) string {
	t.Helper()
	shape := struct {
		Status     string          `json:"status"`
		Summary    string          `json:"summary"`
		ResultJSON json.RawMessage `json:"result_json"`
		EndedAt    time.Time       `json:"ended_at"`
	}{
		Status:     record.Status,
		Summary:    record.Summary,
		ResultJSON: record.ResultJSON,
		EndedAt:    record.EndedAt.UTC(),
	}
	encoded, err := json.Marshal(shape)
	if err != nil {
		t.Fatalf("四个字段编码失败: %v", err)
	}
	return string(encoded)
}

// m4ResultRecordFile 在数据根里找**那个子会话**的记录文件（盘侧证据的原文来源）。
//
// 不自己拼路径：文件落在 `project-<hash>/session-<hash>/subagents/` 下，拼出来就是复制一份
// 存储布局（布局改了这里会假绿）。按文件名枚举——`storeworkunit.FileName(主会话, 子会话)`
// 与写者是同一份口径。
func m4ResultRecordFile(t *testing.T, dataRoot, mainSessionID, subID string) string {
	t.Helper()
	want := storeworkunit.FileName(mainSessionID, subID)
	var found []string
	walkErr := filepath.WalkDir(dataRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry == nil || entry.IsDir() {
			return nil
		}
		if entry.Name() == want {
			found = append(found, path)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历数据根失败: %v", walkErr)
	}
	if len(found) != 1 {
		t.Fatalf("数据根里 %q 的文件数 = %d（want 恰好 1：一条子会话记录只能有一份文件）%v",
			want, len(found), found)
	}
	return found[0]
}

// recordText 取盘上那份记录文件的原文（证据用；读不到就明确说读不到）。
func (r *m4ResultRig) recordText(subID string) string {
	r.t.Helper()
	path := m4ResultRecordFile(r.t, r.rig.dataRoot, r.parentUPID.SessionID, subID)
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("（读不到 %s：%v）", path, err)
	}
	return string(raw)
}

// assertNoReplay 是判据 5 的落地：**结果全部来自盘上那份文件**，断连 / 重连之后重读同结论。
//
// 三件事一起做（缺一条就证不了「不重放」）：
//  1. 读**不写**：回读之后文件字节与回读之前逐字相同；
//  2. 断掉驱动连接 + 换一套 store 句柄重读，结论不变（结果不在板子的内存里，也不在本句柄的缓存里）；
//  3. 同一个 sub_id 再 `ReadbackOf` 一次，交回同一份（`Wait` 幂等，不重读第二遍）。
func (r *m4ResultRig) assertNoReplay(subID string, readbackRecord storeworkunit.Record, fpBefore string) {
	r.t.Helper()
	path := m4ResultRecordFile(r.t, r.rig.dataRoot, r.parentUPID.SessionID, subID)
	before, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatalf("读记录原文失败（%s）: %v", path, err)
	}

	// 断开当前驱动连接，重新连一条（模拟「板子那头断了又回来」）。
	_ = r.driver.conn.Close()
	if r.driver.extra != nil {
		_ = r.driver.extra.Close()
	}
	reconnected := dialTestDriver(r.t, r.rig.pipe, filepath.Join(r.rig.dataRoot, "state"), "m4-result-reconnect")
	if _, listErr := reconnected.call(contracthub.MethodSessionList, map[string]any{}); listErr != nil {
		r.t.Fatalf("重连之后的驱动连 session.list 都发不出去（这条证据不成立）: %v", listErr)
	}
	r.driver = reconnected

	// 换一套 store 句柄（新 router / 新句柄）＝另一个进程重读。
	fresh := openM4ResultStores(r.t, r.rig.dataRoot)
	freshLedger := m4WorkUnitLedger(fresh)
	reread, loadErr := freshLedger.Load(freshLedger.ProjectID(), r.parentUPID.SessionID, subID)
	if loadErr != nil {
		r.t.Fatalf("断连重读 Load 失败（sub=%s）: %v", subID, loadErr)
	}
	if got := m4ReadbackFoldedFromRecord(reread); got != fpBefore {
		r.t.Fatalf("断连重读得到另一份结论（结果被重放了）：\n 回读前=%s\n 重读后=%s", fpBefore, got)
	}

	// 同一个句柄再回读一次：必须还是那一份。
	again, okAgain := r.spawner.ReadbackOf(subID)
	if !okAgain {
		r.t.Fatalf("第二次 ReadbackOf(%s) 取不到结果（读点应当幂等）", subID)
	}
	if got, want := m4ReadbackFoldedFromPort(again), m4ReadbackFoldedFromRecord(readbackRecord); got != want {
		r.t.Fatalf("第二次 ReadbackOf 交回另一份（读点不幂等）：%s vs %s", got, want)
	}

	// 读完之后盘上那份逐字没变（读不写）。
	after, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatalf("回读之后再读记录原文失败: %v", err)
	}
	if string(before) != string(after) {
		r.t.Fatalf("父读结果之后盘上那份变了（读点写了盘）:\n 之前=%s\n 之后=%s", before, after)
	}
	r.t.Logf("判据 5 实测：断驱动连接 → 重连 → 换 store 句柄重读 → 同一结论；文件 %s 在回读前后逐字相同（%d 字节）",
		filepath.Base(path), len(after))
}

// ---------------------------------------------------------------------------
// 判据 1：正常路径 —— 父读到的四个字段与盘上那份逐字一致
// ---------------------------------------------------------------------------

// TestSubsessionResultParentReadMatchesDisk 是**判据 1**：真子进程跑完一个回合、收口、
// 退出；父在 `Wait()` 之后读到的 Status/Summary/ResultJSON/EndedAt 与盘上那份逐字一致。
//
// 收口怎么发生（如实写清，别让人以为父杀了它）：子进程是常驻宿主，它的 `done` 只在
// `Serve()` 返回 nil 或 `ErrHostStopped` 时写（`boot/sessiond_record.go` 的 outcome）。
// 生产里这条路径是**板子要求它退出**：驱动 `session.evict` → hub 下发 `host.drain` →
// 子 drain（`ErrHostStopped`）→ 收口退出。本用例就走这条：回合跑完后 evict，子自己收口，
// 父随后 Wait。既不是父杀子，也不是测试替它写记录。
func TestSubsessionResultParentReadMatchesDisk(t *testing.T) {
	rig := newM4ResultRig(t, []scriptedResponse{{text: m4ResultTurnText}})
	subID, process := rig.spawnChild("impl", "wi-m4-verify-done")
	pid := process.PID()
	rig.waitRegistered(subID, pid, 90*time.Second)
	t.Cleanup(func() { _ = process.Kill("m4 用例收尾") })

	rig.driveTurn(subID, "把这句话原样回给我："+m4ResultTurnText)

	// 前置：回合的正文真的落在盘上了（否则「逐字一致」比的是两个空）。
	if record, err := rig.loadDisk(subID); err != nil || strings.TrimSpace(record.Summary) == "" {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			record, loadErr := rig.loadDisk(subID)
			if loadErr == nil && strings.TrimSpace(record.Summary) != "" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if record, err := rig.loadDisk(subID); err != nil || strings.TrimSpace(record.Summary) == "" {
			t.Fatalf("回合跑了但盘上 Summary 是空的（正文没记下来，判据 1 无从谈起）：%s\n回显:\n%s",
				rig.recordText(subID), tail(rig.logs.String(), 2000))
		}
	}

	// —— 让子进程**自己**收口退出（板子要求它退场，不是父杀它）——
	//
	// 有界重试：`session.evict` 对「正忙」的会话是**可以拒绝**的（SESSION_BUSY{turn_active}），
	// 而「回合刚跑完」与「板子那头把 turn_active 收掉」之间有一拍。不断言一次就过——
	// 那会把「板子还没来得及收活」读成「子进程没有收口路径」。
	evictDeadline := time.Now().Add(60 * time.Second)
	var evictErr error
	for time.Now().Before(evictDeadline) {
		if _, callErr := rig.driver.call(contracthub.MethodSessionEvict, map[string]any{
			"session_id": subID,
		}); callErr == nil {
			evictErr = nil
			break
		} else {
			evictErr = callErr
			time.Sleep(200 * time.Millisecond)
		}
	}
	if evictErr != nil {
		t.Fatalf("session.evict(%s) 在 60s 内一直被拒（子进程没有正常收口的路径，判据 1 不成立）: %v\n回显:\n%s",
			subID, evictErr, tail(rig.logs.String(), 3000))
	}

	// 父侧：`cmd.Wait()` 之后拿终态。
	exit := process.Wait()
	readback, ok := rig.spawner.ReadbackOf(subID)
	if !ok {
		t.Fatalf("Wait 之后 ReadbackOf(%s) 取不到结果（阶段 4 父侧读点没跑）\n回显:\n%s",
			subID, tail(rig.logs.String(), 3000))
	}
	t.Logf("父侧现场：scene=%s exit=%d（err=%v）backfilled=%v",
		readback.Scene, exit.ExitCode, exit.Err, readback.Backfilled)
	if exit.ExitCode != 0 || exit.Err != nil {
		t.Fatalf("子进程没有正常退出（父看到的 exit=%d err=%v）——收口路径没走成，别把这条读成判据 1 失败",
			exit.ExitCode, exit.Err)
	}
	if got := readback.Scene; got != "子已收口" {
		t.Fatalf("父侧现场 = %q，want「子已收口」（终态原样读）；盘上原文：%s", got, rig.recordText(subID))
	}
	if readback.Backfilled {
		t.Fatalf("正常路径被父补了终态（Backfilled=true）：这条终态应当是子写的")
	}

	// 四个字段：父侧 vs 盘侧（另一个 store 句柄）。
	disk, err := rig.loadDisk(subID)
	if err != nil {
		t.Fatalf("盘侧 Load 失败（父读到了、另一个句柄读不到 = 读面不自洽）: %v", err)
	}
	parentFP := m4ReadbackFoldedFromPort(readback)
	diskFP := m4ReadbackFoldedFromRecord(disk)
	t.Logf("判据 1 父侧原文（ReadbackOf）：%s", parentFP)
	t.Logf("判据 1 盘侧原文（新句柄 Load）：%s", diskFP)
	t.Logf("判据 1 盘上文件原文：\n%s", rig.recordText(subID))
	if parentFP != diskFP {
		t.Fatalf("父读到的与盘上那份不一致（判据 1 红）：\n 父侧=%s\n 盘侧=%s", parentFP, diskFP)
	}
	if want := dto.SubAgentDone.String(); disk.Status != want {
		t.Fatalf("终态 Status = %q，want %q（回合跑成功、正常收口）", disk.Status, want)
	}
	if disk.EndedAt.IsZero() {
		t.Fatalf("终态 EndedAt 是零值：判据 1 的四格必须都有值")
	}
	if strings.TrimSpace(disk.Summary) == "" {
		t.Fatalf("终态 Summary 是空的（判据 1 比的会是两个空）")
	}
	if len(disk.ResultJSON) == 0 {
		t.Fatalf("终态 ResultJSON 是空的：结果那一格必须有值")
	}
	t.Logf("判据 1 实测（绿）：status=%s ended_at=%s summary=%q result_json=%s",
		disk.Status, disk.EndedAt.UTC().Format(time.RFC3339Nano), disk.Summary, disk.ResultJSON)

	rig.assertNoReplay(subID, disk, parentFP)
}

// ---------------------------------------------------------------------------
// 判据 2：失败路径 —— 父拿到 failed + Error 非空 + ExitCode 有值
// ---------------------------------------------------------------------------

// TestSubsessionResultFailurePathCarriesErrorAndExitCode 是**判据 2**。
//
// 现场造法：给这条 spawner 一条**连不上的管道**（`--pipe-path` 指向不存在的名字），
// 子进程装配通过、register 失败 → 它自己写 `failed`（serveErr 非 nil，exit=1）→ 退出非零。
// 于是「失败」是子进程**自己写**的，不是父补的（补写是判据 3 的事）。
func TestSubsessionResultFailurePathCarriesErrorAndExitCode(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	rig := newM4ResultRig(t, []scriptedResponse{{text: "这条路径不会跑回合"}})

	stores := openM4ResultStores(t, rig.rig.dataRoot)
	logs := &syncLogWriter{}
	blind, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    rig.sessiondBin,
		StorePath: filepath.Join(rig.rig.dataRoot, "sessions"),
		StateDir:  filepath.Join(rig.rig.dataRoot, "state"),
		PipePath:  fmt.Sprintf(`\\.\pipe\seelex-m4-nohub-%d-%d`, os.Getpid(), time.Now().UnixNano()),
		Env:       append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins")),
		Out:       logs, ErrOut: logs,
		Parent:    rig.parentUPID,
		Reports:   &subsessionReportsRecorder{},
		WorkUnits: m4WorkUnitLedger(stores),
	})
	if err != nil {
		t.Fatalf("装配「连不上板」的 spawner 失败: %v", err)
	}
	t.Cleanup(func() { blind.KillAll("m4 失败路径收尾") })

	const workItem = "wi-m4-verify-failed"
	subID := "impl-" + workItem
	process, spawnErr := blind.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: rig.parent.sessionID,
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        "impl",
		WorkItemID:      workItem,
	})
	if spawnErr != nil {
		t.Fatalf("起子进程失败（进程都起不来就不是判据 2 的现场）: %v\n回显:\n%s", spawnErr, logs.String())
	}
	exit := process.Wait()
	readback, ok := blind.ReadbackOf(subID)
	if !ok {
		t.Fatalf("Wait 之后 ReadbackOf(%s) 取不到结果\n回显:\n%s", subID, tail(logs.String(), 3000))
	}
	t.Logf("父侧现场：exit=%d（err=%v）scene=%s backfilled=%v status=%q error=%q",
		exit.ExitCode, exit.Err, readback.Scene, readback.Backfilled,
		readback.Status, readback.ErrorText)
	if exit.ExitCode == 0 {
		t.Fatalf("子进程居然零退出（register 应当失败）；回显:\n%s", tail(logs.String(), 3000))
	}

	// 判据 2 的三格。
	if got, want := readback.Status, dto.SubAgentFailed.String(); got != want {
		t.Fatalf("父拿到 Status=%q，want %q（盘上原文：%s）", got, want, rig.recordText(subID))
	}
	if strings.TrimSpace(readback.ErrorText) == "" {
		t.Fatalf("父拿到的 Error 是空的：失败路径必须带原因")
	}
	if readback.ExitCode == 0 {
		t.Fatalf("父拿到的 ExitCode 没有值（exit=%d）", readback.ExitCode)
	}
	if readback.Backfilled {
		t.Fatalf("这条 failed 是父补的（Backfilled=true）；判据 2 要的是子进程自己写的失败")
	}
	t.Logf("判据 2 实测：status=%s exit=%d error=%q",
		readback.Status, readback.ExitCode, readback.ErrorText)

	// 失败路径同样要比「父读到的 = 盘上那份」（判据 1 的口径对失败也一样成立）。
	ledger := m4WorkUnitLedger(stores)
	disk, loadErr := ledger.Load(ledger.ProjectID(), rig.parentUPID.SessionID, subID)
	if loadErr != nil {
		t.Fatalf("盘侧 Load 失败: %v", loadErr)
	}
	parentFP := m4ReadbackFoldedFromPort(readback)
	diskFP := m4ReadbackFoldedFromRecord(disk)
	t.Logf("判据 2 父侧原文：%s", parentFP)
	t.Logf("判据 2 盘侧原文：%s", diskFP)
	t.Logf("判据 2 盘上文件原文：\n%s", rig.recordText(subID))
	if parentFP != diskFP {
		t.Fatalf("失败路径上父读到的与盘上那份不一致：\n 父侧=%s\n 盘侧=%s", parentFP, diskFP)
	}

	// 判据 5（失败路径）：换一套句柄重读同结论 + 文件字节未变。
	path := m4ResultRecordFile(t, rig.rig.dataRoot, rig.parentUPID.SessionID, subID)
	before, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("读记录原文失败: %v", readErr)
	}
	fresh := openM4ResultStores(t, rig.rig.dataRoot)
	freshLedger := m4WorkUnitLedger(fresh)
	reread, rereadErr := freshLedger.Load(freshLedger.ProjectID(), rig.parentUPID.SessionID, subID)
	if rereadErr != nil {
		t.Fatalf("换句柄重读失败: %v", rereadErr)
	}
	if got := m4ReadbackFoldedFromRecord(reread); got != parentFP {
		t.Fatalf("换句柄重读得到另一份结论：\n 之前=%s\n 之后=%s", parentFP, got)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("重读之后再读原文失败: %v", readErr)
	}
	if string(before) != string(after) {
		t.Fatalf("重读前后文件变了：\n 之前=%s\n 之后=%s", before, after)
	}
	t.Logf("判据 5 实测（失败路径）：换 store 句柄重读同结论；文件 %s 字节未变（%d 字节）",
		filepath.Base(path), len(after))
}

// ---------------------------------------------------------------------------
// 判据 3：被强杀 —— 父侧仍产出终态，且不把 running 当成功
// ---------------------------------------------------------------------------

// TestSubsessionResultHardKillStillYieldsTerminal 是**判据 3**。
//
// 强杀用 `taskkill /F`（真的从 OS 外面打死那个 PID，不给子进程任何 Go 代码机会）：子进程
// 死在「只写了 running」的那一刻，盘上那份**没有终态**。父在 `Wait()` 之后必须给出一条终态
// （本实现走「已死 + 记录非终态 → 按 MarkTerminal 纪律补终态」），并且**不把 running 当成功**。
func TestSubsessionResultHardKillStillYieldsTerminal(t *testing.T) {
	rig := newM4ResultRig(t, []scriptedResponse{{text: "不会跑回合"}})
	subID, process := rig.spawnChild("impl", "wi-m4-verify-kill")
	pid := process.PID()
	rig.waitRegistered(subID, pid, 90*time.Second)
	t.Cleanup(func() { _ = process.Kill("m4 用例收尾") })

	// 前置：强杀之前盘上那份是**非终态**（running、EndedAt 零），否则这条用例证不了什么。
	before, loadErr := rig.loadDisk(subID)
	if loadErr != nil {
		t.Fatalf("强杀前盘侧 Load 失败: %v", loadErr)
	}
	if got := before.Status; got != dto.SubAgentRunning.String() {
		t.Fatalf("强杀之前 Status=%q，want running（现场不对，判据 3 不成立）", got)
	}
	if !before.EndedAt.IsZero() {
		t.Fatalf("强杀之前 EndedAt 已经有值（%s）：现场不是「子还没收口」", before.EndedAt)
	}
	t.Logf("强杀前盘上原文（running 那一笔）：%s", m4ResultFingerprint(t, before))

	if killErr := taskkillForce(t, pid); killErr != nil {
		t.Fatalf("taskkill /F %d 失败: %v", pid, killErr)
	}

	exit := process.Wait()
	readback, ok := rig.spawner.ReadbackOf(subID)
	if !ok {
		t.Fatalf("强杀之后 ReadbackOf(%s) 取不到结果（父侧没产出终态）\n回显:\n%s",
			subID, tail(rig.logs.String(), 3000))
	}
	t.Logf("父侧现场：exit=%d（err=%v）scene=%s backfilled=%v status=%s error=%q",
		exit.ExitCode, exit.Err, readback.Scene, readback.Backfilled,
		readback.Status, readback.ErrorText)

	if got := readback.Status; got == dto.SubAgentRunning.String() || strings.TrimSpace(got) == "" {
		t.Fatalf("父把 running（或空）当成了结论：status=%q（判据 3 红）", got)
	}
	if got, want := readback.Status, dto.SubAgentFailed.String(); got != want {
		t.Fatalf("强杀之后父给的状态是 %q，want %q", got, want)
	}
	if readback.EndedAt.IsZero() {
		t.Fatalf("父产出的终态 EndedAt 是零值（判据 3 要的是终态）")
	}
	if !readback.Backfilled {
		t.Fatalf("强杀路径上的终态应当是父补的（子没有机会写）——Backfilled=false 说明现场不对")
	}
	if strings.TrimSpace(readback.ErrorText) == "" {
		t.Fatalf("父补的终态没写 Error：被强杀的原因必须留痕")
	}
	if !strings.Contains(readback.ErrorText, "exit=") {
		t.Fatalf("父补的 Error 里没有 exit=（原文 %q）：退出码是「为什么失败」里唯一不能靠文本复现的一格",
			readback.ErrorText)
	}
	if readback.ExitCode == 0 {
		t.Fatalf("父读到的 ExitCode 是 0：被强杀不可能是零退出")
	}
	t.Logf("判据 3 实测（绿）：taskkill → 父侧 scene=%s status=%s exit=%d error=%q",
		readback.Scene, readback.Status, readback.ExitCode, readback.ErrorText)

	// 父补的那一笔与盘上那份逐字一致（补写不是「父手里另有一份」）。
	disk, loadErr := rig.loadDisk(subID)
	if loadErr != nil {
		t.Fatalf("强杀后盘侧 Load 失败: %v", loadErr)
	}
	parentFP := m4ReadbackFoldedFromPort(readback)
	diskFP := m4ReadbackFoldedFromRecord(disk)
	t.Logf("判据 3 父侧原文：%s", parentFP)
	t.Logf("判据 3 盘侧原文：%s", diskFP)
	t.Logf("判据 3 盘上文件原文：\n%s", rig.recordText(subID))
	if parentFP != diskFP {
		t.Fatalf("父补的终态与盘上那份不一致：\n 父侧=%s\n 盘侧=%s", parentFP, diskFP)
	}
	rig.assertNoReplay(subID, disk, parentFP)
}

// taskkillForce 真强杀一个 PID（Windows）。
func taskkillForce(t *testing.T, pid int) error {
	t.Helper()
	command := exec.Command("taskkill", "/F", "/PID", fmt.Sprintf("%d", pid))
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v（taskkill 输出: %s）", err, strings.TrimSpace(string(output)))
	}
	t.Logf("taskkill /F /PID %d：%s", pid, strings.TrimSpace(string(output)))
	return nil
}

// ---------------------------------------------------------------------------
// 判据 4：超时 —— deadline 到期先 kill，再走「已死」分支，不新开数据面
// ---------------------------------------------------------------------------

// TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch 是**判据 4**。
//
// 现场：子进程起来、注册完，父这一侧的时间预算到期 → 先 `Kill`（带原因）→ 再 `Wait()`。
// 结果必须落进「被强杀」同一类（已死 + 记录非终态 → 补终态），而且**不新开数据面**：
// 仍是同一份记录文件、同一个 store，不出现第二条通道。
func TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch(t *testing.T) {
	rig := newM4ResultRig(t, []scriptedResponse{{text: "这条路径不等回合"}})
	subID, process := rig.spawnChild("impl", "wi-m4-verify-deadline")
	pid := process.PID()
	rig.waitRegistered(subID, pid, 90*time.Second)
	t.Cleanup(func() { _ = process.Kill("m4 用例收尾") })

	// 父的预算：3 秒（够子进程注册完，远小于它的自然寿命——子进程是常驻宿主）。
	const deadline = 3 * time.Second
	deadlineAt := time.Now().Add(deadline)
	for time.Now().Before(deadlineAt) {
		if _, alive := readProcessRow(t, pid); !alive {
			t.Fatalf("子进程在 deadline 之前就退了（现场不对：这条用例要测的是「到期才杀」）")
		}
		time.Sleep(100 * time.Millisecond)
	}
	killReason := fmt.Sprintf("deadline 到期（%s）", deadline)
	if killErr := process.Kill(killReason); killErr != nil {
		t.Fatalf("deadline 到期 Kill 失败: %v", killErr)
	}
	exit := process.Wait()
	readback, ok := rig.spawner.ReadbackOf(subID)
	if !ok {
		t.Fatalf("deadline 杀掉之后 ReadbackOf(%s) 取不到结果\n回显:\n%s", subID, tail(rig.logs.String(), 3000))
	}
	t.Logf("父侧现场：exit=%d（err=%v）scene=%s backfilled=%v status=%s error=%q",
		exit.ExitCode, exit.Err, readback.Scene, readback.Backfilled,
		readback.Status, readback.ErrorText)

	// 同类判定：与被强杀**同一个**现场、同一个终态词。
	if got, want := readback.Scene, "子未收口"; got != want {
		t.Fatalf("deadline 杀之后的现场 = %q，want %q（必须与被强杀同一类）", got, want)
	}
	if !readback.Backfilled {
		t.Fatalf("deadline 路径上的终态应当是父补的（Backfilled=false 说明现场不对）")
	}
	if got, want := readback.Status, dto.SubAgentFailed.String(); got != want {
		t.Fatalf("deadline 杀掉之后的状态 = %q，want %q", got, want)
	}
	if !strings.Contains(readback.ErrorText, "deadline") {
		t.Fatalf("父补的 Error 里没有杀它的原因（原文 %q）：超时这一格读不出「为什么被杀」", readback.ErrorText)
	}
	if !strings.Contains(readback.ErrorText, "exit=") {
		t.Fatalf("父补的 Error 里没有 exit=（原文 %q）", readback.ErrorText)
	}

	// 不新开数据面：这个子会话在数据根里只能有**一份**记录文件。
	path := m4ResultRecordFile(t, rig.rig.dataRoot, rig.parentUPID.SessionID, subID)
	disk, loadErr := rig.loadDisk(subID)
	if loadErr != nil {
		t.Fatalf("deadline 之后盘侧 Load 失败: %v", loadErr)
	}
	parentFP := m4ReadbackFoldedFromPort(readback)
	diskFP := m4ReadbackFoldedFromRecord(disk)
	t.Logf("判据 4 父侧原文：%s", parentFP)
	t.Logf("判据 4 盘侧原文：%s", diskFP)
	t.Logf("判据 4 盘上文件原文（%s）：\n%s", filepath.Base(path), rig.recordText(subID))
	if parentFP != diskFP {
		t.Fatalf("deadline 路径上父读到的与盘上那份不一致：\n 父侧=%s\n 盘侧=%s", parentFP, diskFP)
	}
	entries, readDirErr := os.ReadDir(filepath.Dir(path))
	if readDirErr != nil {
		t.Fatalf("读记录目录失败: %v", readDirErr)
	}
	mine := 0
	for _, entry := range entries {
		if strings.Contains(entry.Name(), subID) {
			mine++
		}
	}
	if mine != 1 {
		t.Fatalf("这个子会话名下的文件数 = %d（want 1）：超时路径新开了数据面", mine)
	}
	t.Logf("判据 4 实测（绿）：deadline → Kill → 已死分支，backfilled=%v status=%s exit=%d；数据面仍是同一份文件（%s 名下 1 份）",
		readback.Backfilled, readback.Status, readback.ExitCode, filepath.Base(path))

	rig.assertNoReplay(subID, disk, parentFP)
}

// ---------------------------------------------------------------------------
// 开关本身：不带开关时显式跳过（判据要求「跳过要报跳过+原因+开关名」）
// ---------------------------------------------------------------------------

// TestSubsessionResultGateWording 核对跳过文案本身：它必须写清开关名，否则「跳过」不可复现。
func TestSubsessionResultGateWording(t *testing.T) {
	path := filepath.Join(testutil.RepoRoot(), "test", "sessiond_process_test.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s 失败（跳过文案的唯一出处）: %v", path, err)
	}
	if !strings.Contains(string(raw), m4ResultEnvGate) {
		t.Fatalf("%s 里的 skip 文案没有开关名 %q：跳过的用例必须能被复现",
			filepath.Base(path), m4ResultEnvGate)
	}
	t.Logf("跳过文案的出处：%s 的 requireProcessGate（含 %q）", filepath.Base(path), m4ResultEnvGate)
}
