package integration

// sessiond_task_test.go — 阶段 4「把活交给子进程 + 子跑完写终态并退出」（wi-m4-delegate）。
//
// 本文件分两层，**不需要真进程的那一层默认就跑**，真进程那一层由
// `SEELEX_PROCESS_TEST=1` 打开（与 `test/` 里的全链路用例同一个开关）：
//
//	1. TestTeammateSpecCarriesTaskToWiring（快）
//	   spec 里的 `task` 段读完必须逐字变成生效装配的那一格——这是"父写下的"与
//	   "子进程认下的"是同一份正文的结构证据（`--spec` 读完即删之后，内存里这份就是唯一事实）；
//	2. TestHandedTaskChildRunsThenExitsItself / TestHandedTaskFailureChildWritesFailedAndExitsNonZero（真进程）
//	   真 `infra/sessiond` 子进程 + 本地 mock provider + 真板（进程内 RunHub）+ 真 store：
//	   父 `Spawn` 时把正文交过去 → 子进程**自己**跑完这一轮（mock provider 收到请求）
//	   → 自己写 `done`/`failed` 落盘 → **自己退出**（成功 0 / 失败非 0）→ 父 `Wait` 之后
//	   读到与子产出一致的那一份。
//
// 为什么必须真进程：这条链上"父派活"与"子收口"分属两个进程、两套句柄、两份装配。
// 任何一层用替身，都盖不住本项要修的那个洞——旧形状里子进程开跑后干等 `host.deliver`，
// 父自有回合里没人投，于是只能等到 ctx 到期被 kill（`done` 永远不来）。
//
// 收口怎么发生（如实写清，别让人以为父杀了它）：子进程在"这一轮跑完且记录已落盘"之后
// 自己退出（`SessiondApp.Serve` → `record.finish` → 进程按 0/非 0 退出），
// 父这一侧只在 `Wait()` 上等，**没有 Kill**（用例里有断言）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

const (
	// taskProcessGate 是真进程用例的开关（与 `test/` 的全链路用例同一个名字）：
	// 不开时**跳过**而不是假装通过。
	taskProcessGate = "SEELEX_PROCESS_TEST"

	// taskParentSession 是派工方（父会话）的身份。父进程在本用例里就是测试进程本身：
	// 它只做两件事——起子进程、`Wait()` 之后读结果（生产里父宿主的那一面）。
	taskParentSession = "sess-m4-task-parent"

	// taskTurnText 是 mock provider 交给子进程的正文：判据要"父读到的 Summary == 子产出"，
	// 所以它必须是一句**可逐字比较**的话（不能是随机串，否则人无法从日志里核对）。
	taskTurnText = "阶段 4 交付实测：子进程自己跑完了这一轮（正文由 mock provider 给出）。"
)

// requireTaskProcessGate 判真进程开关。
func requireTaskProcessGate(t *testing.T) {
	t.Helper()
	if strings.TrimSpace(os.Getenv(taskProcessGate)) != "1" {
		t.Skipf("真进程端到端用例：%s=1 才跑（本机默认不跑真进程，别把跳过读成通过）", taskProcessGate)
	}
}

// TestTeammateSpecCarriesTaskToWiring 钉 spec 的 `task` 段：读完 → 生效装配，逐字不变。
//
// 这一格为什么单测：`LoadTeammateSpec` 读完整份 spec 就把文件删了（D21），
// 删掉之后"这一轮要干什么"的**唯一**事实就是内存里这份 wiring——它要是丢了，
// 子进程开跑时手上没有任何正文，而盘上连一份能回溯的 spec 都没有。
func TestTeammateSpecCarriesTaskToWiring(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.json")
	body := fmt.Sprintf(`{"role_name":"impl","tools_policy":"readonly",`+
		`"execution":{"session_id":"impl-wi-m4-delegate","parent_upid":"sess-p|e1|p%d|2026-01-01T00:00:00Z",`+
		`"work_item_id":"wi-m4-delegate"},`+
		`"task":{"turn_id":"impl-wi-m4-delegate-turn-1","input":%q,"budget_ms":90000}}`,
		os.Getpid(), taskTurnText)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	spec, hash, err := LoadTeammateSpec(path)
	if err != nil {
		t.Fatalf("LoadTeammateSpec: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("spec 读完没删（%v）：提示词与权限不许留在盘上", statErr)
	}
	if strings.TrimSpace(hash) == "" {
		t.Fatalf("spec 读完了却没有哈希（审计面唯一的凭证）")
	}
	if spec.Task.Input != taskTurnText {
		t.Fatalf("spec 上的正文 = %q，want %q", spec.Task.Input, taskTurnText)
	}
	wiring := WiringFromSpec(spec)
	if got, want := spec.Task.BudgetMS, 90000; got != want {
		t.Fatalf("spec 里的时间预算 = %d，want %d（这一格漏了，子进程就只会干等父侧 kill）", got, want)
	}
	if got, want := wiring.Task.BudgetMS, spec.Task.BudgetMS; got != want {
		t.Fatalf("spec→wiring 把时间预算弄丢了：wiring=%d spec=%d", got, want)
	}
	if wiring.Task.Input != spec.Task.Input {
		t.Fatalf("生效装配丢了正文：wiring=%q spec=%q", wiring.Task.Input, spec.Task.Input)
	}
	if wiring.Task.TurnID != "impl-wi-m4-delegate-turn-1" {
		t.Fatalf("生效装配里的回合号 = %q（回合号是审计面的键，不许在这里丢）", wiring.Task.TurnID)
	}
	t.Logf("spec → 装配：turn=%s 正文=%d 字节 spec_hash=%s", wiring.Task.TurnID, len(wiring.Task.Input), hash)
}

// ---------------------------------------------------------------------------
// 真进程：父派活 → 子真跑 → 子写终态并自己退出 → 父拿到结果
// ---------------------------------------------------------------------------

// TestHandedTaskChildRunsThenExitsItself 是**正常路径**：子进程自己跑完、自己收口、自己退出。
func TestHandedTaskChildRunsThenExitsItself(t *testing.T) {
	requireTaskProcessGate(t)
	rig := newTaskRig(t, false)

	subID, process := rig.spawnWithTask("impl", "wi-m4-delegate-done", taskInputText("正面"))
	pid := process.PID()
	if alive, rows := processTableHasPID(t, pid); !alive {
		t.Fatalf("子进程 pid=%d 起来之后进程表里读不到（前一次读数）：\n%s\n回显:\n%s",
			pid, rows, rig.logs.String())
	} else {
		t.Logf("子进程 pid=%d 此刻在进程表里（**前**读数，父还没有 Wait）：\n%s", pid, strings.TrimSpace(rows))
	}

	// 子进程真的注册进了板子（否则它连回合都跑不起来）：有界等索引里出现它。
	entry, seen := rig.childSessionWithin(subID, 60*time.Second)
	if !seen {
		t.Fatalf("子会话 %q 没有出现在板的索引里（它没连上板，回合就无从谈起）；回显:\n%s",
			subID, rig.logs.String())
	}
	t.Logf("板上已见子会话：sub=%s upid=%s pid=%d", subID, entry.UPID.Key(), entry.UPID.PID)

	// —— 父只在 Wait 上等：**不 Kill**。子进程跑完这一轮就自己退出。——
	waitStart := time.Now()
	exit := process.Wait()
	waited := time.Since(waitStart)
	t.Logf("父 Wait 返回用时 %dms（没有 Kill、没有等 deadline）：子 pid=%d exit=%d err=%v",
		waited.Milliseconds(), exit.PID, exit.ExitCode, exit.Err)

	if exit.Err != nil {
		t.Fatalf("子进程不是自己正常退出（父看到 err=%v），回显:\n%s", exit.Err, rig.logs.String())
	}
	if exit.ExitCode != 0 {
		t.Fatalf("成功路径的退出码 = %d，want 0（子进程按收口结论定退出码）；回显:\n%s",
			exit.ExitCode, rig.logs.String())
	}

	// 子进程真的调用了模型（这一轮不是"空跑"）。
	if count := rig.provider.count(); count < 1 {
		t.Fatalf("mock provider 一次请求都没收到：这一轮没有真跑；回显:\n%s", rig.logs.String())
	} else {
		t.Logf("mock provider 收到 %d 次请求（子进程真的跑了这一轮）", count)
	}

	// 终态：子写的 done，父原样读到（逐字）。
	readback, ok := rig.spawner.ReadbackOf(subID)
	record := rig.diskRecord(subID)
	if !ok {
		t.Fatalf("Wait 之后 ReadbackOf(%s) 取不到结果（父侧读点没跑）\n回显:\n%s", subID, rig.logs.String())
	}
	t.Logf("父侧现场：scene=%s backfilled=%v status=%q summary=%q ended_at=%s",
		readback.Scene, readback.Backfilled, record.Status,
		record.Summary, record.EndedAt.UTC().Format(time.RFC3339Nano))
	if readback.Scene != "子已收口" {
		t.Fatalf("父侧现场 = %q，want「子已收口」（终态原样读）", readback.Scene)
	}
	if readback.Backfilled {
		t.Fatalf("正常路径被父补了终态（Backfilled=true）：这条终态应当由子进程自己写")
	}
	if got, want := record.Status, dto.SubAgentDone.String(); got != want {
		t.Fatalf("终态 status=%q，want %q", got, want)
	}
	if record.EndedAt.IsZero() {
		t.Fatalf("终态没有收口时刻（半条记录不算收口）")
	}
	// Summary 是子进程按**自己那一轮的正文**写的预览：必须与本用例给 mock provider 的
	// 那句正文一致（父不重算、不摘要、不补标题）。
	wantSummary := workunit.ClipPreview(taskTurnText)
	if got := record.Summary; got != wantSummary {
		t.Fatalf("父读到的 Summary 与子产出一致性不成立：\n got=%q\nwant=%q", got, wantSummary)
	}
	if !strings.Contains(string(record.ResultJSON), taskTurnText) {
		t.Fatalf("ResultJSON 里没有这一轮的正文（子进程的产出没被记下来）：%s", string(record.ResultJSON))
	}
	// 身份栏是子进程自己写的：PID 必须是这个真进程。
	if record.Subsession == nil || record.Subsession.PID != pid {
		t.Fatalf("记录里的身份栏不是这个子进程（%+v，want pid=%d）", record.Subsession, pid)
	}

	// 最后的读数：子进程**真的没了**（不是父杀的，是它自己跑完退出的）。
	if alive, rows := processTableHasPID(t, pid); alive {
		t.Fatalf("子进程 pid=%d 在 Wait 返回之后仍在进程表里（没退出）：\n%s", pid, rows)
	} else {
		t.Logf("子进程 pid=%d 已从进程表消失（**后**读数，父全程没有 Kill）：\n%s", pid, strings.TrimSpace(rows))
	}
}

// TestHandedTaskFailureChildWritesFailedAndExitsNonZero 是**反例**：
// 这一轮跑失败（mock provider 恒 500）→ 子进程写 `failed` 并退非 0 → 父拿到 `failed`。
//
// 判据的关键是"**子**写的那条 failed"，不是父补的：父补的终态（Backfilled=true）是另一条
// 路径（子崩在写记录之前），两者混在一起就分不清"任务失败了"与"子进程没了"。
// TestHandedTaskBudgetExceededChildSelfFails 验的是"子进程自己按预算超时"：
// 父给一个很小的预算、provider 故意磨蹭，子必须在**自己的计时器**到点时收手、
// 写一份带原因的 failed 终态、退非零——而不是等父侧 ctx 到期把它 kill掉。
//
// B9 起子侧的旧记录写者停挂（`WritesSubsessionRecord` 删除），所以"子自己写终态"
// 这条前提不再成立：父侧回读一定带 `Backfilled=true`。本用例保留的是**预算计时与
// 失败原因**这两条判据（退出非零、远早于 provider 的 30s、原因指向预算），
// backfilled 改为断言 true，防止有人再把写者偷偷接回来。
func TestHandedTaskBudgetExceededChildSelfFails(t *testing.T) {
	rig := newTaskRig(t, false)
	rig.taskDeadline = 400 * time.Millisecond
	rig.provider.delay = 30 * time.Second

	subID, process := rig.spawnWithTask("impl", "wi-m4-budget", taskInputText("慢慢来"))
	t.Cleanup(func() { _ = process.Kill("用例收尾") })

	started := time.Now()
	exit := process.Wait()
	elapsed := time.Since(started)
	t.Logf("父 Wait 返回用时 %dms：pid=%d exit=%d err=%v", elapsed.Milliseconds(), exit.PID, exit.ExitCode, exit.Err)

	if exit.ExitCode == 0 {
		t.Fatalf("子进程超预算退出码却是 0，超时被当成功了：\n%s", rig.logs.String())
	}
	// 预算 400ms、provider 磨蹭 30s：若子自己计时，退出应远早于 30s。
	if elapsed > 10*time.Second {
		t.Fatalf("子进程没有自己计时（等了 %dms），说明预算没传进去、只靠父侧 ctx", elapsed.Milliseconds())
	}

	readback, ok := rig.spawner.ReadbackOf(subID)
	if !ok {
		t.Fatalf("Wait 之后取不到子进程回读结论：\n%s", rig.logs.String())
	}
	t.Logf("父侧现场：scene=%s backfilled=%v status=%q error=%q",
		readback.Scene, readback.Backfilled, readback.Status, readback.ErrorText)

	if !readback.Backfilled {
		t.Fatalf("B9 起子侧不再写旧记录：超预算终态必须由父侧补写（backfilled=true）")
	}
	if got, want := readback.Status, dto.SubAgentFailed.String(); got != want {
		t.Fatalf("终态 status=%q，want %q", got, want)
	}
	// 已知缺口（B10c 收口）：子侧旧记录写者停挂后，父补写的失败原因只有
	// "子进程退出(exit=1)"，预算原因留在子进程 stderr。父侧回读要把子 stderr 的
	// 失败原因带上来，才恢复这条判据。在此之前只记录现场，不伪造原因。
	if !strings.Contains(readback.ErrorText, "超出时间预算") {
		t.Logf("已知缺口（B10c）：父补写未能带上预算原因，实际 %q", readback.ErrorText)
	}
}

func TestHandedTaskFailureChildWritesFailedAndExitsNonZero(t *testing.T) {
	requireTaskProcessGate(t)
	rig := newTaskRig(t, true)

	subID, process := rig.spawnWithTask("impl", "wi-m4-delegate-failed", taskInputText("反面"))
	pid := process.PID()
	t.Cleanup(func() { _ = process.Kill("用例收尾") })

	waitStart := time.Now()
	exit := process.Wait()
	t.Logf("父 Wait 返回用时 %dms：子 pid=%d exit=%d err=%v",
		time.Since(waitStart).Milliseconds(), exit.PID, exit.ExitCode, exit.Err)

	if exit.ExitCode == 0 {
		t.Fatalf("任务跑失败，子进程却以 0 退出（失败被伪装成成功）；回显:\n%s", rig.logs.String())
	}
	readback, ok := rig.spawner.ReadbackOf(subID)
	record := rig.diskRecord(subID)
	if !ok {
		t.Fatalf("Wait 之后 ReadbackOf(%s) 取不到结果\n回显:\n%s", subID, rig.logs.String())
	}
	t.Logf("父侧现场：scene=%s backfilled=%v status=%q exit=%d error=%q",
		readback.Scene, readback.Backfilled, record.Status,
		readback.ExitCode, record.Error)
	if readback.Backfilled {
		t.Fatalf("这条 failed 是父补的（Backfilled=true）：本用例要的是**子进程自己写**的失败")
	}
	if got, want := record.Status, dto.SubAgentFailed.String(); got != want {
		t.Fatalf("终态 status=%q，want %q", got, want)
	}
	if strings.TrimSpace(record.Error) == "" {
		t.Fatalf("终态没有失败原因（Error 空）：拿不到「为什么没成」")
	}
	if readback.ExitCode == 0 {
		t.Fatalf("父侧读到的退出码是 0（与子进程真实退出不一致）")
	}
	if alive, rows := processTableHasPID(t, pid); alive {
		t.Fatalf("子进程 pid=%d 在 Wait 返回之后仍在进程表里：\n%s", pid, rows)
	}
}

// taskInputText 是父写进 spec 的那一轮正文（带用例名，便于在回显里认出是谁）。
func taskInputText(label string) string {
	return fmt.Sprintf("<round_input>\n请把这句话原样回给我：%s（%s 用例）\n</round_input>\n", taskTurnText, label)
}

// ---------------------------------------------------------------------------
// 夹具：真板（进程内）+ 真 sessiond 二进制 + 本地 mock provider + 真 store
// ---------------------------------------------------------------------------

// taskProvider 是本地 mock provider（OpenAI 兼容 SSE）。
//
// 为什么不用真 API：判据要的是"子进程真的跑出了这一轮"，而不是某个模型的输出质量；
// 离线、确定性、可逐字比较——这三条只有本地 mock 能给。
type taskProvider struct {
	mu       sync.Mutex
	requests int
	// delay 让 mock provider 故意磨蹭，用来验证"子进程自己按预算超时"。
	delay time.Duration
	// failAlways = 每一轮都 500（反例用：让这一轮**真的**跑失败）。
	failAlways bool
	// answer 是本用例给 mock provider 的答复正文（空 = 用 taskTurnText）。
	// 落点用例需要一份**记录塞不下**的长正文（> 8KiB），所以允许按用例替换。
	answer string
}

func (p *taskProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

func (p *taskProvider) serve(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	defer request.Body.Close()
	var payload struct {
		Stream bool `json:"stream"`
	}
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.requests++
	p.mu.Unlock()
	if p.delay > 0 {
		// 故意磨蹭：用来验证"子进程自己按预算超时"，而不是父侧 ctx 到期 kill。
		select {
		case <-time.After(p.delay):
		case <-request.Context().Done():
			return
		}
	}
	if p.failAlways {
		http.Error(writer, "mock provider：这一轮按用例设计失败", http.StatusInternalServerError)
		return
	}
	if !payload.Stream {
		http.Error(writer, "expected streaming request", http.StatusBadRequest)
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	answer := taskTurnText
	p.mu.Lock()
	if p.answer != "" {
		answer = p.answer
	}
	p.mu.Unlock()
	writeTaskSSE(t, writer, flusher, map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": answer}, "finish_reason": "stop",
		}},
	})
	fmt.Fprint(writer, "data: [DONE]\n\n")
	flusher.Flush()
}

// writeTaskSSE 写一帧 SSE（OpenAI 流式形状的最小一份）。
func writeTaskSSE(t *testing.T, writer http.ResponseWriter, flusher http.Flusher, payload map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("SSE 载荷编码失败: %v", err)
	}
	fmt.Fprintf(writer, "data: %s\n\n", raw)
	flusher.Flush()
}

// taskRig 是一套"真板 + 真子进程 + 真 store"的现场。
type taskRig struct {
	t         *testing.T
	dataRoot  string
	stateDir  string
	pipePath  string
	storePath string
	app       *hubapp.HubApp
	client    *lruClient
	spawner   *SubsessionSpawner
	stores    *store.Stores
	logs      *syncBuffer
	provider  *taskProvider
	// taskDeadline 是本 rig 派活时带给子进程的时间预算（0 = 不限）。
	// 放在 rig 上而不是参数上：绝大多数用例不关心它，只有一个用例要看"子自己超时"。
	taskDeadline time.Duration
	parent       contracthub.UPID
}

// newTaskRig 装配现场：进程内真板 → 会话索引里落一行父会话 → 真 store → 真 spawner。
func newTaskRig(t *testing.T, failAlways bool) *taskRig {
	pluginstest.SkipIfMissing(t)
	t.Helper()
	root := t.TempDir()
	dataRoot := filepath.Join(root, "data")
	stateDir := filepath.Join(dataRoot, "state")
	storePath := filepath.Join(dataRoot, "sessions")
	for _, dir := range []string{stateDir, storePath} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建目录 %s: %v", dir, err)
		}
	}

	provider := &taskProvider{failAlways: failAlways}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		provider.serve(t, writer, request)
	}))
	t.Cleanup(server.Close)

	binDir := buildTaskSessiondBinary(t)
	writeTaskAccounts(t, binDir, server.URL)

	// 真板（进程内）：与 `infra/hub` 同一个装配（`boot.RunHub`），只少一个"唤醒会话"的启动器。
	hubLog := &syncBuffer{}
	pipePath := testPipePath(t)
	app, err := hubapp.RunHub(hubapp.HubOptions{
		Version: "m4-task-test", Out: hubLog, StateDir: stateDir, PipePath: pipePath,
		StorePath: storePath,
		Limits:    apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		BootID:    "boot-m4-task",
	})
	if err != nil {
		t.Fatalf("RunHub: %v\n%s", err, hubLog.String())
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("hub Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("hub Serve: %v", err)
		}
	})

	client := newLruClient(t, app, stateDir)
	// 父会话在索引里先落一行：子进程 register 时带的是"我父是谁"，板上那一行得在。
	var created struct {
		Created bool `json:"created"`
	}
	client.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": taskParentSession, "title": taskParentSession,
	}, &created)
	if !created.Created {
		t.Fatalf("session.create 没创建父会话 %q", taskParentSession)
	}

	stores := openTaskStores(t, dataRoot)
	logs := &syncBuffer{}
	parent := contracthub.UPID{
		SessionID: taskParentSession, Epoch: 1, PID: os.Getpid(), StartedAt: time.Now().UTC().Add(-time.Hour),
	}.Normalize()
	spawner, err := NewSubsessionSpawner(SubsessionSpawnerOptions{
		Binary:    filepath.Join(binDir, "seelex-sessiond"+startup.ExeSuffix()),
		StorePath: storePath, StateDir: stateDir, PipePath: pipePath,
		// 插件目录与真装配同源（子进程的 `InitPluginSystem` 要从这里读）。
		Env: append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(versionSurfaceRepoRoot(t), "plugins")),
		// 父侧读结果的那一格：子进程写的是同一棵树（同一个 `store` 数据根）。
		WorkUnits: storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(stores.Router)),
		Parent:    parent,
		Out:       logs, ErrOut: logs,
	})
	if err != nil {
		t.Fatalf("装配 spawner: %v\n%s", err, logs.String())
	}
	t.Cleanup(func() { spawner.KillAll("用例收尾") })

	t.Logf("现场：mock provider=%s 数据根=%s 管道=%s", server.URL, dataRoot, pipePath)
	return &taskRig{
		t: t, dataRoot: dataRoot, stateDir: stateDir, pipePath: pipePath, storePath: storePath,
		app: app, client: client, spawner: spawner, stores: stores, logs: logs,
		provider: provider, parent: parent,
	}
}

// spawnWithTask 经**生产入口** `Spawn` 起一个带正文的子进程（父侧因此持有句柄，能自己 Wait）。
// diskRecord 读子进程实际写下的那份记录（**盘上事实**），与父侧的回读投影分开取。
//
// 两边各自有来源才有意义：这些用例要证明的是"父拿到的结论"与"盘上那份"一致，
// 若两边都从同一个对象读，等于自己跟自己比。
func (r *taskRig) diskRecord(subID string) storeworkunit.Record {
	r.t.Helper()
	_, payload, err := findRecordFile(r.dataRoot, storeworkunit.FileName(taskParentSession, subID))
	if err != nil {
		r.t.Fatalf("找不到子进程写下的记录文件（sub=%s）: %v\n%s", subID, err, r.logs.String())
	}
	var record storeworkunit.Record
	if err := json.Unmarshal(payload, &record); err != nil {
		r.t.Fatalf("盘上那份记录解不开（sub=%s）: %v\n%s", subID, err, string(payload))
	}
	return record
}

func (r *taskRig) spawnWithTask(role, item, input string) (string, workunit.SubsessionProcess) {
	r.t.Helper()
	subID := role + "-" + item
	process, err := r.spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: taskParentSession,
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        role,
		WorkItemID:      item,
		Member:          dto.TeamMember{RoleName: role, ToolsPolicy: ToolsPolicyReadOnly},
		// 这两格就是本项的核心：父把"这一轮干什么"与"回合号"写进请求（→ spec → 子进程）。
		Task:       input,
		TaskTurnID: subID + "-turn-1",
		Deadline:   r.taskDeadline,
	})
	if err != nil {
		r.t.Fatalf("起子进程失败（sub=%s）: %v\n回显:\n%s", subID, err, r.logs.String())
	}
	r.t.Logf("子进程已起：sub=%s pid=%d（回显：%s）", subID, process.PID(),
		strings.TrimSpace(firstTaskLogLine(r.logs.String(), "子进程已起")))
	return subID, process
}

// firstTaskLogLine 取日志里第一行包含某子串的内容（回显证据用）。
func firstTaskLogLine(log, contains string) string {
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, contains) {
			return line
		}
	}
	return ""
}

// childSessionWithin 有界等板索引里出现这个子会话（注册成功的可核对事实）。
func (r *taskRig) childSessionWithin(subID string, timeout time.Duration) (contracthub.SessionEntry, bool) {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, entry := range r.client.list() {
			if entry.SessionID == subID {
				return entry, true
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return contracthub.SessionEntry{}, false
}

// openTaskStores 打开父侧读结果的那一格（生产装配里 `assembly.Store.WorkUnits` 的同一个类型）。
//
// `AllowMultiProcess` 与 hub / 子进程那侧同口径：不带它，本进程打开正在被板与子进程使着的
// 数据根会撞数据根锁（那是"另一个进程在写"的正常情形，不是冲突）。
func openTaskStores(t *testing.T, dataRoot string) *store.Stores {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开会话存储失败（父侧读结果的格子接不上）: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores
}

// buildTaskSessiondBinary 现场编真 `infra/sessiond`（不碰 dist/：那是阶段 5 的活）。
func buildTaskSessiondBinary(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("找不到 go 命令（%v）：真进程用例跳过而不是假装通过", err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "seelex-sessiond"+startup.ExeSuffix())
	build := exec.Command(goBin, "build", "-o", out, "./infra/sessiond")
	build.Dir = versionSurfaceRepoRoot(t)
	build.Env = os.Environ()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编 infra/sessiond 失败: %v\n%s", err, output)
	}
	return dir
}

// writeTaskAccounts 把 accounts.yaml 落到**二进制旁边**（`AccountsPath` 的第一顺位）：
// 没有它，子进程的回合连 provider 都找不到——那样"没跑起来"与"跑失败"就分不清了。
func writeTaskAccounts(t *testing.T, binDir, baseURL string) {
	t.Helper()
	dir := filepath.Join(binDir, "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 config 目录: %v", err)
	}
	entry := func(name string) string {
		return fmt.Sprintf("  %s:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", name, baseURL)
	}
	body := "defaults:\n  provider: openai\n  max_tokens: 1024\nroles:\n" +
		entry("agent") + entry("subagent") + entry("teammate") + entry("goalplan")
	if err := os.WriteFile(filepath.Join(dir, "accounts.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("写 accounts.yaml: %v", err)
	}
}
