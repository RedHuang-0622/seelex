package test

// dot_im_demo_manual_test.go —— Dot-IM 工作台的**真机演示场景**（手工触发，默认跳过）。
//
// 触发：SEELEX_DOT_IM_DEMO=1 go test ./test/ -run TestDotIMWorkbenchDemo -count=1 -v -timeout 30m
//
// 场景（与 dot_e2e_manual_test.go 同一套基建，复用假平台/产物构建/日志助手）：
//
//	构建四产物（hub / sessiond / seelex-im / seelex_gui）
//	  → in-process 假 Telegram + **演示壳页面**（http://127.0.0.1:8635/：
//	    Telegram 风格聊天页，轮询真实出站、输入框注入真实入站）
//	  → 真 hub（state/store 全在 %TEMP%/seelex-dot-im-demo，全新数据根）
//	  → 探针建两个 Dot（atlas=ops 项目绑定 chat 42 并启动 master；scout 未分组未绑定，
//	    供 GUI 分组列表的视觉）
//	  → 真 seelex-im 进程轮询假平台；真 seelex_gui 进程打开工作台窗口
//	  → **阻塞等哨兵文件**（人工截图期间保持现场）：%TEMP%/seelex-dot-im-demo/demo.stop
//	    出现后按 E2E 同款级联收尾（board.shutdown + 杀子进程）。
//
// 凭据纪律：不打印 config/accounts.yaml 内容；模型回合用本机既有账号配置（进程自己
// 读取，与正常产品运行同一通道）。演示产物/数据全部落在 TEMP 的 scratch 目录，
// 不触碰 dist/seelex-gui-dev 与仓库内 .seelex。
//
// 演示产物二进制与 URL 固定在 %TEMP%/seelex-dot-im-demo（go build -o 直接覆盖，
// 无 clean、无用户数据）。demo.stop 若已存在会在启动时显式失败提醒删除（那是
// 上一次演示自己的哨兵残留，不含任何用户数据）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/localhub"
)

const (
	demoToken        = "demo-token"
	demoChatID       = "42"
	demoViewerPort   = 8635
	demoStopInterval = time.Second
)

// demoTranscript 是演示壳的**有序聊天记录**（出站由 sendMessage 包装器记，入站由
// 注入端点记；/demo/view 按序下发，页面只搬运）。
type demoTranscript struct {
	mu        sync.Mutex
	entries   []map[string]any
	updateID  int
	messageID int
}

func (t *demoTranscript) addOut(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries = append(t.entries, map[string]any{"dir": "out", "text": text, "at": time.Now().Format("15:04:05")})
}

func (t *demoTranscript) addIn(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.updateID++
	t.messageID++
	t.entries = append(t.entries, map[string]any{"dir": "in", "text": text, "at": time.Now().Format("15:04:05")})
}

func (t *demoTranscript) inject() (updateID, messageID int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.updateID++
	t.messageID++
	return t.updateID, t.messageID
}

func (t *demoTranscript) view() []map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]map[string]any, len(t.entries))
	copy(out, t.entries)
	return out
}

func TestDotIMWorkbenchDemo(t *testing.T) {
	if os.Getenv("SEELEX_DOT_IM_DEMO") == "" {
		t.Skip("工作台演示场景：设 SEELEX_DOT_IM_DEMO=1 触发（构建四产物、起真 hub/im/gui、演示壳页面）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	base := filepath.Join(os.TempDir(), "seelex-dot-im-demo")
	stopFile := filepath.Join(base, "demo.stop")
	if _, err := os.Stat(stopFile); err == nil {
		t.Fatalf("哨兵 %s 已存在（上一次演示残留；删除它即可重跑——内容只是空哨兵文件，无用户数据）", stopFile)
	}
	// 每次演示一个独立的数据根（run-<时间戳>）：Dot 注册表/会话持久化在数据根里，
	// 复用会让 dot.create 撞重名。目录只增不清（TEMP scratch，无用户数据），重跑
	// 天然幂等——这里绝不删除任何既有目录。
	runDir := filepath.Join(base, "run-"+time.Now().Format("20060102-150405"))
	stateDir := filepath.Join(runDir, "state")
	storePath := filepath.Join(runDir, "sessions")
	for _, dir := range []string{
		filepath.Join(base, "bin"),
		stateDir,
		storePath,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// ── 1. 构建四产物（hub / sessiond / im / gui；-o 覆盖，无 clean）──
	hubBin, sessiondBin, imBin := buildDotE2EBinaries(t, filepath.Join(base, "bin"))
	guiBin := buildDemoGUIBinary(t, filepath.Join(base, "bin"))

	// ── 2. 假 Telegram + 演示壳（聊天页 / 注入 / 记录）────────────────
	updates := &telegramQueue{updates: make([]map[string]any, 0, 4)}
	sent := &telegramSent{}
	requests := &telegramRequests{}
	transcript := &demoTranscript{}
	share := http.NewServeMux()
	share.HandleFunc("/bot"+demoToken+"/sendMessage", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		transcript.addOut(r.Form.Get("text"))
		telegramHandler(updates, sent, demoToken, requests).ServeHTTP(w, r)
	})
	share.Handle("/bot"+demoToken+"/", telegramHandler(updates, sent, demoToken, requests))
	share.HandleFunc("/demo/view", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(transcript.view())
	})
	share.HandleFunc("/demo/inject", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		text := strings.TrimSpace(r.Form.Get("text"))
		if text == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
			return
		}
		transcript.addIn(text)
		updateID, messageID := transcript.inject()
		updates.push(map[string]any{
			"update_id": updateID,
			"message": map[string]any{
				"message_id": messageID, "date": 1700000000 + int64(messageID),
				"text": text,
				"chat": map[string]any{"id": 42, "title": "值班群"},
				"from": map[string]any{"id": 7, "first_name": "e2e", "username": "e2e"},
			},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	share.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(demoViewerHTML()))
	})
	viewerAddr := net.JoinHostPort("127.0.0.1", fmt.Sprint(demoViewerPort))
	viewer := httptest.NewUnstartedServer(share)
	viewer.Listener, _ = net.Listen("tcp", viewerAddr)
	viewer.Start()
	defer viewer.Close()
	viewerURL := "http://" + viewerAddr + "/"

	// ── 3. im 驱动凭据配置（指向假平台）─────────────────────────────
	imConfigPath := filepath.Join(base, "im.yaml")
	writeE2EFile(t, imConfigPath, fmt.Sprintf(`platforms:
  telegram:
    token: %q
    allowed_users: ["7"]
    api_base: "http://%s"
`, demoToken, viewerAddr))

	// ── 4. 真 hub ───────────────────────────────────────────────────
	hubCmd := exec.CommandContext(ctx, hubBin, "-state-dir", stateDir, "-store-path", storePath)
	hubCmd.Dir = repoRootForE2E(t)
	hubCmd.Env = append(os.Environ(),
		"SEELEX_HUB_STATE_DIR="+stateDir,
		"SEELEX_SESSIOND_BIN="+sessiondBin,
	)
	hubOut, hubDump := lineBuffer(t, "hub")
	hubCmd.Stdout, hubCmd.Stderr = hubOut, hubOut
	if err := hubCmd.Start(); err != nil {
		t.Fatalf("起 hub: %v", err)
	}
	defer func() { _ = hubCmd.Process.Kill(); _, _ = hubCmd.Process.Wait() }()

	var endpoint localhub.HubEndpoint
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if e, err := localhub.ReadHubEndpoint(stateDir); err == nil {
			endpoint = e
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if endpoint.Pipe == "" {
		t.Fatalf("hub endpoint 未就绪；hub 日志：\n%s", hubDump())
	}

	// ── 5. 探针：两个 Dot（分组视觉）+ 绑定启动 ─────────────────────
	probe, err := frontendapp.DialDriver(ctx, frontendapp.DriverDialOptions{
		StateDir: stateDir, PipePath: endpoint.Pipe,
		DriverID: "seelex-dot-demo", Kind: "debug", BuildID: "demo",
	})
	if err != nil {
		t.Fatalf("探针连板失败：%v\nhub 日志：\n%s", err, hubDump())
	}
	defer func() { _ = probe.Close() }()

	atlas, err := probe.DotCreate(ctx, dto.DotSpec{Name: "atlas", Plugin: "default"}, "ops")
	if err != nil {
		t.Fatalf("dot.create atlas: %v", err)
	}
	if _, err := probe.DotCreate(ctx, dto.DotSpec{Name: "scout", Plugin: ""}, ""); err != nil {
		t.Fatalf("dot.create scout: %v", err)
	}
	if _, err := probe.DotBindChannel(ctx, atlas.ID, dto.DotChannel{Platform: "telegram", ChatID: demoChatID, Title: "值班群"}); err != nil {
		t.Fatalf("dot.bind: %v", err)
	}
	started, err := probe.DotStart(ctx, atlas.ID)
	if err != nil {
		t.Fatalf("dot.start: %v\nhub 日志：\n%s", err, hubDump())
	}
	masterSessionID := started.MasterSessionRef.SessionID

	waitFor(t, 90*time.Second, "master 宿主注册（pinned）", func() bool {
		listed, err := probe.ListSessions(ctx)
		if err != nil {
			return false
		}
		for _, session := range listed {
			if session.SessionID != masterSessionID {
				continue
			}
			if session.State != string(contracthub.SessionStateActive) {
				return false
			}
			for _, reason := range session.BusyReasons {
				if reason == string(contracthub.BusyReasonUserPinned) {
					return true
				}
			}
		}
		return false
	})

	// ── 6. 真 seelex-im 进程 ────────────────────────────────────────
	imCmd := exec.CommandContext(ctx, imBin,
		"-topology=split", "-frontend=im", "-im-config="+imConfigPath,
		"-store", storePath)
	imCmd.Dir = repoRootForE2E(t)
	imCmd.Env = append(os.Environ(), "SEELEX_HUB_STATE_DIR="+stateDir)
	imOut, _ := lineBuffer(t, "im")
	imCmd.Stdout, imCmd.Stderr = imOut, imOut
	if err := imCmd.Start(); err != nil {
		t.Fatalf("起 seelex-im: %v", err)
	}
	defer func() { _ = imCmd.Process.Kill(); _, _ = imCmd.Process.Wait() }()
	waitFor(t, 60*time.Second, "seelex-im 上线（开始轮询 getUpdates）", func() bool {
		for _, path := range requests.all() {
			if strings.Contains(path, "/getUpdates") {
				return true
			}
		}
		return false
	})

	// ── 7. 真 seelex_gui 进程（工作台窗口）─────────────────────────
	guiCmd := exec.CommandContext(ctx, guiBin,
		"-topology=split", "-frontend=gui", "-store", storePath)
	guiCmd.Dir = repoRootForE2E(t)
	guiCmd.Env = append(os.Environ(), "SEELEX_HUB_STATE_DIR="+stateDir)
	guiOut, guiDump := lineBuffer(t, "gui")
	guiCmd.Stdout, guiCmd.Stderr = guiOut, guiOut
	if err := guiCmd.Start(); err != nil {
		t.Fatalf("起 seelex_gui: %v\nGUI 日志：\n%s", err, guiDump())
	}
	defer func() { _ = guiCmd.Process.Kill(); _, _ = guiCmd.Process.Wait() }()

	// ── 8. 保持现场，等哨兵 ────────────────────────────────────────
	t.Logf("DEMO READY  演示壳页面：%s", viewerURL)
	t.Logf("DEMO READY  master 会话：%s", masterSessionID)
	t.Logf("DEMO READY  在聊天页输入即注入平台消息；截图完成后放哨兵文件收尾：")
	t.Logf("DEMO READY  %s", stopFile)
	for {
		select {
		case <-ctx.Done():
			t.Logf("演示上下文到期，开始收尾")
			demoShutdown(t, probe)
			return
		default:
		}
		if _, err := os.Stat(stopFile); err == nil {
			t.Logf("哨兵出现，开始收尾")
			break
		}
		time.Sleep(demoStopInterval)
	}
	demoShutdown(t, probe)
}

// demoShutdown 与 E2E 同款级联：board.shutdown 收宿主（sessiond 是 hub 拉起的孤儿，
// 不收口会锁住临时目录），hub/im/gui 由 defer 杀。
func demoShutdown(t *testing.T, probe *hubclient.Client) {
	t.Helper()
	if _, err := probe.Shutdown(context.Background(), portShutdownDrain()); err != nil {
		t.Logf("board.shutdown（清理）：%v", err)
	}
}

// buildDemoGUIBinary 构建 GUI 产物（-tags "gui,desktop,production"；-o 覆盖到演示
// scratch 目录，绝不写 dist/seelex-gui-dev）。
func buildDemoGUIBinary(t *testing.T, binDir string) string {
	t.Helper()
	root := repoRootForE2E(t)
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	out := filepath.Join(binDir, "seelex_gui"+ext)
	cmd := exec.Command("go", "build", "-tags", "gui,desktop,production", "-o", out, "./infra/gui")
	cmd.Dir = root
	outText, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build ./infra/gui: %v\n%s", err, outText)
	}
	return out
}

// demoViewerHTML 是演示壳的聊天页（Telegram 风格暗色壳）：轮询 /demo/view 渲染
// 真实出站（左）与注入的入站（右），输入框 POST /demo/inject。纯静态内联页，
// 只搬运 transcript，不做任何状态机。
func demoViewerHTML() string {
	return `<!doctype html>
<html lang="zh">
<head>
<meta charset="utf-8">
<title>Seelex Dot-IM 演示 · 假 Telegram（值班群 42）</title>
<style>
  :root { color-scheme: dark; }
  body { margin: 0; font: 14px/1.5 "Segoe UI", system-ui, sans-serif; background: #0e1621; color: #e9edf2; display: flex; flex-direction: column; height: 100vh; }
  header { padding: 10px 16px; background: #17212b; border-bottom: 1px solid #101921; }
  header b { font-size: 15px; }
  header span { color: #7d8e9e; font-size: 12px; margin-left: 8px; }
  #chat { flex: 1; overflow-y: auto; padding: 14px 18px; display: flex; flex-direction: column; gap: 6px; }
  .msg { max-width: 72%; padding: 8px 12px; border-radius: 12px; white-space: pre-wrap; word-break: break-word; box-shadow: 0 1px 1px rgba(0,0,0,.25); }
  .msg time { display: block; font-size: 10px; color: #7d8e9e; text-align: right; margin-top: 2px; }
  .out { align-self: flex-start; background: #182533; }
  .in { align-self: flex-end; background: #2b5278; }
  .muted { align-self: center; color: #7d8e9e; font-size: 12px; }
  form { display: flex; gap: 8px; padding: 10px 14px; background: #17212b; border-top: 1px solid #101921; }
  input { flex: 1; background: #242f3d; border: 1px solid #101921; border-radius: 8px; color: #e9edf2; padding: 9px 12px; font: inherit; }
  button { background: #2b5278; border: 0; border-radius: 8px; color: #fff; padding: 9px 18px; font: inherit; cursor: pointer; }
  button:hover { background: #33608d; }
</style>
</head>
<body>
<header><b>值班群（chat 42）</b><span>Seelex Dot-IM 演示 · 假 Telegram：气泡 = seelex-im 驱动的真实出站；右侧蓝 = 你注入的入站</span></header>
<div id="chat"><div class="muted">（演示壳就绪——在下方输入即可向 masteragent 发消息）</div></div>
<form id="f"><input id="t" autocomplete="off" placeholder="输入消息，回车发送…"><button type="submit">发送</button></form>
<script>
  const chat = document.getElementById("chat");
  function esc(v) { return String(v ?? "").replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll(">","&gt;"); }
  async function render() {
    try {
      const res = await fetch("/demo/view");
      const items = await res.json();
      chat.innerHTML = items.length ? items.map(it =>
        '<div class="msg ' + (it.dir === "in" ? "in" : "out") + '">' + esc(it.text) + '<time>' + esc(it.at) + '</time></div>'
      ).join("") : '<div class="muted">（暂无消息——在下方输入即可向 masteragent 发消息）</div>';
      chat.scrollTop = chat.scrollHeight;
    } catch (e) { /* 演示壳：轮询失败下一轮重试 */ }
  }
  document.getElementById("f").addEventListener("submit", async ev => {
    ev.preventDefault();
    const input = document.getElementById("t");
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    await fetch("/demo/inject", { method: "POST", body: new URLSearchParams({ text }) });
    render();
  });
  render();
  setInterval(render, 700);
</script>
</body>
</html>`
}
