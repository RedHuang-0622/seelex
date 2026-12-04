package test

// subsession_turn_progress_test.go — 判据 2（详情：各自在干什么）的**全链路**实测面，
// 以及它今天**没通过**的那一格（wi-m2-verify）。
//
// 与 subsession_progress_probe_test.go 的分工：
//   - 那边量"这条上行通道对不对"（取最新 / 幂等 / 不连坐），发送方是与子进程同形状的探针；
//   - 这边量"帧是谁发的"：子进程 `boot/subsession_progress.go` 的工具活动回调
//     → `host.subsession.progress`。所以必须让子进程真的跑出工具步。
//
// 怎么让子进程跑起来（离线、确定性、不碰真 API）：给两个二进制旁边落一份
// `config/accounts.yaml`（`internal/startup.AccountsPath` 的第一顺位，二进制旁边优先于
// CWD），base_url 指向本用例起的**本地 mock provider**（OpenAI 兼容 SSE，复用同包
// `repro_second_round_engine_released_test.go` 里那份 `scriptedProvider`）；前几轮各返回一次
// `read_file` 工具调用，最后一轮返回一句正文收尾。随后用真驱动发 `turn.on`
// （唯一的下行入口，与人在界面上说话同一条路），子进程收到 `host.deliver` 跑回合。
//
// ## 这一条用例当前的结论：**绿**（缺口已补齐，锚已按设计翻成正向断言）
//
// 实测（本文件就是证据）：子进程真的跑完了 3 个工具步（mock provider 收到 4 次请求 =
// 3 次工具调用 + 1 次收尾），子进程回显里也有 `子进程进度上报点已接：sub=…`——**但板上
// 一帧都没收到**。
//
// 原因在事件源的角色闸，不在 caller：
// `backend/multiagent/subagent/tool_events.go` 的 `Middleware()` 只在
// `dto.SceneScopeFromContext(ctx)` 取到**非空 SceneID 且 Role == dto.RoleSubAgent** 时才
// `Publish` 事件；而 subsession 进程跑的是一个**普通会话回合**（`boot/sessiond_teammate.go`
// 的 `TeammateTurnRunner` 只往 ctx 里放员工主体与插件面），ctx 上没有 subagent 场景作用域
// ⇒ 一次也不 `Publish` ⇒ `SubsessionProgressReporter.Observe` 一次也不被调用。
//
// 所以 `wi-m2-progress-emit` 接的是"子代理节点内的工具调用"，不是"子进程自己的工具调用"。
// 判据 2 要的是后者。两处缺口已补齐：`wi-m2-progress-producer`（subsession 回合放专用 ctx 标记，
// `tool_events.go` 的判据"真作用域**或**标记"，不动 `SceneScope.Role` 语义）与 `wi-m2-parent-block`
// （子进程 register 带 parent 块，帧才归得到父会话名下）。
//
// 于是本用例按当时的约定**翻成正向断言**：帧必须出现、seq 必须严格递增、每一帧都必须归到
// **父会话**名下、父会话索引摘要必须取到 seq 最大的那一帧。历史留档，别再改回去：
// 缺口在时这里写的是"断言 0 帧"的自翻红锚，缺口一修就失败。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// newScriptedProviderServer 起一个本地 mock provider（应答脚本由调用方给）。
//
// 工具名取 `read_file`：`tools_policy=readonly` 下它是必在的读面工具；判据要的是
// "跑出工具步"这件事，不是某个工具的具体行为。
func newScriptedProviderServer(t *testing.T, responses []scriptedResponse) (*scriptedProvider, string) {
	t.Helper()
	provider := &scriptedProvider{responses: responses}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		provider.serve(t, writer, request)
	}))
	t.Cleanup(server.Close)
	return provider, server.URL
}

// writeAccountsBesideBinaries 把 accounts.yaml 落到**二进制旁边**（AccountsPath 第一顺位）。
//
// 这一份文件是"子进程能说话"的唯一前提：没有它，`host.deliver` 进来的回合连 provider
// 都找不到，工具步一个都不会有（那样就分不清"没帧"是缺口还是没跑起来）。
func writeAccountsBesideBinaries(t *testing.T, sessiondBin, baseURL string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(sessiondBin), "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 config 目录失败: %v", err)
	}
	entry := func(name string) string {
		return fmt.Sprintf("  %s:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", name, baseURL)
	}
	body := "defaults:\n  provider: openai\n  max_tokens: 1024\nroles:\n" +
		entry("agent") + entry("subagent") + entry("teammate") + entry("goalplan")
	path := filepath.Join(dir, "accounts.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写 accounts.yaml 失败: %v", err)
	}
	return path
}

// hubProgressFrame 是从板日志里读回来的**一帧真的落过投影的上行**。
type hubProgressFrame struct {
	seq  uint64
	step string
	line string
}

var hubProgressKeyPattern = regexp.MustCompile(`key=([^|]+)\|s(\d+)`)

// hubProgressFramesOf 从板日志里取"真的落过投影"的那些帧（丢弃/重投那两行不算）：
// 板上每落一帧都会写一行 `subsession.progress: session=… key=<sub>|s<seq> … step=<step>`。
func hubProgressFramesOf(logPath, subID string) []hubProgressFrame {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil
	}
	var frames []hubProgressFrame
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, "subsession.progress") || !strings.Contains(line, "step=") {
			continue
		}
		match := hubProgressKeyPattern.FindStringSubmatch(line)
		if match == nil || match[1] != subID {
			continue
		}
		seq, convErr := strconv.ParseUint(match[2], 10, 64)
		if convErr != nil {
			continue
		}
		step := ""
		if index := strings.Index(line, "step="); index >= 0 {
			rest := line[index+len("step="):]
			if space := strings.IndexAny(rest, " \r"); space >= 0 {
				step = rest[:space]
			} else {
				step = rest
			}
		}
		frames = append(frames, hubProgressFrame{seq: seq, step: step, line: strings.TrimSpace(line)})
	}
	return frames
}

// waitProviderRequests 有界等 mock provider 收到至少 want 次请求（= 模型真的跑了 want 轮）。
func waitProviderRequests(t *testing.T, provider *scriptedProvider, want int, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if provider.count() >= want {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return provider.count() >= want
}

// TestSubsessionChildTurnToolStepsReachBoardAsProgress 是判据 2（详情：各自在干什么）的
// 全链路正向断言：子进程真的跑出 3 个工具步，板上的**父会话**名下一帧帧收到进度。
//
// 原身是一条反着的自翻红锚（断言"板上 0 帧"）；缺口补齐后按设计翻正。反面情形改由下面
// 四条各自报错兜住：帧数不足 / seq 不严格递增 / 归属落到别的会话 / 摘要没取到最大 seq。
func TestSubsessionChildTurnToolStepsReachBoardAsProgress(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	// 三个工具步（一轮一个）＋ 第四轮收尾。
	provider, providerURL := newScriptedProviderServer(t, []scriptedResponse{
		{toolName: "read_file", toolArgs: `{"path":"go.mod"}`},
		{toolName: "read_file", toolArgs: `{"path":"AGENTS.md"}`},
		{toolName: "read_file", toolArgs: `{"path":"README.md"}`},
		{text: "三步跑完了"},
	})

	hubBin, sessiondBin := buildProcessBinaries(t)
	accountsPath := writeAccountsBesideBinaries(t, sessiondBin, providerURL)
	t.Logf("mock provider = %s；accounts.yaml = %s", providerURL, accountsPath)

	rig := newProcessRig(t, hubBin)
	parent := startHostProcess(t, rig, sessiondBin, "sess-turn-parent", nil, nil)
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), "m2-turn-progress")
	parentEntry, ok := sessionEntryWithin(t, driver, parent.sessionID, 30*time.Second, nil)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有父会话 %q", parent.sessionID)
	}
	parentUPID := parentEntry.UPID
	if parentUPID.IsZero() {
		t.Fatalf("父会话 %q 的 UPID 是零值", parent.sessionID)
	}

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
		Parent:  parentUPID,
		Reports: reports,
	})
	if err != nil {
		t.Fatalf("装配 spawner 失败: %v", err)
	}
	t.Cleanup(func() { spawner.KillAll("判据 2 全链路收尾") })

	params := validSpawnParams(t, parent.sessionID, "impl", "wi-m2-verify-turn", parentUPID.Key())
	if err := params.Validate(); err != nil {
		t.Fatalf("spawn 参数不合法: %v", err)
	}
	spawned, spawnErr := spawner.SpawnCommand(context.Background(), params)
	if spawnErr != nil {
		t.Fatalf("SpawnCommand 失败: %v\n回显:\n%s", spawnErr, logs.String())
	}
	if _, listed := sessionEntryWithin(t, driver, params.SubSessionID, 90*time.Second,
		func(entry contracthub.SessionEntry) bool { return entry.UPID.PID == spawned.PID }); !listed {
		t.Fatalf("子会话 %q 没有以自己身份注册进板；回显:\n%s",
			params.SubSessionID, strings.TrimSpace(tail(logs.String(), 2000)))
	}

	// —— 真驱动投一次回合（与人在界面上说话同一条下行入口）——
	if _, turnErr := driver.call(contracthub.MethodTurnOn, map[string]any{
		"session_id":    params.SubSessionID,
		"client_msg_id": "m2-turn-progress-1",
		"input":         map[string]any{"text": "跑三个读面工具步，然后把结果说一句"},
	}); turnErr != nil {
		t.Fatalf("turn.on 失败: %v", turnErr)
	}

	// 前置（判据 2 能不能读成结论，全靠这一条）：回合**真的**跑起了 3 个工具步。
	// 判据是 mock provider 收到的请求数：3 次工具调用 + 1 次收尾 = 4 轮。
	if !waitProviderRequests(t, provider, 4, 120*time.Second) {
		t.Fatalf("回合没有跑出 3 个工具步（mock provider 只收到 %d 次请求）；子进程回显末段:\n%s",
			provider.count(), tail(logs.String(), 3000))
	}
	// 给上行留一拍（真有帧的话，子→板是一次同步调用，落盘在毫秒级）。
	time.Sleep(3 * time.Second)

	hubLogPath := filepath.Join(rig.dataRoot, "hub.log")
	frames := hubProgressFramesOf(hubLogPath, params.SubSessionID)
	t.Logf("判据 2 实测：子进程 %s 跑出 3 个工具步（mock provider 收到 %d 次请求，"+
		"工具=read_file×3）；板上收到的进度帧数 = %d", params.SubSessionID, provider.count(), len(frames))
	if attachLine := firstLineContaining(logs.String(), "子进程进度上报点已接"); attachLine != "" {
		t.Logf("判据 2 实测：子进程自己的回显 = %s", strings.TrimSpace(attachLine))
	}
	if progressFail := firstLineContaining(logs.String(), "host.subsession.progress 上报失败"); progressFail != "" {
		t.Logf("判据 2 实测：子进程上报失败原文 = %s", strings.TrimSpace(progressFail))
	}

	// —— 判据 2 正向断言：帧要出现、seq 严格递增、每帧归父会话、摘要取最大 seq ——
	// 只卡下限不卡具体帧数：一步几帧是实现自由度（当前每步两帧：起手 + 终态），
	// 但"一帧都没有"绝不合格。
	const wantMinFrames = 3
	if len(frames) < wantMinFrames {
		t.Fatalf("板上只收到 %d 帧子进程进度（要求 ≥%d：3 个工具步至少各一帧）——"+
			"生产者缺口或归属缺口又回来了（查 backend/multiagent/subagent/tool_events.go 的判据、"+
			"boot/sessiond.go 的 parent 块、application/hub/server/hostlink.go 的 hostOrigin）。"+
			"子进程回显末段:\n%s",
			len(frames), wantMinFrames, tail(logs.String(), 2000))
	}
	lastSeq := uint64(0)
	for _, frame := range frames {
		if frame.seq <= lastSeq {
			t.Fatalf("进度 seq 没有严格递增：上一帧 seq=%d，这一帧 seq=%d（原文 %s）",
				lastSeq, frame.seq, frame.line)
		}
		lastSeq = frame.seq
		// 归错会话比没帧更坏：那会让"谁在干什么"落到别人头上，而板子看起来一切正常。
		if !strings.Contains(frame.line, "session="+parent.sessionID) {
			t.Fatalf("进度帧没有归到父会话 %q 名下（归属错了）：%s", parent.sessionID, frame.line)
		}
	}
	t.Logf("判据 2 实测（绿）：板上收到 %d 帧，seq=%d..%d，全部归到父会话 %s",
		len(frames), frames[0].seq, lastSeq, parent.sessionID)

	// 详情这一格：父会话索引摘要必须**取到 seq 最大那一帧**（不是先到的那帧）。
	summaryEntry, summaryOK := sessionEntryWithin(t, driver, parent.sessionID, 30*time.Second,
		func(entry contracthub.SessionEntry) bool {
			for _, summary := range entry.Subsessions {
				if summary.SubID == params.SubSessionID && summary.Seq == lastSeq {
					return true
				}
			}
			return false
		})
	if !summaryOK {
		projected := make([]string, 0, len(summaryEntry.Subsessions))
		for _, summary := range summaryEntry.Subsessions {
			projected = append(projected, fmt.Sprintf("{sub_id=%s seq=%d state=%s}",
				summary.SubID, summary.Seq, summary.State))
		}
		t.Fatalf("父会话 %q 的 subsessions 摘要没有取到 seq=%d（当前投影=[%s]）——进度投影没跟上最新一帧",
			parent.sessionID, lastSeq, strings.Join(projected, " "))
	}
	for _, summary := range summaryEntry.Subsessions {
		if summary.SubID == params.SubSessionID {
			t.Logf("判据 2 实测（绿）：父会话摘要={sub_id=%s seq=%d state=%s}",
				summary.SubID, summary.Seq, summary.State)
		}
	}

	// 收尾：真收尸（用例不留进程），exited 照常上报。
	if shutdownErr := spawner.Shutdown("判据 2 全链路收尾", 20*time.Second); shutdownErr != nil {
		t.Fatalf("Shutdown 失败: %v\n回显:\n%s", shutdownErr, logs.String())
	}
	childInstance := processInstance{pid: spawned.PID, marker: "--session-id=" + params.SubSessionID}
	if gone, elapsed, survivor := childInstance.goneWithin(t, 5*time.Second); !gone {
		t.Fatalf("Shutdown 之后 5s 内子进程 pid=%d 仍在进程表里（等了 %s，命令行=%q）",
			spawned.PID, elapsed, survivor.CommandLine)
	}
}
