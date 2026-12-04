package test

// subsession_link_test.go — 判据 1/2/4 的**生产入口**实测（wi-m1d-anchor）。
//
// 上一件（wi-m1-link）在这个文件里立过一条"自翻红"的缺缝闸：一旦 boot 导出父身份
// 注入面就失败，提示"把判据 1/2 改成实测"。这个文件就是那次翻转的落点——闸拆了，
// 换成真跑通的三条读数：
//
//	判据 1  TestSubsessionSpawnCommandStartsRealSessiondChild 的前半段
//	        一次 `NewSubsessionSpawner(Parent/Reports)` + `SpawnCommand` 之后，
//	        进程表里出现一个**真 seelex-sessiond**（PID>0），命令行逐项含
//	        `--role=subsession` / `--kind=teammate` / `--parent-upid=<父 UPID.Key()>` / `--spec=`；
//	        它自己还能注册进真 hub（真 exe + 真 pipe + 真 lease）——"真 sessiond" 的证明。
//	判据 2a 同用例后半段：`Shutdown` 之后 PID 从进程表消失，5s 复查仍在不在。
//	判据 2c 同用例末段：`KillAll` 收尸也要真把 PID 带走（两条显式收尸入口都量）。
//	判据 2b TestSubsessionChildDiesWithHardKilledParent：父被 `taskkill /F`
//	        （父一行 Go 代码都跑不到）之后，子进程 5s 内消失，5s 复查仍不在。
//	判据 4  同判据 1 用例末段：父会话行能否读到这个子进程。**预期半绿**——
//	        会话级（subsession_count）有，身份级（pid/role/kind）没有，因为上报载荷
//	        仍只有 `sub_id`（boot/sessiond_host.go 的 ReportSubsessionSpawned）。归阶段 2，
//	        这里如实记录，不把半绿写成绿。
//
// 生产代码一行不改：父身份注入面由 wi-m1c-reap 导出（`SubsessionSpawnerOptions.Parent/Reports`），
// 本文件只**用**它。
//
// 默认跳过（要构建两个真二进制并起子进程）：
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsession -count=1 -v

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// itoa 只为拼 `rel:行` 与 taskkill 参数用（strconv 在这里多一个 import 不划算）。
func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

// validSpawnParams 是板子下发 `host.subsession.spawn` 时会带的一份合法参数。
//
// 形状照 contract/hub/subsession.go:180 走：kind=teammate、role_name、
// sub_session_id=`<role>-<wi>`、spec 内联 JSON（含 parent_upid，与生产
// `teammateSpecFor` 写进 spec 的那一格同形）。
func validSpawnParams(t *testing.T, sessionID, roleName, workItemID, parentUPIDKey string) contracthub.HostSubsessionSpawnParams {
	t.Helper()
	spec, err := json.Marshal(map[string]any{
		"role_name":     roleName,
		"tools_policy":  "readonly",
		"system_prompt": "你是 " + roleName,
		"execution": map[string]any{
			"session_id":      roleName + "-" + workItemID,
			"parent_upid":     parentUPIDKey,
			"max_subsessions": 0,
		},
	})
	if err != nil {
		t.Fatalf("序列化 spec 失败: %v", err)
	}
	return contracthub.HostSubsessionSpawnParams{
		SessionID:    sessionID,
		WorkItemID:   workItemID,
		Kind:         "teammate",
		RoleName:     roleName,
		SubSessionID: roleName + "-" + workItemID,
		Spec:         spec,
	}
}

// syncLogWriter 是并发安全的回显收集器：spawner 的 `spawned` 行与 Wait 的收尸行
// 从不同 goroutine 写同一个 writer，`strings.Builder` 在这种情况下是数据竞争。
type syncLogWriter struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (w *syncLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *syncLogWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// subsessionReportsRecorder 是 `boot.SubsessionReports` 的替身。
//
// 它做两件事，缺一不可：
//  1. 计数（收尸之后 exited 报过没有）；
//  2. **按生产载荷形状**转发给真 hub（判据 1 的「父会话行能不能读到子进程及其身份」）。
//
// 载荷形状不再靠"读生产源码的原文"来钉（上一版那条 `sourceAnchorSubsessionSpawnPayload`
// 已按设计退役）：wi-m2-identity 之后两端用的是**同一个 Go 类型**
// `contracthub.HostSubsessionParams`（生产侧 `boot/sessiond_host.go` 的 reportSubsession
// 也只构造它），所以这里直接构造同一个类型转发——形状漂移在这条路径上已经不可能发生，
// 不需要第二份断言去盯源码字面量。
//
// 替身替的只是"上报口的另一端是板"这一格；身份那几格由生产代码给（`boot` 的 spawner
// 从 spawn 参数与真 PID 折出 `SubsessionIdentity`），本文件只**校验**它逐格非零。
type subsessionReportsRecorder struct {
	mu       sync.Mutex
	spawned  []contracthub.SubsessionIdentity
	exited   []contracthub.SubsessionIdentity
	forward  func(identity contracthub.SubsessionIdentity) error
	fwdError []string
}

func (r *subsessionReportsRecorder) ReportSubsessionSpawned(identity contracthub.SubsessionIdentity) error {
	r.mu.Lock()
	r.spawned = append(r.spawned, identity)
	forward := r.forward
	r.mu.Unlock()
	if forward == nil {
		return nil
	}
	if err := forward(identity); err != nil {
		r.mu.Lock()
		r.fwdError = append(r.fwdError, identity.SubID+": "+err.Error())
		r.mu.Unlock()
		return err
	}
	return nil
}

func (r *subsessionReportsRecorder) ReportSubsessionExited(identity contracthub.SubsessionIdentity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = append(r.exited, identity)
	return nil
}

// spawnedIdentities / exitedIdentities 返回上报口收到的身份段（判据 1 要逐格看）。
func (r *subsessionReportsRecorder) spawnedIdentities() []contracthub.SubsessionIdentity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contracthub.SubsessionIdentity(nil), r.spawned...)
}

// counts 返回 (spawned 次数, exited 次数)。
func (r *subsessionReportsRecorder) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.spawned), len(r.exited)
}

// forwardErrors 返回转发失败的原文（空 = 上报口通到板子上了）。
func (r *subsessionReportsRecorder) forwardErrors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.fwdError...)
}

var _ boot.SubsessionReports = (*subsessionReportsRecorder)(nil)

// forwardSpawnedToHub 是"上报口通到真板上"的那一跳：**构造生产同一个类型**
// （`contracthub.HostSubsessionParams`，父宿主 UPID + 身份段）交给真 hub。
func (r *subsessionReportsRecorder) forwardSpawnedToHub(driver *testDriver, parentUPID contracthub.UPID) {
	r.forward = func(identity contracthub.SubsessionIdentity) error {
		_, callErr := driver.call(contracthub.MethodHostSubsessionSpawn,
			contracthub.HostSubsessionParams{UPID: parentUPID, Sub: identity})
		return callErr
	}
}

// processInstance 是"同一个进程实例"的判死口径。
//
// 只按 PID 判会读错一件真事：Windows 的 PID 会被系统复用，满载跑一套用例（本机几秒内
// 起停十几个进程）时，刚死的号可能立刻发给另一个进程——于是"5s 复查还在不在"会读到
// "又活了"，而实际上我们的那个进程早就没了（本用例第三次连跑就撞上过一次，PID 1632）。
// 所以判死要带一个**命令行指纹**：同号但命令行不是它 = 另一个进程，我们的那个已经没了。
type processInstance struct {
	pid    int
	marker string // 命令行里的指纹（PID 复用时命令行必然不同）
}

// gone 读一次进程表，判定这个实例是否已不存在（返回同号的那一行，供日志贴原文）。
func (instance processInstance) gone(t *testing.T) (bool, processRow) {
	t.Helper()
	row, alive := readProcessRow(t, instance.pid)
	if !alive {
		return true, processRow{}
	}
	if instance.marker != "" && !strings.Contains(row.CommandLine, instance.marker) {
		// 同号不同人：PID 被复用了，我们的那个进程已经不在。
		return true, row
	}
	return false, row
}

// goneWithin 有界轮询"这个实例从进程表消失"并返回耗时（判据 2 的唯一口径）。
func (instance processInstance) goneWithin(t *testing.T, timeout time.Duration) (bool, time.Duration, processRow) {
	t.Helper()
	start := time.Now()
	deadline := start.Add(timeout)
	for {
		gone, row := instance.gone(t)
		if gone {
			return true, time.Since(start), row
		}
		if time.Now().After(deadline) {
			return false, time.Since(start), row
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// sessionEntryWithin 复用一个驱动连接轮询 session.list，直到某会话行满足条件
// （有界轮询，不用固定 sleep 猜时间；每次轮询新建连接会把驱动的观察面灌满）。
func sessionEntryWithin(t *testing.T, driver *testDriver, sessionID string,
	timeout time.Duration, accept func(contracthub.SessionEntry) bool) (contracthub.SessionEntry, bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last contracthub.SessionEntry
	for {
		reply, err := driver.call(contracthub.MethodSessionList, map[string]any{})
		if err != nil {
			t.Fatalf("session.list 失败: %v", err)
		}
		var result struct {
			Sessions []contracthub.SessionEntry `json:"sessions"`
		}
		if err := reply.DecodeResult(&result); err != nil {
			t.Fatalf("解析 session.list 回执失败: %v", err)
		}
		for _, entry := range result.Sessions {
			if entry.SessionID != sessionID {
				continue
			}
			last = entry
			if accept == nil || accept(entry) {
				return entry, true
			}
		}
		if time.Now().After(deadline) {
			return last, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// describeSubsessionSummaries 把父会话行下的身份投影逐条打出来（判据 1 要贴的就是它）。
func describeSubsessionSummaries(summaries []contracthub.SubsessionSummary) string {
	if len(summaries) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		parts = append(parts, fmt.Sprintf("{sub_id=%s pid=%d epoch=%d role=%q kind=%q parent_upid=%q work_item_id=%q state=%q seq=%d}",
			summary.SubID, summary.PID, summary.Epoch, summary.Role, summary.Kind,
			summary.ParentUPID, summary.WorkItemID, summary.State, summary.Seq))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// identityProblems 逐格校验身份段（判据 1 的口径：五格全都非零且指向这一次派生）。
//
// 为什么逐格：上一版判据 4 只问"有没有一条 pid=<真 pid> 的摘要"，那是**身份可读**的
// 必要条件而不是充分条件——role/kind/parent_upid/work_item_id 任缺一格，运维读面就
// 回答不了"这是谁、替谁干的、谁派下来的"。所以这里一个格都不放过。
func identityProblems(got contracthub.SubsessionIdentity, want contracthub.SubsessionIdentity) []string {
	var problems []string
	for _, field := range []struct {
		name      string
		got, want string
	}{
		{"sub_id", got.SubID, want.SubID},
		{"role", got.Role, want.Role},
		{"kind", got.Kind, want.Kind},
		{"parent_upid", got.ParentUPID, want.ParentUPID},
		{"work_item_id", got.WorkItemID, want.WorkItemID},
	} {
		if field.got == "" {
			problems = append(problems, field.name+"=空")
			continue
		}
		if field.want != "" && field.got != field.want {
			problems = append(problems, fmt.Sprintf("%s=%q（期望 %q）", field.name, field.got, field.want))
		}
	}
	if got.PID <= 0 {
		problems = append(problems, fmt.Sprintf("pid=%d（必须 >0）", got.PID))
	} else if want.PID > 0 && got.PID != want.PID {
		problems = append(problems, fmt.Sprintf("pid=%d（期望 %d）", got.PID, want.PID))
	}
	if got.Epoch == 0 {
		problems = append(problems, "epoch=0（与父宿主同一代）")
	}
	return problems
}

// ---------------------------------------------------------------------------
// 判据 1 + 判据 2a + 判据 4：生产入口起真进程 / 收尸 / 父会话行的读面
// ---------------------------------------------------------------------------

// TestSubsessionSpawnCommandStartsRealSessiondChild 是判据 1/2a/4 的实测面。
//
// 与 boot/subsession_reap_test.go 的分工：那边用"替身子进程"钉 argv/env/spec 形状与
// Job 语义；这边只认真产物——`go build ./infra/sessiond` 出来的 exe、真 hub、
// 真命名管道、真 lease。区别是"这个进程表里跑的是不是产品"。
func TestSubsessionSpawnCommandStartsRealSessiondChild(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	// 真父宿主：它的 UPID 来自真 register（epoch、pid、started_at 都是板的读面给的），
	// 不是我在测试里编一个 —— 判据 1 要贴的 `--parent-upid` 得是**真的那个**。
	parent := startHostProcess(t, rig, sessiondBin, "sess-link-parent", nil, nil)
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), "m1d-anchor")
	parentEntry, ok := sessionEntryWithin(t, driver, parent.sessionID, 30*time.Second, nil)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有父会话 %q", parent.sessionID)
	}
	parentUPID := parentEntry.UPID
	if parentUPID.IsZero() {
		t.Fatalf("父会话 %q 的 UPID 是零值（板子没记父身份，父身份注入面就无从谈起）", parent.sessionID)
	}
	if parentUPID.PID != parent.cmd.Process.Pid {
		t.Fatalf("板子记的父 upid.pid=%d，进程表里父进程是 %d（判据 1 的父身份读数不可信）",
			parentUPID.PID, parent.cmd.Process.Pid)
	}
	t.Logf("父会话实测：session=%s upid=%s（真 register 拿到的）", parent.sessionID, parentUPID.Key())

	// 收尸上报口 + 判据 1 的上报转发：构造生产同一个类型（`HostSubsessionParams`）
	// 交给真 hub，所以量到的身份段是生产代码填的那一份，不是我编的形状。
	reports := &subsessionReportsRecorder{}
	reports.forwardSpawnedToHub(driver, parentUPID)

	logs := &syncLogWriter{}
	spawner, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    sessiondBin,
		StorePath: filepath.Join(rig.dataRoot, "sessions"),
		StateDir:  filepath.Join(rig.dataRoot, "state"),
		PipePath:  rig.pipe,
		// 子进程要能找到插件根（与 startHostProcess 给宿主的那一份同源）。
		Env: append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins")),
		Out: logs, ErrOut: logs,
		Parent:  parentUPID,
		Reports: reports,
	})
	if err != nil {
		t.Fatalf("装配 spawner 失败: %v", err)
	}
	// 收尾一律 KillAll：用例不该给机器留进程（判据 2b 的收尾同理）。
	t.Cleanup(func() { spawner.KillAll("用例收尾") })
	t.Logf("装配回显：%s", strings.TrimSpace(firstLineContaining(logs.String(), "子进程收尸面")))

	params := validSpawnParams(t, parent.sessionID, "impl", "wi-m1d-anchor", parentUPID.Key())
	if err := params.Validate(); err != nil {
		t.Fatalf("本用例给的 spawn 参数不合法（先修参数，别把校验失败读成结论）: %v", err)
	}

	// —— 判据 1：经生产入口起真进程（SpawnCommand 就是 host.subsession.spawn 的处理器）——
	result, spawnErr := spawner.SpawnCommand(context.Background(), params)
	if spawnErr != nil {
		t.Fatalf("SpawnCommand 失败（父身份已接上，入口应当可驱动）: %v\n回显:\n%s", spawnErr, logs.String())
	}
	if result.PID <= 0 {
		t.Fatalf("SpawnCommand 回执 pid=%d：>0 才算真起了进程", result.PID)
	}
	if result.SubSessionID != params.SubSessionID || result.SessionID != params.SessionID {
		t.Fatalf("回执对不上：%+v（要求原样答回 %s/%s）", result, params.SessionID, params.SubSessionID)
	}

	row, alive := readProcessRow(t, result.PID)
	if !alive {
		t.Fatalf("子进程 pid=%d 起来就不在进程表里了（前置不成立）；回显:\n%s", result.PID, logs.String())
	}
	for _, want := range []string{
		sessiondBin, // 真产物，不是替身
		"--role=subsession",
		"--kind=teammate",
		"--session-id=" + params.SubSessionID,
		"--parent-upid=" + parentUPID.Key(),
		"--spec=",
	} {
		if !strings.Contains(row.CommandLine, want) {
			t.Fatalf("子进程命令行缺 %q\n原文: %s", want, row.CommandLine)
		}
	}
	if row.ParentPID != os.Getpid() {
		t.Fatalf("子进程 ppid=%d，本测试进程 pid=%d：它不是这条入口起的（读数不可信）",
			row.ParentPID, os.Getpid())
	}
	t.Logf("判据 1 实测：pid=%d ppid=%d\n命令行原文：%s", row.PID, row.ParentPID, row.CommandLine)
	t.Logf("判据 1 回执+回显：sub=%s pid=%d；%s",
		result.SubSessionID, result.PID, strings.TrimSpace(firstLineContaining(logs.String(), "子进程已起")))

	// 判据 1 的强证据：它**自己**注册进真 hub（真 exe + 真 pipe + 真 lease）。
	childEntry, registered := sessionEntryWithin(t, driver, params.SubSessionID, 60*time.Second,
		func(entry contracthub.SessionEntry) bool { return entry.UPID.PID == result.PID })
	if !registered {
		stderrHint := strings.TrimSpace(logs.String())
		t.Fatalf("子进程 pid=%d 没有以自己身份注册进 hub（upid.pid 对不上）；回显/stderr:\n%s",
			result.PID, tail(stderrHint, 2000))
	}
	t.Logf("判据 1 注册实测：hub 的 session.list 里有 sub=%s state=%s upid=%s",
		childEntry.SessionID, childEntry.State, childEntry.UPID.Key())

	// —— 判据 1（列表：有哪些）：父会话索引行能读到这个子进程，身份逐格非零 ——
	time.Sleep(300 * time.Millisecond) // 上报是父→板的一次异步调用，给它一拍落地
	afterEntry, ok := sessionEntryWithin(t, driver, parent.sessionID, 10*time.Second,
		func(entry contracthub.SessionEntry) bool {
			for _, summary := range entry.Subsessions {
				if summary.SubID == params.SubSessionID && summary.PID == result.PID {
					return true
				}
			}
			return false
		})
	if !ok {
		t.Fatalf("父会话 %s 名下读不到子进程 %q（pid=%d）；投影原文=%s",
			parent.sessionID, params.SubSessionID, result.PID, describeSubsessionSummaries(afterEntry.Subsessions))
	}
	if forwardErrs := reports.forwardErrors(); len(forwardErrs) != 0 {
		t.Fatalf("父→板的 spawned 上报失败（判据 1 的读数因此不可信）: %v", forwardErrs)
	}
	if afterEntry.SubsessionCount < 1 {
		t.Fatalf("父会话行连「会话级」读数都没有（subsession_count=%d）：上报口没通到板子上",
			afterEntry.SubsessionCount)
	}

	// 身份段的两个来源都要对：① 生产上报口交给板的那一份（boot 折的）；② 板的索引投影。
	// 只对 ② 是"板能显示"，加 ① 才是"生产真的报了"——两者缺一都回答不了"这是谁"。
	wantIdentity := contracthub.SubsessionIdentity{
		SubID:      params.SubSessionID,
		PID:        result.PID,
		Epoch:      parentUPID.Epoch,
		Role:       params.RoleName,
		Kind:       params.Kind,
		ParentUPID: parentUPID.Key(),
		WorkItemID: params.WorkItemID,
	}
	spawnedIdentities := reports.spawnedIdentities()
	if len(spawnedIdentities) == 0 {
		t.Fatalf("spawned 上报口一次都没被调用：判据 1 的身份来源不存在")
	}
	if problems := identityProblems(spawnedIdentities[0], wantIdentity); len(problems) != 0 {
		t.Fatalf("生产上报的 spawned 身份段不全（%v）；原文=%s", problems, mustJSON(t, spawnedIdentities[0]))
	}
	var projected contracthub.SubsessionSummary
	for _, summary := range afterEntry.Subsessions {
		if summary.SubID == params.SubSessionID {
			projected = summary
		}
	}
	if problems := identityProblems(projected.SubsessionIdentity, wantIdentity); len(problems) != 0 {
		t.Fatalf("父会话索引行里的身份投影不全（%v）；投影原文=%s", problems, describeSubsessionSummaries(afterEntry.Subsessions))
	}

	// 判据 1 的证据原文：整行 JSON（不是我的格式化输出）。
	rowJSON := mustJSON(t, afterEntry)
	t.Logf("判据 1 实测（列表）：父会话索引行原文 = %s", rowJSON)
	t.Logf("判据 1 实测（身份）：上报口=%s；投影=%s",
		mustJSON(t, spawnedIdentities[0]), mustJSON(t, projected))

	// —— 判据 2a：Shutdown 收尸 → PID 消失 → 5s 复查仍不在 ——
	if live := spawner.Live(); live != 1 {
		t.Fatalf("起完之后登记簿里有 %d 个活子进程（应当正好 1 个）", live)
	}
	shutdownStart := time.Now()
	if shutdownErr := spawner.Shutdown("m1d-anchor: 判据 2a 收尸", 20*time.Second); shutdownErr != nil {
		t.Fatalf("Shutdown 收尸失败: %v\n回显:\n%s", shutdownErr, logs.String())
	}
	// 判死的口径带命令行指纹：这个 PID 万一被系统复用，也不会被读成"又活了"。
	childInstance := processInstance{pid: result.PID, marker: "--session-id=" + params.SubSessionID}
	gone, goneAfter, reusedRow := childInstance.goneWithin(t, 5*time.Second)
	if !gone {
		t.Fatalf("Shutdown 之后 5s 内子进程 pid=%d 仍在进程表里（命令行=%q）；回显:\n%s",
			result.PID, reusedRow.CommandLine, logs.String())
	}
	if reusedRow.PID != 0 {
		t.Logf("判据 2a 备注：5s 内 pid=%d 已被系统复用给另一个进程（命令行=%q），"+
			"判死按命令行指纹认，不按号认", result.PID, reusedRow.CommandLine)
	}
	if live := spawner.Live(); live != 0 {
		t.Fatalf("Shutdown 之后登记簿还剩 %d 个", live)
	}
	t.Logf("判据 2a 实测：Shutdown 返回耗时=%s，pid=%d 在 %s 内从进程表消失；登记簿=0",
		time.Since(shutdownStart).Round(time.Millisecond), result.PID, goneAfter.Round(10*time.Millisecond))

	// 5s 复查：确认"消失"不是一次读数抖动（同样按命令行指纹认人，不按 PID 号认）。
	time.Sleep(5 * time.Second)
	if stillGone, rowAfter := childInstance.gone(t); !stillGone {
		t.Fatalf("5s 复查：被判死的子进程 pid=%d 又出现在进程表里（命令行=%q，读数不可信）",
			result.PID, rowAfter.CommandLine)
	}
	t.Logf("判据 2a 复查：5s 后 pid=%d 仍不在进程表里", result.PID)

	// —— 判据 2c：KillAll 收尸（另一条显式路径：与 Shutdown 同源，但入口不同）——
	// 为什么还要这一条：Shutdown 是"先 Kill 再等全部 Wait（有 deadline）"，KillAll 是
	// "不再等"的强杀入口（父自己都要立刻死了）。两条入口都得真把 PID 从进程表带走，
	// 否则"不残留孤儿"只在一条路径上成立。
	params2 := validSpawnParams(t, parent.sessionID, "impl", "wi-m1d-anchor-killall", parentUPID.Key())
	if err := params2.Validate(); err != nil {
		t.Fatalf("判据 2c 的 spawn 参数不合法: %v", err)
	}
	second, secondErr := spawner.SpawnCommand(context.Background(), params2)
	if secondErr != nil {
		t.Logf("判据 2c 回显:\n%s", logs.String())
		t.Fatalf("判据 2c：第二次 SpawnCommand 失败: %v", secondErr)
	}
	if live := spawner.Live(); live != 1 {
		t.Fatalf("判据 2c：起完之后登记簿里有 %d 个活子进程（应当正好 1 个）", live)
	}
	secondInstance := processInstance{pid: second.PID, marker: "--session-id=" + params2.SubSessionID}
	if alreadyGone, secondRow := secondInstance.gone(t); alreadyGone {
		t.Fatalf("判据 2c 的前置不成立：第二次起的子进程 pid=%d 起来就不在进程表里（命令行=%q）",
			second.PID, secondRow.CommandLine)
	}
	killStart := time.Now()
	spawner.KillAll("m1d-anchor: 判据 2c 收尸（KillAll 路径）")
	secondGone, secondGoneAfter, secondSurvivor := secondInstance.goneWithin(t, 5*time.Second)
	if !secondGone {
		t.Logf("判据 2c 回显:\n%s", logs.String())
		t.Fatalf("KillAll 之后 5s 内子进程 pid=%d 仍在进程表里（命令行=%q）",
			second.PID, secondSurvivor.CommandLine)
	}
	// 登记簿由 Wait 的收尾 goroutine 摘（KillAll 不等 Wait），有界轮询，不用固定 sleep 猜。
	for deadline := time.Now().Add(5 * time.Second); spawner.Live() != 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if live := spawner.Live(); live != 0 {
		t.Fatalf("KillAll 之后登记簿还剩 %d 个（Wait 收尾没落）", live)
	}
	t.Logf("判据 2c 实测：KillAll 返回耗时=%s，pid=%d 在 %s 内从进程表消失；登记簿=0",
		time.Since(killStart).Round(time.Millisecond), second.PID, secondGoneAfter.Round(10*time.Millisecond))
	// 5s 复查：同样按命令行指纹认人，不按 PID 号认。
	time.Sleep(5 * time.Second)
	if stillGone, rowAfter := secondInstance.gone(t); !stillGone {
		t.Fatalf("判据 2c 复查：被判死的子进程 pid=%d 又出现在进程表里（命令行=%q，读数不可信）",
			second.PID, rowAfter.CommandLine)
	}
	t.Logf("判据 2c 复查：5s 后 pid=%d 仍不在进程表里", second.PID)

	// 上报口读数：两条收尸路径（Shutdown / KillAll）各报过 spawned、exited 一次（§2.3：唯一触发点是 Wait 返回）。
	spawnedCount, exitedCount := reports.counts()
	if spawnedCount < 2 || exitedCount < 2 {
		t.Fatalf("上报口读数不对：spawned=%d exited=%d（收尸之后 exited 必须报过一次）",
			spawnedCount, exitedCount)
	}
	t.Logf("上报口实测：spawned=%d exited=%d（sub=%v）", spawnedCount, exitedCount, reports.spawned)
	t.Logf("收尸面回显原文：%s", strings.TrimSpace(firstLineContaining(logs.String(), "子进程已收尸")))
}

// ---------------------------------------------------------------------------
// 判据 2b：父被 `taskkill /F`（最坏形态）之后，子进程必须消失
// ---------------------------------------------------------------------------

// TestSubsessionChildDiesWithHardKilledParent 是判据 2b 的实测面。
//
// 为什么这一条必须单独量：生产代码的收尸全部是**显式调用**——
//   - 优雅路径 boot/sessiond_host.go 的 drainLocked → reapSubsessions → Shutdown；
//   - 最后手段 Kill → KillAll。
//
// 两条都要求"父还有机会跑 Go 代码"。父被 `taskkill /F` 时一行都跑不到，能起作用的只剩
// 两道兜底：① 父持有的 Job（KILL_ON_JOB_CLOSE，OS 级，立即）；② **子进程自己**盯父
// （boot/subsession_parentwatch.go，轮询 1s，有延迟）。
//
// 本用例量的是**结果**：父被强杀之后，子进程 5s 内从进程表消失且 5s 复查仍不在。
// 归属说明（诚实读数）：这里的子进程是**本测试进程** exec 的，不在被杀父的 Job 里，
// 所以本用例证明的是兜底②（证据：子进程 stderr 里那行"父进程 pid=… 已不在进程表里"）；
// 兜底①的 OS 级证明在 in-package 用例
// boot/subsession_reap_test.go:TestSubsessionJobCloseKillsChildWithoutKill（只关 Job 句柄、
// 不发 Kill，子进程仍消失）。
//
// wantOrphan 已从 true 翻成 false（上一件的"升级信号"到点）：现在这条判据是**正向断言**，
// 子进程活着就是失败。
func TestSubsessionChildDiesWithHardKilledParent(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)
	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	// 父：一个真的、注册过的 sessiond（它的 pid 就是子进程 `--parent-upid` 里的那一格）。
	parent := startHostProcess(t, rig, sessiondBin, "sess-orphan-parent", nil, nil)
	parentPID := parent.cmd.Process.Pid

	// 子进程用**生产 argv 形状**（与 boot/subsession_spawn.go 的 argv() 同形）：
	// 谁 exec 它不影响"父死子随"这件事的成立条件——子进程只认 --parent-upid 里那个 pid。
	const childSessionID = "impl-wi-m1d-anchor"
	parentUPID := fmt.Sprintf("sess-orphan-parent|e1|p%d|%s",
		parentPID, time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	specPath := writeSubsessionSpec(t, filepath.Join(rig.dataRoot, "spec"), childSessionID, parentUPID, "impl")
	child := startHostProcess(t, rig, sessiondBin, childSessionID, []string{
		"--role=subsession",
		"--kind=teammate",
		"--parent-upid=" + parentUPID,
		"--spec=" + specPath,
	}, nil)
	childPID := child.cmd.Process.Pid

	// 前置 1：子进程此刻活着，且命令行是生产形状（否则"之后消失"的读数没有意义）。
	row, alive := readProcessRow(t, childPID)
	if !alive {
		t.Fatalf("子进程 pid=%d 注册后就没了，本用例的前置不成立", childPID)
	}
	if !strings.Contains(row.CommandLine, "--role=subsession") ||
		!strings.Contains(row.CommandLine, "--parent-upid="+parentUPID) {
		t.Fatalf("子进程命令行不是生产形状（缺 --role=subsession / --parent-upid）：%q", row.CommandLine)
	}
	t.Logf("父退出前：child pid=%d ppid=%d 命令行=%s", row.PID, row.ParentPID, row.CommandLine)

	// 前置 2：兜底② **真的武装了**（子进程自己打出"父 pid=…，每 1s 复查一次"）。
	// 没有这一条，"子进程消失了"可能来自任何别的原因（连不上板、spec 非法…）。
	if !waitForLogLine(t, child.stdoutPath, "子侧父存活监控：父 pid="+itoa(parentPID), 30*time.Second) {
		stderr, _ := os.ReadFile(child.stderrPath)
		t.Fatalf("子进程没有武装父存活监控（本用例测的兜底不存在）；stderr:\n%s", tail(string(stderr), 1500))
	}
	t.Logf("前置实测：%s", strings.TrimSpace(firstLineContaining(readTextFile(t, child.stdoutPath), "子侧父存活监控")))

	// 前置 3：hub 侧确认子会话真的注册了（活 lease，不是"只是有个进程"）。
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), "m1d-anchor-orphan")
	childEntry, listed := sessionEntryWithin(t, driver, childSessionID, 30*time.Second,
		func(entry contracthub.SessionEntry) bool { return entry.UPID.PID == childPID })
	if !listed {
		t.Fatalf("hub 的 session.list 里没有子会话 %q（upid.pid 对不上）", childSessionID)
	}
	t.Logf("父退出前 hub 读面：session=%s state=%s upid=%s",
		childEntry.SessionID, childEntry.State, childEntry.UPID.Key())

	parentInstance := processInstance{pid: parentPID, marker: "--session-id=sess-orphan-parent"}
	childInstance := processInstance{pid: childPID, marker: "--parent-upid=" + parentUPID}

	// —— 最坏形态：父被 taskkill /F（没有 drain、没有 KillAll、没有 deregister）——
	if out, err := exec.Command("taskkill", "/F", "/PID", itoa(parentPID)).CombinedOutput(); err != nil {
		t.Fatalf("强杀父进程 pid=%d 失败: %v（输出 %q）", parentPID, err, string(out))
	}
	if parentGone, elapsed, _ := parentInstance.goneWithin(t, 10*time.Second); !parentGone {
		t.Fatalf("父进程 pid=%d 强杀后 %s 仍在进程表里，本用例的读数不可信", parentPID, elapsed)
	}
	t.Logf("父进程 pid=%d 已从进程表消失（taskkill /F）", parentPID)

	// —— 判据 2b 的正向断言：子进程 5s 内必死 ——
	const wantOrphan = false
	childGone, goneAfter, survivorRow := childInstance.goneWithin(t, 5*time.Second)
	if childGone == wantOrphan {
		t.Fatalf("父被强杀 5s 后：child pid=%d 存活=%v（期望消失）。存活时的命令行=%q；"+
			"子进程 stdout 末段:\n%s", childPID, !childGone, survivorRow.CommandLine,
			tail(readTextFile(t, child.stdoutPath), 1200))
	}
	t.Logf("判据 2b 实测：父被杀后 child pid=%d 在 %s 内从进程表消失（wantOrphan=false）",
		childPID, goneAfter.Round(10*time.Millisecond))

	// 归因证据：是哪一道兜底动的手（子进程自己写下的那一行）。
	parentGoneLine := firstLineContaining(readTextFile(t, child.stderrPath), "已不在进程表里")
	if parentGoneLine == "" {
		t.Fatalf("子进程消失了但 stderr 里没有「父已不在进程表里」的原文：消失原因不明，不能算兜底②的读数；"+
			"stdout 末段:\n%s", tail(readTextFile(t, child.stdoutPath), 1500))
	}
	t.Logf("归因实测（兜底②原文）：%s", strings.TrimSpace(parentGoneLine))

	// hub 侧读面：子会话应当已 deregister（drain → deregistered），不再是活租约。
	if afterChild, still := sessionEntryWithin(t, driver, childSessionID, 10*time.Second,
		func(entry contracthub.SessionEntry) bool { return entry.State != contracthub.SessionStateActive }); still {
		t.Logf("hub 读面：子会话 %s 现在是 state=%s（不再是 active）", afterChild.SessionID, afterChild.State)
	} else {
		t.Logf("hub 读面：子会话 %s 仍被列为 active（%s）——子进程已死但板的投影要靠租约过期/后续清理，"+
			"不算本判据的红，如实记录", childSessionID, afterChild.State)
	}

	// 5s 复查：确认"消失"不是一次读数抖动（按命令行指纹认人，防 PID 复用读成"又活了"）。
	time.Sleep(5 * time.Second)
	if stillGone, rowAfter := childInstance.gone(t); !stillGone {
		t.Fatalf("5s 复查：child pid=%d 又出现在进程表里（命令行=%q，读数不可信）",
			childPID, rowAfter.CommandLine)
	}
	t.Logf("判据 2b 复查：5s 后 child pid=%d 仍不在进程表里", childPID)

	// 收尾：真的没留下进程（用例不该给机器留孤儿）。
	if stillRunning, _ := childInstance.gone(t); !stillRunning {
		_ = exec.Command("taskkill", "/F", "/PID", itoa(childPID)).Run()
	}
}
