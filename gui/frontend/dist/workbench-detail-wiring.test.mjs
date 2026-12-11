// workbench-detail-wiring.test.mjs — R9 修复批次：工作台页的两条「被旧面板带走」的接线。
//
// 现场（R9a1/R9a2/R9b 删旧 status/workbench/code 面板之后）：
//   1) page-workbench.js 渲染的团队看板（renderTeamBoard）与目标卡（renderGoalPanel）
//      带 `data-team-ms-open` / `data-team-page-open` / `data-team-member-open` /
//      `data-team-role-open` / `data-team-queue-goto` / `data-goal-board-open` 钩子，
//      但旧 app.js 的 `bindTeamBoardActions` 与 `#goal-view` 委托随面板删除 →
//      这些下钻点了没反应（渲染件写了钩子、没人挂监听 = 点不动的入口）。
//   2) `lastGoalView`（目标详情弹窗的只读输入）原本由已删的 `renderGoal` 更新 →
//      目标详情打开是空的（弹窗保留，数据没人喂）。
//
// 本文件钉住修复后的形态（单一实现原则，AGENTS §8）：
//   · 事件名只有 page-workbench.js 一处（WORKBENCH_DETAIL_EVENT），app.js import 同一常量；
//   · 页面根委托覆盖六类钩子；"该看哪一页"只走 team-board-view.js 的 parseTeamPageRef；
//   · `data-team-queue-goto` 是**页内翻页**（本地 DOM 操作），不发事件；
//   · app.js 只有**一个**监听并把 detail 转调三个既有函数；
//   · `syncGoalProjection` 由 render() 调用，`lastGoalView` 只在那一处写；
//   · 目标 active 判据仍只有 `goal_governance.active` 一份（app.js 与页面各一处，不新增第二份）。
//
// DOM 用最小替身驱动真实控制流（与 page-workbench.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { WORKBENCH_DETAIL_EVENT, mount } from "./page-workbench.js";

const sources = await Promise.all([
  readFile(new URL("./page-workbench.js", import.meta.url), "utf8"),
  readFile(new URL("./app.js", import.meta.url), "utf8")
]);
const [pageSource, appSource] = sources;

// ── DOM 替身（只实现本页真的用到的那几个成员）──────────────────────────────
class StubNode {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.hidden = false;
    this.innerHTML = "";
    this.textContent = "";
    this.className = "";
    this.classList = { toggle() {}, add() {}, remove() {}, contains: () => false };
  }
  appendChild(child) {
    this.children.push(child);
    child.parentNode = this;
    return child;
  }
  removeChild(child) {
    this.children = this.children.filter(item => item !== child);
    return child;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
  }
  addEventListener(type, handler) {
    this.listeners[type] = [...(this.listeners[type] || []), handler];
  }
  fire(type, extra = {}) {
    const event = { target: null, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

// stubDocument 收集 dispatchEvent 的每一个 CustomEvent（页面只往这里发事件）。
function stubDocument(events) {
  return {
    head: null,
    createElement: tag => new StubNode(tag),
    getElementById: () => null,
    dispatchEvent: event => {
      events.push(event);
      return true;
    }
  };
}

function mountPage() {
  const events = [];
  const host = new StubNode("section");
  host.ownerDocument = stubDocument(events);
  const handle = mount(host, { invoke: async () => null });
  return { host, handle, events, root: host.children[0] };
}

// clickable 造一个只认给定选择器的点击目标（页面委托只问 closest），
// 命中时返回自己——这样 `event.target.closest(sel).dataset` 读到的就是钩子数据。
function clickable(selector, data = {}) {
  const node = {
    dataset: data,
    closest: sel => (sel === selector ? node : null)
  };
  return node;
}

// pagedQueue 造一个 3 页的成员排（section[data-team-queue] > .team-roster-pages > 页）。
function pagedQueue(startPage = 0) {
  const scrolls = [];
  const pages = [0, 1, 2].map(() => ({
    classList: { toggles: [], toggle(name, on) { this.toggles.push([name, on]); } }
  }));
  const count = { textContent: "" };
  const list = { clientWidth: 300, children: pages, scrollTo: options => scrolls.push(options) };
  const queue = {
    dataset: { page: String(startPage) },
    querySelector: sel => (sel === ".team-roster-pages" ? list : sel === "[data-team-queue-count]" ? count : null)
  };
  const button = {
    dataset: { teamQueueGoto: "1" },
    closest: sel => (sel === "[data-team-queue-goto]" ? button : sel === "[data-team-queue]" ? queue : null)
  };
  return { queue, list, button, count, scrolls, pages };
}

// ── 1. 页面根的点击委托覆盖六类下钻钩子 ───────────────────────────────────
test("页面根委托：目标卡 / 里程碑 / 成员 / 角色会话 / 团队页 ref 各发一条 WORKBENCH_DETAIL_EVENT", () => {
  const { root, events, handle } = mountPage();

  root.fire("click", { target: clickable("[data-goal-board-open]") });
  assert.equal(events.length, 1, "目标卡点击必须发事件（否则下钻没反应）");
  assert.equal(events[0].type, WORKBENCH_DETAIL_EVENT, "事件名取页面导出的唯一常量");
  assert.deepEqual(events[0].detail, { kind: "goal" }, "目标卡 → { kind: \"goal\" }");

  root.fire("click", { target: clickable("[data-team-ms-open]", { teamMsOpen: "M2" }) });
  assert.deepEqual(events.at(-1).detail, { kind: "milestone", id: "M2" }, "里程碑行 → { kind: \"milestone\", id }");

  root.fire("click", { target: clickable("[data-team-member-open]", { teamMemberOpen: "impl" }) });
  assert.deepEqual(events.at(-1).detail, { kind: "teammate", id: "impl" }, "成员头像 → { kind: \"teammate\", id }");

  root.fire("click", {
    target: clickable("[data-team-role-open]", { teamRoleOpen: "impl", teamRoleSession: "s-2", teamItem: "WI-1" })
  });
  assert.deepEqual(
    events.at(-1).detail,
    { kind: "role", role: "impl", session: "s-2", item: "WI-1" },
    "「当前会话」chip → { kind: \"role\", role, session, item }"
  );

  handle.destroy();
});

test("data-team-page-open 走 team-board-view.js 的 parseTeamPageRef（该看哪一页只有一处判据）", () => {
  const { root, events, handle } = mountPage();

  root.fire("click", { target: clickable("[data-team-page-open]", { teamPageOpen: "item:WI-3" }) });
  assert.deepEqual(events.at(-1).detail, { kind: "item", id: "WI-3" }, "ref 解析成 { kind, id }");
  root.fire("click", { target: clickable("[data-team-page-open]", { teamPageOpen: "milestone:M1" }) });
  assert.deepEqual(events.at(-1).detail, { kind: "milestone", id: "M1" });

  const before = events.length;
  root.fire("click", { target: clickable("[data-team-page-open]", { teamPageOpen: "认不出来的 ref" }) });
  assert.equal(events.length, before, "parseTeamPageRef 认不出来 → 不打开（不猜一个默认页）");

  // 单一实现：页面引用既有解析件，不自写第二份 ref 解析。
  assert.match(pageSource, /import \{[^}]*parseTeamPageRef[^}]*\} from "\.\/team-board-view\.js"/, "必须引用既有解析件");
  assert.ok(!/split\(":"\)/.test(pageSource), "页面不得自写第二份 ref 解析");
  handle.destroy();
});

test("data-team-queue-goto 是页内翻页（本地 DOM），不发事件", () => {
  const { root, events, handle } = mountPage();
  const paged = pagedQueue(0);

  root.fire("click", { target: paged.button });

  assert.equal(events.length, 0, "翻页不是下钻：不得发 WORKBENCH_DETAIL_EVENT");
  assert.equal(paged.queue.dataset.page, "1", "页号记在 section[data-team-queue] 上");
  assert.deepEqual(paged.scrolls, [{ left: 300, behavior: "smooth" }], "滚动到下一页（clientWidth × page）");
  assert.equal(paged.count.textContent, "2/3", "页码文本同步");
  assert.deepEqual(paged.pages[1].classList.toggles, [["is-current", true]], "当前页标记同步");

  handle.destroy();
});

// ── 2. app.js：唯一监听 + 唯一转调点 ──────────────────────────────────────
test("app.js 用同一个事件常量注册唯一监听，并按 kind 转调三个既有入口", () => {
  const registrations = [...appSource.matchAll(/document\.addEventListener\(\s*WORKBENCH_DETAIL_EVENT/g)];
  assert.equal(registrations.length, 1, "监听只能有一处（第二处就是第二份判据）");
  assert.match(appSource, /import \{[^}]*WORKBENCH_DETAIL_EVENT[^}]*\} from "\.\/page-workbench\.js"/, "事件名从页面模块导入，不写字面量");

  const body = appSource.slice(
    appSource.indexOf("document.addEventListener(WORKBENCH_DETAIL_EVENT"),
    appSource.indexOf("document.addEventListener(WORKBENCH_DETAIL_EVENT") + 1200
  );
  assert.match(body, /openGoalDetail\(\)/, "goal → 既有 openGoalDetail");
  assert.match(body, /openTeamPage\(/, "milestone / item / teammate → 既有 openTeamPage");
  assert.match(body, /openRoleSessionDetail\(/, "role → 既有 openRoleSessionDetail");
  assert.match(body, /catch/, "转调失败不外抛（一次点击没打开不该带崩渲染循环）");

  // 页面不得反向依赖 app.js / 不得自己调弹窗函数。
  assert.ok(!/from "\.\/app\.js"/.test(pageSource), "page-workbench.js 不得 import app.js");
  for (const modalCall of ["openGoalDetail(", "openTeamPage(", "openRoleSessionDetail("]) {
    assert.equal(pageSource.includes(modalCall), false, `页面不得直接调用 ${modalCall}`);
  }
});

// ── 3. 目标详情数据新鲜度 ────────────────────────────────────────────────
test("syncGoalProjection 由 render() 调用，lastGoalView 只在那一处写", () => {
  const renderStart = appSource.indexOf("function render(snapshot, options = {}) {");
  assert.ok(renderStart > 0, "app.js 必须有 render(snapshot)");
  const renderEnd = appSource.indexOf("\nfunction renderIncremental", renderStart);
  const renderBody = appSource.slice(renderStart, renderEnd);
  assert.match(renderBody, /syncGoalProjection\(snapshot\)/, "render() 必须推进目标投影（否则详情弹窗停在上一轮）");

  const syncStart = appSource.indexOf("function syncGoalProjection(");
  assert.ok(syncStart > 0, "app.js 必须有 syncGoalProjection（目标详情只读输入的唯一写入口）");
  const syncEnd = appSource.indexOf("\n}", syncStart);
  const syncBody = appSource.slice(syncStart, syncEnd);
  assert.match(syncBody, /goal_governance\?\.active/, "active 判据沿用 goal_governance.active");
  assert.match(syncBody, /latestUserInput\(snapshot\)/, "目标文本来自最近一条用户输入");
  assert.match(syncBody, /lastGoalView = \{ governance, goalText \}/, "sync 是 lastGoalView 的唯一写处");
  assert.match(syncBody, /refreshGoalDetail\(\)/, "开着的详情弹窗要跟着刷新");

  const writes = [...appSource.matchAll(/lastGoalView\s*=(?!=)/g)]
    .map(match => {
      const line = appSource.slice(appSource.lastIndexOf("\n", match.index) + 1, appSource.indexOf("\n", match.index));
      return line.trim();
    });
  assert.equal(writes.length, 2, "lastGoalView 只有「声明」与「sync 写入」两处");
  assert.ok(writes.some(line => line.startsWith("let lastGoalView")), "一处是声明");
  assert.ok(writes.some(line => line === "lastGoalView = { governance, goalText };"), "另一处在 syncGoalProjection");
});

test("latestUserInput 语义与旧实现一致：末尾向前找第一条非空 role=user", () => {
  const start = appSource.indexOf("function latestUserInput(snapshot)");
  assert.ok(start > 0, "latestUserInput 必须恢复（目标文本数据源）");
  const body = appSource.slice(start, appSource.indexOf("\n}", start));
  assert.match(body, /for \(let index = conversation\.length - 1; index >= 0; index -= 1\)/, "从末尾向前找");
  assert.match(body, /message\?\.role === "user"/, "只看 role=user");
  assert.match(body, /String\(message\.content\)\.trim\(\)/, "跳过空正文");
});

test("目标 active 判定不出现第二份：app.js 只有 syncGoalProjection 一行读 goal_governance", () => {
  const lines = [...appSource.matchAll(/goal_governance/g)]
    .map(match => {
      const lineStart = appSource.lastIndexOf("\n", match.index) + 1;
      return appSource.slice(lineStart, appSource.indexOf("\n", match.index)).trim();
    })
    .filter(line => !line.startsWith("//"));
  assert.equal(new Set(lines).size, 1, `app.js 只能有一行读 goal_governance，实际：${JSON.stringify(lines)}`);
  assert.ok(lines[0].includes("goal_governance?.active"), "那一行必须是 active 判据");

  // 页面侧的 active 判据同样只有一处（goalHtml：governance + activeGoalFrame）。
  const pageLines = [...pageSource.matchAll(/goal_governance/g)]
    .map(match => {
      const lineStart = pageSource.lastIndexOf("\n", match.index) + 1;
      return pageSource.slice(lineStart, pageSource.indexOf("\n", match.index)).trim();
    })
    .filter(line => !line.startsWith("//"));
  assert.equal(new Set(pageLines).size, 1, "page-workbench.js 只能有一行读 goal_governance");
});

test("同步数据不写旧面板 DOM：syncGoalProjection 内没有旧目标面板宿主", () => {
  const start = appSource.indexOf("function syncGoalProjection(");
  const body = appSource.slice(start, appSource.indexOf("\n}", start));
  for (const retired of ['elements["goal-view"]', 'elements["goal-badge"]', 'elements["goal-section"]', "renderGoalPanel("]) {
    assert.equal(body.includes(retired), false, `sync 不得回写旧面板：${retired}`);
  }
  // 这几枚钩子的消费者只有工作台页：app.js 不得持有第二份委托（注释不算）。
  // （data-team-page-open / data-team-role-open 例外：它们同时长在 `#team-page-view`
  // 的详情页壳里，那条委托是保留面，不属于本批接回的看板入口。）
  const appCode = appSource.replace(/^\s*\/\/.*$/gm, "");
  for (const hook of ["data-team-ms-open", "data-team-member-open", "data-team-queue-goto", "data-goal-board-open"]) {
    assert.equal(appCode.includes(hook), false, `app.js 不得再持有 ${hook} 的委托`);
  }
});
