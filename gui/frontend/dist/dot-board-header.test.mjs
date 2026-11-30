import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { renderDotChatHeader, renderDotTaskBoard } from "./dot-view.js";

// dot-board-header.test.mjs —— v30 M4/S19 补全的两块真界面判据 + D11 三处入口的
// 静态连线证据（此前只有 Composer 一处是真的，另两处选择器悬空）。

const DIR = dirname(fileURLToPath(import.meta.url));

test("S19：任务 KV 看板按 K→Workers 渲染，Worker 可点跳转带原指令锚", () => {
  const html = renderDotTaskBoard([
    {
      dispatch_id: "dsp-1",
      owner_dot_id: "dot-atlas",
      instruction_summary: "把导出链路提速",
      aggregate_state: "review",
      board_read_state: "unread",
      unread_count: 2,
      workers: [
        { worker_session_id: "ses-w1", role_id: "backend", target_workspace_id: "proj-a", status: "done", delivery_read_state: "unread" },
        { worker_session_id: "ses-w2", role_id: "frontend", target_workspace_id: "proj-b", status: "blocked_permission", delivery_read_state: "unread" }
      ]
    }
  ], "dot-atlas");
  assert.ok(html.includes("把导出链路提速"));
  assert.ok(html.includes("待查阅"), "聚合态展示名");
  assert.ok(html.includes("未读 2"));
  assert.ok(html.includes('data-jump-worker="ses-w1"'), "Worker 可点");
  assert.ok(html.includes('data-jump-key-session="cs-group"') === false, "无 K 会话时不编锚");
  assert.ok(html.includes("撞权限墙"), "blocked_permission 展示名");
  assert.ok(html.includes("backend") && html.includes("frontend"));
});

test("S19：看板 Worker 跳转携带 K 会话与原指令摘要（返回面包屑的数据面）", () => {
  const html = renderDotTaskBoard([
    {
      dispatch_id: "dsp-2", instruction_summary: "平台域改版",
      key_session_id: "cs-group-9", aggregate_state: "running", unread_count: 0,
      workers: [{ worker_session_id: "ses-w9", role_id: "test", status: "running", delivery_read_state: "none" }]
    }
  ], "dot-atlas");
  assert.ok(html.includes('data-jump-key-session="cs-group-9"'));
  assert.ok(html.includes('data-jump-summary="平台域改版"'));
});

test("S19：空看板给引导文案；跨 Dot 拒绝文案不摆空表", () => {
  assert.ok(renderDotTaskBoard([], "dot-atlas").includes("还没有派发单"));
  const refused = renderDotTaskBoard([], "dot-atlas");
  assert.ok(!refused.includes("cannot_read_other_dot_tasks"), "拒绝文案由调用方落，不伪造");
});

test("S19：群头栏展示 Dot 身份 + 聊天窗口 + 驻群成员头像", () => {
  const html = renderDotChatHeader({
    dot: { id: "dot-atlas", name: "atlas", status: "bound" },
    sessions: [
      { session_id: "cs-g", kind: "group", title: "全链路群", members: ["dot-atlas", "dot-vesper"], owner_dot_id: "dot-atlas" },
      { session_id: "cs-d", kind: "direct", title: "", owner_dot_id: "dot-atlas" }
    ]
  });
  assert.ok(html.includes("atlas"));
  assert.ok(html.includes("工作台就绪"));
  assert.ok(html.includes("全链路群"));
  assert.ok(html.includes("群聊") && html.includes("私聊"));
  assert.ok(html.includes("dot-vesper"), "驻群成员进入头像组");
  assert.ok(html.includes('data-chat-header-dot="dot-atlas"'));
  // 无窗口时给引导，不渲染空壳。
  const bare = renderDotChatHeader({ dot: { id: "d1", name: "scout", status: "unbound" }, sessions: [] });
  assert.ok(bare.includes("还没有聊天窗口"));
  assert.ok(bare.includes("待开启"));
  assert.equal(renderDotChatHeader({}), "");
});

test("旧次级设置抽屉已删除：不留重复输入框 ID，也不留 5 参 DotUpdate 丢路由的路径", async () => {
  // 抽屉渲染件与它的保存分支一起删除（2026-11-30 用户旅程验收）：
  //   · 它的 #dot-custom-prompt-input 与运维面板重复（getElementById 会读错一个）；
  //   · 它的 DotUpdate 只有 5 个实参，projects 落成 nil —— 一点保存就把逐项目路由清空。
  // 设定/渠道的唯一入口是左栏「Dot 运维」面板（真输入框与优化入口的判据在
  // dot-ops-and-dock.test.mjs）。
  const dotView = await readFile(join(DIR, "dot-view.js"), "utf8");
  const app = await readFile(join(DIR, "app.js"), "utf8");
  assert.ok(!dotView.includes("renderDotSettingsDrawer"), "抽屉渲染件必须已删除");
  assert.ok(!dotView.includes("data-dot-settings-save"), "抽屉保存键必须已删除");
  assert.ok(!app.includes("data-dot-settings-save"), "app.js 不得再有抽屉保存分支");

  // 所有 DotUpdate 调用都必须把逐项目路由随保存上送（projects 是最后一个实参）。
  const calls = app.split('invoke("DotUpdate"').slice(1);
  assert.ok(calls.length > 0, "运维面板保存仍在");
  for (const tail of calls) {
    const args = tail.slice(0, tail.indexOf(");"));
    assert.ok(args.includes("projects"), `DotUpdate 必须带 projects，得到：${args.trim()}`);
  }
});

test("D11 三处入口在 app.js 里都有真实存在的目标控件（不悬空）", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  const roles = await readFile(join(DIR, "roles-view.js"), "utf8");
  const dotView = await readFile(join(DIR, "dot-view.js"), "utf8");
  const html = await readFile(join(DIR, "index.html"), "utf8");
  // user_composer：Composer 底栏按钮（index.html 真控件）。
  assert.ok(html.includes('data-optimize-prompt="user_composer"'), "Composer 入口");
  // subagent_role：Role 运维页的提示词框（roles-view 渲染 #role-edit-prompt）。
  assert.ok(roles.includes('id="role-edit-prompt"'), "Role 提示词框必须真实存在");
  assert.ok(roles.includes('data-optimize-prompt="subagent_role"'), "Role 页必须有可见的优化入口");
  assert.ok(app.includes('document.querySelector("#role-edit-prompt")'), "Role 入口选择器指向真控件");
  // dot_system：Dot 设定抽屉的自定义提示词框（dot-view 渲染 #dot-custom-prompt-input）。
  assert.ok(dotView.includes('id="dot-custom-prompt-input"'), "Dot 自定义提示词框必须真实存在");
  assert.ok(app.includes('document.querySelector("#dot-custom-prompt-input")'), "Dot 入口选择器指向真控件");
});
