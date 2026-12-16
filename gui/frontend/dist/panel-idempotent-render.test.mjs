import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  accountsRenderSignature,
  contextUsageRenderSignature,
  interactionRenderSignature,
  pluginSkillsRenderSignature,
  pluginsRenderSignature,
  projectStatusRenderSignature,
  runtimeRenderSignature,
  sessionsRenderSignature
} from "./panel-signatures.js";

// 这一份钉的是 W3「发送一条消息整页闪一下」的三条根因（D1/D2/D3 的 D1、D3 与
// 侧栏幂等面；D2 的领养判据由 conversation-view.test.mjs 用真实 key 钉住）：
//
//   D1：提交后的强制整份 refresh + render() 无条件重写所有面板 —— 面板必须
//       按**输入签名**幂等，相同输入不写 innerHTML；提交路径不再无条件刷新；
//   D3：对话签名 memo 只在整页 render() 写回 —— 增量/流式/激活路径渲染后
//       也必须把签名落到同一个出口，下一次整份快照才不会把对话区整页重算。
//
// 签名函数是纯函数（panel-signatures.js），可以直接跑；DOM 写入面用源码断言
// 钉住"只有 writePanelHTML 一个出口"（既有前端测试的同一手法）。

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// scanThrough 从 index 起逐字符扫描，跳过注释与字符串/模板字面量，按 open/close
// 计数括号（模板里的 `${...}` 整段视为字面量，不参与计数）。
function scanThrough(source, index, open, close) {
  let depth = 0;
  let quote = "";
  for (; index < source.length; index += 1) {
    const ch = source[index];
    const next = source[index + 1];
    if (quote) {
      if (ch === "\\") { index += 1; continue; }
      if (ch === quote) quote = "";
      continue;
    }
    if (ch === "/" && next === "/") {
      const end = source.indexOf("\n", index);
      index = end < 0 ? source.length : end;
      continue;
    }
    if (ch === "/" && next === "*") {
      const end = source.indexOf("*/", index + 2);
      index = end < 0 ? source.length : end + 1;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") { quote = ch; continue; }
    if (ch === open) depth += 1;
    else if (ch === close) {
      depth -= 1;
      if (depth === 0) return index;
    }
  }
  return -1;
}

function functionBody(source, name) {
  const signatureStart = source.indexOf(`function ${name}(`);
  assert.ok(signatureStart >= 0, `app.js must expose ${name}()`);
  const parenStart = source.indexOf("(", signatureStart);
  const parenEnd = scanThrough(source, parenStart, "(", ")");
  assert.ok(parenEnd > parenStart, `unbalanced params in ${name}()`);
  const braceStart = source.indexOf("{", parenEnd);
  const braceEnd = scanThrough(source, braceStart, "{", "}");
  assert.ok(braceEnd > braceStart, `unbalanced braces in ${name}()`);
  return source.slice(braceStart, braceEnd + 1);
}

// ── D1 / 侧栏幂等 ───────────────────────────────────────────────────────────

const sessionItems = [
  { id: "s1", name: "会话甲", status: "running", updated_at: "2026-12-10T10:00:00Z", token_count: 12, meta: { pinned: false } },
  { id: "s2", name: "会话乙", status: "idle", updated_at: "2026-12-09T10:00:00Z", token_count: 0, meta: { pinned: true } }
];
const sessionFacts = new Map([
  ["s1", { status: "running", approvalCount: 0, unread: false, failureKind: "" }],
  ["s2", { status: "idle", approvalCount: 0, unread: true, failureKind: "" }]
]);
const sessionInput = () => ({
  items: sessionItems.map(item => ({ ...item, meta: { ...item.meta } })),
  currentID: "s1",
  displayOf: session => session.name || "未命名会话",
  statusFactsOf: session => sessionFacts.get(session.id) || null,
  sessionWorkspaces: { s1: "ws-a", s2: "ws-a" },
  workspaceNames: new Map([["ws-a", "项目甲"]]),
  workspaceNameCounts: new Map([["项目甲", 1]]),
  collapsedKeys: [],
  resumingSessionID: "",
  openSessionMenu: ""
});

test("侧栏会话列表：同一输入两次渲染签名相同（不重写 innerHTML）", () => {
  assert.equal(sessionsRenderSignature(sessionInput()), sessionsRenderSignature(sessionInput()));
});

test("侧栏会话列表：状态点/未读/置顶/标题/顺序/绑定变化都必须换签名", () => {
  const base = sessionsRenderSignature(sessionInput());

  const unread = sessionInput();
  unread.statusFactsOf = session => ({ ...sessionFacts.get(session.id), unread: session.id === "s1" });
  assert.notEqual(sessionsRenderSignature(unread), base, "未读红点出现必须重画侧栏");

  // 未读由 true→false 也必须换签名：未读是正交标记（data-session-unread + 可访问名），
  // 清掉未读只改这一格事实，不换签名就会把已读的行永远画成未读。
  const readCleared = sessionInput();
  readCleared.statusFactsOf = session => ({ ...sessionFacts.get(session.id), unread: false });
  assert.notEqual(sessionsRenderSignature(readCleared), base, "未读被清掉必须重画侧栏");
  // s1 从"running 未读"变成"running 已读"：只有未读这一格变化，同样必须换签名。
  const unreadOnBaseline = sessionInput();
  unreadOnBaseline.statusFactsOf = session => ({
    ...sessionFacts.get(session.id),
    unread: session.id === "s1",
    status: "running"
  });
  const clearedOnBaseline = sessionInput();
  clearedOnBaseline.statusFactsOf = session => ({
    ...sessionFacts.get(session.id),
    unread: false,
    status: "running"
  });
  assert.notEqual(
    sessionsRenderSignature(clearedOnBaseline),
    sessionsRenderSignature(unreadOnBaseline),
    "忙态行上未读 true→false 也必须换签名（否则未读光环永不消失）"
  );

  const running = sessionInput();
  running.statusFactsOf = session => ({ ...sessionFacts.get(session.id), status: "idle" });
  assert.notEqual(sessionsRenderSignature(running), base, "运行态切换必须重画状态点");

  const runningFlag = sessionInput();
  runningFlag.items = runningFlag.items.map(item =>
    item.id === "s1" ? { ...item, status: "idle" } : item);
  assert.notEqual(sessionsRenderSignature(runningFlag), base, "目录行 status 变化必须重画");

  const pinned = sessionInput();
  pinned.items = pinned.items.map(item => item.id === "s1" ? { ...item, meta: { pinned: true } } : item);
  assert.notEqual(sessionsRenderSignature(pinned), base, "置顶变化必须重画（排序也会变）");

  const titled = sessionInput();
  titled.items = titled.items.map(item => item.id === "s1" ? { ...item, name: "会话甲（新）" } : item);
  assert.notEqual(sessionsRenderSignature(titled), base, "标题变化必须重画");

  const reordered = sessionInput();
  reordered.items = [reordered.items[1], reordered.items[0]];
  assert.notEqual(sessionsRenderSignature(reordered), base, "行序变化影响重名编号与展示顺序，必须重画");

  const rebound = sessionInput();
  rebound.sessionWorkspaces = { s1: "ws-b", s2: "ws-a" };
  rebound.workspaceNames = new Map([["ws-a", "项目甲"], ["ws-b", "项目乙"]]);
  assert.notEqual(sessionsRenderSignature(rebound), base, "工作区归属变化必须重画分组");

  const renamed = sessionInput();
  renamed.workspaceNames = new Map([["ws-a", "项目甲（改名）"]]);
  assert.notEqual(sessionsRenderSignature(renamed), base, "工作区名变化必须重画分组标题");
});

test("侧栏会话列表：本地视图态（折叠 / 菜单 / 选中 / 恢复中）也必须进签名", () => {
  const base = sessionsRenderSignature(sessionInput());

  const collapsed = sessionInput();
  collapsed.collapsedKeys = ["ws-a"];
  assert.notEqual(sessionsRenderSignature(collapsed), base, "折叠切换必须重画（否则用户点了没反应）");

  const menu = sessionInput();
  menu.openSessionMenu = "s2";
  assert.notEqual(sessionsRenderSignature(menu), base, "⋯ 菜单开合改变行样式，必须重画");

  const current = sessionInput();
  current.currentID = "s2";
  assert.notEqual(sessionsRenderSignature(current), base, "选中行变化必须重画");

  const resuming = sessionInput();
  resuming.resumingSessionID = "s2";
  assert.notEqual(sessionsRenderSignature(resuming), base, "恢复中态改变行文案与禁用，必须重画");
});

test("侧栏会话列表：app.js 经 writePanelHTML + sessionsRenderSignature 写 #session-list", () => {
  assert.doesNotMatch(app, /elements\["session-list"\]\.innerHTML\s*=/,
    "#session-list 不得再直接赋值 innerHTML——必须走签名幂等出口");
  assert.match(app, /writePanelHTML\(\s*elements\["session-list"\],\s*sessionsRenderSignature\(/,
    "#session-list 的写入必须走 writePanelHTML(sessionsRenderSignature(...))");
});

// ── D1 / 其它面板输入签名 ───────────────────────────────────────────────────

test("插件 / 账户面板：同一输入签名相同，选中与来源变化换签名", () => {
  const runtime = {
    plugin: "core",
    plugins: [
      { name: "core", description: "内置", skills: [{ name: "a" }], source_kind: "builtin" },
      { name: "local-one", description: "本机", skills: [], source_kind: "local", source_url: "file:///x" }
    ]
  };
  assert.equal(pluginsRenderSignature(runtime, "core"), pluginsRenderSignature(runtime, "core"));
  assert.notEqual(pluginsRenderSignature(runtime, "local-one"), pluginsRenderSignature(runtime, "core"),
    "停留位（本页选中插件）变化必须换签名");
  assert.notEqual(pluginsRenderSignature({ ...runtime, plugin: "local-one" }, "core"),
    pluginsRenderSignature(runtime, "core"), "当前激活插件变化必须换签名");
  assert.notEqual(pluginsRenderSignature({
    ...runtime,
    plugins: [{ ...runtime.plugins[0], skills: [{ name: "a" }, { name: "b" }] }, runtime.plugins[1]]
  }, "core"), pluginsRenderSignature(runtime, "core"), "随包 Skill 数变化必须换签名");

  const accounts = {
    account: "work",
    accounts: [
      { name: "work", provider: "anthropic", model: "opus" },
      { name: "home", provider: "openai", model: "gpt", disabled: true }
    ]
  };
  assert.equal(accountsRenderSignature(accounts, "anthropic"), accountsRenderSignature(accounts, "anthropic"));
  assert.notEqual(accountsRenderSignature(accounts, "openai"), accountsRenderSignature(accounts, "anthropic"),
    "停留的供数商分组变化必须换签名");
  assert.notEqual(accountsRenderSignature({ ...accounts, account: "home" }, "anthropic"),
    accountsRenderSignature(accounts, "anthropic"), "当前生效账户变化必须换签名");

  const skills = [{ name: "goal", description: "目标管理" }, { name: "review", description: "评审" }];
  assert.equal(pluginSkillsRenderSignature(skills, "空"), pluginSkillsRenderSignature(structuredClone(skills), "空"));
  assert.notEqual(pluginSkillsRenderSignature([skills[0]], "空"), pluginSkillsRenderSignature(skills, "空"),
    "插件切换（Skill 清单变化）必须换签名");
  assert.notEqual(pluginSkillsRenderSignature(skills, "别的空态"), pluginSkillsRenderSignature(skills, "空"),
    "空态文案随所选插件变化，必须进签名");
});

test("上下文用量 / 状态遥测：同输入签名相同，读数变化换签名", () => {
  const snapshot = {
    runtime: {
      context_usage: {
        available: true,
        window: 200000,
        zones: [
          { kind: "system", tokens: 4000, injected: true },
          { kind: "board", tokens: 900, injected: false }
        ],
        compact_seq: 3
      },
      context_compaction_stats: { samples: 2, p50_ms: 10, p90_ms: 20, p99_ms: 30 }
    },
    sessions: [{ id: "s1", running: true }, { id: "s2", resident: true }]
  };
  assert.equal(contextUsageRenderSignature(snapshot), contextUsageRenderSignature(structuredClone(snapshot)));
  const grown = structuredClone(snapshot);
  grown.runtime.context_usage.zones[0].tokens = 4200;
  assert.notEqual(contextUsageRenderSignature(grown), contextUsageRenderSignature(snapshot),
    "分段 token 变化必须换签名（占比条要重画）");
  const unavailable = structuredClone(snapshot);
  unavailable.runtime.context_usage = { available: false };
  assert.equal(contextUsageRenderSignature(unavailable), "unavailable");

  const statusArgs = () => ({
    snapshot, running: true,
    config: { enabled: true, metrics: ["ttft", "running_sessions"] },
    sample: { seq: 7, ttft_ms: 120, running_sessions: 1, lru_pool: { current: 2, limit: 4 }, memory: { hub_mb: 90 } }
  });
  assert.equal(projectStatusRenderSignature(statusArgs()), projectStatusRenderSignature(statusArgs()));
  const sampleGrown = statusArgs();
  sampleGrown.sample = { ...sampleGrown.sample, seq: 8, ttft_ms: 130 };
  assert.notEqual(projectStatusRenderSignature(sampleGrown), projectStatusRenderSignature(statusArgs()),
    "外挂监控新样本到达必须换签名");
  const metricOff = statusArgs();
  metricOff.config = { enabled: true, metrics: ["ttft"] };
  assert.notEqual(projectStatusRenderSignature(metricOff), projectStatusRenderSignature(statusArgs()),
    "指标勾选变化改变卡片结构，必须换签名");
});

test("审批卡：同一张卡签名相同，提案/选项/证据变化换签名", () => {
  const card = {
    id: "i1", kind: "approval", tool_name: "bash", risk: "high",
    title: "执行命令", question: "是否继续？", preview: "rm -rf build",
    proposal: {
      intent: "删除构建目录", lineage: ["fact:用户要求"], blast_radius: "仅 build/",
      reversibility: "可重建", rollback_plan: "重新生成", touches: { commands: ["rm"], paths: ["build/"] },
      evidence_refs: ["proof:git status"], cost: "1s", expires_at: "2026-12-10T11:00:00Z", idempotency_key: "k1"
    },
    options: [{ id: "yes", label: "同意", style: "primary" }],
    diff_paths: ["gui/frontend/dist/app.js"]
  };
  const sign = value => interactionRenderSignature(value, { diffPaths: value.diff_paths || [] });
  assert.equal(sign(card), sign(structuredClone(card)));
  const newOption = structuredClone(card);
  newOption.options.push({ id: "no", label: "拒绝", style: "danger" });
  assert.notEqual(sign(newOption), sign(card), "选项集合变化必须换签名");
  const newPath = structuredClone(card);
  newPath.diff_paths.push("gui/frontend/dist/styles.css");
  assert.notEqual(sign(newPath), sign(card), "diff 证据目标变化必须换签名");
  const noProposal = structuredClone(card);
  delete noProposal.proposal;
  assert.notEqual(sign(noProposal), sign(card), "提案缺席改变整卡结构，必须换签名");
  assert.equal(interactionRenderSignature(null), "");
});

test("运行细节 / 权限芯片：同输入签名相同，模式与开关变化换签名", () => {
  const runtime = {
    model: "opus", provider: "anthropic", plugin: "core", visible_tools: ["a", "b"],
    permission_profile: "default", allow_desktop: false,
    permission_profiles: [
      { id: "default", label: "默认", short: "默认", description: "每次询问" },
      { id: "full", label: "完全访问", short: "全权", description: "不再询问" }
    ]
  };
  assert.equal(runtimeRenderSignature(runtime), runtimeRenderSignature(structuredClone(runtime)));
  assert.notEqual(runtimeRenderSignature({ ...runtime, allow_desktop: true }), runtimeRenderSignature(runtime),
    "「允许操作电脑」开关变化必须换签名");
  assert.notEqual(runtimeRenderSignature({ ...runtime, permission_profile: "full" }), runtimeRenderSignature(runtime),
    "权限模式切换必须换签名（选中态与说明都变）");
  assert.notEqual(runtimeRenderSignature({ ...runtime, visible_tools: ["a"] }), runtimeRenderSignature(runtime),
    "可见工具数变化改变运行细节行，必须换签名");
});

test("app.js：每个面板的 innerHTML 写入都经 writePanelHTML（签名判断）", () => {
  // 单点：DOM 写入只有 writePanelHTML 一处实现，其它面板调它。
  assert.match(functionBody(app, "writePanelHTML"), /signature/,
    "writePanelHTML 必须以签名判定是否写 DOM");
  // 旧状态面板（project-status / context-usage / account-list）的三条写入随 R9 删除；
  // 剩余面板仍必须全部走签名幂等出口。
  for (const pattern of [
    /writePanelHTML\(elements\["runtime-details"\], runtimeSignature/,
    /writePanelHTML\(group, runtimeSignature/,
    /writePanelHTML\(elements\["plugin-list"\], pluginSignature/,
    /writePanelHTML\(elements\["skill-list"\], pluginSkillsRenderSignature\(/,
    /writePanelHTML\(host, signature, accounts\.map/,
    /writePanelHTML\(elements\["interaction-card"\], interactionSignature/,
    /writePanelHTML\(elements\["interaction-options"\], interactionSignature/
  ]) {
    assert.match(app, pattern, `面板写入必须走签名幂等出口：${pattern}`);
  }
  assert.match(app, /rightOverviewRender\(/, "右栏概览三个子面必须走签名幂等出口");
  assert.doesNotMatch(app, /capsuleHost\.innerHTML\s*=/, "右栏胶囊不得直接赋值 innerHTML");
  assert.doesNotMatch(app, /islandHost\.innerHTML\s*=/, "右栏浮岛不得直接赋值 innerHTML");
});

// ── D3 / 对话签名统一出口 ───────────────────────────────────────────────────

test("对话签名只在 renderConversationSurface 一个出口写回", () => {
  const writes = app.match(/state\.lastConversationSignature\s*=/g) || [];
  assert.equal(writes.length, 1,
    `state.lastConversationSignature 只允许一个写回点（现状 ${writes.length} 处：整页 render 独占，增量/流式/激活从不写回）`);
  assert.match(functionBody(app, "renderConversationSurface"), /state\.lastConversationSignature\s*=/,
    "签名写回必须在统一出口 renderConversationSurface 内");
});

test("整页 / 增量 / 流式 / 视图激活四条渲染路径都经过统一出口", () => {
  const surfaceCalls = app.match(/renderConversationSurface\(/g) || [];
  assert.ok(surfaceCalls.length >= 5,
    `四条渲染路径都要调 renderConversationSurface（定义 1 + 调用 4），现状 ${surfaceCalls.length} 处`);
  for (const name of ["render", "renderIncremental", "renderStreamPhase", "applyConversationMode"]) {
    assert.match(functionBody(app, name), /renderConversationSurface\(/,
      `${name}() 必须经统一出口渲染对话区并写回签名`);
  }
  const direct = app.match(/chatView\.renderConversation\(/g) || [];
  assert.equal(direct.length, 1,
    `chatView.renderConversation 只允许在统一出口调用一次，现状 ${direct.length} 处（增量/流式/激活各写一份就是 D3 的漂移源）`);
});

// ── D1 / 提交路径 ───────────────────────────────────────────────────────────

test("常规对话提交不再强制整份 refresh（回执 + 增量事件已表达结果）", () => {
  const submit = (() => {
    const start = app.indexOf('async function submitComposerInput(');
    const end = app.indexOf('elements.prompt.addEventListener("keydown"', start);
    assert.ok(start >= 0 && end > start, "main composer submit handler must exist");
    return app.slice(start, end);
  })();
  assert.doesNotMatch(submit, /await refresh\(\{\s*scroll:\s*"bottom"\s*\}\)/,
    "提交成功后无条件整份 refresh 是这一轮'发一条消息整页闪一下'的直接来源");
  assert.match(submit, /client\.confirmSubmission\(optimisticClientMsgID, \{ queued: receipt\?\.queued === true \}\)/,
    "queued 态必须由提交回执落定（唯一权威），不靠刷新后的快照猜");
  assert.match(submit, /plan\.rpc !== "SubmitToSession"[\s\S]{0,160}refresh\(/,
    "sigil 路由（命令/插件/技能）没有可消费的回执面，仍需一次快照对齐");
});
