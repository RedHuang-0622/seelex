package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/gui/terminal"
)

const eventName = "seelex:event"

// EventEmitter receives Application events after the Bridge has adapted them
// to the stable desktop event names. Desktop hosts pass the function that
// forwards events into their renderer runtime.
type EventEmitter func(context.Context, string, any)

type Options struct {
	Title       string
	Version     string
	ProjectRoot string
	Width       int
	Height      int
	// StartupWarning 是启动期配置问题的可见文本。bootstrap 同时把它写入会话
	// 通知区；GUI 不再用原生模态框阻塞窗口打开。
	StartupWarning string
	// AppearancePath 是 GUI 外观设置（当前皮肤 + 由它派生的窗口材质）的落盘路径，
	// 由宿主按配置责任链给出（见 wiring/config 的 GUIAppearancePath）。建窗期读它决定窗口
	// 是否走透明/亚克力；换肤期由 Bridge.SetWindowAppearance 写它。
	// 空串 = 不落盘：窗口保持不透明，换肤照常。
	AppearancePath string
	// StartHidden 是 `--tray` 启动（wi-p4-gui-tray）：不显窗口，只留托盘图标。
	// 窗口仍被创建（WebView/Bridge 要活着），所以"藏起来"与"没启动"是两回事。
	StartHidden bool
	// InstanceID 是单实例锁的名字（Wails SingleInstanceLock.UniqueId）。
	// 空 = `seelex-gui`；测试与多安装联调可覆盖。
	InstanceID string
	// IconRoot 是运行期图标根责任链的**显式 rung**（见 gui/icons 的 icons.RootChain）：
	// 非空时优先于 $SEELEX_ICON_DIR 与 <exe>/icons。空 = 不注入，由后两 rung 与
	// 内置兜底接手。托盘图标与前端品牌图都走外置优先 + 内置兜底，不静默失败。
	IconRoot string
	// IconPreferencesPath 是图标客制化偏好（图标集 + 逐项覆盖）的落盘路径，由宿主按
	// 同一套配置责任链给出（startup.GUIIconPreferencesPath）。空串 = 不落盘：偏好只在
	// 内存里活一轮。用户自定义 SVG 放在它同目录的 icons/ 下（用户数据根，clean/release 不触碰）。
	IconPreferencesPath string
	// PluginRoots 是插件根责任链（由组合根用 startup.PluginRoots 解析）。
	// 只有"打开 office 文件"这类**宿主侧动作**需要它：动作脚本随插件发行，
	// 技能与 GUI 必须调同一份。空 = 该动作显式不可用（不静默降级）。
	PluginRoots []string
}

type AppInfo struct {
	Title   string      `json:"title"`
	Version string      `json:"version"`
	Project ProjectInfo `json:"project"`
}

type ProjectInfo struct {
	Name    string          `json:"name"`
	Root    string          `json:"root"`
	Sources []ProjectSource `json:"sources"`
}

type ProjectSource struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// Bridge adapts the headless application service to desktop-safe methods.
type Bridge struct {
	// deps 是装配表交出的逐 owner 窄端口。
	deps Dependencies
	info AppInfo
	mu   sync.Mutex
	// switchMu 串行化“视图会话切换类”命令（BeginNewSession/ResumeSession/
	// ForkSessionLatest/EditUserMessageAndFork）：忙时会话产生高频事件时，并发点击
	// 多个会话会导致多次 resubscribe 交错；串行后一次只处理一次切换。
	switchMu sync.Mutex
	// resubMu 串行化事件订阅换代本身：先注销旧 observer 再注册新 filter，两条
	// 并发换代不能互相把对方的观察者注销掉。
	resubMu sync.Mutex
	// quit 是"退出"的**唯一**入口注入点（P2）：窗口内没有托盘时的"退出 Seelex"
	// 按钮走它，落到与托盘菜单同一个 `trayMenu.Quit`。
	//
	// 为什么不在这里自己调 runtime.Quit：收尾只能有一处实现（拒新活 → 等 idle →
	// 级联 → quit）。前端方法体再写一遍，就有了第二条"退出"语义。
	quitMu sync.Mutex
	quit   func()
	// ctx/cancel 由 **ctxMu 单独**保护，不归 mu：读它的三个位置
	// （subscribeViewLocked / resubscribe / catchUpRenderer）本来就持有 mu，
	// 而端口方法层唯一的 ctx 出口 requestContext 也在同一条链上
	// （Start → subscribeViewLocked → viewSnapshot → requestContext）——
	// 共用一把锁就是自锁（sync.Mutex 不可重入，Start 曾因此在第 211 行
	// 持有 mu、第 220 行的调用链又去 Lock 同一把锁而永久挂住）。
	// 纪律：持有 ctxMu 时只读写这两个字段，不调用任何其他函数（无锁序依赖）。
	ctxMu  sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	sub    viewStream
	// subscribedSessionID 是当前订阅的事件会话键（mu 保护）：草稿早分配
	// SID 后，视图会话在 Submit 物化（或 legacy 引擎回退 StartSession 另发
	// ID）时可能变化；relay 发现事件 sid 与订阅键不一致即重订阅。
	subscribedSessionID string
	wg                  sync.WaitGroup
	running             bool
	emitFn              EventEmitter
	// 事件投递回执（C4，均由 mu 保护）：Go→WebView 这条腿没有任何投递反馈
	// （EventEmitter 无返回值），事件"发过了"不等于"渲染层应用了"。ackedSeq 是
	// 渲染层回执的应用水位；落后于订阅水位时 Bridge 从重放窗口增量重推，
	// resendTimer/resendTries 是那次重推的节流与止损。
	ackedSeq    uint64
	resendTimer *time.Timer
	resendTries int
	// relayGen 是 relay 代际（mu 保护）：每次（重）订阅自增。relay 在投递每条
	// 事件前校验自己仍是当前代际，被更新的 resubscribe 取代后立即退出——
	// 旧订阅的余量事件不得在新订阅的权威基线之后再投递到渲染层（跨会话
	// 迟到事件会污染新订阅从 1 重计的 delivery_seq 水位；渲染层已幂等容忍，
	// 此处把污染源收窄到最小）。
	relayGen uint64
	// sessionCursors 是**每会话**回执游标记忆（mu 保护，B3c）：键是事件所属
	// 会话，值是渲染层已确认该会话到哪条 seq。重订阅把它作为 FromCursor 带回，
	// 板上（B1 起）按 per-session 游标补播重放环——"关旧订阅 → 建新订阅"之间
	// 的空窗由此闭合。它是内存态：进程重启后从 0 重新挂接，板上事实仍在。
	sessionCursors map[string]uint64
	// terminals 是下栏终端的会话管理器（termMu 保护，惰性创建）。它刻意**不**
	// 属于会话状态：终端是用户本地 shell，与 Snapshot/revision/订阅换代无关。
	terminals *terminal.Manager
	termMu    sync.Mutex
	// appearancePath 是 GUI 外观设置的落盘路径（构造时固定，之后只读）：
	// SetWindowAppearance 写它，run_wails 启动期读它。空串 = 不落盘。
	appearancePath string
	// iconPreferencesPath 是图标客制化偏好的落盘路径（构造时固定，之后只读）：
	// IconPreferences 读它，SetIconPreferences 写它。空串 = 不落盘。
	iconPreferencesPath string
	// pluginRoots 是插件根责任链（构造时固定，之后只读）：office 打开脚本
	// （plugins/office/open/open_office.py）由它定位。空 = 不提供该动作。
	pluginRoots []string
}

const (
	// 会话级事件订阅的缓冲与重放窗口：窗口 ≥ 缓冲，落后一档仍可增量补取，
	// 不必整份重拉快照。
	eventSubscriptionBuffer = 256
	eventReplayWindow       = 1024
	// eventResendDelay 必须显著大于渲染层回执节流（150ms），否则每次正常投递都
	// 会被误判为丢失而白发一遍重复事件（重复虽幂等，但白耗一次跨进程往返）。
	eventResendDelay = 500 * time.Millisecond
	// eventResendMaxTries 后停止重推：渲染层多半已经不可达，继续重推只会掩盖
	// 真问题；下一条事件或下一次回执会重新武装。
	eventResendMaxTries = 3
)

// NewBridge 按装配表构造桥面。
//
// 空装配表（零值 Dependencies）在构造期就被拒绝：那是组合根漏填整张表，不是
// 某个前端能力缺失。单个端口漏填由装配表的编译期结构断言与端口调用点兜住——
// 桥面不再探测"宿主支持哪几件事"。
func NewBridge(deps Dependencies, options Options) (*Bridge, error) {
	if deps == (Dependencies{}) {
		return nil, errors.New("gui: dependencies are required")
	}
	if deps.Observations == nil {
		// 装配错误，不是运行期回退：没有帧通道就没有事件流，等于界面永远停在
		// 一张旧快照上。在构造期拒绝，比让它在 Start 之后静默降级诚实。
		return nil, errors.New("gui: observations port is required (observer.register)")
	}
	title := strings.TrimSpace(options.Title)
	if title == "" {
		title = "Seelex"
	}
	return &Bridge{
		deps:                deps,
		info:                AppInfo{Title: title, Version: options.Version, Project: discoverProject(options.ProjectRoot)},
		appearancePath:      strings.TrimSpace(options.AppearancePath),
		iconPreferencesPath: strings.TrimSpace(options.IconPreferencesPath),
		sessionCursors:      map[string]uint64{},
		pluginRoots:         append([]string(nil), options.PluginRoots...),
	}, nil
}

// SetQuitHandler 接上"退出"的唯一入口（`trayMenu.Quit`）。
//
// 它给**无托盘形态**留一条等价的出口：托盘起不来时，窗口内的"退出 Seelex"按钮
// 调 `Bridge.QuitSeelex`，落到与托盘菜单完全相同的那一条路径（R6）。
func (b *Bridge) SetQuitHandler(quit func()) {
	if b == nil {
		return
	}
	b.quitMu.Lock()
	b.quit = quit
	b.quitMu.Unlock()
}

// QuitSeelex 是窗口内"退出 Seelex"按钮的入口：与托盘"退出"**同一个**收尾。
//
// 前端只需要调这一个方法，不必知道托盘在不在、也不必自己判断"现在能不能退"。
// 返回的错误只有一种：本进程都没接上退出口（装配缺陷），如实说出来而不是静默吞。
func (b *Bridge) QuitSeelex() error {
	if b == nil {
		return errors.New("gui: bridge 未装配")
	}
	b.quitMu.Lock()
	quit := b.quit
	b.quitMu.Unlock()
	if quit == nil {
		return errors.New("gui: 退出口未接上（SetQuitHandler 没有在 wails.Run 之前调用）")
	}
	// 异步：收尾要等会话落盘（可能几秒），不能把前端的一次点击卡在一条 RPC 上。
	go quit()
	return nil
}

func discoverProject(root string) ProjectInfo {
	if strings.TrimSpace(root) == "" {
		return ProjectInfo{}
	}
	absRoot, err := filepath.Abs(root)
	if err == nil {
		root = absRoot
	}
	project := ProjectInfo{Name: filepath.Base(filepath.Clean(root)), Root: filepath.Clean(root)}
	candidates := []ProjectSource{
		{Name: "README", Kind: "documentation", Path: "README.md"},
		{Name: "Changelog", Kind: "documentation", Path: "CHANGELOG.md"},
		{Name: "Agent configuration", Kind: "configuration", Path: "seele.yaml"},
		{Name: "Account template", Kind: "configuration", Path: filepath.Join("config", "accounts.example.yaml")},
		{Name: "Plugins", Kind: "capability", Path: "plugins"},
		{Name: "Project docs", Kind: "documentation", Path: "docs"},
	}
	for _, source := range candidates {
		if _, statErr := os.Stat(filepath.Join(root, source.Path)); statErr == nil {
			source.Path = filepath.ToSlash(source.Path)
			project.Sources = append(project.Sources, source)
		}
	}
	return project
}

// Start begins relaying the initial snapshot and subsequent Application events
// to the desktop renderer. It is idempotent.
func (bridge *Bridge) Start(ctx context.Context, emit EventEmitter) {
	bridge.mu.Lock()
	if bridge.running {
		bridge.mu.Unlock()
		return
	}
	loopContext := bridge.installRequestContext(ctx)
	bridge.emitFn = emit
	bridge.running = true
	// 同一份快照只读一遍（订阅对齐不变量 G2/B3c 的读面成本口径）：这份 snapshot
	// 同时决定订阅键、被记入 subscribedSessionID，并作为新 relay 首帧 seelex:ready
	// 的权威基线原样投递——比较/订阅/基线三处复用，不跨时刻拼接。
	snapshot := bridge.viewSnapshot()
	sessionID := snapshot.Session.ID
	fromCursor := bridge.sessionCursors[sessionID]
	bridge.subscribedSessionID = sessionID
	bridge.mu.Unlock()

	// 跨进程 Observe RPC 必须在 bridge.mu 锁外执行：否则 Stop() 等 bridge.mu
	// 才能 cancel loopContext，与阻塞中的 Observe 构成死锁。
	subscription := bridge.openViewStream(loopContext, sessionID, fromCursor)

	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		subscription.Close()
		return
	}
	bridge.sub = subscription
	bridge.mu.Unlock()
	bridge.startRelay(loopContext, emit, subscription, bridge.nextRelayGeneration(), snapshot)
}

// installRequestContext 安装进程级 ctx，返回 relay 用的 loopContext。
//
// 调用方持有 bridge.mu（Start 的唯一入口）；ctx/cancel 的存储由 ctxMu 单独保护，
// 与 mu 无关——见 Bridge.ctxMu 的注释。
func (bridge *Bridge) installRequestContext(parent context.Context) context.Context {
	loopContext, cancel := context.WithCancel(parent)
	bridge.ctxMu.Lock()
	bridge.ctx, bridge.cancel = loopContext, cancel
	bridge.ctxMu.Unlock()
	return loopContext
}

// loopContext 返回当前进程级 ctx（未启动时为 nil，调用方自行处理）。
func (bridge *Bridge) loopContext() context.Context {
	bridge.ctxMu.Lock()
	defer bridge.ctxMu.Unlock()
	return bridge.ctx
}

// takeRequestContext 取出并清空进程级 ctx/cancel（Stop 专用）：清空后
// requestContext 回退 context.Background()，与"未启动"同口径。
func (bridge *Bridge) takeRequestContext() context.CancelFunc {
	bridge.ctxMu.Lock()
	defer bridge.ctxMu.Unlock()
	cancel := bridge.cancel
	bridge.ctx, bridge.cancel = nil, nil
	return cancel
}

// nextRelayGeneration 分配一个新的 relay 代际序号（调用方不需要持有 mu）。
func (bridge *Bridge) nextRelayGeneration() uint64 {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	bridge.relayGen++
	return bridge.relayGen
}

// relayIsCurrent 报告指定代际是否仍是当前 relay（未被更新的 resubscribe
// 取代）。投递事件前校验，代际过期即退出，旧订阅余量事件不再外投。
func (bridge *Bridge) relayIsCurrent(gen uint64) bool {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	return bridge.running && bridge.relayGen == gen
}

// startRelay 启动一个订阅的转发 goroutine（relay 生命周期随 bridge.ctx
// 取消或 resubscribe 换代；gen 是本次订阅的代际，被取代后 relay 不得再投递）。
// baseline 是建立本订阅那一刻读到的权威快照：首帧 seelex:ready 原样投递它，
// 不再重读一遍（订阅键与基线必须是同一份一致视图，见 subscribeViewLocked）。
func (bridge *Bridge) startRelay(loopContext context.Context, emit EventEmitter, subscription viewStream, gen uint64, baseline protocol.Snapshot) {
	bridge.wg.Add(1)
	go func() {
		defer bridge.wg.Done()
		if emit != nil {
			emit(loopContext, "seelex:ready", baseline)
		}
		for {
			select {
			case <-loopContext.Done():
				return
			case event, ok := <-subscription.Events():
				if !ok {
					return
				}
				// 已被更新的 resubscribe 取代：本 relay 停在这里，已取出的
				// 旧订阅事件不再投递（避免其 delivery_seq 污染新订阅水位）。
				if !bridge.relayIsCurrent(gen) {
					return
				}
				bridge.invalidateReadCachesForEvent(event)
				// 应用在后台异步改回了权威视图会话（运行中冷恢复失败回退）：
				// 本订阅仍钉在失败目标会话上，其会话级事件流之后将永远沉默，
				// 渲染层停在 restoring 空壳（输入区禁用）。该进程级事件不是给
				// 渲染层的内容，而是订阅对齐信号——重建后新订阅的 seelex:ready
				// 会把权威基线重投给渲染层。
				if event.Kind == protocol.EventViewSessionChanged {
					bridge.syncSubscriptionToView()
					return
				}
				if event.Kind == protocol.EventBoardEvent {
					// 板级事实（@board 流）不走会话匹配检查——它的 SessionID 是
					// 载荷里的会话键，不是订阅键，落进下面的漂移检查会误触发
					// 重订阅。先清本地缓存，再原样交给渲染层（会话条目清理）。
					bridge.applyBoardEventLocked(&event)
					if emit != nil {
						emit(loopContext, eventName, event)
					}
					continue
				}
				if emit != nil {
					emit(loopContext, eventName, event)
				}
				// 会话键漂移（草稿物化 / legacy 引擎回退 StartSession 另发
				// ID）：视图会话已切到 event.SessionID，重建订阅后旧 relay
				// 退出，触发事件本身已先交给渲染层。
				if event.SessionID != "" && event.SessionID != boardStreamID && bridge.subscribedIDLocked() != event.SessionID {
					bridge.resubscribe()
					return
				}
				// 交给 renderer 只是"发过"；等它回执才算送达。收不到回执时
				// 由 catchUpRenderer 从重放窗口增量重推（C4）。
				bridge.armResend()
			}
		}
	}()
}

// subscribeViewLocked 按**显式当前视图 sid** 订阅事件流（G2：订阅键含
// sid；会话切换由 Bridge 重订阅，不再依赖 application 的"空 sid 跟随视图
// 指针"判定）。草稿期 sid 为空时保留跟随视图过渡口径（G4 早分配 SID 后
// 彻底消失）；调用方必须持有 bridge.mu。
//
// snapshot 由调用方传入而非在这里重读：它就是"订阅对齐那一刻"的一致视图，
// 调用方（Start / resubscribeWithSnapshot）已经用它做过对齐判定，订阅键与
// relay 首帧基线复用同一份（同一份快照只读一遍）。
//
// 先申请带重放窗口的会话级订阅：缓冲写满时事件不丢，落后的渲染层可以按
// delivery_seq 增量补取而不是整份重拉快照（C4）。后两档是**运行期错误**回退
// （owner 拒绝会话级订阅 / 拒绝重放窗口时），不是能力探测：有没有这些能力只由
// 装配表说话，缺 owner 是装配错误（见 dependencies.go 的 ViewEvents）。
func (bridge *Bridge) openViewStream(loopContext context.Context, sessionID string, fromCursor uint64) viewStream {
	// W2 片 3：删掉进程内回退，只剩帧通道。注册失败**不能**静默退回——那样界面
	// 看起来在实时刷新，其实收的是本地订阅，运维永远发现不了。这里把原因说出来，
	// 并交回一条只会推一次 `resync.required` 的死流：渲染层据此整份重拉、停在快照态，
	// 不装成"还活着"。（W3 会把这条抬成启动期关键失败：拒绝启动并点名。）
	stream, err := openFrameViewStream(loopContext, bridge.deps.Observations, sessionID, eventSubscriptionBuffer, fromCursor)
	if err != nil {
		log.Printf("seelex: observer.register 失败（事件通道不可用）：%v", err)
		return newUnavailableViewStream(err)
	}
	return stream
}

// subscribedIDLocked 返回当前订阅的会话键（无订阅时为空串）。
func (bridge *Bridge) subscribedIDLocked() string {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	return bridge.subscribedSessionID
}

// resubscribe 在视图会话切换后重建事件订阅（G2：切换即重订阅，新订阅从
// 当前权威快照基线开始，replay/ack 游标随新订阅重置）。旧订阅立即关闭，
// 渲染层按 delivery_seq 去重，因此切换瞬间可能重复/跳号由新订阅窗口承接。
//
// 调用方手里没有现成快照时走这里（relay 会话键漂移路径）：读一次权威快照，
// 再交给 resubscribeWithSnapshot；手里已有对齐用快照的调用方
// （syncSubscriptionToView）直接走 resubscribeWithSnapshot，避免读两遍。
func (bridge *Bridge) resubscribe() {
	bridge.resubscribeWithSnapshot(bridge.viewSnapshot())
}

// resubscribeWithSnapshot 用调用方给定的快照重建事件订阅：这份 snapshot 既是
// 对齐判定用的那份，也是新订阅的键与 relay 首帧 seelex:ready 的基线——同一份
// 一致视图贯穿整个换代，不跨时刻重读拼接。
func (bridge *Bridge) resubscribeWithSnapshot(snapshot protocol.Snapshot) {
	bridge.resubMu.Lock()
	defer bridge.resubMu.Unlock()

	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		return
	}
	old := bridge.sub
	bridge.mu.Unlock()

	// 一条驱动连接同时只能持有一个 observer。必须先释放旧 filter，再建立新
	// filter；顺序反过来会被 hubclient 拒绝，旧流随后又关闭，实时事件永久沉默。
	if old != nil {
		old.Close()
	}

	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		return
	}
	loopContext := bridge.loopContext()
	emit := bridge.emitFn
	sessionID := snapshot.Session.ID
	fromCursor := bridge.sessionCursors[sessionID]
	bridge.mu.Unlock()

	// 跨进程 Observe 必须在 bridge.mu 锁外执行（resubMu 已串行化换代），
	// 否则 Bridge.Stop() 等 bridge.mu 才能 cancel loopContext，引发持锁 I/O 死锁。
	subscription := bridge.openViewStream(loopContext, sessionID, fromCursor)

	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		subscription.Close()
		return
	}
	bridge.subscribedSessionID = sessionID
	bridge.sub = subscription
	// 回执水位从记忆游标起步（B3c）：渲染层对该会话已确认到 cursor；新订阅补播
	// 的只是 cursor 之后的区间。清零会让 catchUpRenderer 把"补播中的区间"当成
	// 渲染层落后而无限重推。
	bridge.ackedSeq = bridge.sessionCursors[bridge.subscribedSessionID]
	bridge.resendTries = 0
	bridge.stopResendLocked()
	bridge.mu.Unlock()
	// 订阅换代后作废驱动侧附加读面缓存：切换前那次快照是在旧 observer filter
	// 下算的——hub 的 empty-draft 可见性按 attachedSessionIDs 去重（旧空草稿
	// 优先），且 sessions 读面有 1s TTL。不失效的话切换后的首次 refresh 会复用
	// 这份陈旧目录（新建空草稿重复行/当前草稿缺失）。新 observer 注册后下一次
	// 读取由新 filter 重新投影。
	if invalidator, ok := bridge.deps.ViewSnapshot.(readCacheInvalidator); ok {
		invalidator.InvalidateReadCaches()
	}
	// 换代：旧 relay 在下次取事件时发现代际过期即退出，不投递余量事件。
	bridge.startRelay(loopContext, emit, subscription, bridge.nextRelayGeneration(), snapshot)
}

// syncSubscriptionToView 把事件订阅键对齐到应用的权威视图会话。应用可能在
// Bridge 不知情时**异步**改回视图会话（运行中冷恢复失败：hot attach 回切换
// 前会话 / 退化为新建草稿）：此时订阅键仍钉在失败目标会话上，其会话级订阅
// 永远沉默，渲染层停在 restoring 空壳（输入区禁用、消息发不出去）。调用方
// 为 relay（收到 view.session.changed 进程级事件）与视图命令成功路径；订阅
// 已对齐时不做任何事（幂等，无锁空转成本以外无副作用）。
//
// 权威快照只读一遍：比较用它与对齐用它是同一份——不一致时把这份快照直接交给
// resubscribeWithSnapshot 作为订阅键与 ready 基线，不再重读第二遍。
func (bridge *Bridge) syncSubscriptionToView() {
	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		return
	}
	subscribed := bridge.subscribedSessionID
	bridge.mu.Unlock()
	snapshot := bridge.viewSnapshot()
	if subscribed == snapshot.Session.ID {
		return
	}
	bridge.resubscribeWithSnapshot(snapshot)
}

// Stop cancels the event relay and waits until its goroutine has exited. It is
// safe to call more than once.
func (bridge *Bridge) Stop() {
	bridge.mu.Lock()
	if !bridge.running {
		bridge.mu.Unlock()
		return
	}
	cancel := bridge.takeRequestContext()
	subscription := bridge.sub
	bridge.running = false
	bridge.emitFn = nil
	bridge.stopResendLocked()
	bridge.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if subscription != nil {
		subscription.Close()
	}
	bridge.wg.Wait()
	// 终端随宿主退出一起结束：先杀子进程再关伪控制台，否则退出路径会留下
	// 悬挂的 shell（Windows 上还会拖住 conhost）。
	bridge.closeTerminals()
}

// AckEvents 是渲染层的应用回执（C4）：seq 是它已经应用过的最后一个
// delivery_seq。回执推进即说明事件真送达，重推止损计数随之清零；Bridge 立刻
// 尝试补齐缺口，不必等下一个定时器。
//
// 回执只允许单调推进：Wails 的 invoke 之间无顺序保证，旧回执直接忽略。
func (bridge *Bridge) AckEvents(seq uint64) {
	bridge.mu.Lock()
	if seq <= bridge.ackedSeq {
		bridge.mu.Unlock()
		return
	}
	bridge.ackedSeq = seq
	bridge.resendTries = 0
	stream := bridge.sub
	// 每会话游标记忆（B3c）：键取事件归属会话（与 observer.ack 同一口径），值是
	// 渲染层已确认的 seq（本条回执），只前进。重订阅把它作为 FromCursor 带回，
	// 切换空窗由板侧重放环闭合。注意记的是**回执值**而非流的 lastSeq：后者可能
	// 已投递未确认，按它记忆会把没应用过的区间当已应用跳过。
	if stream != nil {
		if cursorSession, _ := stream.Cursor(); cursorSession != "" && seq > bridge.sessionCursors[cursorSession] {
			bridge.sessionCursors[cursorSession] = seq
		}
	}
	bridge.mu.Unlock()
	// 回执要**同时**回给传输层：进程内订阅那边是空操作，帧通道那边是
	// `observer.ack`（板据此释放重放窗口）。只更新本地水位会让板一直替我们
	// 留着窗口，等于把"我已消费"这句话吞掉。
	stream.Ack(seq)
	bridge.catchUpRenderer()
}

// ReplayEvents 供渲染层在 delivery_seq 跳号时主动增量补取（C4）：返回窗口内
// 晚于 sinceSeq 的事件。Covered=false 表示窗口已不覆盖（或宿主订阅没有窗口），
// 调用方必须整份重拉快照。
func (bridge *Bridge) ReplayEvents(sinceSeq uint64) protocol.ReplayResult {
	bridge.mu.Lock()
	subscription, running := bridge.sub, bridge.running
	bridge.mu.Unlock()
	if !running {
		return protocol.ReplayResult{}
	}
	return subscription.ReplaySince(sinceSeq)
}

// SessionEvents reads durable transcript rows after a source seq for
// delivery-gap recovery. Unlike ReplayEvents, this source survives hub restart.
func (bridge *Bridge) SessionEvents(
	sessionID string,
	afterSeq uint64,
	limit int,
	kinds []string,
) (port.EventPage, error) {
	if bridge == nil || bridge.deps.EventReads == nil {
		return port.EventPage{}, errors.New("gui: session.events reader is not assembled")
	}
	return bridge.deps.EventReads.Events(bridge.requestContext(), sessionID, afterSeq, limit, kinds)
}

// AttachSession 是渲染层的原子挂接口（`session.attach`，v23，B3）：一次调用带回
// 基线一屏 + 宿主视图现场 + source_seq 水位 + 书签之后的持久补读页 + 宿主期号。
//
// 渲染层把 (host_epoch, watermark) 与本地缓存一起记住；下次切回该会话时把它作
// 为书签传回来——期号对不上回执会显式 resync=full，渲染层据此整份重装基线而不
// 拼增量。它与订阅游标（sessionCursors）互补：游标闭订阅空窗，attach 闭快照与
// 增量之间的拼缝。
func (bridge *Bridge) AttachSession(
	sessionID string,
	afterSourceSeq, knownHostEpoch uint64,
	limit int,
) (port.Attachment, error) {
	if bridge == nil {
		return port.Attachment{}, errors.New("gui: bridge 未装配")
	}
	attacher, ok := bridge.deps.EventReads.(port.Attacher)
	if !ok {
		return port.Attachment{}, errors.New("gui: session.attach 未装配（读面不支持挂接）")
	}
	// 前台路径（用户回到会话）：noWake=false，宿主不在时照常唤醒。
	return attacher.Attach(bridge.requestContext(), sessionID, afterSourceSeq, knownHostEpoch, limit, false)
}

// applyBoardEvent 清理板级事实涉及的本地缓存（B4 删除联动）：
//   - kind=deleted：该会话已从存储与索引消失——丢掉游标记忆与后台书签
//     （SessionCursors / DriverView.bookmarks 由各自 owner 清）；
//   - kind=evicted：宿主被 LRU 淘汰——游标记忆保留（source_seq 跨宿主仍单调），
//     后台书签由 poller 的退避兜底。
func (bridge *Bridge) applyBoardEventLocked(event *protocol.Event) {
	var payload struct {
		Kind      string `json:"kind"`
		SessionID string `json:"session_id"`
	}
	if len(event.Payload) == 0 || json.Unmarshal(event.Payload, &payload) != nil {
		return
	}
	if payload.Kind != "deleted" || payload.SessionID == "" {
		return
	}
	bridge.mu.Lock()
	if bridge.sessionCursors != nil {
		delete(bridge.sessionCursors, payload.SessionID)
	}
	bridge.mu.Unlock()
}

// armResend 武装一次"等回执"的重推：同一时刻至多一个待触发定时器，
// 事件密集期不会堆积定时器。
func (bridge *Bridge) armResend() {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	if !bridge.running || bridge.resendTimer != nil {
		return
	}
	bridge.resendTimer = time.AfterFunc(eventResendDelay, func() {
		bridge.mu.Lock()
		bridge.resendTimer = nil
		bridge.mu.Unlock()
		bridge.catchUpRenderer()
	})
}

// catchUpRenderer 比较渲染层回执水位与本订阅的投递水位：落后就把重放窗口里的
// 事件重推一遍（渲染层按 delivery_seq 去重，重复投递是幂等的）；窗口不再覆盖
// 时改为投递一条带当前水位的 resync.required，让渲染层整份重拉并把水位抬到该
// 处，避免对补不回来的区间无限重推。
func (bridge *Bridge) catchUpRenderer() {
	bridge.mu.Lock()
	if !bridge.running || bridge.emitFn == nil || bridge.sub == nil {
		bridge.mu.Unlock()
		return
	}
	subscription, emit, loopContext := bridge.sub, bridge.emitFn, bridge.loopContext()
	acked := bridge.ackedSeq
	watermark := subscription.Watermark()
	if acked >= watermark {
		bridge.resendTries = 0
		bridge.mu.Unlock()
		return
	}
	if bridge.resendTries >= eventResendMaxTries {
		// 止损：渲染层大概率不可达。下一条事件或下一次回执会重新走这里。
		bridge.mu.Unlock()
		return
	}
	bridge.resendTries++
	bridge.mu.Unlock()
	// ReplaySince 会发起跨进程观察者补取，必须在 bridge.mu 锁外执行，
	// 避免补取超时/阻塞时拖死 Bridge.Stop() 与其它持锁路径。
	replay := subscription.ReplaySince(acked)

	if replay.Covered {
		// 覆盖但 0 条是"没有可补取的窗口"（单观察者传输上主观察者健在时）：
		// 回执落后是延迟，不是丢帧，不得升级成 resync.required。真丢帧的
		// 信号是板侧 gap 帧（pump 直接投 resync.required）或 Covered=false。
		if len(replay.Events) == 0 {
			return
		}
		for _, item := range replay.Events {
			emit(loopContext, eventName, item)
		}
		bridge.armResend()
		return
	}
	// 窗口补不齐：显式要求整份重拉，并把本订阅水位交给渲染层作为新基准
	// （渲染层应用后按该值回执，缺口到此收敛）。
	emit(loopContext, eventName, protocol.Event{
		ProtocolVersion: protocol.ProtocolVersion,
		DeliverySeq:     watermark,
		Kind:            protocol.EventResyncRequired,
	})
	bridge.armResend()
}

func (bridge *Bridge) stopResendLocked() {
	if bridge.resendTimer != nil {
		bridge.resendTimer.Stop()
		bridge.resendTimer = nil
	}
	bridge.resendTries = 0
}

// requestContext 是 Wails 方法层交给端口的 ctx 来源（D20/D23）。
//
// 前端一次 `invoke` **没有请求作用域**：JS 侧没有可取消的调用、也没有 deadline，
// 所以端口拿到的是**进程级** ctx——启动 ctx（Wails 注册后就是它），注册前回退
// `context.Background()`。取消/超时因此只对"整个进程退出"有意义，不是给某一次
// 调用造的作用域；写成 `context.Background()` 或写成这里，对端口是同一件事，
// 但这一处是唯一出口（审美规则 2：一处判据）。
//
// 这里**不能**碰 bridge.mu：调用链 Start → subscribeViewLocked → viewSnapshot
// 已经在 mu 里，再 Lock 同一把锁就是自锁（sync.Mutex 不可重入）。ctx 的存储由
// ctxMu 保护，与 mu 无关——见 Bridge.ctxMu 的注释。
func (bridge *Bridge) requestContext() context.Context {
	if loopContext := bridge.loopContext(); loopContext != nil {
		return loopContext
	}
	return context.Background()
}

func (bridge *Bridge) Info() AppInfo { return bridge.info }

// readCacheInvalidator 是 ViewSnapshot 的可选事件失效面。生产实现
// （driverViewSnapshot）实现了它；测试替身没有实现时这里静默跳过。
type readCacheInvalidator interface {
	InvalidateReadCaches()
}

// invalidateReadCachesForEvent 在会改变附加只读读面事实（会话目录、工作区、
// 账号、板级删除/淘汰）的事件到达时作废驱动侧缓存；其它高频流式事件不触发。
func (bridge *Bridge) invalidateReadCachesForEvent(event protocol.Event) {
	switch event.Kind {
	case protocol.EventSnapshotChanged,
		protocol.EventSessionsChanged,
		protocol.EventResyncRequired,
		protocol.EventBoardEvent,
		protocol.EventViewSessionChanged:
	default:
		return
	}
	if invalidator, ok := bridge.deps.ViewSnapshot.(readCacheInvalidator); ok {
		invalidator.InvalidateReadCaches()
	}
}

// sessionCatalogSettleTimeout 是"等目录收敛"的预算：超过它就直接返回，让
// renderer 拿到当时的快照，随后 worker 发布的 snapshot.changed 仍会到达。
const sessionCatalogSettleTimeout = 2 * time.Second

// settleCatalog 在会改变会话目录的命令返回前等一轮目录刷新，使前端紧接着
// 重拉的 Snapshot() 已含本次变更（新建/删除/分支/展示元数据）。超时按最佳
// 努力处理而不向上报错：命令本身已成功，未收敛的列表由异步
// snapshot.changed 补齐，前端不得为此回填旧列表。
func (bridge *Bridge) settleCatalog() {
	ctx, cancel := context.WithTimeout(bridge.requestContext(), sessionCatalogSettleTimeout)
	defer cancel()
	_ = bridge.deps.SessionCatalog.WaitCatalogRefresh(ctx)
}

// Snapshot 是 Wails 暴露给前端的渲染基线读法（D21：可能 reject）。
func (bridge *Bridge) Snapshot() (protocol.Snapshot, error) {
	snapshot, err := bridge.deps.ViewSnapshot.Snapshot(bridge.requestContext())
	if err != nil {
		return protocol.Snapshot{}, err
	}
	if len(snapshot.Runtime.AgentProfiles) == 0 {
		snapshot.Runtime.AgentProfiles = bridge.loadAgentProfiles()
	}
	return snapshot, nil
}

// viewSnapshot 是 Bridge **内部**的快照读法：事件负载、会话 ID 解析、面板数据
// 那些位置没有上报口（`emit(...)`、`func() string` 之类的形状），读不到时留一行
// 日志并退化成零值——渲染基线缺席时宁可画空壳，也不能 panic。
//
// Wails 暴露的那一条不走这里：`Bridge.Snapshot` 把 error 原样交给前端（D21）。
func (bridge *Bridge) viewSnapshot() protocol.Snapshot {
	snapshot, err := bridge.deps.ViewSnapshot.Snapshot(bridge.requestContext())
	if err != nil {
		log.Printf("gui: 读取视图快照失败（零值兜底）：%v", err)
		return protocol.Snapshot{}
	}
	return snapshot
}

// CancelChat 取消当前视图会话的运行中回合。request_id 可能滞后一个事件 tick，
// 归属判断（停掉本会话当前回合）在 application 层，Bridge 只做转发。
//
// 2026-12-03 起按“急停”语义：先写 goal 暂停位（有 active goal 时；它会顺带中断
// 子会话并打断主回合），再走 turn.off。只停回合不写位的话，goal 会在下一轮边界
// 自动续跑——用户看到的就是“停了又跑”。没有 goal / 续跑被关时 GoalPause 报错，
// 那不是停止失败，忽略即可。
//
// D21：这个方法真的会失败（没有可停的回合 / 板子不可达），因此把 `error` 交给前端
// （Wails 侧表现为 promise reject），由调用点给人话提示。
func (bridge *Bridge) CancelChat(requestID string) (bool, error) {
	stoppedGoalContinuation := false
	if bridge.deps.Goals != nil {
		if err := bridge.deps.Goals.GoalPause(bridge.requestContext()); err == nil {
			stoppedGoalContinuation = true
		}
	}
	cancelled, err := bridge.deps.Turn.CancelChat(bridge.requestContext(), requestID)
	return cancelled || stoppedGoalContinuation, err
}

// resolveComposerImages 把输入框的 ref 列表解析成提交随行的图片元数据。
// 没有 ref（绝大多数提交）时不做任何媒体调用。
func (bridge *Bridge) resolveComposerImages(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
	if len(refs) == 0 {
		// 契约：无图提交保持 nil 切片（见 TestBridgeSubmitToSessionResolvesImageRefs）。
		var noImages []dto.ComposerImage
		return noImages, nil
	}
	media := bridge.composerMedia()
	if media == nil {
		return nil, fmt.Errorf("图片附件未装配（当前宿主不支持）")
	}
	return media.ResolveUserImages(ctx, sessionID, refs)
}

// resolveComposerDocuments 把输入框的文档 ref 列表解析成提交随行的展示元数据。
// 与图片同口径：ref 不在本会话媒体分区就报错，调用方据此让整条提交失败（不写
// 一条指着打不开的文档的消息）；没有 ref 时不做任何媒体调用。
func (bridge *Bridge) resolveComposerDocuments(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerDocument, error) {
	if len(refs) == 0 {
		// 与 resolveComposerImages 同口径：无文档提交保持 nil 切片。
		var noDocuments []dto.ComposerDocument
		return noDocuments, nil
	}
	media := bridge.composerMedia()
	if media == nil {
		return nil, fmt.Errorf("文档附件未装配（当前宿主不支持）")
	}
	return media.ResolveUserDocuments(ctx, sessionID, refs)
}

func (bridge *Bridge) SwitchEffort(level string) error {
	return bridge.deps.Switches.SwitchEffort(bridge.requestContext(), level)
}

// SetReasoningEffort 下发"想多深"（composer 底部「推理强度」拉条）。
//
// 与 SwitchEffort 的分工：SwitchEffort 一次改三项（prompt 层 / plan 策略 / ReAct
// 预算，界面上已没有它的滑杆，只经 `/effort` 命令），这两个入口各改一项。两者共用
// 同一条运行守卫（视图会话 running 时拒绝）。
func (bridge *Bridge) SetReasoningEffort(effort string) error {
	return bridge.deps.Switches.SetReasoningEffort(bridge.requestContext(), effort)
}

// SetLoopLimit 下发"跑多少轮"（composer 底部「循环次数」拉条）。
func (bridge *Bridge) SetLoopLimit(limit int) error {
	return bridge.deps.Switches.SetLoopLimit(bridge.requestContext(), limit)
}

// SetWindowAppearance 落盘"当前皮肤 + 由它派生的窗口材质"。前端在换肤回流时调用
// （材质由 window-treatment.js 的责任链确认），run_wails 在**下次建窗时**读回它决定
// 窗口要不要走透明/亚克力——Wails 没有运行时开关，所以换毛玻璃皮肤需要重启才生效。
//
// 它是纯本地副作用（写一个小 JSON），不碰 Application，因此不设运行守卫：换肤在任何
// 时刻都该能记住。落盘失败按原样返回给调用方（前端只记不弹），不阻断换肤本身。
func (bridge *Bridge) SetWindowAppearance(skin, treatment string) error {
	return writeWindowAppearance(bridge.appearancePath, windowAppearance{
		Skin:            strings.TrimSpace(skin),
		WindowTreatment: normalizeWindowTreatment(treatment),
	})
}

// IconPreferences 读回图标客制化偏好的权威读面（图标集 + 逐项覆盖的实况）。
//
// 它是纯本地读（一个小 JSON + 若干自定义 SVG），不碰 Application，因此不设运行守卫。
// 文件缺失 / 损坏 / 含未知词一律回落内置默认并出声（终端一行），不报错——
// 图标偏好永远不该阻断界面。
func (bridge *Bridge) IconPreferences() (protocol.IconPreferences, error) {
	return readIconPreferences(bridge.iconPreferencesPath)
}

// SetIconPreferences 落盘图标客制化偏好：整体图标集 + 逐项覆盖（工具图标 / 按钮图标）。
//
// 写路径**严格**：未知图标集、畸形覆盖语法、不安全的自定义图标名一律显式失败且不落盘
// （旧驱动或笔误发的词不许被静默降级吞掉）。落盘成功后返回解析好的读面：
// 自定义图标缺失或不是安全 SVG 时，状态是 missing / invalid 并出声，由前端降级到下一档。
//
// 落盘失败按原样返回给调用方（前端只记不弹），不阻断界面本身。
func (bridge *Bridge) SetIconPreferences(set string, overrides map[string]string) (protocol.IconPreferences, error) {
	normalized, err := protocol.NormalizeIconSet(set)
	if err != nil {
		return protocol.IconPreferences{}, err
	}
	for slot, spec := range overrides {
		if _, _, err := protocol.ParseIconOverrideSpec(spec); err != nil {
			return protocol.IconPreferences{}, fmt.Errorf("图标槽位 %q：%w", slot, err)
		}
	}
	if err := writeIconPreferences(bridge.iconPreferencesPath, normalized, overrides); err != nil {
		return protocol.IconPreferences{}, err
	}
	return resolveIconPreferences(bridge.iconPreferencesPath, normalized, overrides), nil
}

func (bridge *Bridge) Suggestions(input string) ([]dto.Suggestion, error) {
	return bridge.deps.Completion.Suggestions(bridge.requestContext(), input)
}

// ── 设置 → 应用（默认 plugin）────────────────────────────────────────
//
// 前端 app.js 的 invoke("SetDefaultPlugin") 对应 Bridge.SetDefaultPlugin。
// 权限 v2 S3c（2026-11-22）删除了角色权限面板的全部桥面（主代理向量读写 /
// 按角色向量读写 / 本会话覆盖 / 继承）：判定唯一收敛到 defaultpolicy.Judge。

// ── 会话 SSH（项目环境表 + 会话状态）─────────────────────────────────────────
//
// 两块分开，口径不混（2026-10-25 用户定调）：
//   · 环境表挂在**项目**上（dev / test / prod …）——连接信息的唯一事实源；
//     项目操作直接收项目 ID，与会话是否已经建立持久 binding 无关；
//   · 会话只持有首次固定、之后不可切换的环境名。
//
// 桥面照抄角色设置面的做法（端口在 dependencies.go 里由装配表绑定）。

// permissionRoleGroups 把账号列表按角色归并：返回角色顺序（按账号出现顺序，稳定）
// 与角色 → 账号列表。SetRoleAccount 用它校验"账号属于同名角色组"。
func permissionRoleGroups(accounts []protocol.AccountInfo) ([]string, map[string][]protocol.AccountInfo) {
	order := make([]string, 0, len(accounts)+len(dto.AccountRoleVocabulary()))
	groups := map[string][]protocol.AccountInfo{}
	// 四个标准 agent role 是角色表的固定骨架：即使某个角色今天没有账号，它的账号组
	// 仍然存在（空组），账号只是角色的子项，不能反过来决定角色是否存在。
	for _, role := range dto.AccountRoleVocabulary() {
		order = append(order, role)
		groups[role] = []protocol.AccountInfo{}
	}
	for _, account := range accounts {
		role := strings.TrimSpace(account.Role)
		if role == "" {
			// 兼容旧宿主快照：新快照总是携带显式 Role。
			role = string(dto.AccountRoleFromName(account.Name))
		}
		if _, ok := groups[role]; !ok {
			order = append(order, role)
			groups[role] = []protocol.AccountInfo{}
		}
		groups[role] = append(groups[role], account)
	}
	return order, groups
}

// permissionRoleInfoFor 组装「按角色」的一行：账号名 + 展示用供应商/模型 + 当前账号。
// 供应商/模型取第一个未禁用账号（只做展示，任何判定都不看它）。
//
// 权限 v2 S3c：权限向量字段已删除，这里不再读角色默认向量 / 生效向量 / 继承。
func permissionRoleInfoFor(role string, accounts []protocol.AccountInfo, current string) dto.PermissionRoleInfo {
	info := dto.PermissionRoleInfo{Role: role, Account: current}
	for _, account := range accounts {
		info.Accounts = append(info.Accounts, account.Name)
		if !account.Disabled && info.Model == "" {
			info.Provider, info.Model = account.Provider, account.Model
		}
	}
	return info
}

// ── 角色会话读面（团队看板用）────────────────────────────────────────
//
// 2026-10-12（J-1a）：本段原本是 Agent Team 子页的数据源（成员表 / 角色 CRUD /
// 工作顺序 / 团队库 / 员工库 / 母本 / 员工提示词），整条退场；只留下面两条**读者**
// （角色会话观察面 + teammate 实时会话），它们服务的是团队看板（teamwork，保留面）。
//
// sessionID 为空 = 当前视图会话（前端不必自己记会话号；会话切换后重拉即可）。
// 这些方法只做参数归一与窄转发，语义在 application 与存储侧。

// roleSessionTarget 解析目标会话：显式 ID 优先，空值取当前视图会话。
func (bridge *Bridge) roleSessionTarget(sessionID string) string {
	if trimmed := strings.TrimSpace(sessionID); trimmed != "" {
		return trimmed
	}
	return bridge.viewSnapshot().Session.ID
}

// teammateSessionLive 是上面两个读法的共同实现（同一份参数归一：只读、不写任何状态）。
func (bridge *Bridge) teammateSessionLive(roleSessionID string, offset, limit int, paginated bool) (dto.TeammateSessionLiveView, error) {
	if bridge.deps.WorkItems == nil {
		return dto.TeammateSessionLiveView{}, errors.New("当前 Application 未装配工作项读面")
	}
	roleSessionID = strings.TrimSpace(roleSessionID)
	if roleSessionID == "" {
		return dto.TeammateSessionLiveView{}, errors.New("会话号不能为空（工作项自己的会话号）")
	}
	if paginated {
		return bridge.deps.WorkItems.SessionPage(bridge.requestContext(), roleSessionID, offset, limit), nil
	}
	return bridge.deps.WorkItems.SessionLive(bridge.requestContext(), roleSessionID), nil
}

// PerfStats 返回性能追踪钩子的后端数据面（无内容指标：快照载荷体积/
// 会话规模/归档体积，供前端渲染进程对照）。
func (bridge *Bridge) PerfStats() (protocol.PerfStats, error) {
	return bridge.deps.Perf.PerfStats(bridge.requestContext())
}

// PromptLayers 返回当前会话注入的 prompt 前缀层（轨迹视图数据源）。
func (bridge *Bridge) PromptLayers() []dto.PromptLayer {
	if bridge == nil || bridge.deps.Prompts == nil {
		return nil
	}
	return bridge.deps.Prompts.Layers(bridge.requestContext())
}
