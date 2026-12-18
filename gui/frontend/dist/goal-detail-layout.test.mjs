import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { renderGoalDetail } from "./goal-board-view.js";
import { ICON_NAMES } from "./icon-registry.js";

// goal-detail-layout.test.mjs — 右栏「目标详情」详情页与「工作台」页的**结构门禁**。
//
// 这一批用户诉求（目标详情页 + 右栏工作台）里有三条是「结构」而不是「像素」的：
//   1. 目标详情只能有**一个**关闭入口（右栏页签的 ×），面板内不再放第二个 ✕；
//   2. 目标详情的内容**嵌套不超过两层**（容器 + 直属内容，禁止容器 → 卡片 → 卡片）；
//   3. 目标详情与工作台页**共用同一套组件**（分区抬头 = 图标 + 标题 + 计数）。
// 另外两条是「表达」：元信息尽量用**已注册图标**表达（并保留可访问名称），
// 工作台页的「打点表」退场（它与任务行的打点条数是同一事实的第二处展示）。
//
// 判据写法：
//   · 渲染件是纯函数 → 直接跑真实输出（不抄一份 HTML 进用例）。
//   · DOM 接线在 app.js / index.html / right-pages.js → 源码级断言（与
//     goal-panel-lifecycle.test.mjs / legacy-*-zero-reference.test.mjs 同口径）。
//   · 不依赖 jsdom：结构断言用一只自写的标签栈解析器。

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

// readOptional 读一个可能还不存在的模块：缺失时返回空串（让断言自己点名缺什么）。
async function readOptional(name) {
  try {
    return await read(name);
  } catch {
    return "";
  }
}

// 分组容器 = 承担**视觉分组**（自带边框 / 底色 / 留白分组）的元素。
// 表格与 tabpanel（内容切换区）是内容，不是分组容器：把它们算进嵌套会让
// 「≤ 2 层」变成一个量不到边界的数字。
const GOAL_DETAIL_CONTAINERS = new Set([
  "goal-detail",
  "goal-detail-section",
  "goal-detail-frame",
  "goal-detail-frame-top",
  "goal-detail-panels"
]);

const VOID_TAGS = new Set([
  "area", "base", "br", "col", "embed", "hr", "img", "input",
  "link", "meta", "param", "source", "track", "wbr"
]);

// containerDepths 用一只标签栈算出每个分组容器的**嵌套层数**（自身算第 1 层）。
// 返回 ["goal-detail:1", "goal-detail-frame:2", …]。
function containerDepths(html, containers = GOAL_DETAIL_CONTAINERS) {
  const stack = [];
  const depths = [];
  const tagPattern = /<(\/)?([a-zA-Z][a-zA-Z0-9-]*)((?:"[^"]*"|'[^']*'|[^>"'])*?)(\/)?>/g;
  let match;
  while ((match = tagPattern.exec(html)) !== null) {
    const closing = Boolean(match[1]);
    const tag = match[2].toLowerCase();
    const attrs = match[3] || "";
    if (closing) {
      for (let index = stack.length - 1; index >= 0; index -= 1) {
        if (stack[index].tag === tag) {
          stack.length = index;
          break;
        }
      }
      continue;
    }
    const classMatch = /class="([^"]*)"/.exec(attrs);
    const classes = classMatch ? classMatch[1].split(/\s+/).filter(Boolean) : [];
    const isContainer = classes.some(name => containers.has(name));
    if (isContainer) {
      let ancestors = 0;
      for (let index = stack.length - 1; index >= 0; index -= 1) {
        if (stack[index].isContainer) ancestors += 1;
      }
      depths.push(`${classes.join(" ")}:${ancestors + 1}`);
    }
    if (!VOID_TAGS.has(tag) && !match[4]) {
      stack.push({ tag, isContainer });
    }
  }
  return depths;
}

// 单帧治理投影：没有活动栈总览表，断言只看详情本体。
const SINGLE_FRAME = {
  active: true,
  goal_id: "g-1",
  title: "把整批保序落地",
  status: "active",
  stack: [
    {
      id: "g-1",
      title: "把整批保序落地",
      status: "active",
      active: true,
      statement: "按会话顺序整批提交",
      acceptance: ["提交顺序不变"],
      out_of_scope: ["不改写历史"],
      created_at: 1700000000,
      updated_at: 1700000123,
      progress_all: [{ kind: "milestone", content: "第一批已落", at: 1700000100 }]
    }
  ]
};

// 两帧治理投影：栈上有压栈关系，详情页会多一块活动栈总览。
const TWO_FRAMES = {
  active: true,
  goal_id: "g-2",
  status: "active",
  stack: [
    { id: "g-1", title: "外层目标", status: "paused", statement: "先做外层", active: false },
    { id: "g-2", title: "把整批保序落地", status: "active", active: true, statement: "按会话顺序整批提交" }
  ]
};

test("目标详情只有一个关闭入口：页内 ✕ 与第二份关闭路径都退场", async () => {
  const [html, app, pages] = await Promise.all([read("index.html"), read("app.js"), read("right-pages.js")]);

  assert.equal(html.includes("goal-detail-close"), false,
    "index.html 的目标详情源节点里不得再放第二个关闭按钮（右栏页签已经有一个 ×）");
  assert.equal(app.includes("goal-detail-close"), false,
    "app.js 不得再注册 / 引用 goal-detail-close");
  assert.equal(/function\s+closeGoalDetail\s*\(/.test(app), false,
    "app.js 不得再留第二份目标详情关闭路径（关页只走 right-pages）");

  // 唯一入口 = 右栏页签上的 ×：right-pages.js 为每个页面生成它。
  assert.match(pages, /right-page-tab-close/, "右栏页签必须自带关闭按钮");
  assert.match(pages, /closePage\(key\)/, "页签 × 必须走 closePage");

  // 未误伤：另外两个详情页的关闭按钮原样保留（它们不在这批诉求里）。
  assert.ok(html.includes('id="node-detail-close"'), "节点详情的关闭按钮必须保留");
  assert.ok(html.includes('id="role-session-close"'), "角色会话详情的关闭按钮必须保留");
});

test("目标详情的分组容器嵌套不超过两层（容器 + 直属内容）", () => {
  const html = renderGoalDetail(TWO_FRAMES, "把整批保序落地");
  const depths = containerDepths(html);
  const max = depths.reduce((peak, item) => Math.max(peak, Number(item.split(":").pop())), 0);
  assert.ok(max <= 2, `分组容器嵌套 ${max} 层，超过 2 层：${depths.join(" | ")}`);

  // 纯包装层必须**删掉**（不是改名）：这两层没有自己的内容，只是把内容再包一层。
  assert.equal(html.includes("goal-detail-frame-top"), false,
    "goal-detail-frame-top 是纯包装层，必须删除（不是换个名字）");
  assert.equal(html.includes("goal-detail-panels"), false,
    "goal-detail-panels 是纯包装层，必须删除（不是换个名字）");
});

test("分区头复用工作台那套抬头（图标 + 标题 + 计数），不新造第二套小字样式", async () => {
  const html = renderGoalDetail(TWO_FRAMES, "把整批保序落地");

  assert.equal(html.includes("goal-detail-section-title"), false,
    "旧的分区小字标题（全大写等宽小字 + 括号说明）必须退场");
  assert.match(html, /class="workbench-block-head"/, "分区头必须复用 workbench-block-head");
  assert.match(html, /class="workbench-block-title"/);
  assert.match(html, /class="workbench-block-icon"/);
  assert.match(html, /<h3>活动栈<\/h3>/, "分区标题用 h3");
  assert.match(html, /class="workbench-block-count"[^>]*>2 帧</, "分区计数复用 workbench-block-count");

  // 单一实现：抬头只有一份实现，两个页面共用同一份。
  const [page, board, head] = await Promise.all([
    read("page-workbench.js"),
    read("goal-board-view.js"),
    readOptional("section-head.js")
  ]);
  assert.ok(head.length > 0, "必须有共享的分区抬头实现 section-head.js");
  assert.match(page, /import \{ sectionHeadHtml \} from "\.\/section-head\.js"/,
    "工作台页必须 import 共享抬头实现");
  assert.match(board, /import \{ sectionHeadHtml \} from "\.\/section-head\.js"/,
    "目标详情页必须 import 共享抬头实现");
  assert.equal((page.match(/function\s+sectionHeadHtml\s*\(/g) || []).length, 0,
    "page-workbench.js 不得再自己写一份抬头实现");
  assert.equal((board.match(/function\s+sectionHeadHtml\s*\(/g) || []).length, 0,
    "goal-board-view.js 不得再自己写一份抬头实现");
});

test("状态 / 时间 / 类型改用已注册图标，并保留可访问名称", async () => {
  const html = renderGoalDetail(SINGLE_FRAME, "把整批保序落地");

  // 状态位不再是大写英文文字胶囊。
  assert.equal(/class="chip goal-frame-status[^"]*">ACTIVE</.test(html), false,
    "状态位不得再是大写文字胶囊");
  assert.match(html, /class="goal-detail-flag goal-frame-status is-active"/,
    "状态位必须是图标件");
  assert.match(html, /<span class="sr-only">状态：ACTIVE<\/span>/,
    "图标必须配可访问名称（不靠图标吞掉状态词）");

  // 「当前目标」标记改成图标，可访问名称保留。
  assert.match(html, /title="当前目标"/, "当前目标标记要有 title");
  assert.match(html, /<span class="sr-only">当前目标<\/span>/, "当前目标标记要有可访问名称");

  // 时间行带时钟图标（文本仍在，图标只是补充表达）。
  const created = /<th scope="row">创建<\/th><td>([\s\S]*?)<\/td>/.exec(html);
  assert.ok(created, "必须有创建时间行");
  assert.match(created[1], /<svg/, "创建时间必须用时钟图标表达");

  // 打点类型用图标，不再是一行小字类型词。
  const mark = /<li class="goal-detail-mark"[\s\S]*?<\/li>/.exec(html);
  assert.ok(mark, "必须有打点行");
  assert.match(mark[0], /<svg/, "打点类型必须用图标表达");

  // 详情页页头不再有冗余 eyebrow 小字。
  const app = await read("app.js");
  assert.equal(/eyebrow">目标/.test(app), false, "详情页页头不得再写 eyebrow 小字");

  // 图标名必须已注册（不新增未注册图标）。
  const board = await read("goal-board-view.js");
  const names = [...board.matchAll(/\bicon\(\s*"([^"]+)"/g)].map(match => match[1]);
  assert.ok(names.length > 0, "目标详情必须真的用图标表达元信息");
  for (const name of names) {
    assert.ok(ICON_NAMES.includes(name), `图标名未在 icon-registry.js 注册：${name}`);
  }
});

test("工作台页不再保留打点表实现（打点数据仍在快照里，只是不再展示）", async () => {
  const page = await read("page-workbench.js");

  assert.equal(/tracePoints|traceHtml|data-wb-trace-table/.test(page), false,
    "工作台页不得再保留打点表实现");
  assert.equal(/dataset\.wb = "trace"/.test(page), false,
    "工作台页不得再挂 trace 分区宿主");
  assert.equal(page.includes('from "./team-board-view.js"'), false,
    "删掉打点表后不得再依赖 team-board-view.js（它只贡献了打点时间格式化）");

  // 三块内容仍在（工具记录与任务不重复：一个是工具成败计数，一个是工作项）。
  assert.match(page, /renderGoalPanel\(/, "目标分区仍在");
  assert.match(page, /renderWorkbenchSummary\(/, "任务分区仍在");
  assert.match(page, /renderToolRecordBoard\(/, "工具记录仍在");
});
