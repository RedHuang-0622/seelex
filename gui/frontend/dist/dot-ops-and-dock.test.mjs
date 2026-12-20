import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import {
  groupDispatchesByChat,
  renderDotDispatchList,
  renderDotOpsPanel,
  renderDotWindowList,
  renderDotWorkerPointers
} from "./dot-view.js";

// dot-ops-and-dock.test.mjs —— Agent 工作台（dots 形态）的左右栏判据（v30）：
//   左栏 = Dot 运维（能力 + 项目管理 + 渠道 + 启停）→ Dots 列表 → 会话（私聊/群聊/传唤）；
//   右栏 = #dot-dock 三页（群聊 Todo / Dot Todo / Worker 指针），不复用 workeragent 组件。
// 群聊 Todo 的唯一过滤判据是 groupDispatchesByChat（按 K 锚点会话的 kind）。

const DIR = dirname(fileURLToPath(import.meta.url));

const dot = {
  id: "dot-atlas", name: "atlas", plugin: "atlas-pack", status: "bound",
  custom_prompt: "你是结算域管家",
  merged_routing_summary: "结算归我，网关归 vesper",
  project_map: [
    { workspace_id: "proj-a", project_name: "结算", responsibility_note: "结算与对账" },
    { workspace_id: "proj-b", responsibility_note: "网关与平台" }
  ],
  channel: { platform: "telegram", chat_id: "42", title: "值班群" }
};

test("左栏运维：能力面（身份包/提示词/优化入口/启停）与项目管理（逐项目路由行）都是真控件", () => {
  const html = renderDotOpsPanel(dot);
  assert.ok(html.includes("atlas-pack"), "身份包只读展示");
  assert.ok(html.includes('id="dot-custom-prompt-input"'), "自定义提示词输入框");
  assert.ok(html.includes('data-optimize-prompt="dot_system"'), "优化入口复用对比预览卡");
  assert.ok(html.includes("dot-route-row"), "逐项目路由行");
  assert.ok(html.includes('value="proj-a"') && html.includes("结算与对账"), "路由行带 workspace 与责任说明");
  assert.ok(html.includes("data-dot-route-add"), "可加项目");
  assert.ok(html.includes("data-dot-route-remove"), "可删项目");
  assert.ok(html.includes("结算归我，网关归 vesper"), "合并路由说明回显");
  assert.ok(html.includes("data-dot-ops-save"), "保存键");
  assert.ok(html.includes("data-dot-ops-bind"), "渠道绑定保存键");
  assert.ok(html.includes('data-dot-action="stop"'), "已绑定时给停止动作");
  // 未选 Dot / 未绑定 的两条边界。
  assert.ok(renderDotOpsPanel(null).includes("选中一个 Dot"));
  const unbound = renderDotOpsPanel({ id: "d2", name: "scout", status: "unbound" });
  assert.ok(unbound.includes('data-dot-action="start"'), "未绑定时给启动动作");
  assert.ok(unbound.includes("（未绑定身份包）"));
});

test("左栏会话：私聊 / 项目群聊 / 传唤 三组，群聊带驻群头像，点击带会话锚", () => {
  const sessions = [
    { session_id: "cs-g1", kind: "group", title: "全链路群", members: ["dot-atlas", "dot-vesper"], unread_count: 2 },
    { session_id: "cs-d1", kind: "direct", title: "" },
    { session_id: "cs-a2a-1", kind: "dot_a2a", title: "和 vesper 的传唤" }
  ];
  const html = renderDotWindowList(dot, sessions);
  assert.ok(html.includes("私聊") && html.includes("项目群聊") && html.includes("传唤"), "三组标题");
  assert.ok(html.includes('data-dot-window="cs-g1"'), "群聊行可点");
  assert.ok(html.includes('data-dot-window="cs-d1"'));
  assert.ok(html.includes('data-dot-window="cs-a2a-1"'));
  assert.ok(html.includes("未读 2"), "未读徽标");
  assert.ok(html.includes("dot-vesper"), "群聊驻群头像");
  assert.ok(html.includes('dot-window-title">私聊<'), "直接会话无标题时用组名兜底而非空");
  // 空表与未选中。
  assert.ok(renderDotWindowList(dot, []).includes("还没有会话"));
  assert.ok(renderDotWindowList(null, []).includes("选中一个 Dot"));
});

test("groupDispatchesByChat 是群聊 Todo 的唯一过滤判据", () => {
  const chats = [
    { session_id: "cs-g1", kind: "group" },
    { session_id: "cs-d1", kind: "direct" },
    { session_id: "cs-a2a", kind: "dot_a2a" }
  ];
  const records = [
    { dispatch_id: "d1", key_session_id: "cs-g1" },
    { dispatch_id: "d2", key_session_id: "cs-d1" },
    { dispatch_id: "d3", key_session_id: "cs-a2a" },
    { dispatch_id: "d4", key_session_id: "cs-unknown" }
  ];
  const { group, other } = groupDispatchesByChat(records, chats);
  assert.deepEqual(group.map(r => r.dispatch_id), ["d1"], "只有群聊锚点命中");
  assert.deepEqual(other.map(r => r.dispatch_id), ["d2", "d3", "d4"], "私聊/传唤/未知会话不命中");
  // 空输入不抛。
  assert.deepEqual(groupDispatchesByChat().group, []);
});

test("Dot Todo 与群聊 Todo 共用渲染件：摘要/聚合态/未读/Worker 跳转属性齐全", () => {
  const records = [{
    dispatch_id: "dsp-1", instruction_summary: "把导出链路提速", aggregate_state: "review",
    unread_count: 2, key_session_id: "cs-g1",
    workers: [{ worker_session_id: "ses-w1", role_id: "backend", status: "done", delivery_read_state: "unread" }]
  }];
  const html = renderDotDispatchList(records);
  assert.ok(html.includes("把导出链路提速"));
  assert.ok(html.includes("待查阅"));
  assert.ok(html.includes("未读 2"));
  assert.ok(html.includes('data-jump-worker="ses-w1"'), "Worker 可跳转");
  assert.ok(html.includes('data-jump-key-session="cs-g1"'), "带 K 会话锚");
  assert.ok(renderDotDispatchList([]).includes("暂无派发单"));
});

test("Worker 指针页：dispatch workers 与受管辖指针合并，状态取自账本，点击只有重定向", () => {
  const records = [{
    instruction_summary: "平台域改版", key_session_id: "cs-g1",
    workers: [
      { worker_session_id: "ses-w1", role_id: "backend", target_workspace_id: "proj-a", status: "running", delivery_read_state: "none" },
      { worker_session_id: "ses-w2", role_id: "frontend", target_workspace_id: "proj-b", status: "blocked_permission", delivery_read_state: "unread" }
    ]
  }];
  const pointers = [{ session_id: "s-legacy-1", role: "owner", state: "active" }];
  const html = renderDotWorkerPointers(records, pointers);
  assert.ok(html.includes('data-jump-worker="ses-w1"'));
  assert.ok(html.includes('data-jump-worker="ses-w2"'));
  assert.ok(html.includes('data-jump-session="s-legacy-1"'), "受管辖指针也列出");
  assert.ok(html.includes("撞权限墙"), "状态徽标取自账本词表");
  assert.ok(html.includes("在跑"));
  // 只有重定向属性，没有任何干预按钮（干预主体只有两个：用户经会话页 / Dot 经工具面）。
  assert.ok(!html.includes("data-dot-cancel"), "GUI 不造 Dot 专属刹停入口");
  assert.ok(!html.includes("data-dot-resume"), "GUI 不造 Dot 专属续跑入口");
  assert.ok(renderDotWorkerPointers([], []).includes("还没有 workeragent 指针"));
});

test("接线：形态切换、三页签、运维保存与窗口切换都在 app.js 落位", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  const html = await readFile(join(DIR, "index.html"), "utf8");
  // 右栏形态判据唯一。
  assert.ok(app.includes("function applyDotDock("), "applyDotDock 唯一判据");
  assert.ok(app.includes('host.classList.toggle("hidden", dots)'), "dots 形态隐藏 workeragent 右栏");
  assert.ok(!app.includes('agentTabs?.classList.toggle("hidden", dots)'), "旧的右栏停靠页签条已随 dock 退役，不得再有它的显隐接线");
  // 三页签。
  for (const page of ["group-todo", "dot-todo", "workers", "topology"]) {
    assert.ok(html.includes(`data-dot-dock-page="${page}"`), `缺少 ${page} 页签`);
  }
  // 运维保存走 DotUpdate（含逐项目路由）。
  assert.ok(app.includes('invoke("DotUpdate"'), "保存走 Bridge.DotUpdate");
  assert.ok(app.includes("projects.push({ workspace_id:"), "逐项目路由随保存上送");
  // 会话行点击走同一套会话切换骨架。
  assert.ok(app.includes('closest?.("[data-dot-window]")'), "会话行点击");
  assert.ok(app.includes("resumeSessionFromList(sessionID, { keepLeftPage: true })"), "复用会话切换");
  // 左栏 5 格导航（含联系人通讯录 + Dots IM 会话）、中栏运维资料卡、微信式菜单与独立空态存在。
  assert.ok(html.includes('data-left-page="contacts"') && html.includes('id="left-page-contacts"'), "联系人导航与面板存在");
  assert.ok(html.includes('id="contacts-groups-toggle"') && html.includes('id="contacts-dots-toggle"'), "通讯录折叠群聊与展开联系人存在");
  assert.ok(html.includes('id="dot-chat-plus-menu"') && html.includes('id="dot-chat-context-menu"'), "微信式 + 菜单与右键菜单存在");
  assert.ok(html.includes("empty-state-agent") && html.includes("empty-state-dots"), "workeragent 与 dots 空态独立区分");
  assert.ok(html.includes('id="dot-ops-stage"') && html.includes('id="dot-ops"') && html.includes('id="dot-view"') && html.includes('id="dot-windows"'));
});
