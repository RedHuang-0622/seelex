//go:build gui

package test

// gui_user_journey_test.go —— **用户习惯级**验收：按界面的真实调用顺序走一遍桥面。
//
// 为什么不是"端口空参冒烟"：用户不会空参调 `dot.dispatch.create`。用户是
// 「进聊天页 → 看会话列表 → 切到 Agent 工作台 → 看现有 Dot → 建一个 → 改提示词与
// 多项目路由 → 绑渠道 → 解绑 → 看群聊/指针/任务看板 → 删掉这个 Dot」。
// 本用例按前端**真实 invoke 的名字与参数个数**把这条路径走一遍
// （`DotList` / `DotCreate` / `DotUpdate` / `DotBindChannel` / `DotUnbindChannel` /
// `DotBoard` / `DotChatSessions` / `DotPointers` / `DotTaskBoard` / `DotDelete`），
// 断言每一步的**用户可见结果**：列表里出现/消失、字段被改、空表不是错误、
// 重名被拒是可见提示。
//
// 数据面：默认用**当前开发数据根**（dist/seelex-gui-dev/.seelex/sessions），
// 可用 `SEELEX_JOURNEY_STORE` 指到别处。为了不碰已有 Dot：
//   - 只用唯一名字 `journey-<unixnano>` 建一个，结尾删掉，`t.Cleanup` 兜底；
//   - 默认**不启动 master**（`DotStart` 会 spawn 真 sessiond 并写 master 会话），
//     需要时 `SEELEX_JOURNEY_WAKE=1` 打开，且会在用例里立刻 `DotStop`；
//   - 聊天页只做只读的 `ListSessions` / `Snapshot`：不 `ResumeSession`（会唤醒宿主）。
//
// 板子是**本用例亲手起的**（临时状态目录 + 独立管道），不复用开发 GUI 的连接；
// 但存储路径指向开发数据根——所以它会像开发 GUI 启动一样跑一遍幂等迁移/重建索引。
//
// 运行：go test -tags gui ./test/ -run TestGUIUserJourney -v -count=1
//
// 为什么必须带 `-tags gui`：装配入口 `entry.SplitAttachGUI` 在 gui 构建标签下
// （split 形态的唯一装配点），用例不另写一份端口映射表。

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/gui"
)

// journeyDefaultStore 是"当前开发数据根"的存储路径（cwd 已由 TestMain 切到仓库根）。
const journeyDefaultStore = "dist/seelex-gui-dev/.seelex/sessions"

// TestGUIUserJourneyDots 是 Agent 工作台的用户路径。
func TestGUIUserJourneyDots(t *testing.T) {
	storePath := strings.TrimSpace(os.Getenv("SEELEX_JOURNEY_STORE"))
	if storePath == "" {
		// 默认在隔离 TempDir 全跑，绝不触碰或污染 dist/seelex-gui-dev/.seelex 真实用户数据。
		storePath = filepath.Join(t.TempDir(), "sessions")
		if err := os.MkdirAll(storePath, 0o700); err != nil {
			t.Fatalf("创建临时存储目录失败: %v", err)
		}
	} else if _, err := os.Stat(storePath); err != nil {
		t.Skipf("指定数据根不存在（%s）", storePath)
	}

	bridge := journeyBridge(t, storePath)

	// ── 步骤 0：用户打开聊天页（只读） ────────────────────────────────
	sessions := bridge.ListSessions()
	step(t, "打开聊天页：ListSessions", "会话 %d 条", len(sessions))
	snapshot, err := bridge.Snapshot()
	if err != nil {
		// 当前视图会话可能是空/休眠：用户看到的是空对话区，不是崩溃。
		step(t, "打开聊天页：Snapshot", "按现状返回错误（空视图）: %v", err)
	} else {
		step(t, "打开聊天页：Snapshot", "revision=%d · 会话 %d 条 · 消息 %d 条",
			snapshot.Revision, len(snapshot.Sessions), len(snapshot.Conversation))
	}

	// ── 步骤 1：切到 Agent 工作台，先看现有 Dot ───────────────────────
	before, err := bridge.DotList()
	if err != nil {
		t.Fatalf("DotList 失败（用户会看到空白工作台）：%v", err)
	}
	existing := len(before.Dots)
	step(t, "切到 Agent 工作台：DotList", "现有 Dot %d 个 · bound 上限 %d", existing, before.PinnedLimit)

	// ── 步骤 2：建一个 Dot（用户填名字/身份包） ───────────────────────
	name := fmt.Sprintf("journey-%d", time.Now().UnixNano())
	created, err := bridge.DotCreate(name, "", "")
	if err != nil {
		t.Fatalf("DotCreate(%q) 失败：%v", name, err)
	}
	if created.ID == "" || created.Name != name {
		t.Fatalf("DotCreate 回执不完整：%+v", created)
	}
	if created.Status != dto.DotStatusUnbound {
		t.Fatalf("新建 Dot 应为 unbound，得到 %q", created.Status)
	}
	createdID := created.ID
	t.Cleanup(func() {
		// 兜底：中途失败也要把自己的 Dot 删掉（不碰别人的）。
		if _, err := bridge.DotDelete(createdID); err == nil {
			t.Logf("cleanup：已删除 %s", createdID)
		}
		// 板侧 delete 只删 dot.json、保留 dots/<id>/ 目录（对话/记忆可能还在）。
		// 本用例的 Dot 没有对话，目录删完就是空的：顺手收掉，别让开发数据根
		// 每跑一次验收就多一个空目录。非空时 os.Remove 会失败——那正是"还有东西，
		// 别删"的信号，忽略即可。
		_ = os.Remove(filepath.Join(filepath.Dir(storePath), "dots", createdID))
	})
	step(t, "新建 Dot：DotCreate", "id=%s name=%s status=%s", created.ID, created.Name, created.Status)

	// 用户会立刻在列表里找它（前端 refreshDotPanel 的同一调用）。
	afterCreate, err := bridge.DotList()
	if err != nil {
		t.Fatalf("建完 Dot 后 DotList 失败：%v", err)
	}
	if !hasDot(afterCreate.Dots, createdID) {
		t.Fatalf("新建的 Dot 没出现在列表里：%+v", afterCreate.Dots)
	}
	if len(afterCreate.Dots) != existing+1 {
		t.Fatalf("列表数量应为 %d，得到 %d", existing+1, len(afterCreate.Dots))
	}
	step(t, "回到列表：DotList", "新 Dot 已出现（%d 个）", len(afterCreate.Dots))

	// 重名是用户最容易撞的一下：必须是**看得懂的拒绝**，不是静默覆盖。
	if _, err := bridge.DotCreate(name, "", ""); err == nil {
		t.Fatal("重名建 Dot 必须被拒（否则用户会以为建了两个）")
	} else {
		step(t, "重名建 Dot：DotCreate", "按契约拒绝：%v", err)
	}

	// ── 步骤 3：运维面板改提示词 + 多项目路由，保存 ─────────────────
	// 参数个数与 app.js 的 `invoke("DotUpdate", id, name, plugin, prompt, summary, projects)`
	// 逐字一致（源：gui/frontend/dist/app.js 运维面板保存键）。
	projects := []dto.ProjectRouteEntry{
		{WorkspaceID: "proj-journey", ProjectName: "验收项目", ResponsibilityNote: "验收期间由我负责"},
	}
	updated, err := bridge.DotUpdate(createdID, name, "", "你是验收域管家", "验收归我", projects)
	if err != nil {
		t.Fatalf("DotUpdate 失败：%v", err)
	}
	if updated.CustomPrompt != "你是验收域管家" || updated.MergedRoutingSummary != "验收归我" {
		t.Fatalf("更新后的投影没回显提示词/合并说明：%+v", updated)
	}
	if len(updated.ProjectMap) != 1 || updated.ProjectMap[0].WorkspaceID != "proj-journey" {
		t.Fatalf("逐项目路由没落上：%+v", updated.ProjectMap)
	}
	step(t, "运维面板保存：DotUpdate", "提示词/合并说明/1 条路由已回显")

	// 用户切走再切回（列表重新拉）：改动必须还在。
	afterUpdate, err := bridge.DotList()
	if err != nil {
		t.Fatalf("改完 DotList 失败：%v", err)
	}
	view, ok := findDot(afterUpdate.Dots, createdID)
	if !ok {
		t.Fatalf("更新后 Dot 从列表消失：%+v", afterUpdate.Dots)
	}
	if view.CustomPrompt != "你是验收域管家" || len(view.ProjectMap) != 1 {
		t.Fatalf("重新拉列表后改动丢了：%+v", view)
	}
	step(t, "切走再切回：DotList", "改动仍在（持久化生效）")

	// ── 步骤 4：右栏三页（群聊 Todo / Dot Todo / Worker 指针） ──────
	// 新建的 Dot 没有群聊、没有派发、没有指针：三页都应是**空表而不是错误**。
	chats, err := bridge.DotChatSessions(createdID)
	if err != nil {
		t.Fatalf("DotChatSessions 失败（用户会看到右栏报错）：%v", err)
	}
	pointers, err := bridge.DotPointers(createdID)
	if err != nil {
		t.Fatalf("DotPointers 失败：%v", err)
	}
	dispatches, err := bridge.DotTaskBoard(createdID, false)
	if err != nil {
		t.Fatalf("DotTaskBoard 失败：%v", err)
	}
	step(t, "右栏三页", "群聊 %d · 指针 %d · 派发单 %d", len(chats), len(pointers), len(dispatches))
	if len(chats) != 0 || len(pointers) != 0 || len(dispatches) != 0 {
		t.Fatalf("新建 Dot 不该自带群聊/指针/派发：%d/%d/%d", len(chats), len(pointers), len(dispatches))
	}

	// 点阅即消费（markRead=true）也不能对空账本报错。
	if _, err := bridge.DotTaskBoard(createdID, true); err != nil {
		t.Fatalf("DotTaskBoard(markRead=true) 失败：%v", err)
	}
	step(t, "点阅即消费：DotTaskBoard(markRead)", "空账本下幂等")

	// 任务运行看板：没有 master 时只回 dot 自身（board 区为空），不是错误。
	board, err := bridge.DotBoard(createdID)
	if err != nil {
		t.Fatalf("DotBoard 失败：%v", err)
	}
	if _, ok := board["dot"]; !ok {
		t.Fatalf("DotBoard 回执缺 dot：%+v", board)
	}
	if _, hasMaster := board["master"]; hasMaster {
		t.Fatalf("未启动的 Dot 不该有 master 运行态：%+v", board)
	}
	step(t, "任务运行看板：DotBoard", "只有 dot 自身，无 master（符合未启动状态）")

	// ── 步骤 5：渠道绑定 / 解绑（运维面板的渠道行） ─────────────────
	bound, err := bridge.DotBindChannel(createdID, "telegram", "journey-chat", "验收值班群")
	if err != nil {
		t.Fatalf("DotBindChannel 失败：%v", err)
	}
	if bound.Channel == nil || bound.Channel.Platform != "telegram" || bound.Channel.ChatID != "journey-chat" {
		t.Fatalf("绑定后投影没有渠道：%+v", bound.Channel)
	}
	step(t, "运维面板绑渠道：DotBindChannel", "%s/%s", bound.Channel.Platform, bound.Channel.ChatID)

	unbound, err := bridge.DotUnbindChannel(createdID)
	if err != nil {
		t.Fatalf("DotUnbindChannel 失败：%v", err)
	}
	if unbound.Channel != nil {
		t.Fatalf("解绑后不该再有渠道：%+v", unbound.Channel)
	}
	step(t, "运维面板解绑渠道：DotUnbindChannel", "渠道已清空")

	// ── 步骤 6：启动 / 停止（默认跳过：会 spawn 真 sessiond） ────────
	if os.Getenv("SEELEX_JOURNEY_WAKE") == "1" {
		started, err := bridge.DotStart(createdID)
		if err != nil {
			t.Fatalf("DotStart 失败：%v", err)
		}
		if started.MasterSessionRef == nil || started.MasterSessionRef.SessionID == "" {
			t.Fatalf("启动后没有 master 会话引用：%+v", started)
		}
		step(t, "启停面板：DotStart", "master=%s", started.MasterSessionRef.SessionID)
		stopped, err := bridge.DotStop(createdID)
		if err != nil {
			t.Fatalf("DotStop 失败：%v", err)
		}
		if stopped.MasterSessionRef != nil {
			t.Fatalf("停止后仍有 master 引用：%+v", stopped.MasterSessionRef)
		}
		step(t, "启停面板：DotStop", "master 已解绑")
	} else {
		step(t, "启停面板：DotStart/DotStop", "SKIP（会 spawn 真 sessiond；SEELEX_JOURNEY_WAKE=1 打开）")
	}

	// ── 步骤 7：删掉这个 Dot（列表里消失，再删会拒绝） ──────────────
	deleted, err := bridge.DotDelete(createdID)
	if err != nil {
		t.Fatalf("DotDelete 失败：%v", err)
	}
	if deleted.ID != createdID {
		t.Fatalf("删除回执 dot 不符：%+v", deleted)
	}
	afterDelete, err := bridge.DotList()
	if err != nil {
		t.Fatalf("删除后 DotList 失败：%v", err)
	}
	if hasDot(afterDelete.Dots, createdID) {
		t.Fatal("删除后 Dot 还在列表里")
	}
	if len(afterDelete.Dots) != existing {
		t.Fatalf("删除后列表数量应回到 %d，得到 %d", existing, len(afterDelete.Dots))
	}
	step(t, "删除 Dot：DotDelete", "列表回到 %d 个，已消失", len(afterDelete.Dots))

	if _, err := bridge.DotDelete(createdID); err == nil {
		t.Fatal("重复删除必须被拒（幂等语义由 stop 承担，delete 不是静默成功）")
	} else {
		step(t, "重复删除：DotDelete", "按契约拒绝：%v", err)
	}

	// ── 步骤 8（Layer 3 扩展）：多 Dot 群聊全旅程（建群/拉人/顺位继承/客场拒删/主场可删/专属记忆）──
	dFE, err := bridge.DotCreate("journey-fe", "", "")
	if err != nil {
		t.Fatalf("DotCreate(fe): %v", err)
	}
	dLead, err := bridge.DotCreate("journey-lead", "", "")
	if err != nil {
		t.Fatalf("DotCreate(lead): %v", err)
	}
	dBE, err := bridge.DotCreate("journey-be", "", "")
	if err != nil {
		t.Fatalf("DotCreate(be): %v", err)
	}
	dQA, err := bridge.DotCreate("journey-qa", "", "")
	if err != nil {
		t.Fatalf("DotCreate(qa): %v", err)
	}
	t.Cleanup(func() {
		for _, id := range []string{dFE.ID, dLead.ID, dBE.ID, dQA.ID} {
			_, _ = bridge.DotDelete(id)
		}
	})

	group, err := bridge.DotChatCreate(dFE.ID, "group", "全旅程联调群", dLead.ID, []string{dFE.ID, dLead.ID, dBE.ID})
	if err != nil {
		t.Fatalf("DotChatCreate(group): %v", err)
	}
	if group.Kind != dto.DotChatKindGroup || group.OwnerDotID != dFE.ID || group.CoordinatorDotID != dLead.ID {
		t.Fatalf("建群回执不符：%+v", group)
	}
	step(t, "新建项目群聊：DotChatCreate", "session=%s owner=%s coord=%s", group.SessionID, group.OwnerDotID, group.CoordinatorDotID)

	invited, err := bridge.DotChatInvite(group.SessionID, dFE.ID, dQA.ID, "member")
	if err != nil {
		t.Fatalf("DotChatInvite: %v", err)
	}
	if len(invited.Members) != 4 {
		t.Fatalf("拉人后成员数期望 4，实得 %d", len(invited.Members))
	}
	step(t, "拉 Dot 入群：DotChatInvite", "members=%d", len(invited.Members))

	afterLeave, err := bridge.DotChatLeave(group.SessionID, dFE.ID)
	if err != nil {
		t.Fatalf("DotChatLeave(owner): %v", err)
	}
	if afterLeave.OwnerDotID != dLead.ID {
		t.Fatalf("S25 Owner 顺位继承期望 %s，实得 %s", dLead.ID, afterLeave.OwnerDotID)
	}
	step(t, "Owner 退群顺位继承：DotChatLeave", "new_owner=%s", afterLeave.OwnerDotID)

	if _, err := bridge.DotChatDelete(group.SessionID, dBE.ID); err == nil || !strings.Contains(err.Error(), "guest_cannot_delete") {
		t.Fatalf("客场成员删群应报 guest_cannot_delete，实得: %v", err)
	}
	step(t, "客场拒删：DotChatDelete(guest)", "按契约拒绝 guest_cannot_delete")

	if ok, err := bridge.DotChatDelete(group.SessionID, dLead.ID); err != nil || !ok {
		t.Fatalf("新 Owner 删群失败: ok=%v err=%v", ok, err)
	}
	step(t, "新 Owner 解散群：DotChatDelete(owner)", "删除成功")

	if mem, err := bridge.DotMemorySummary(dLead.ID); err != nil || mem["dot_id"] != dLead.ID {
		t.Fatalf("DotMemorySummary 失败: %v %+v", err, mem)
	}
	step(t, "专属记忆与 Dream 读面：DotMemorySummary", "空目录返回合法投影")
}

// journeyBridge 起一台真板、按 split 形态的唯一装配点拿到 deps，并建出真桥。
//
// 收尾用 t.Cleanup 而不是 defer：清理是 LIFO——用例里后登记的「删掉自己的 Dot」
// 会先跑，桥和板后关。defer 会反过来（先关板），让中途 panic 时的兜底删除打在
// 已断开的桥上，测试 Dot 就残留在开发数据根里（2026-11-30 首跑踩过）。
func journeyBridge(t *testing.T, storePath string) *gui.Bridge {
	t.Helper()
	stateDir := t.TempDir()
	pipePath := driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version: "gui-journey", Out: io.Discard, StateDir: stateDir,
		PipePath: pipePath, StorePath: storePath, BootID: "boot-gui-journey", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("起板失败（数据根 %s）：%v", storePath, err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	attached, err := entry.SplitAttachGUI(ctx, entry.SplitOptions{
		StateDir: stateDir, PipePath: pipePath, Version: "gui-journey", Out: io.Discard,
	})
	closeAll := func() {
		attached.Close()
		_ = app.Shutdown()
		<-served
	}
	if err != nil {
		_ = app.Shutdown()
		<-served
		t.Fatalf("split 装配 GUI 失败：%v", err)
	}
	bridge, err := gui.NewBridge(attached.Deps, gui.Options{
		Title: "用户旅程验收", Version: "gui-journey", ProjectRoot: journeyProjectRoot(),
	})
	if err != nil {
		closeAll()
		t.Fatalf("建桥失败：%v", err)
	}
	t.Cleanup(closeAll)
	return bridge
}

// journeyProjectRoot 是 GUI 显示用的项目根（桥只拿它做展示，不参与落盘）。
func journeyProjectRoot() string {
	root, err := filepath.Abs(".")
	if err != nil {
		return ""
	}
	return root
}

func step(t *testing.T, name, format string, args ...any) {
	t.Helper()
	t.Logf("✓ %-28s %s", name, fmt.Sprintf(format, args...))
}

func hasDot(dots []dto.DotView, id string) bool {
	_, ok := findDot(dots, id)
	return ok
}

func findDot(dots []dto.DotView, id string) (dto.DotView, bool) {
	for _, dot := range dots {
		if dot.ID == id {
			return dot, true
		}
	}
	return dto.DotView{}, false
}
