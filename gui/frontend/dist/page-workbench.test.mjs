// page-workbench.test.mjs — 右栏「工作台」页（R3）契约测试。
//
// 判据只认 page-workbench.js 的 mount 契约（update(model) / destroy()）与它真的消费的
// 端口，不读 app.js：页面若自己订阅事件流、自己维护第二份快照，或只画按钮不接线，
// 这里会红。DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs 同一手法），
// 不依赖 jsdom。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §3.2 的 D1 与 §4 的 R3：
//   · 工作台内容（目标 / 任务 / 工具记录 / 团队观察 / 打点表）从同一份 model.snapshot 渲染；
//   · GoalPause / GoalContinue 真的被调用（注入 ports.invoke spy 断言方法名）；
//   · 打点表列结构固定为 时间 / 事件 / 操作者 / 说明，行文本来自快照现有字段。

import assert from "node:assert/strict";
import test from "node:test";

import { mount } from "./page-workbench.js";

class FakeClassList {
  constructor() {
    this.names = new Set();
  }
  add(...list) {
    for (const name of list) this.names.add(name);
  }
  remove(...list) {
    for (const name of list) this.names.delete(name);
  }
  toggle(name, force) {
    const on = force === undefined ? !this.names.has(name) : Boolean(force);
    if (on) this.names.add(name);
    else this.names.delete(name);
    return on;
  }
  contains(name) {
    return this.names.has(name);
  }
  get value() {
    return [...this.names].join(" ");
  }
}

class FakeElement {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.textContent = "";
    this.innerHTML = "";
    this.hidden = false;
    this.type = "";
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() {
    return this.classList.value;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) {
    return this.attributes[name] ?? null;
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  removeChild(child) {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove() {
    this.parentNode?.removeChild(this);
  }
  addEventListener(type, handler) {
    this.listeners[type] = [...(this.listeners[type] || []), handler];
  }
  removeEventListener(type, handler) {
    this.listeners[type] = (this.listeners[type] || []).filter(item => item !== handler);
  }
  fire(type, extra = {}) {
    const event = {
      target: this,
      currentTarget: this,
      preventDefault() {},
      stopPropagation() {},
      ...extra
    };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function fakeDocument() {
  return { createElement: tag => new FakeElement(tag), head: null, getElementById: () => null };
}

// fakeHost 造一个带 ownerDocument 的页面宿主（right-pages.js 传进来的就是空 section）。
function fakeHost() {
  const host = new FakeElement("section");
  host.ownerDocument = fakeDocument();
  return host;
}

function rootOf(host) {
  return host.children[0] || null;
}

// section 按 data-wb 取页内分区（goal / tasks / tools / team / trace / error）。
function section(host, name) {
  const root = rootOf(host);
  return root ? root.children.find(child => child.dataset.wb === name) || null : null;
}

// clickWith 造一个只认给定选择器的点击目标（页面事件委托只问 closest）。
function clickWith(match) {
  return { closest: selector => (selector === match ? {} : null) };
}

function baseSnapshot() {
  return {
    session: { id: "s-1", name: "主会话" },
    conversation: [{ role: "user", content: "把整批保序落地" }],
    runtime: {
      goal_governance: {
        active: true,
        stack: [{
          id: "g-1",
          title: "整批保序",
          status: "active",
          active: true,
          continuation: { paused: false, can_pause: true, can_continue: true, attempts: 1, max_attempts: 3 }
        }]
      },
      active_skills: ["goal"],
      work_table: [
        {
          id: "task:1",
          kind: "task",
          task: "M2 就绪队列整批 commit",
          status: "running",
          assignee: "subagent:sa-1",
          role: "worker",
          trace: [{
            at: "2026-12-11T16:21:00+08:00",
            status: "running",
            operation: "go test",
            evidence: "go test ./application/conversation"
          }]
        },
        {
          id: "todo:1",
          kind: "todo",
          task: "M1 契约与活性判据",
          status: "done",
          assignee: "main:s-1",
          trace: [{
            at: "2026-12-11T16:10:00+08:00",
            status: "done",
            operation: "task_check_node",
            evidence: "<b>已落</b>"
          }]
        }
      ],
      teamwork_board: {
        team_id: "team-a",
        version: 1,
        max_members: 4,
        max_jobs: 2,
        members: [{ role: "worker", status: "running", queue: ["WI-1"] }],
        milestones: [{ id: "M1", name: "契约", status: "done" }],
        work_items: [{ id: "WI-1", milestone: "M1", role: "worker", name: "端口清单", status: "done" }],
        jobs: [],
        events: [{ at: 1765430400, kind: "dispatch", role: "main", detail: "派发 M2" }]
      }
    }
  };
}

function toolRecordBoard() {
  return {
    enabled: true,
    total: 3,
    success: 2,
    failure: 1,
    tools: [{ tool: "bash", success: 2, failure: 1, reasons: [{ reason: "timeout", count: 1 }] }]
  };
}

// portsInvoke 造一个按方法名分派的 invoke spy（记录调用顺序）。
function spyPorts(snapshot, table = {}) {
  const calls = [];
  return {
    calls,
    invoke: async (method, ...args) => {
      calls.push([method, ...args]);
      if (method === "ToolRecordBoard") return toolRecordBoard();
      if (method === "Snapshot") return snapshot;
      if (Object.prototype.hasOwnProperty.call(table, method)) {
        const entry = table[method];
        if (entry instanceof Error) throw entry;
        return entry;
      }
      return undefined;
    }
  };
}

const flush = () => new Promise(resolve => setTimeout(resolve, 0));

test("从 model.snapshot 渲染等价：目标 / 任务 / 工具记录 / 团队观察 / 打点表都在页面内", async () => {
  const snapshot = baseSnapshot();
  const ports = spyPorts(snapshot);
  const host = fakeHost();
  const handle = mount(host, ports);

  assert.equal(typeof handle?.update, "function", "mount 必须返回 { update(model), destroy() }");
  assert.equal(typeof handle?.destroy, "function", "mount 必须返回 destroy()（取消异步写回）");

  handle.update({ snapshot });
  await flush();

  assert.ok(section(host, "goal"), "页面内有目标分区");
  assert.ok(section(host, "tasks"), "页面内有任务 / 作业行分区");
  assert.ok(section(host, "tools"), "页面内有工具记录分区");
  assert.ok(section(host, "team"), "页面内有团队观察分区");
  assert.ok(section(host, "trace"), "页面内有打点表分区");

  const goal = section(host, "goal").innerHTML;
  assert.match(goal, /整批保序/, "目标标题来自 runtime.goal_governance 栈帧");
  assert.match(goal, /data-goal-pause/, "复用 goal-board-view 的暂停按钮");
  assert.match(goal, /data-goal-continue/, "复用 goal-board-view 的继续按钮");

  const tasks = section(host, "tasks").innerHTML;
  assert.match(tasks, /M2 就绪队列整批 commit/, "Task 行来自 runtime.work_table");
  assert.match(tasks, /M1 契约与活性判据/, "Todo 行来自 runtime.work_table");

  const tools = section(host, "tools").innerHTML;
  assert.match(tools, /bash/, "工具记录来自 ToolRecordBoard 端口");
  assert.match(tools, /共 <strong>3<\/strong> 次/, "工具记录读数来自端口返回");

  const team = section(host, "team").innerHTML;
  assert.match(team, /team-a/, "团队观察渲染 runtime.teamwork_board");
  assert.match(team, /端口清单/, "团队工作项行文本来自快照");

  assert.deepEqual(ports.calls.map(call => call[0]).filter(name => name === "ToolRecordBoard"), ["ToolRecordBoard"]);
  handle.destroy();
});

test("打点表列结构固定为 时间 / 事件 / 操作者 / 说明，行文本如实映射快照字段", async () => {
  const snapshot = baseSnapshot();
  const host = fakeHost();
  const handle = mount(host, spyPorts(snapshot));
  handle.update({ snapshot });
  await flush();

  const html = section(host, "trace").innerHTML;
  const head = [...html.matchAll(/<th[^>]*data-wb-trace-col="([a-z]+)"[^>]*>([^<]*)<\/th>/g)].map(match => [match[1], match[2]]);
  assert.deepEqual(head, [
    ["time", "时间"],
    ["event", "事件"],
    ["actor", "操作者"],
    ["detail", "说明"]
  ], "打点表四列：时间 / 事件 / 操作者 / 说明");

  const rows = [...html.matchAll(/<tr data-wb-trace-row[^>]*>([\s\S]*?)<\/tr>/g)].map(match => match[1]);
  assert.equal(rows.length, 2, "每个打点一行");
  const cells = rows.map(row => [...row.matchAll(/<td data-wb-trace-col="([a-z]+)"[^>]*>([\s\S]*?)<\/td>/g)].map(match => [match[1], match[2]]));
  assert.deepEqual(cells[0], [
    ["time", "16:21"],
    ["event", "go test"],
    ["actor", "subagent:sa-1"],
    ["detail", "go test ./application/conversation"]
  ], "time/operation/assignee/evidence 如实映射");
  assert.deepEqual(cells[1], [
    ["time", "16:10"],
    ["event", "task_check_node"],
    ["actor", "main:s-1"],
    ["detail", "&lt;b&gt;已落&lt;/b&gt;"]
  ], "说明列按 HTML 转义输出，不注入正文");
  handle.destroy();
});

test("GoalPause 真的被调用，成功后重拉 Snapshot 并用同一 update 渲染", async () => {
  const afterPause = baseSnapshot();
  afterPause.runtime.goal_governance.stack = [{
    id: "g-1",
    title: "整批保序（已暂停）",
    status: "paused",
    active: true,
    continuation: { paused: true, can_pause: false, can_continue: true, attempts: 1, max_attempts: 3 }
  }];
  const ports = spyPorts(afterPause);
  const host = fakeHost();
  const handle = mount(host, ports);
  handle.update({ snapshot: baseSnapshot() });
  await flush();

  ports.calls.length = 0;
  rootOf(host).fire("click", { target: clickWith("[data-goal-pause]") });
  await flush();

  assert.deepEqual(ports.calls.map(call => call[0]), ["GoalPause", "Snapshot"], "暂停先写位、再重拉快照");
  assert.match(section(host, "goal").innerHTML, /整批保序（已暂停）/, "同一 update 用重拉的快照重渲染");
  assert.equal(section(host, "error").hidden, true, "成功时不显示错误行");
  handle.destroy();
});

test("GoalContinue 真的被调用（不是只画按钮不接线）", async () => {
  const ports = spyPorts(baseSnapshot());
  const host = fakeHost();
  const handle = mount(host, ports);
  handle.update({ snapshot: baseSnapshot() });
  await flush();

  ports.calls.length = 0;
  rootOf(host).fire("click", { target: clickWith("[data-goal-continue]") });
  await flush();

  assert.deepEqual(ports.calls.map(call => call[0]), ["GoalContinue", "Snapshot"]);
  handle.destroy();
});

test("暂停 / 继续失败必须可见：页内错误行显示原因，不静默吞掉", async () => {
  const ports = spyPorts(baseSnapshot(), { GoalPause: new Error("goal 续跑未装配") });
  const host = fakeHost();
  const handle = mount(host, ports);
  handle.update({ snapshot: baseSnapshot() });
  await flush();

  rootOf(host).fire("click", { target: clickWith("[data-goal-pause]") });
  await flush();

  const errorLine = section(host, "error");
  assert.equal(errorLine.hidden, false, "失败时错误行出现");
  assert.match(errorLine.textContent, /goal 续跑未装配/, "错误行带上真实原因");
  handle.destroy();
});

test("destroy 之后异步端口结果不再写回 DOM（不泄漏定时器 / 订阅）", async () => {
  const host = fakeHost();
  let release = null;
  const gate = new Promise(resolve => { release = resolve; });
  const ports = {
    invoke: async method => {
      if (method === "ToolRecordBoard") {
        await gate;
        return toolRecordBoard();
      }
      return undefined;
    }
  };
  const handle = mount(host, ports);
  handle.update({ snapshot: baseSnapshot() });
  handle.destroy();
  const before = section(host, "tools")?.innerHTML || "";
  release();
  await flush();
  assert.equal(section(host, "tools")?.innerHTML || "", before, "destroy 后迟到的端口结果不得改写页面");
});
