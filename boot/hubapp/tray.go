package hubapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/internal/brandicons"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/energye/systray"
)

const hubOwnsTrayEnv = "SEELEX_HUB_OWNS_TRAY"

// HubTray is the hub-owned long-lived control surface. GUI windows are
// disposable frontends: closing one leaves the board and sessiond running.
type HubTray struct {
	app       *HubApp
	version   string
	stateDir  string
	storePath string
	plugins   string
	guiBinary string
	sessiond  string

	ready     chan struct{}
	stop      sync.Once
	stopCh    chan struct{}
	status    *systray.MenuItem
	statusMu  sync.Mutex
	statusMsg string
}

// NewHubTray constructs the tray only when the hub was started with --tray.
func NewHubTray(app *HubApp) *HubTray {
	if app == nil || !app.opts.Tray {
		return nil
	}
	return &HubTray{
		app:       app,
		version:   app.opts.Version,
		stateDir:  app.stateDir,
		storePath: app.opts.StorePath,
		plugins:   app.opts.PluginsDir,
		guiBinary: app.opts.GUIBinary,
		sessiond:  app.opts.SessiondBinary,
		ready:     make(chan struct{}),
		stopCh:    make(chan struct{}),
		statusMsg: "正在启动",
	}
}

// Start runs systray on its own message-loop goroutine.
func (tray *HubTray) Start() {
	if tray == nil {
		return
	}
	go systray.Run(tray.onReady, tray.onExit)
}

// Stop is idempotent and safe on a nil controller.
func (tray *HubTray) Stop() {
	if tray == nil {
		return
	}
	tray.stop.Do(func() {
		close(tray.stopCh)
		systray.Quit()
	})
}

func (tray *HubTray) onReady() {
	// 与 GUI 自带托盘共用同一份解析（internal/brandicons）：外置优先、缺失/损坏降级内置并出声。
	systray.SetIcon(brandicons.ResolveTray("").Data)
	systray.SetTitle("Seelex Hub")
	systray.SetTooltip("Seelex Hub · 正在启动")

	openGUI := systray.AddMenuItem("打开 Seelex 窗口", "启动 GUI；窗口关闭时 hub 与 sessiond 继续运行")
	closeGUI := systray.AddMenuItem("关闭当前 GUI", "只关闭前端窗口，会话宿主继续在后台运行")
	systray.AddSeparator()
	status := systray.AddMenuItem(tray.statusText(), "hub、sessiond 与 GUI 的当前状态")
	stopHosts := systray.AddMenuItem("收掉全部会话宿主", "优雅关闭 sessiond，保留 hub 以便下次打开 GUI")
	systray.AddSeparator()
	quit := systray.AddMenuItem("完全关闭 Seelex", "先收 sessiond，再关闭 GUI 与 hub")
	systray.SetOnClick(func(systray.IMenu) { go tray.openGUI() })

	tray.statusMu.Lock()
	tray.status = status
	tray.statusMu.Unlock()

	openGUI.Click(func() { go tray.openGUI() })
	closeGUI.Click(func() { tray.app.CloseFrontends("hub tray: close GUI") })
	stopHosts.Click(func() {
		go func() {
			tray.setStatus("正在关闭会话宿主")
			hosts, err := tray.app.StopSessiondHosts(false, 8000)
			if err != nil {
				tray.setStatus(fmt.Sprintf("会话宿主关闭失败：%v", err))
				return
			}
			tray.setStatus(fmt.Sprintf("已请求关闭 %d 个会话宿主", len(hosts)))
		}()
	})
	quit.Click(func() {
		go func() {
			tray.setStatus("正在完全关闭")
			_ = tray.app.RequestFullShutdown("drain", 8000)
			_ = tray.app.Shutdown()
			systray.Quit()
		}()
	})

	tray.refreshStatus()
	tray.startStatusLoop()
	close(tray.ready)
}

func (tray *HubTray) onExit() { tray.setStatus("已退出") }

func (tray *HubTray) startStatusLoop() {
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				tray.refreshStatus()
			case <-tray.stopCh:
				return
			}
		}
	}()
}

func (tray *HubTray) refreshStatus() {
	if tray == nil || tray.app == nil {
		return
	}
	hosts := len(tray.app.LiveSessionIDs())
	frontends := 0
	if server := tray.app.Server(); server != nil {
		frontends = len(server.Frontends())
	}
	tray.setStatus(fmt.Sprintf("sessiond %d · GUI %d · v%s", hosts, frontends, tray.version))
}

func (tray *HubTray) statusText() string {
	tray.statusMu.Lock()
	defer tray.statusMu.Unlock()
	return tray.statusMsg
}

func (tray *HubTray) setStatus(text string) {
	if tray == nil || strings.TrimSpace(text) == "" {
		return
	}
	tray.statusMu.Lock()
	tray.statusMsg = text
	item := tray.status
	tray.statusMu.Unlock()
	systray.SetTooltip("Seelex Hub · " + text)
	if item != nil {
		item.SetTitle(text)
	}
}

func (tray *HubTray) openGUI() {
	binary, err := resolveGUIBinary(tray.guiBinary)
	if err != nil {
		tray.setStatus("打开 GUI 失败：" + err.Error())
		return
	}
	if strings.TrimSpace(tray.storePath) == "" {
		tray.setStatus("打开 GUI 失败：hub 未配置 --store-path")
		return
	}
	sessiondBinary, err := startup.ResolveSessiondBinary(tray.sessiond)
	if err != nil {
		tray.setStatus("打开 GUI 失败：" + err.Error())
		return
	}
	hubBinary, err := os.Executable()
	if err != nil {
		tray.setStatus("打开 GUI 失败：" + err.Error())
		return
	}
	command := tray.guiCommand(binary, hubBinary, sessiondBinary)
	if err := command.Start(); err != nil {
		tray.setStatus("打开 GUI 失败：" + err.Error())
		return
	}
	_ = command.Process.Release()
	tray.setStatus("GUI 已启动")
}

func (tray *HubTray) guiCommand(binary, hubBinary, sessiondBinary string) *exec.Cmd {
	args := []string{
		"-frontend", "gui",
		"-topology=split",
		"-store", tray.storePath,
	}
	env := append(os.Environ(),
		hubOwnsTrayEnv+"=1",
		"SEELEX_HUB_BIN="+hubBinary,
		"SEELEX_SESSIOND_BIN="+sessiondBinary,
		"SEELEX_HUB_STATE_DIR="+tray.stateDir,
	)
	if plugins := strings.TrimSpace(tray.plugins); plugins != "" {
		args = append(args, "-plugins", plugins)
		env = append(env, "SEELEX_PLUGINS="+plugins)
	}
	command := exec.Command(binary, args...)
	// 保持 hub 自己的工作目录，而不是切到 GUI 二进制目录：配置责任链以
	// CWD/config 为第一优先级，切成发行目录会让开发拓扑悄悄落回 fallback 账户。
	command.Env = env
	return command
}

func resolveGUIBinary(explicit string) (string, error) {
	binary := strings.TrimSpace(explicit)
	if binary == "" {
		binary = strings.TrimSpace(os.Getenv("SEELEX_GUI_BIN"))
	}
	if binary == "" {
		self, err := os.Executable()
		if err == nil {
			dir := filepath.Dir(self)
			for _, name := range []string{"seelex-gui.exe", "seelex_gui.exe"} {
				candidate := filepath.Join(dir, name)
				if _, statErr := os.Stat(candidate); statErr == nil {
					binary = candidate
					break
				}
			}
		}
	}
	if binary == "" {
		return "", fmt.Errorf("找不到 GUI；设置 SEELEX_GUI_BIN 或使用 --gui-binary")
	}
	if _, err := os.Stat(binary); err != nil {
		return "", fmt.Errorf("GUI 不可用（%s）：%w", binary, err)
	}
	return binary, nil
}
