package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	defaultViewportW = 1280
	defaultViewportH = 800
)

// BuildLaunchArgs 生成启动真实 Chrome/Edge 的命令行参数：
// 1. 绑定独立持久化 --user-data-dir，保留正常登录态与 Cookie；
// 2. 不注入 --enable-automation，并禁用 AutomationControlled 标记以降低脚本特征；
// 3. 使用 --remote-debugging-port=0 由系统分配空闲端口并写入 DevToolsActivePort。
func BuildLaunchArgs(profileDir string, headless bool) []string {
	args := []string{
		"--remote-debugging-port=0",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
		"--disable-background-networking",
		"--disable-sync",
		fmt.Sprintf("--window-size=%d,%d", defaultViewportW, defaultViewportH),
	}
	if headless {
		args = append(args, "--headless=new")
	} else {
		// 后台新窗口最小化或独立启动，不抢占用户当前焦点窗口
		args = append(args, "--new-window", "about:blank")
	}
	return args
}

// DetectBrowserExecutable 按平台探测本机安装的真实 Chrome / Edge 可执行文件。
func DetectBrowserExecutable() (string, error) {
	if env := strings.TrimSpace(os.Getenv("SEELEX_BROWSER_EXECUTABLE")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env, nil
		}
	}
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		localAppData := os.Getenv("LOCALAPPDATA")
		programFiles := os.Getenv("ProgramFiles")
		programFilesX86 := os.Getenv("ProgramFiles(x86)")
		candidates = []string{
			filepath.Join(programFiles, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(programFilesX86, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(localAppData, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(programFiles, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(programFilesX86, "Microsoft", "Edge", "Application", "msedge.exe"),
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		candidates = []string{
			"google-chrome",
			"google-chrome-stable",
			"chromium",
			"chromium-browser",
			"microsoft-edge",
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if filepath.IsAbs(c) {
			if _, err := os.Stat(c); err == nil {
				return c, nil
			}
			continue
		}
		if found, err := exec.LookPath(c); err == nil {
			return found, nil
		}
	}
	return "", errors.New("browser: 未检测到本机 Chrome 或 Edge，请安装后重试或设置 SEELEX_BROWSER_EXECUTABLE")
}

// TabState 维护单个受控标签页的 CDP Target/Session 及最新元素引用表。
type TabState struct {
	TabID     string
	SessionID string // CDP Attach SessionID
	OwnerSID  string // Seelex 会话/子代理标识
	URL       string
	Title     string
	TargetID  string
	mu        sync.RWMutex
	Refs      map[string]NodeAnchor
}

// SetRef / GetRef / ReplaceRefs 保证多并发读取与快照更新时的线程安全。
func (t *TabState) ReplaceRefs(next map[string]NodeAnchor) {
	t.mu.Lock()
	t.Refs = next
	t.mu.Unlock()
}

func (t *TabState) GetRef(ref string) (NodeAnchor, bool) {
	t.mu.RLock()
	a, ok := t.Refs[ref]
	t.mu.RUnlock()
	return a, ok
}

func (t *TabState) SetMeta(url, title string) {
	t.mu.Lock()
	if url != "" {
		t.URL = url
	}
	if title != "" {
		t.Title = title
	}
	t.mu.Unlock()
}

func (t *TabState) Meta() (string, string) {
	t.mu.RLock()
	u, ti := t.URL, t.Title
	t.mu.RUnlock()
	return u, ti
}

// NodeAnchor 记录 Accessibility Tree 中可交互节点的定位信息。
type NodeAnchor struct {
	Ref           string
	BackendNodeID int64
	Role          string
	Name          string
}

// Manager 负责独立 Chrome 进程、持久化 Profile、标签页与投影协调的生命周期。
type Manager struct {
	mu          sync.Mutex
	profileDir  string
	headless    bool
	cmd         *exec.Cmd
	cdp         *CDPClient
	debugPort   string
	tabs        map[string]*TabState
	sessionTabs map[string]string // ownerSessionID -> 默认 tabID（多子代理并发隔离）
	activeTabID string
	projection  *ProjectionHub
	handoff     *HandoffCoordinator
}

// NewManager 创建一个托管在 dataRoot/browser-profile 的浏览器管理器。
// 默认使用 --headless=new 在后台静默运行，不弹出桌面窗口打扰用户；
// 如需调试可见窗口可设置 SEELEX_BROWSER_HEADLESS=0。
func NewManager(dataRoot string, publisher func(dto.BrowserProjectionFrame)) *Manager {
	profileDir := filepath.Join(strings.TrimSpace(dataRoot), "browser-profile", "default")
	if strings.TrimSpace(dataRoot) == "" {
		profileDir = filepath.Join(os.TempDir(), "seelex-browser-profile")
	}
	headless := true
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEELEX_BROWSER_HEADLESS"))) {
	case "0", "false", "off", "no":
		headless = false
	}
	return &Manager{
		profileDir:  profileDir,
		headless:    headless,
		tabs:        make(map[string]*TabState),
		sessionTabs: make(map[string]string),
		projection:  NewProjectionHub(publisher),
		handoff:     NewHandoffCoordinator(),
	}
}

// Projection 返回投影管理器。
func (m *Manager) Projection() *ProjectionHub { return m.projection }

// Handoff 返回人工接管协调器。
func (m *Manager) Handoff() *HandoffCoordinator { return m.handoff }

// RunningSummary 返回用于设置页展示的简短运行状态。
func (m *Manager) RunningSummary() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cdp == nil {
		return "未启动"
	}
	return fmt.Sprintf("运行中（%d 个标签页）", len(m.tabs))
}

// EnsureStarted 确保受控 Chrome 进程与根 CDP 连接就绪。
func (m *Manager) EnsureStarted(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cdp != nil {
		return nil
	}
	exe, err := DetectBrowserExecutable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.profileDir, 0o755); err != nil {
		return err
	}
	activePortFile := filepath.Join(m.profileDir, "DevToolsActivePort")
	_ = os.Remove(activePortFile)

	cmd := exec.Command(exe, BuildLaunchArgs(m.profileDir, m.headless)...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("browser start: %w", err)
	}

	wsURL, port, err := waitForDevToolsActivePort(ctx, activePortFile, 12*time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return err
	}
	client, err := DialCDP(ctx, wsURL)
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return err
	}
	m.cmd = cmd
	m.cdp = client
	m.debugPort = port
	return nil
}

func waitForDevToolsActivePort(ctx context.Context, path string, timeout time.Duration) (string, string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		default:
		}
		if raw, err := os.ReadFile(path); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) >= 2 {
				port := strings.TrimSpace(lines[0])
				wsPath := strings.TrimSpace(lines[1])
				if port != "" && wsPath != "" {
					return fmt.Sprintf("ws://127.0.0.1:%s%s", port, wsPath), port, nil
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", "", errors.New("browser: 等待 Chrome DevTools 端口超时")
}

// EnsureTab 返回或创建一个活跃受控标签页（按 ownerSessionID 隔离默认 Tab，支持多子代理并发）。
// 仅在读写内存映射表时持锁，CDP 网络 RPC 全程在锁外执行，避免阻塞其它协程。
func (m *Manager) EnsureTab(ctx context.Context, tabID string, ownerSID ...string) (*TabState, error) {
	if err := m.EnsureStarted(ctx); err != nil {
		return nil, err
	}
	owner := ""
	if len(ownerSID) > 0 {
		owner = strings.TrimSpace(ownerSID[0])
	}

	m.mu.Lock()
	if tabID != "" {
		if t, ok := m.tabs[tabID]; ok {
			if owner != "" {
				m.sessionTabs[owner] = tabID
			}
			m.activeTabID = tabID
			m.mu.Unlock()
			return t, nil
		}
	}
	if tabID == "" && owner != "" {
		if boundID, ok := m.sessionTabs[owner]; ok {
			if t, exists := m.tabs[boundID]; exists {
				m.mu.Unlock()
				return t, nil
			}
		}
	}
	if tabID == "" && owner == "" && m.activeTabID != "" {
		if t, ok := m.tabs[m.activeTabID]; ok {
			m.mu.Unlock()
			return t, nil
		}
	}
	cdp := m.cdp
	m.mu.Unlock()

	if cdp == nil {
		return nil, errors.New("browser: CDP 连接未就绪")
	}

	var createOut struct {
		TargetID string `json:"targetId"`
	}
	if err := cdp.Call(ctx, "", "Target.createTarget", map[string]any{
		"url": "about:blank",
	}, &createOut); err != nil {
		return nil, fmt.Errorf("browser createTarget: %w", err)
	}

	var attachOut struct {
		SessionID string `json:"sessionId"`
	}
	if err := cdp.Call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": createOut.TargetID,
		"flatten":  true,
	}, &attachOut); err != nil {
		return nil, fmt.Errorf("browser attachToTarget: %w", err)
	}

	_ = cdp.Call(ctx, attachOut.SessionID, "Page.enable", nil, nil)
	_ = cdp.Call(ctx, attachOut.SessionID, "DOM.enable", nil, nil)
	_ = cdp.Call(ctx, attachOut.SessionID, "Accessibility.enable", nil, nil)
	_ = cdp.Call(ctx, attachOut.SessionID, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             defaultViewportW,
		"height":            defaultViewportH,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}, nil)

	t := &TabState{
		TabID:     createOut.TargetID,
		TargetID:  createOut.TargetID,
		SessionID: attachOut.SessionID,
		OwnerSID:  owner,
		URL:       "about:blank",
		Refs:      make(map[string]NodeAnchor),
	}

	m.mu.Lock()
	m.tabs[t.TabID] = t
	if owner != "" {
		m.sessionTabs[owner] = t.TabID
	}
	m.activeTabID = t.TabID
	m.mu.Unlock()
	return t, nil
}

// ListTabs 返回当前受控标签页摘要列表。
func (m *Manager) ListTabs() []dto.BrowserTabSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]dto.BrowserTabSummary, 0, len(m.tabs))
	for id, t := range m.tabs {
		out = append(out, dto.BrowserTabSummary{
			TabID:  id,
			URL:    t.URL,
			Title:  t.Title,
			Active: id == m.activeTabID,
		})
	}
	return out
}

// SwitchTab 切换活跃标签页。
func (m *Manager) SwitchTab(ctx context.Context, tabID string) (*TabState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tabs[tabID]
	if !ok {
		return nil, fmt.Errorf("browser: 未找到标签页 %q", tabID)
	}
	if m.cdp != nil {
		_ = m.cdp.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": t.TargetID}, nil)
	}
	m.activeTabID = tabID
	return t, nil
}

// CloseTab 关闭指定标签页。
func (m *Manager) CloseTab(ctx context.Context, tabID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tabs[tabID]
	if !ok {
		return fmt.Errorf("browser: 未找到标签页 %q", tabID)
	}
	if m.cdp != nil {
		_ = m.cdp.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.TargetID}, nil)
	}
	delete(m.tabs, tabID)
	if m.activeTabID == tabID {
		m.activeTabID = ""
		for id := range m.tabs {
			m.activeTabID = id
			break
		}
	}
	return nil
}

// FocusWindow 唤起受控浏览器窗口到前台（用于人工接管登录/人机验证）。
func (m *Manager) FocusWindow(ctx context.Context, tabID string) error {
	m.mu.Lock()
	cdp := m.cdp
	debugPort := m.debugPort
	if tabID == "" {
		tabID = m.activeTabID
	}
	t := m.tabs[tabID]
	m.mu.Unlock()
	if cdp == nil || t == nil {
		return errors.New("browser: 当前没有活跃浏览器窗口")
	}
	if err := cdp.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": t.TargetID}, nil); err != nil {
		return err
	}
	// 请求 /json/activate 作为补充唤醒
	if debugPort != "" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%s/json/activate/%s", debugPort, t.TargetID), nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}
	return nil
}

// Close 优雅关闭 CDP 连接与受控 Chrome 进程（关闭 browser_use 开关或应用退出时调用）。
func (m *Manager) Close() error {
	m.handoff.AbortAll()
	m.mu.Lock()
	cdp := m.cdp
	cmd := m.cmd
	m.cdp = nil
	m.cmd = nil
	m.debugPort = ""
	m.tabs = make(map[string]*TabState)
	m.sessionTabs = make(map[string]string)
	m.activeTabID = ""
	m.mu.Unlock()

	if cdp != nil {
		_ = cdp.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	return nil
}

// ResetProfile 关闭运行中的浏览器并清空独立持久化 Profile。
func (m *Manager) ResetProfile() error {
	_ = m.Close()
	m.mu.Lock()
	dir := m.profileDir
	m.mu.Unlock()
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return os.RemoveAll(dir)
}

// Client 返回当前底层 CDP 连接（供同包工具执行调用）。
func (m *Manager) Client() *CDPClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cdp
}
