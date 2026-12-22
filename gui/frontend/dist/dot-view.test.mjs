import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { buildDotBindSpec, buildDotCreateSpec, dotChannelView, dotMasterView, dotStatusView, renderDotBoard, renderDotChatCreateForm, renderDotContactContextMenu, renderDotCreateStage, renderDotDispatchList, renderDotMemoryPanel, renderDotOpsPanel, renderDotPointers, renderDotTaskStrip, renderDotWindowList, renderDotWorkerPointers, renderDots } from "./dot-view.js";

// dot-view.test.mjs —— Dot（masteragent）渲染件的纯函数用例（与 scheduled-tasks-view.test.mjs 同款）。

test("renderDots 空表给出工作台直接交互引导文案（不以绑定 IM 渠道为主路径）", () => {
  const html = renderDots([], 8);
  assert.ok(html.includes("还没有 Dot"));
  assert.ok(html.includes("工作台开启独立会话"));
  assert.ok(!html.includes("绑定 IM 渠道后即可在聊天软件里驱动它"));
});

test("renderDots 展示名遮蔽 id + 运行态徽标（防裸 id 回归）", () => {
  const html = renderDots([{
    id: "dot-abcdef1234567890",
    name: "atlas",
    plugin: "atlas",
    project: "p-ops",
    status: "bound",
    channel: { platform: "telegram", chat_id: "42", title: "值班群" },
    master_session_ref: { kind: "main", session_id: "s-master-1234567890" },
    master_state: { state: "active", busy_reasons: ["subsession_alive"], subsessions: 2 }
  }], 8);
  // 防裸 id 约束的是**展示文本**：id 只允许出现在 data-* 属性（事件委托的
  // 机器可读键），title/sub 行必须是展示名；master 会话 id 走 data-dot-open。
  assert.ok(!html.includes(`<div class="dot-row-title">dot-abcdef`), "标题行不得裸 id");
  assert.ok(!html.includes(">dot-abcdef1234567890<"), "可见文本不得裸 id");
  assert.ok(!html.includes(">s-master-1234567890<"), "master 会话 id 不进可见文本");
  assert.ok(html.includes('data-dot-id="dot-abcdef1234567890"'), "动作键保留机器 id");
  assert.ok(html.includes('data-dot-open="s-master-1234567890"'), "行跳转键保留 master 会话 id");
  assert.ok(html.includes("atlas"));
  assert.ok(html.includes("已绑定"), "绑定状态徽标");
  assert.ok(html.includes("运行中"), "master 运行态徽标");
  assert.ok(html.includes("worker 在跑"), "busy 理由展示");
  assert.ok(!html.includes("dot-row-actions"), "联系人行内不再塞悬浮按钮条（动作收敛至右键菜单）");
  assert.ok(html.includes('data-identicon="agent:atlas"'), "Dot 行使用 identicon 头像");
  assert.ok(html.includes("工作台会话就绪"));
  assert.ok(html.includes("身份包 atlas"));
  assert.ok(html.includes("IM telegram:42（值班群）"));
  assert.ok(!html.includes("master 预算"), "D14/S24 废除身份上限后不再展示 master 预算旧文案");

  const unboundHtml = renderDots([{ id: "d2", name: "scout", status: "unbound" }], 8);
  assert.ok(!unboundHtml.includes("未绑定渠道"), "未绑定 IM 时不在主行刷屏提示");
  assert.ok(unboundHtml.includes("点击开启会话"));
  const ctxHtml = renderDotContactContextMenu({ id: "d2", name: "scout", status: "unbound" });
  assert.ok(ctxHtml.includes('data-dot-action="open"'), "右键菜单提供发消息入口");
  assert.ok(ctxHtml.includes('data-dot-action="settings"'), "右键菜单提供运维资料入口");
});

test("renderDots 按项目分组（用户语义），空项目归未分组", () => {
  const html = renderDots([
    { id: "d1", name: "atlas", project: "ops", status: "unbound" },
    { id: "d2", name: "scout", project: "ops", status: "unbound" },
    { id: "d3", name: "nomad", status: "unbound" }
  ], 8);
  const groupTitles = [...html.matchAll(/<div class="dot-group-title[^"]*">([^<]*)<\/div>/g)].map(m => m[1]);
  assert.deepEqual(groupTitles, ["ops", "未分组"], "分组标题按项目，空 = 未分组");
  const atlasAt = html.indexOf('data-dot-id="d1"');
  const scoutAt = html.indexOf('data-dot-id="d2"');
  const nomadAt = html.indexOf('data-dot-id="d3"');
  assert.ok(atlasAt < scoutAt && scoutAt < nomadAt, "同组行相邻，组间按序");
});

test("renderDots 选中态与行跳转键（工作台）", () => {
  const bound = {
    id: "d1", name: "atlas", status: "bound",
    master_session_ref: { kind: "main", session_id: "s-master-1" }
  };
  assert.ok(renderDots([bound], 8, "d1").includes("dot-row is-selected"), "选中行带 is-selected");
  assert.ok(!renderDots([bound], 8, "d2").includes("dot-row is-selected"), "未选中不带");
});

test("renderDotTaskStrip 进程行：状态徽标 + hover 详情 + 跳转键（防裸 id）", () => {
  const html = renderDotTaskStrip({
    dot: { id: "d1", name: "atlas", status: "bound", master_session_ref: { session_id: "s-master-1" } },
    master: { state: "active", busy_reasons: ["subsession_alive"], subsessions: 1 },
    board: {
      session_id: "s-master-1",
      work_items: [{
        id: "wi-1", name: "重构分片", role: "impl", status: "running", live: true,
        session_id: "s-wi-9", worktree: "wt/impl-9", gate: "等验收", next: "team_accept",
        note: "进行到一半", started_at: 1763653200
      }],
      members: [{ role: "impl", status: "running", worktree: "wt/impl-9", current_session_id: "s-wi-9", current_work_item: "重构分片", queue: ["收尾"] }],
      jobs: [{ handle: "j-1", title: "impl 回合", state: "running", role: "emp_impl" }]
    }
  });
  assert.ok(html.includes("masteragent atlas"), "master 头行");
  assert.ok(html.includes("运行中"), "master 状态词表");
  assert.ok(html.includes("worker 在跑"), "busy 展示");
  assert.ok(html.includes('data-jump-session="s-master-1"'), "master 会话跳转键");
  assert.ok(html.includes('data-jump-session="s-wi-9"'), "任务会话跳转键（work item + member 各一）");
  assert.ok(html.includes("重构分片"), "任务名");
  assert.ok(html.includes("进行中"), "任务状态词表（权威直陈）");
  assert.ok(html.includes('class="badge dot-task-live"'), "live 标记使用可读徽标而非裸符号");
  assert.ok(html.includes("worktree wt/impl-9"), "hover 上下文：worktree");
  assert.ok(html.includes("卡点 等验收"), "hover 上下文：gate");
  assert.ok(html.includes("干活中"), "worker 段状态");
  assert.ok(html.includes("impl 回合"), "作业段");
  assert.ok(!html.includes(">s-wi-9<"), "会话 id 不进可见文本");
  // 无会话引用的行不挂跳转键（没得跳就不要装能跳）。
  const bare = renderDotTaskStrip({ board: { work_items: [{ id: "wi-2", name: "未派发", status: "pending" }] } });
  assert.ok(!bare.includes("data-jump-session"), "无会话引用不挂跳转键");
  assert.ok(bare.includes("待派发"), "pending 词表");
});

test("renderDotTaskStrip 当前查看的会话行高亮（跳进去之后仍知道自己在哪）", () => {
  const payload = {
    board: { work_items: [{ id: "wi-1", name: "重构分片", status: "running", session_id: "s-wi-9" }] }
  };
  assert.ok(renderDotTaskStrip(payload, "s-wi-9").includes("dot-task-row is-current"), "当前会话行带 is-current");
  assert.ok(!renderDotTaskStrip(payload, "s-other").includes("is-current"), "别的会话不高亮");
});

test("renderDotTaskStrip 空看板与错误面如实显示", () => {
  const empty = renderDotTaskStrip({ dot: { name: "atlas" }, master: { state: "idle" }, board: { session_id: "s-master-1" } });
  assert.ok(empty.includes("当前没有派发的任务"), "空态引导");
  const error = renderDotTaskStrip({ dot: { name: "atlas" }, master: { state: "idle" }, board_error: "宿主未起" });
  assert.ok(error.includes("任务进程读不到"), "错误面");
  assert.ok(error.includes("宿主未起"), "原因原文");
});

test("renderDotBoard 权威状态直陈（不分组、不造判据）", () => {
  const html = renderDotBoard({
    dot: { id: "d1", name: "atlas", status: "bound" },
    master: { state: "active", busy_reasons: ["turn_active"], subsessions: 1 },
    board: {
      session_id: "s-master",
      work_items: [{ id: "wi-1", name: "重构分片", role: "impl", status: "running", live: true, note: "进行到一半" }],
      milestones: [{ id: "m-1", content: "首版分片落地", status: "open" }],
      jobs: [{ id: "j-1", title: "impl 回合", kind: "worker" }],
      scheduled_tasks: [{ id: "t-1", title: "每日巡检" }]
    }
  });
  assert.ok(html.includes("master：运行中"), "状态词表展示");
  assert.ok(html.includes("回合进行中"), "busy 展示");
  assert.ok(html.includes("进行中"), "权威状态直陈");
  assert.ok(html.includes("重构分片"), "任务名");
  assert.ok(html.includes('class="badge dot-task-live"'), "live 标记使用可读徽标而非裸符号");
  assert.ok(html.includes("首版分片落地"), "里程碑");
  assert.ok(html.includes("impl 回合"), "作业");
  assert.ok(html.includes("每日巡检"), "定时任务");
});

test("renderDotBoard 缺数据如实显示（不编造看板）", () => {
  const html = renderDotBoard({ dot: { id: "d1", name: "scout", status: "bound" }, board_error: "宿主未起" });
  assert.ok(html.includes("看板读不到"), "错误面");
  assert.ok(html.includes("宿主未起"), "原因原文");
});

test("renderDots 转义 HTML（注入面）", () => {
  const html = renderDots([{ id: "x", name: '<img src=x onerror=alert(1)>', status: "unbound" }], 8);
  assert.ok(!html.includes("<img"), "名字必须转义");
  assert.ok(html.includes("&lt;img"));
});

test("renderDotContactContextMenu unbound 给启动/删除，bound 同时保留停止与删除动作", () => {
  const html = renderDotContactContextMenu({ id: "d1", name: "scout", status: "unbound" });
  assert.ok(html.includes('data-dot-action="start"'));
  assert.ok(html.includes('data-dot-action="delete"'));
  assert.ok(!html.includes('data-dot-action="stop"'));
  const boundHtml = renderDotContactContextMenu({ id: "d2", name: "atlas", status: "bound", master_session_ref: { session_id: "s-d2" } });
  assert.ok(boundHtml.includes('data-dot-action="stop"'));
  assert.ok(boundHtml.includes('data-dot-action="delete"'));
});

test("buildDotCreateSpec / buildDotBindSpec 是表单 → 入参的唯一形状", () => {
  assert.deepEqual(buildDotCreateSpec({ name: " atlas ", plugin: " atlas ", project: " p1 " }),
    { name: "atlas", plugin: "atlas", projectID: "p1" });
  assert.deepEqual(buildDotBindSpec({ id: "d1", platform: "", chatID: " 42 ", title: " 值班 " }),
    { id: "d1", platform: "telegram", chatID: "42", title: "值班" });
});

test("状态与渠道词表兜底（未知值如实显示，不猜）", () => {
  assert.equal(dotStatusView({ status: "paused" }), "paused");
  assert.equal(dotChannelView({}), "未绑定渠道");
  assert.equal(dotMasterView({}), "—");
});

test("renderDotPointers 客场地删除动作置灰，主场可删除，防裸 id（v29 T4）", () => {
  const empty = renderDotPointers([], "dot-a");
  assert.ok(empty.includes("暂无受管辖的任务会话指针"));

  const html = renderDotPointers([
    {
      id: "ptr-1111",
      session_id: "sess-owner-1234567890",
      owner: "dot-a",
      grants: { "dot-b": ["continue", "end"] },
      state: "active",
      role: "owner"
    },
    {
      id: "ptr-2222",
      session_id: "sess-guest-9876543210",
      owner: "dot-x",
      grants: { "dot-a": ["continue", "end"] },
      state: "active",
      role: "guest"
    }
  ], "dot-a");

  assert.ok(html.includes("主场"), "owner 角色徽标");
  assert.ok(html.includes("客场"), "guest 角色徽标");
  assert.ok(html.includes("已分享 1"), "分享计数徽标");
  assert.ok(html.includes('disabled title="客场地不能删除会话"'), "客场地删除按钮必须置灰");
  assert.ok(!html.includes(">sess-owner-1234567890<"), "会话 id 不得裸露");
  assert.ok(!html.includes(">sess-guest-9876543210<"), "客场会话 id 不得裸露");
  assert.ok(html.includes('<svg class="icon"'), "动作必须使用 SVG 图标");
  assert.ok(!/[⏹▶📋🔗🗑⚙⏰⚠]/u.test(html), "不得出现 emoji 动作图标");
});

test("dot-view 全部渲染面使用 SVG 图标，零 emoji", () => {
  const emojiRe = /[⏹▶📋🔗🗑⚙⏰⚠]/u;
  const dotsHtml = renderDots([
    { id: "d1", name: "atlas", status: "bound", master_session_ref: { session_id: "s-1" } },
    { id: "d2", name: "scout", status: "unbound" }
  ], 8);
  const boardHtml = renderDotBoard({
    dot: { id: "d1", name: "atlas", status: "bound" },
    board: {
      work_items: [{ id: "w1", name: "t", status: "running" }],
      milestones: [{ id: "m1", content: "ms" }],
      jobs: [{ id: "j1", title: "job" }],
      scheduled_tasks: [{ id: "s1", title: "cron" }]
    }
  });
  const stripHtml = renderDotTaskStrip({
    dot: { id: "d1", name: "atlas", master_session_ref: { session_id: "s-1" } },
    master: { state: "active" },
    board: {
      work_items: [{ id: "w1", name: "t", status: "running", interrupted: true }],
      jobs: [{ handle: "j1", title: "job", state: "running" }],
      scheduled_tasks: [{ id: "s1", title: "cron" }]
    }
  });
  for (const html of [dotsHtml, boardHtml, stripHtml]) {
    assert.ok(html.includes('<svg class="icon"'), "必须渲染 SVG icon");
    assert.ok(!emojiRe.test(html), "渲染输出不得含 emoji");
  }
});

test("Batch 2/3：新建群聊表单、群管理操作（Guest 解散置灰）、派发刹停、权限墙引导与专属记忆/Dream 页签", () => {
  const formHtml = renderDotChatCreateForm([
    { id: "dot-fe", name: "fe" },
    { id: "dot-be", name: "be" }
  ], "dot-fe", "group");
  assert.ok(formHtml.includes('data-chat-create-kind="group"'));
  assert.ok(formHtml.includes('name="owner_dot_id"'));
  assert.ok(formHtml.includes('name="member_dot_ids"'));
  assert.ok(formHtml.includes('name="coordinator_dot_id"'));

  const winHtmlOwner = renderDotWindowList({ id: "dot-fe", name: "fe" }, [{
    session_id: "cs-g1", kind: "group", title: "联调群", owner_dot_id: "dot-fe", members: ["dot-fe", "dot-be"]
  }]);
  assert.ok(winHtmlOwner.includes('data-chat-action="invite"'));
  assert.ok(winHtmlOwner.includes('data-chat-action="leave"'));
  assert.ok(winHtmlOwner.includes('data-chat-action="delete"'));
  assert.ok(!winHtmlOwner.includes('data-chat-action="delete" data-chat-session="cs-g1" disabled'), "Owner 解散按钮应可点");

  const winHtmlGuest = renderDotWindowList({ id: "dot-be", name: "be" }, [{
    session_id: "cs-g1", kind: "group", title: "联调群", owner_dot_id: "dot-fe", members: ["dot-fe", "dot-be"]
  }]);
  assert.ok(winHtmlGuest.includes('data-chat-action="delete" data-chat-session="cs-g1" disabled'), "Guest 解散按钮必须置灰");

  const dispatchHtml = renderDotDispatchList([{
    dispatch_id: "dsp-1", owner_dot_id: "dot-fe", key_session_id: "cs-g1",
    instruction_summary: "修复登录接口", aggregate_state: "running", unread_count: 1,
    workers: [
      { worker_session_id: "s-w1", role_id: "backend", status: "running", delivery_read_state: "none" },
      { worker_session_id: "s-w2", role_id: "frontend", status: "blocked_permission", delivery_read_state: "unread" }
    ]
  }]);
  assert.ok(dispatchHtml.includes('data-dispatch-cancel="dsp-1"'), "running 派发单必须有刹停按钮");
  assert.ok(dispatchHtml.includes('data-worker-resume-guide="s-w2"'), "blocked_permission Worker 必须有去会话确认引导");

  const memHtml = renderDotMemoryPanel({ id: "dot-fe", name: "fe" }, {
    last_dream_at: "2026-12-01T10:00:00Z",
    memories: [{ name: "login.md", snippet: "登录 token 约定", updated_at: "2026-12-01 10:00" }],
    digests: [{ session_id: "cs-g1", role: "owner", digest: "联调群已确定使用 access_token" }]
  });
  assert.ok(memHtml.includes("2026-12-01T10:00:00Z"));
  assert.ok(memHtml.includes("login.md"));
  assert.ok(memHtml.includes("联调群已确定使用 access_token"));

  const appSrc = readFileSync(new URL("./app.js", import.meta.url), "utf8");
  assert.ok(appSrc.includes('payload.kind === "dot.board.worker_settled"'), "app.js 必须响应 dot.board.worker_settled 实时刷新看板");
});

test("回归：syncDotPanels 不得引用未声明变量 sessions（保存运维设定时 ReferenceError: sessions is not defined）", () => {
  const appSrc = readFileSync(new URL("./app.js", import.meta.url), "utf8");
  assert.ok(!appSrc.includes("renderDotDockPanels({ records, chats: sessions,"), "syncDotPanels 不得传未声明的 sessions");
  assert.ok(appSrc.includes("renderDotDockPanels({ records, chats: selectedSessions,"), "syncDotPanels 应传 selectedSessions");
  assert.ok(appSrc.includes("dot.merged_routing_summary"), "dot_system 优化提示词应读取 merged_routing_summary");
});

test("回归：app.js 不得引用未声明的全局 activeSessionID（防止 syncDotPanels 与提示词优化触发 ReferenceError）", () => {
  const appSrc = readFileSync(new URL("./app.js", import.meta.url), "utf8");
  assert.ok(
    !appSrc.includes("renderDotChatHeader({ dot, sessions: dotUnifiedSessions, activeSessionID })"),
    "syncDotPanels 不得传未声明的 activeSessionID"
  );
  assert.ok(
    !appSrc.includes("target.sessionID || activeSessionID"),
    "requestPromptOptimization 不得引用未声明的 activeSessionID"
  );
  assert.ok(
    !appSrc.includes("sessionID: activeSessionID"),
    "提示词优化入口不得引用未声明的 activeSessionID"
  );
});

test("回归：Dots 工作台收起为胶囊时不得被 CSS 强制隐藏 #right-overview-capsule", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  assert.ok(
    !/html\[data-workspace-mode="dots"\]\s+#right-overview-capsule\s*\{\s*display:\s*none\s*!important/.test(css),
    "dots 形态下不得强制 display:none 隐藏 #right-overview-capsule（最小化浮岛后必须保留胶囊入口）"
  );
});

test("回归：.dot-icon-btn 必须显式声明前景色与几何，避免被 Pico button 覆盖导致关闭图标不可见", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const match = css.match(/\.dot-icon-btn\s*\{([^}]*)\}/);
  assert.ok(match, "styles.css 必须定义 .dot-icon-btn");
  const body = match[1];
  assert.match(body, /color:\s*var\(--muted\)/, ".dot-icon-btn 必须显式设置可见前景色 color: var(--muted)");
  assert.match(body, /padding:\s*0/, ".dot-icon-btn 必须清零 Pico padding");
  assert.match(body, /width:\s*28px/, ".dot-icon-btn 必须声明固定图标按钮宽度");
});

test("回归：Dot 项目管理区以表格 + 「+」按钮打开二级弹窗（不再在表头堆放已有工作区下拉和选择文件夹按钮）", () => {
  const html = renderDotOpsPanel(
    {
      id: "dot-test",
      name: "test",
      plugin: "software-engineering",
      status: "bound",
      project_map: [{ workspace_id: "ws-1", project_name: "seelex_feed", root_path: "G:\\Project\\seelex_feed", responsibility_note: "" }]
    },
    ["software-engineering"],
    [{ id: "ws-1", name: "seelex_feed", root_path: "G:\\Project\\seelex_feed" }]
  );
  assert.ok(html.includes("data-dot-route-add"), "表格下方必须提供 + 添加按钮");
  assert.ok(!html.includes("data-dot-add-existing-ws"), "表头不得再塞 inline <select> 下拉框");
  assert.ok(!html.includes("data-dot-pick-folder"), "表头不得再塞 inline 选择文件夹按钮");
  const indexHtml = readFileSync(new URL("./index.html", import.meta.url), "utf8");
  assert.ok(indexHtml.includes('id="dot-workspace-picker-modal"'), "index.html 必须包含 Dot 项目管理二级弹窗");
  assert.ok(indexHtml.includes('id="dot-ws-picker-list"'), "二级弹窗必须列出已有工作区");
  assert.ok(indexHtml.includes('id="dot-ws-picker-folder"'), "二级弹窗必须提供选择文件夹入口");
});

test("回归：Agent 工作台保留对话/轨迹切换栏，且与 project-session 统一左对齐", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  assert.ok(
    !/html\[data-workspace-mode="dots"\]\s+#conversation-tabs\b/.test(css),
    "dots 形态不得隐藏 #conversation-tabs，必须允许在对话与轨迹间切换"
  );
  const tabBar = css.match(/\.conversation-tabs\s*\{([^}]*)\}/);
  assert.ok(tabBar, "styles.css 必须定义 .conversation-tabs");
  assert.match(tabBar[1], /justify-content:\s*flex-start/, ".conversation-tabs 必须显式左对齐（覆盖 Pico nav 的 space-between）");
});

test("回归：Dot 运维资料卡双栏支持拖拽改变宽度（splitter + CSS 变量），且项目管理移除键与行高持平居中", () => {
  const html = renderDotOpsPanel(
    {
      id: "dot-test",
      name: "test",
      plugin: "software-engineering",
      status: "bound",
      project_map: [{ workspace_id: "ws-1", project_name: "seelex_feed", root_path: "G:\\Project\\seelex_feed", responsibility_note: "" }]
    },
    ["software-engineering"],
    [{ id: "ws-1", name: "seelex_feed", root_path: "G:\\Project\\seelex_feed" }]
  );
  assert.ok(html.includes('data-dot-ops-splitter'), "Dot 运维资料卡双栏之间必须渲染可拖拽分隔条");
  assert.ok(html.includes('role="separator"') && html.includes('aria-orientation="vertical"'), "分隔条必须声明垂直 separator 语义");

  const createHtml = renderDotCreateStage(["software-engineering"], []);
  assert.ok(createHtml.includes('data-dot-ops-splitter'), "新建 Dot 双栏同样提供可拖拽分隔条");

  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const gridMatch = css.match(/\.dot-ops-grid\s*\{([^}]*)\}/);
  assert.ok(gridMatch, "styles.css 必须定义 .dot-ops-grid");
  assert.match(gridMatch[1], /--dot-ops-left-fr/, ".dot-ops-grid 必须通过 CSS 变量支持拖拽列宽");
  assert.match(gridMatch[1], /--dot-ops-right-fr/, ".dot-ops-grid 必须通过 CSS 变量支持拖拽列宽");

  const splitterMatch = css.match(/\.dot-ops-splitter\s*\{([^}]*)\}/);
  assert.ok(splitterMatch, "styles.css 必须定义 .dot-ops-splitter");
  assert.match(splitterMatch[1], /cursor:\s*col-resize/, ".dot-ops-splitter 必须使用 col-resize 光标");

  const removeMatch = css.match(/\.app-shell\s+\.dot-route-row\s+\.icon-button\[data-dot-route-remove\]\s*\{([^}]*)\}/);
  assert.ok(removeMatch, "项目管理移除按钮选择器必须压过 .app-shell .icon-button.subtle 的 24px 固定尺寸");
  assert.match(removeMatch[1], /width:\s*100%/, "移除按钮宽度必须填满列");
  assert.match(removeMatch[1], /height:\s*100%/, "移除按钮高度必须与行持平");
  assert.match(removeMatch[1], /place-items:\s*center/, "移除按钮图标必须垂直水平居中");
});

test("Worker chip 与 Worker 指针展示工作区名而不是裸 ws-id", () => {
  const records = [{
    dispatch_id: "dsp-1", instruction_summary: "修复登录接口", aggregate_state: "done",
    workers: [{ worker_session_id: "s-w1", role_id: "backend-coding", target_workspace_id: "ws-raw-id", status: "done" }]
  }];
  const names = { "ws-raw-id": "payments-api" };
  const dispatchHtml = renderDotDispatchList(records, { workspaceNames: names });
  assert.ok(dispatchHtml.includes("payments-api"), "派发单 Worker chip 必须展示工作区名");
  assert.ok(!dispatchHtml.includes("ws-raw-id"), "派发单 Worker chip 不得主要展示裸 ws-id");
  const pointersHtml = renderDotWorkerPointers(records, [], { workspaceNames: names });
  assert.ok(pointersHtml.includes("payments-api"), "Worker 指针行必须展示工作区名");
  assert.ok(!pointersHtml.includes("ws-raw-id"), "Worker 指针行不得主要展示裸 ws-id");
});

test("app.js 响应派发/完工/刹停板级事件刷新当前 Dot 看板", () => {
  const appSrc = readFileSync(new URL("./app.js", import.meta.url), "utf8");
  for (const kind of ["dot.board.worker_settled", "dot.board.dispatched", "dot.board.cancelled"]) {
    assert.ok(appSrc.includes(kind), `app.js 必须响应 ${kind} 实时刷新看板`);
  }
});
