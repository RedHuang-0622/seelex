// conversation-surface.test.mjs — F2 会话面工厂的骨架契约。
//
// 对应 docs/arch/frontend-page-model.md §3.2/§5.1：
//   · 工厂是会话面的唯一骨架：抬头 / 状态行 / 轮分组（时间 + 正文）/ 分页条 /
//     输入区 / 项目 chip / 空态 / 幂等 destroy；
//   · 分页只在 source.paged 时出现，展示「上一页 / 下一页 + 总轮数」；
//   · 输入区只在 input.enabled 时出现，提交只走 input.onSubmit(text)；
//   · 记录渲染只经 components.js 的 renderConversationModel，工厂不含气泡/工具行 HTML；
//   · import 期不碰 window / document（用最小 DOM 替身直接 import 并驱动）。
//
// DOM 用最小替身驱动真实控制流（与 page-status.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { createConversationSurface, DEFAULT_SURFACE_SKIN } from "./conversation-surface.js";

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
    this.disabled = false;
    this.value = "";
    this.placeholder = "";
    this.title = "";
    this.type = "";
    this.rows = 0;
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
    if (!child) return child;
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  append(...list) {
    for (const child of list) {
      if (typeof child === "string") {
        this.textContent += child;
        continue;
      }
      this.appendChild(child);
    }
  }
  replaceChildren(...list) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.innerHTML = "";
    this.textContent = "";
    this.append(...list);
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
    const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function fakeDocument() {
  return { createElement: tag => new FakeElement(tag) };
}

function walk(node, visit) {
  visit(node);
  for (const child of node.children || []) walk(child, visit);
}

function allByClass(root, name) {
  const found = [];
  walk(root, node => {
    if (node.classList?.contains(name)) found.push(node);
  });
  return found;
}

function textOf(node) {
  if (!node) return "";
  return `${node.textContent || ""}${node.innerHTML || ""}${(node.children || []).map(textOf).join("")}`;
}

function setup(overrides = {}) {
  const doc = fakeDocument();
  const host = new FakeElement("section");
  const surface = createConversationSurface({ doc, host, ...overrides });
  return { doc, host, surface };
}

function messageRecords() {
  return [
    { id: "u1", role: "user", content: "开始", created_at: "2026-12-11T10:00:00" },
    { id: "a1", role: "assistant", content: "收到", created_at: "2026-12-11T10:01:00" }
  ];
}

test("工厂建唯一骨架：轮分组（时间 + 正文）、状态行、输入区与项目 chip", () => {
  const { host } = setup({
    title: "Worker",
    projectName: "flashMaker",
    source: {
      recordsForPage: () => [{ id: "t1", at: "2026-12-11T10:00:00", records: messageRecords() }],
      totalTurns: () => 1,
      statusLine: () => [{ text: "运行中" }]
    },
    input: { enabled: true, onSubmit() {} }
  });

  assert.equal(allByClass(host, "conversation-surface").length, 1, "工厂必须建唯一会话面根节点");
  assert.equal(allByClass(host, "conversation-surface-head").length, 1);
  assert.match(textOf(host), /Worker/, "抬头显示工厂 title");

  const turns = allByClass(host, "conversation-turn");
  assert.equal(turns.length, 1, "一个回合组 = 一个轮分组");
  assert.match(textOf(turns[0]), /10:00/, "轮分组必须带回合时间");
  const body = turns[0].children[1];
  assert.match(body.innerHTML, /message user/, "正文必须来自 renderConversationModel 的用户气泡");
  assert.match(textOf(turns[0]), /开始/);

  assert.match(textOf(allByClass(host, "conversation-surface-status")[0]), /运行中/);

  const textareas = [];
  walk(host, node => {
    if (node.tagName === "TEXTAREA") textareas.push(node);
  });
  assert.equal(textareas.length, 1, "input.enabled 时必须渲染唯一输入框");
  assert.match(textOf(allByClass(host, "chip")[0]), /flashMaker/, "项目 chip 显示 projectName");
});

test("分页只在 source.paged 时出现：上一页 / 下一页 + 总轮数", () => {
  const requested = [];
  const { host, surface } = setup({
    source: {
      paged: true,
      turnsPerPage: 3,
      totalTurns: () => 7,
      recordsForPage: page => {
        requested.push(page);
        return [{ id: `t${page + 1}`, at: "2026-12-11T10:00:00", records: messageRecords() }];
      }
    }
  });

  assert.equal(allByClass(host, "conversation-surface-pager").length, 1);
  assert.match(textOf(allByClass(host, "conversation-surface-pager")[0]), /1 \/ 3/);
  assert.match(textOf(allByClass(host, "conversation-surface-pager")[0]), /7 轮/, "分页条必须显示总轮数");

  const prev = allByClass(host, "conversation-surface-pager")[0].children[0];
  const next = allByClass(host, "conversation-surface-pager")[0].children[3];
  assert.equal(prev.disabled, true, "第一页禁用上一页");
  next.fire("click");
  assert.match(textOf(allByClass(host, "conversation-surface-pager")[0]), /2 \/ 3/);
  assert.deepEqual(requested, [0, 1], "翻页必须向页面重新取该页记录");
  surface.setPage(99);
  assert.match(textOf(allByClass(host, "conversation-surface-pager")[0]), /3 \/ 3/, "setPage 必须夹到最后一页");
  assert.equal(allByClass(host, "conversation-surface-pager")[0].children[3].disabled, true);

  const plain = setup({ source: { paged: false, recordsForPage: () => [] } });
  assert.equal(allByClass(plain.host, "conversation-surface-pager").length, 0, "未分页时不得出现分页条");
});

test("输入区仅 input.enabled；缺省项目名是「未选择项目」", () => {
  const disabled = setup({ source: { recordsForPage: () => [] }, input: { enabled: false } });
  let forms = 0;
  walk(disabled.host, node => {
    if (node.tagName === "FORM" || node.tagName === "TEXTAREA") forms += 1;
  });
  assert.equal(forms, 0, "input.enabled=false 时不得建 form/textarea");

  const enabled = setup({ source: { recordsForPage: () => [] }, input: { enabled: true, onSubmit() {} } });
  assert.match(textOf(allByClass(enabled.host, "chip")[0]), /未选择项目/);
});

test("提交只走 input.onSubmit(text)，清空与提示由 controls 提供", () => {
  const seen = [];
  let controls = null;
  const { host } = setup({
    source: { recordsForPage: () => [] },
    input: {
      enabled: true,
      onSubmit(text, api) {
        seen.push(text);
        controls = api;
      }
    }
  });
  let textarea = null;
  walk(host, node => {
    if (node.tagName === "TEXTAREA") textarea = node;
  });
  textarea.value = "  继续  ";
  const form = allByClass(host, "composer")[0];
  form.fire("submit");
  assert.deepEqual(seen, ["继续"], "提交值必须是 trim 后的正文");
  controls.note("已发出", "note");
  assert.match(textOf(allByClass(host, "conversation")[0]), /已发出/);
  controls.clear();
  assert.equal(textarea.value, "", "controls.clear 清空输入框");
});

test("rowPerItem：记录数组视为单组，按渲染行分条并各带时间", () => {
  const { host } = setup({
    source: {
      recordsForPage: () => [
        ...messageRecords(),
        {
          id: "m3", role: "assistant", content: "",
          created_at: "2026-12-11T10:02:00",
          tool: { id: "t1", name: "bash", arguments: "go test ./...", result: "ok", status: "success" }
        }
      ],
      rowPerItem: true
    }
  });

  const rows = allByClass(host, "conversation-turn");
  assert.ok(rows.length >= 3, "每条渲染行一个轮分组");
  const times = [];
  walk(host, node => {
    if (node.classList?.contains("conversation-turn") && node.children[0]) {
      if (/^\d{2}:\d{2}$/.test(node.children[0].textContent)) times.push(node.children[0].textContent);
    }
  });
  assert.ok(times.length >= 3, "每条消息/工具行都带 HH:MM");
  assert.equal(allByClass(host, "is-user").length, 1, "用户消息行带 is-user（右对齐由页面 CSS 承载）");
  assert.match(textOf(host), /tool-run/, "工具行仍由 renderConversationModel 渲染");
});

test("空态与 destroy 幂等：销毁后 update/setPage 不再重建", () => {
  const { host, surface } = setup({
    source: { recordsForPage: () => [], emptyText: "还没有对话内容" }
  });
  assert.match(textOf(host), /还没有对话内容/);

  surface.destroy();
  assert.equal(host.children.length, 0, "destroy 必须清空宿主");
  surface.destroy();
  surface.update({ snapshot: {} });
  surface.setPage(2);
  assert.equal(host.children.length, 0, "destroy 幂等且销毁后不得再挂载");
});

test("渲染只经 renderConversationModel：工厂不写第二份气泡/工具行 HTML", async () => {
  const source = await readFile(new URL("./conversation-surface.js", import.meta.url), "utf8");
  assert.match(source, /import\s*\{[^}]*renderConversationModel[^}]*\}\s*from\s*"\.\/components\.js"/);
  assert.equal(
    (source.match(/renderConversationModel\s*\(/g) || []).length,
    1,
    "工厂只允许一处 renderConversationModel 调用"
  );
  assert.doesNotMatch(source, /message-head|message-body|tool-run|tool-call/, "不得复制气泡/工具行结构");
});

test("同一输入在不同皮肤下渲染结果一致（同类会话面同构）", () => {
  const source = {
    recordsForPage: () => [{ id: "t1", at: "2026-12-11T10:00:00", records: messageRecords() }],
    totalTurns: () => 1
  };
  const plain = setup({ source });
  const skinned = setup({
    source,
    skin: {
      ...DEFAULT_SURFACE_SKIN,
      turnClass: "status-chat-turn",
      bodyClass: "status-chat-message",
      clockBeforeBody: false,
      clockClass: "status-chat-time"
    }
  });
  assert.equal(
    allByClass(plain.host, "conversation-turn")[0].children[1].innerHTML,
    allByClass(skinned.host, "status-chat-message")[0].innerHTML,
    "皮肤只改词表，不改变 renderConversationModel 的正文"
  );
});

test("右栏会话副页 composer 统一主区 .composer 骨架、左右分组与防挤压样式", () => {
  const head = new FakeElement("head");
  const doc = {
    head,
    createElement: tag => new FakeElement(tag),
    getElementById: () => null
  };
  const host = new FakeElement("section");
  createConversationSurface({
    doc,
    host,
    projectName: "seelex",
    skin: {
      ...DEFAULT_SURFACE_SKIN,
      formClass: "status-chat-composer",
      inputClass: "status-chat-input",
      barClass: "status-chat-bar",
      barGrow: true,
      attach: { className: "status-chat-icon", icon: "plus", size: 14, title: "附件", label: "附件" },
      chip: { className: "status-chat-project-chip", icon: "folder", iconSize: 13, labelClass: "status-chat-project-name" },
      send: { className: "status-chat-send", label: "", icon: "send", iconSize: 14, disabled: true, title: "发送", ariaLabel: "发送" }
    },
    source: { recordsForPage: () => [] },
    input: { enabled: true, onSubmit: null }
  });

  const form = allByClass(host, "status-chat-composer")[0];
  assert.ok(form.classList.contains("composer"), "form 必须保留 .composer 语义类");
  assert.ok(form.classList.contains("conversation-surface-composer"));

  const textarea = allByClass(host, "status-chat-input")[0];
  assert.ok(textarea.classList.contains("conversation-surface-input"));
  assert.equal(textarea.rows, 1, "默认单行高度与主区 #prompt 对齐");

  const bar = allByClass(host, "status-chat-bar")[0];
  assert.ok(bar.classList.contains("composer-actions"), "底栏必须带 .composer-actions");
  assert.equal(bar.children.length, 2, "底栏必须收口为左侧工具组 + 右侧发送键");

  const tools = bar.children[0];
  assert.ok(tools.classList.contains("composer-tools"));
  assert.ok(allByClass(tools, "status-chat-icon")[0].classList.contains("icon-button"));
  const chip = allByClass(tools, "status-chat-project-chip")[0];
  assert.ok(chip.classList.contains("composer-project-chip"));
  assert.equal(allByClass(chip, "status-chat-project-name")[0].getAttribute("data-project-chip-label"), "");

  const send = bar.children[1];
  assert.ok(send.classList.contains("status-chat-send"));
  assert.ok(send.classList.contains("icon-button"));
  assert.ok(send.classList.contains("action-button"));
  assert.ok(send.classList.contains("primary-button"));

  assert.equal(head.children.length, 1, "SURFACE_COMPOSER_CSS 应注入到 document.head 一次");
  const css = head.children[0].textContent;
  assert.match(css, /resize:\s*none/, "副页 textarea 必须禁用原生 resize 拖拽角");
  assert.match(css, /flex-shrink:\s*0/, "按钮必须禁止在窄右栏下被压扁");
  assert.match(css, /border-radius:\s*var\(--r-pill\)/, "发送按钮保持圆角胶囊/正圆尺寸");
});
