package test

// dot_e2e_manual_test.go —— Dot-IM 的**真机端到端自测**（手工触发，默认跳过）。
//
// 触发：SEELEX_DOT_E2E=1 go test ./test/ -run TestDotIMEndToEndManual -count=1 -timeout 420s
//
// 它把整条链当真进程跑起来（不是 harness 桩）：
//
//	go build 三产物（hub / sessiond / seelex-im，-tags im）
//	  → in-process 假 Telegram（getUpdates 队列 + sendMessage 落日志）
//	  → 起真 hub（-state-dir/-store-path 全部临时目录；SEELEX_HUB_STATE_DIR 隔离）
//	  → 探针驱动（真管道拨号）做 dot.create/bind/start（管理面）
//	  → launcher 按 master 会话反查 Dot 注册表生成 master spec（C-5）
//	  → 真宿主注册（pinned 自报，C-3）→ 真回合（真实账号配置的模型）
//	  → 真 seelex-im 进程轮询假平台 → corr 去重 → turn.on → 摘要回推平台
//	  → dot.list 富化读数（MasterState：任务运行看板）断言
//
// 凭据纪律：本测试不打印 config/accounts.yaml 的任何内容；模型回合用的是
// 本机既有账号配置（真实调用，消耗一次极短回合的额度）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/localhub"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

func TestDotIMEndToEndManual(t *testing.T) {
	if os.Getenv("SEELEX_DOT_E2E") == "" {
		t.Skip("真机端到端自测：设 SEELEX_DOT_E2E=1 触发（会构建产物、起真 hub/sessiond/im、真实模型回合）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	var hubLogDump, imLogDump func() string
	var sent *telegramSent
	var requests *telegramRequests
	// 任何红点都把 im/hub 日志与平台出站带出来（waitFor 超时不会自带现场）。
	defer func() {
		if !t.Failed() {
			return
		}
		if hubLogDump != nil {
			t.Logf("hub 日志尾： %s", hubLogDump())
		}
		if imLogDump != nil {
			t.Logf("im 日志尾： %s", imLogDump())
		}
		if sent != nil {
			t.Logf("平台出站：%+v", sent.all())
		}
		if requests != nil {
			t.Logf("假平台收到的调用：%v", requests.all())
		}
	}()

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(base, "bin")
	stateDir := filepath.Join(base, "state")
	storePath := filepath.Join(base, "sessions")
	for _, dir := range []string{binDir, stateDir, storePath} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// ── 1. 构建三产物 ────────────────────────────────────────────────
	hubBin, sessiondBin, imBin := buildDotE2EBinaries(t, binDir)

	// ── 2. 假 Telegram（in-process，但端口给真进程用）────────────────
	updates := &telegramQueue{updates: make([]map[string]any, 0, 4)}
	sent = &telegramSent{}
	requests = &telegramRequests{}
	fakeTG := httptest.NewServer(telegramHandler(updates, sent, "e2e-token", requests))
	defer fakeTG.Close()

	// ── 3. im 驱动凭据配置 ───────────────────────────────────────────
	imConfigPath := filepath.Join(base, "im.yaml")
	writeE2EFile(t, imConfigPath, fmt.Sprintf(`platforms:
  telegram:
    token: "e2e-token"
    allowed_users: ["7"]
    api_base: "%s"
`, fakeTG.URL))

	// ── 4. 起真 hub ─────────────────────────────────────────────────
	hubCmd := exec.CommandContext(ctx, hubBin,
		"-state-dir", stateDir, "-store-path", storePath)
	hubCmd.Dir = repoRootForE2E(t)
	hubCmd.Env = append(os.Environ(),
		"SEELEX_HUB_STATE_DIR="+stateDir,
		"SEELEX_SESSIOND_BIN="+sessiondBin,
	)
	hubOut, hubOutCleanup := lineBuffer(t, "hub")
	hubLogDump = hubOutCleanup
	hubCmd.Stdout, hubCmd.Stderr = hubOut, hubOut
	if err := hubCmd.Start(); err != nil {
		t.Fatalf("起 hub: %v", err)
	}
	defer func() {
		_ = hubCmd.Process.Kill()
		_, _ = hubCmd.Process.Wait()
	}()

	// endpoint 就绪（发现文件出现且可校验）。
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
		t.Fatalf("hub endpoint 未就绪；hub 日志：\n%s", hubOutCleanup())
	}

	// ── 5. 探针驱动（真管道）：管理面 dot.create/bind/start ─────────
	probe, err := frontendapp.DialDriver(ctx, frontendapp.DriverDialOptions{
		StateDir: stateDir, PipePath: endpoint.Pipe,
		DriverID: "seelex-dot-e2e", Kind: "debug", BuildID: "e2e",
	})
	if err != nil {
		t.Fatalf("探针连板失败：%v\nhub 日志：\n%s", err, hubOutCleanup())
	}
	defer func() { _ = probe.Close() }()

	view, err := probe.DotCreate(ctx, dto.DotSpec{Name: "atlas", Plugin: "default"}, "")
	if err != nil {
		t.Fatalf("dot.create: %v", err)
	}
	if _, err := probe.DotBindChannel(ctx, view.ID, dto.DotChannel{Platform: "telegram", ChatID: "42", Title: "值班群"}); err != nil {
		t.Fatalf("dot.bind: %v", err)
	}
	started, err := probe.DotStart(ctx, view.ID)
	if err != nil {
		t.Fatalf("dot.start（唤醒 master）：%v\nhub 日志：\n%s", err, hubOutCleanup())
	}
	if started.Status != dto.DotStatusBound || started.MasterSessionRef == nil {
		t.Fatalf("start 后投影不符：%+v", started)
	}
	masterSessionID := started.MasterSessionRef.SessionID

	// master 宿主注册 + pinned 自报（C-3 的真机证据）。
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
	// im 产物把自己的日志写 <数据根>/logs/tui-frontend-<日>.log（infra/tui 的
	// 日志纪律：绝不退回 stderr）——诊断面直接读文件，stdout 收进内存兜底。
	imOut, imOutCleanup := lineBuffer(t, "im")
	imCmd.Stdout, imCmd.Stderr = imOut, imOut
	imLogDump = func() string {
		text := ""
		data, err := os.ReadFile(filepath.Join(base, "logs", "tui-frontend-"+time.Now().Format("20060102")+".log"))
		if err == nil {
			text = string(data)
			if len(text) > 6000 {
				text = text[len(text)-6000:]
			}
		}
		if tail := imOutCleanup(); strings.TrimSpace(tail) != "" {
			text = text + "\n--- stdout/stderr 尾 ---\n" + tail
		}
		return text
	}
	if err := imCmd.Start(); err != nil {
		t.Fatalf("起 seelex-im: %v", err)
	}
	defer func() {
		_ = imCmd.Process.Kill()
		_, _ = imCmd.Process.Wait()
	}()
	// im 上线判据 = 它真的开始轮询平台（假平台收到 getUpdates）。
	// 不看 im 产物日志的装配行：端口全在时 readiness report 是空集（静默是正常）。
	waitFor(t, 60*time.Second, "seelex-im 上线（开始轮询 getUpdates）", func() bool {
		for _, path := range requests.all() {
			if strings.Contains(path, "/getUpdates") {
				return true
			}
		}
		return false
	})

	// ── 7. 注入一条平台消息 → 真 master 回合 → 审批卡/回复回推平台 ──
	updates.push(map[string]any{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 1001, "date": 1700000000,
			"text": "请先运行一句 bash 查看当前目录，然后用一句话总结你会怎么管理这个项目。",
			"chat": map[string]any{"id": 42, "title": "值班群"},
			"from": map[string]any{"id": 7, "first_name": "e2e", "username": "e2e"},
		},
	})
	// 等 IM 出现审批卡或完成段（模型自主决定是否需要拍板——两条路都是链路证据）。
	waitFor(t, 180*time.Second, "IM 收到审批卡或 master 回复", func() bool {
		texts := sent.texts()
		return len(texts) >= 2 // ack + （审批卡 | 完成段）
	})
	// 审批卡在 IM 上 → **循环拍板拒绝**（R-D5 真机证据）：模型被拒后可能重试 bash
	// 再弹新卡（真机实测出现过——单次拍板会把回合留在第二张卡上等死），每张新卡都
	// 回「3」，直到回合走到终态。update/message id 递增：corr 幂等键是平台消息 id，
	// 重发必须用新 id，否则会被驱动侧账本当重放吞掉。
	stopAnswering := make(chan struct{})
	defer close(stopAnswering)
	answeredCards := 0
	nextUpdateID, nextMessageID := 2, 1002
	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopAnswering:
				return
			case <-ticker.C:
				cards := 0
				for _, item := range sent.all() {
					cards += strings.Count(item.Text, "需要你拍板")
				}
				for answeredCards < cards {
					updates.push(map[string]any{
						"update_id": nextUpdateID,
						"message": map[string]any{
							"message_id": nextMessageID, "date": 1700000000 + int64(nextMessageID-1000),
							"text": "3",
							"chat": map[string]any{"id": 42, "title": "值班群"},
							"from": map[string]any{"id": 7, "first_name": "e2e", "username": "e2e"},
						},
					})
					answeredCards++
					nextUpdateID++
					nextMessageID++
				}
			}
		}
	}()
	if sent.containsAny("需要你拍板") {
		waitFor(t, 180*time.Second, "审批裁决后的回合收口", func() bool {
			// ack(卡) + 裁决回执 + 完成段 ≥ 4；或有明确的"已提交"。
			return len(sent.all()) >= 4 && sent.containsAny("已提交")
		})
	}
	waitFor(t, 180*time.Second, "回合终态（turn.completed/failed → 平台收尾段）", func() bool {
		for _, item := range sent.all() {
			if strings.Contains(item.Text, "回合已完成") || strings.Contains(item.Text, "回合失败") {
				return true
			}
		}
		return false
	})

	// corr 幂等：同一条 update 重放 → 不再产生新的回合 ack。
	before := len(sent.all())
	updates.push(map[string]any{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 1001, "date": 1700000000,
			"text": "请先运行一句 bash 查看当前目录，然后用一句话总结你会怎么管理这个项目。",
			"chat": map[string]any{"id": 42, "title": "值班群"},
			"from": map[string]any{"id": 7, "first_name": "e2e", "username": "e2e"},
		},
	})
	time.Sleep(3 * time.Second)
	if len(sent.all()) > before+1 {
		t.Fatalf("重放去重失败：出站从 %d 涨到 %d：%+v", before, len(sent.all()), sent.all())
	}

	// 收尾级联（真实常驻铁律的逆操作）：board.shutdown 收宿主——sessiond 是
	// hub 拉起的孤儿进程，hub 被杀它也不会退；不收口会锁住临时目录。
	if _, err := probe.Shutdown(ctx, portShutdownDrain()); err != nil {
		t.Logf("board.shutdown（清理）：%v", err)
	}

	// ── 8. 任务运行看板读数（MasterState 富化）──────────────────────
	dots, _, err := probe.ListDots(ctx)
	if err != nil {
		t.Fatalf("dot.list: %v", err)
	}
	var bound *dto.DotView
	for index := range dots {
		if dots[index].ID == view.ID {
			bound = &dots[index]
		}
	}
	if bound == nil || bound.MasterState == nil {
		t.Fatalf("dot.list 缺 MasterState 富化：%+v", dots)
	}
	if bound.MasterState.Missing || bound.MasterState.State == "" {
		t.Fatalf("master 运行态不符：%+v", bound.MasterState)
	}
	t.Logf("Dot %s master=%s state=%s busy=%v subsessions=%d",
		bound.Name, masterSessionID, bound.MasterState.State, bound.MasterState.BusyReasons, bound.MasterState.Subsessions)
	for _, item := range sent.all() {
		t.Logf("平台出站： %s", item.Text)
	}
}

// ── 测试基建（假平台 / 产物构建 / 日志）─────────────────────────────

type telegramQueue struct {
	mu      sync.Mutex
	updates []map[string]any
}

func (q *telegramQueue) push(update map[string]any) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.updates = append(q.updates, update)
}

func (q *telegramQueue) drain(offset int64) []map[string]any {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]map[string]any, 0, len(q.updates))
	for _, update := range q.updates {
		// 真实 Telegram 语义：offset = 最后已确认 update_id + 1，服务端回 id >= offset。
		// update_id 可能是注入侧的 int（map 直塞）或解码侧的 float64——两种都认。
		var id int64
		switch value := update["update_id"].(type) {
		case int:
			id = int64(value)
		case float64:
			id = int64(value)
		}
		if id >= offset {
			out = append(out, update)
		}
	}
	return out
}

// telegramRequests 记录假平台收到的每次 API 调用（诊断：im 有没有在轮询）。
type telegramRequests struct {
	mu    sync.Mutex
	paths []string
}

func (r *telegramRequests) add(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.paths) > 200 {
		r.paths = r.paths[len(r.paths)-200:]
	}
	r.paths = append(r.paths, path+" @"+time.Now().Format("15:04:05.000"))
}

func (r *telegramRequests) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

type telegramSent struct {
	mu   sync.Mutex
	sent []struct{ ChatID, Text string }
}

func (s *telegramSent) add(chatID, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, struct{ ChatID, Text string }{chatID, text})
}

func (s *telegramSent) all() []struct{ ChatID, Text string } {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]struct{ ChatID, Text string }(nil), s.sent...)
}

// texts 是全部出站正文（断言用）。
func (s *telegramSent) texts() []string {
	all := s.all()
	out := make([]string, 0, len(all))
	for _, item := range all {
		out = append(out, item.Text)
	}
	return out
}

// containsAny 判断任一出站正文包含 needle。
func (s *telegramSent) containsAny(needle string) bool {
	for _, text := range s.texts() {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func telegramHandler(queue *telegramQueue, sent *telegramSent, token string, requests *telegramRequests) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.add(r.URL.Path + "?" + r.URL.RawQuery)
		if !strings.Contains(r.URL.Path, "/bot"+token+"/") {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/getUpdates"):
			offset := int64(0)
			if raw := r.URL.Query().Get("offset"); raw != "" {
				fmt.Sscanf(raw, "%d", &offset)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": queue.drain(offset)})
		case strings.Contains(r.URL.Path, "/sendMessage"):
			_ = r.ParseForm()
			sent.add(r.Form.Get("chat_id"), r.Form.Get("text"))
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
		}
	})
}

func buildDotE2EBinaries(t *testing.T, binDir string) (hub, sessiond, im string) {
	t.Helper()
	root := repoRootForE2E(t)
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	hub = filepath.Join(binDir, "seelex-hub"+ext)
	sessiond = filepath.Join(binDir, "seelex-sessiond"+ext)
	im = filepath.Join(binDir, "seelex-im"+ext)
	for _, item := range []struct{ out, pkg, tags string }{
		{hub, "./infra/hub", ""},
		{sessiond, "./infra/sessiond", ""},
		{im, "./infra/tui", "im"},
	} {
		args := []string{"build", "-o", item.out}
		if item.tags != "" {
			args = append(args, "-tags", item.tags)
		}
		args = append(args, item.pkg)
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go build %s: %v\n%s", item.pkg, err, out)
		}
	}
	return hub, sessiond, im
}

// portShutdownDrain 是清理用的 board.shutdown 入参（drain + 等宿主退场）。
func portShutdownDrain() port.ShutdownRequest {
	return port.ShutdownRequest{Mode: port.ShutdownDrain, Timeout: 30 * time.Second, Wait: true}
}

func repoRootForE2E(t *testing.T) string {
	t.Helper()
	if root := os.Getenv("SEELEX_DOT_E2E_ROOT"); root != "" {
		return root
	}
	// go env GOMOD 的上一级是仓库根（与 e2e 门禁测试同款判据，不猜 CWD）。
	out, err := exec.Command("go", "env", "GOMOD").CombinedOutput()
	if err != nil {
		t.Fatalf("go env GOMOD: %v", err)
	}
	modFile := strings.TrimSpace(string(out))
	if modFile == "" {
		t.Fatal("go env GOMOD 为空：不在 Go module 里？")
	}
	return filepath.Dir(modFile)
}

func writeE2EFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// waitFor 轮询判据（间隔 300ms；超时把最近日志带出来）。
func waitFor(t *testing.T, budget time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if done() {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("等 %s 超时（%s）", what, budget)
}

// lineBuffer 把子进程输出按行收进内存（红点时带回现场；b 上限防失控）。
func lineBuffer(t *testing.T, name string) (io.Writer, func() string) {
	t.Helper()
	var mu sync.Mutex
	lines := make([]string, 0, 64)
	writer := newLineSink(&mu, &lines)
	return writer, func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(lines) > 120 {
			lines = append([]string{"…（截断）"}, lines[len(lines)-120:]...)
		}
		return strings.Join(lines, "\n")
	}
}

func newLineSink(mu *sync.Mutex, lines *[]string) io.Writer {
	reader, piped := io.Pipe()
	go func() {
		buffer := make([]byte, 0, 4096)
		chunk := make([]byte, 2048)
		for {
			n, err := reader.Read(chunk)
			if n > 0 {
				buffer = append(buffer, chunk[:n]...)
				for {
					index := indexByte(buffer, '\n')
					if index < 0 {
						break
					}
					line := string(buffer[:index])
					buffer = buffer[index+1:]
					mu.Lock()
					*lines = append(*lines, line)
					mu.Unlock()
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return piped
}

func indexByte(buffer []byte, b byte) int {
	for index := range buffer {
		if buffer[index] == b {
			return index
		}
	}
	return -1
}

// unused guards：允许显式留白（探针面以后可能用 account/session 端口）。
var (
	_ = contracthub.MethodDotList
	_ = hubclient.Dial
	_ = startup.ResolveStorePath
	_ = net.JoinHostPort
)
