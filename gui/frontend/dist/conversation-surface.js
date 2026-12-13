// conversation-surface.js — 会话面工厂（F2）。
//
// 生态位：右栏「状态」页的会话详情子页（page-status.js 的 mountSessionDetail）与
// 「子代理」页的会话详情子页（page-subagent.js 的 mountSubagentConversation）
// 共用同一套会话面骨架。页面只提供**数据与展示词表**，不复制气泡/工具行渲染、
// 分页、输入区或销毁路径：
//   · 骨架：抬头（标题 + 状态 chip）、状态行、滚动区（轮分组：时间 + 正文）、
//     分页条（上一页 / 下一页 + 总轮数，仅 source.paged）、输入区（仅 input.enabled）；
//   · 渲染：每个轮分组只调用 components.js 的 renderConversationModel 一次，
//     本文件不含任何气泡 / 工具行 HTML；
//   · 生命周期：destroy 幂等、清空宿主；不订阅事件流、不建第二份快照，
//     数据只经 update(model) 推进（model 本身由页面消费，工厂只按 source 重绘）。
//
// 边界与设计取舍：
//   · 工厂不持有业务判据：标题、项目名、状态行文案、chip 文案、空态文案全部由
//     source/input 回调给出；工厂只负责结构、时序与 DOM 生命周期。
//   · 两页的既有 DOM 词表不同（page-status 的 status-chat-* 与 page-subagent 的
//     agent-conversation-* / subagent-* 被各自样式与既有测试钉住）。因此 skin 是
//     **装配数据**而非分支：工厂代码里没有 `if (kind === "status")`，差异只出现在
//     调用点传入的 skin 表（AGENTS §8.5）。
//   · 轮分组有两种既有形状：状态页按“渲染行”展示（每条消息一个时间），子代理页
//     按“回合”展示（一个回合一个时间、正文合并）。前者用 source.rowPerItem=true，
//     后者把 recordsForPage 返回为回合组数组；两者仍共用同一段渲染与时间格式化。
//   · import 期不访问 window / document；DOM 只在 createConversationSurface 之后
//     经宿主文档创建，因此 `node --test` 可以直接 import。

import { icon, renderConversationModel } from "./components.js";

export const NO_PROJECT_LABEL = "未选择项目";

const STYLED_DOCS = new WeakSet();
const SURFACE_COMPOSER_CSS = `
.app-shell .composer.conversation-surface-composer,
.composer.conversation-surface-composer {
  position: static;
  inset: auto;
  display: block;
  width: auto;
  min-width: 0;
  padding: 10px 14px 8px;
  border: 1px solid var(--border);
  border-radius: var(--r-xl);
  background: var(--surface);
  box-shadow: none;
}
.app-shell .composer.conversation-surface-composer:focus-within,
.composer.conversation-surface-composer:focus-within {
  border-color: var(--border-strong);
  box-shadow: none;
}
.app-shell .composer.conversation-surface-composer textarea.conversation-surface-input,
.composer.conversation-surface-composer textarea.conversation-surface-input {
  display: block;
  box-sizing: border-box;
  width: 100%;
  min-height: 25px;
  max-height: 240px;
  margin: 0;
  padding: 2px 3px;
  overflow-y: auto;
  resize: none;
  border: 0;
  border-radius: 0;
  outline: 0;
  background: transparent;
  box-shadow: none;
  color: var(--text);
  font-size: 13.5px;
  line-height: 1.55;
}
.app-shell .composer.conversation-surface-composer textarea.conversation-surface-input::placeholder,
.composer.conversation-surface-composer textarea.conversation-surface-input::placeholder {
  color: var(--faint);
}
.composer.conversation-surface-composer .composer-actions.conversation-surface-actions {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  margin-top: 6px;
  padding-top: 6px;
  border-top: 1px solid var(--border-hairline);
}
.composer.conversation-surface-composer .composer-tools.conversation-surface-tools {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  align-items: center;
  gap: 4px;
}
.composer.conversation-surface-composer .icon-button {
  display: inline-grid;
  place-items: center;
  flex: 0 0 auto;
  flex-shrink: 0;
  width: var(--control-h);
  height: var(--control-h);
  min-width: var(--control-h);
  min-height: var(--control-h);
  margin: 0;
  padding: 0;
  border-radius: var(--control-radius);
}
.composer.conversation-surface-composer .composer-project-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 1 auto;
  min-width: 0;
  max-width: 14em;
  height: var(--control-h);
  padding: 0 8px;
  overflow: hidden;
  white-space: nowrap;
}
.composer.conversation-surface-composer .composer-project-chip [data-project-chip-label] {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.composer.conversation-surface-composer .composer-project-chip svg {
  width: 12px;
  height: 12px;
  flex: none;
}
.composer.conversation-surface-composer .action-button.primary-button {
  display: inline-grid;
  place-items: center;
  flex: 0 0 auto;
  flex-shrink: 0;
  width: var(--control-h);
  height: var(--control-h);
  min-width: var(--control-h);
  min-height: var(--control-h);
  margin: 0;
  padding: 0;
  border: 1px solid var(--accent);
  border-radius: var(--r-pill);
  background: var(--accent);
  color: var(--on-accent);
}
.composer.conversation-surface-composer .action-button.primary-button.is-labeled {
  width: auto;
  padding: 0 12px;
}
.composer.conversation-surface-composer .action-button.primary-button:disabled {
  opacity: .55;
  cursor: default;
}
`;

function ensureSurfaceStyles(doc) {
  if (!doc?.head || STYLED_DOCS.has(doc)) return;
  STYLED_DOCS.add(doc);
  if (doc.getElementById?.("seelex-conversation-surface-styles")) return;
  const style = doc.createElement("style");
  style.id = "seelex-conversation-surface-styles";
  style.textContent = SURFACE_COMPOSER_CSS;
  doc.head.appendChild(style);
}

function mergeClasses(...values) {
  const seen = new Set();
  for (const value of values) {
    for (const token of String(value || "").split(/\s+/).filter(Boolean)) {
      seen.add(token);
    }
  }
  return [...seen].join(" ");
}

function noop() {}

function clean(value) {
  return String(value ?? "").trim();
}

function resolveDoc(host, injected) {
  if (injected) return injected;
  if (host?.ownerDocument) return host.ownerDocument;
  return typeof document !== "undefined" ? document : null;
}

function element(doc, tag, className = "", text = "") {
  if (!doc?.createElement) return null;
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text) node.textContent = text;
  return node;
}

function clear(node) {
  if (!node) return;
  if (typeof node.replaceChildren === "function") {
    node.replaceChildren();
    return;
  }
  while (node.firstChild) node.removeChild(node.firstChild);
}

// setDataset 接受字符串（值固定为空串）或 { key, value }；两页的既有标记都落在
// `dataset.<key> = ""` 这一种写法上。
function setDataset(node, descriptor) {
  if (!node || !descriptor) return;
  if (typeof descriptor === "string") {
    node.dataset[descriptor] = "";
    return;
  }
  node.dataset[descriptor.key] = String(descriptor.value ?? "");
}

function valueOf(value, page) {
  return typeof value === "function" ? value(page) : value;
}

function recordTime(record) {
  return clean(record?.at) || clean(record?.created_at);
}

// clockLabel 是会话面唯一的时间格式化：对话气泡只读“这一条什么时候发的”，
// 因此压成 HH:MM；日期/秒的格式化仍归轨迹页与目标页的既有实现。
function clockLabel(value) {
  const raw = clean(value);
  if (!raw) return "";
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return "";
  const pad = number => String(number).padStart(2, "0");
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function firstRecordTime(records) {
  for (const record of Array.isArray(records) ? records : []) {
    const at = recordTime(record);
    if (at) return at;
  }
  return "";
}

// DEFAULT_SURFACE_SKIN 只给中性骨架一个可运行默认；页面各自覆盖成既有词表。
export const DEFAULT_SURFACE_SKIN = Object.freeze({
  root: { tag: "section", className: "conversation-surface", dataset: "" },
  headClass: "conversation-surface-head",
  titleBoxClass: "",
  titleTag: "strong",
  titleClass: "",
  kind: null,
  windowClass: "",
  headGrow: false,
  chipsClass: "",
  statusLine: { className: "conversation-surface-status", dataset: "", placement: "after-head" },
  statusSpanClass: "",
  streamClass: "conversation",
  streamAriaLive: "polite",
  turnTag: "section",
  turnClass: "conversation-turn",
  turnDataset: "",
  clockClass: "",
  clockBeforeBody: true,
  bodyClass: "",
  emptyClass: "",
  errorClass: "",
  pager: {
    className: "conversation-surface-pager",
    dataset: "",
    buttonClass: "chip",
    infoClass: "",
    infoDataset: "pageInfo",
    prevDataset: "pagePrev",
    nextDataset: "pageNext",
    totalClass: "",
    totalDataset: ""
  },
  formClass: "composer",
  formDataset: "",
  inputClass: "",
  inputRows: 1,
  barClass: "composer-actions",
  barGrow: false,
  attach: null,
  chip: { className: "chip", icon: "", iconSize: 13, labelClass: "" },
  send: {
    className: "icon-button primary-button",
    label: "发送",
    icon: "",
    iconSize: 14,
    disabled: false,
    title: "",
    ariaLabel: ""
  }
});

// timeIndex 把记录里“行身份 → 时间”的映射建一次。renderConversationModel 按
// message:<id> / tool:<id> / tools:<首条> 对账，这里沿用同一套行 key，
// 不另做身份判据，也不复制 components.js 的分组逻辑。
function timeIndex(records) {
  const byMessage = new Map();
  const byTool = new Map();
  for (const record of Array.isArray(records) ? records : []) {
    if (!record || typeof record !== "object") continue;
    const id = clean(record.id);
    const at = recordTime(record);
    if (!id || !at) continue;
    byMessage.set(id, at);
    const toolID = clean(record.tool?.id);
    if (toolID) byTool.set(toolID, at);
  }
  return { byMessage, byTool };
}

function itemTime(item, index) {
  const key = clean(item?.key);
  if (key.startsWith("message:")) return index.byMessage.get(key.slice("message:".length)) || "";
  if (key.startsWith("tool:")) return index.byTool.get(key.slice("tool:".length)) || "";
  if (key.startsWith("tools:")) {
    const members = Array.isArray(item?.domainMembers) ? item.domainMembers : [];
    const last = members[members.length - 1];
    return index.byTool.get(clean(last?.id)) || index.byMessage.get(clean(last?.messageID)) || "";
  }
  return "";
}

// emptySurface 保持完整句柄形状：调用方（页面）不必为“宿主不可用”再写一套分支。
function emptySurface() {
  return { update: noop, destroy: noop, setPage: noop };
}

// createConversationSurface 是会话面的唯一骨架实现。
//
// source 由页面提供（只读数据，不持有 DOM）：
//   · recordsForPage(page)  页面可见记录：回合组数组 [{ id?, at?, records }]，
//                           或直接给记录数组（视为单组；状态页只需要一次渲染）；
//   · totalTurns()          总回合数（分页条的总轮数/页数）；
//   · paged                 是否显示分页条；
//   · turnsPerPage          每页回合数（仅 paged）；
//   · messages?(records)    记录 → renderConversationModel 的消息形状（缺省同一数组）；
//   · renderOptions?(page)  { chat, phase }，透传给 renderConversationModel；
//   · title? / projectName? 可为值或 (page) => 值；缺省取 options 同名入参；
//   · window?(page)         抬头右侧的窗口说明（缺省不显示）；
//   · statusLine?(page)     状态行 span 描述 [{ text, className?, dataset?, grow? }]；
//   · chips?(page)          抬头 chip 描述 [{ text, className?, dataset? }]；
//   · loading?/error?/emptyText?/loadingText?  页面态文案（值或 (page)=>值）；
//   · rowPerItem            按渲染行分条（状态页）；缺省按回合组。
// input：
//   · enabled               是否渲染输入区（false 时不建 form）；
//   · onSubmit(text, controls)  提交唯一出口；controls = { clear(), note(text, className) }；
//   · chip                  页面自建的 chip 节点（子代理页的既有标记），缺省工厂自建；
//   · placeholder?/ariaLabel?/sendDisabled?/sendTitle?/sendAria?  展示口径。
export function createConversationSurface(options = {}) {
  const host = options.host;
  const doc = resolveDoc(host, options.doc);
  const source = options.source && typeof options.source === "object" ? options.source : {};
  const input = options.input && typeof options.input === "object" ? options.input : {};
  const skin = { ...DEFAULT_SURFACE_SKIN, ...(options.skin || {}) };
  if (!host || !doc) return emptySurface();
  ensureSurfaceStyles(doc);

  const state = { page: 0, destroyed: false, lastSignature: "" };

  const root = element(doc, skin.root.tag || "section", skin.root.className || "");
  setDataset(root, skin.root.dataset);

  const head = element(doc, "header", skin.headClass || "");
  let titleHost = head;
  if (skin.titleBoxClass) {
    titleHost = element(doc, "div", skin.titleBoxClass);
    head.appendChild(titleHost);
  }
  if (skin.kind) {
    titleHost.appendChild(element(doc, "span", skin.kind.className || "", skin.kind.text || ""));
  }
  const titleNode = element(doc, skin.titleTag || "strong", skin.titleClass || "");
  titleHost.appendChild(titleNode);
  const windowNode = skin.windowClass ? element(doc, "span", skin.windowClass) : null;
  if (windowNode) titleHost.appendChild(windowNode);
  if (skin.headGrow) head.appendChild(element(doc, "span", "grow"));
  const chipsNode = element(doc, "div", skin.chipsClass || "");
  head.appendChild(chipsNode);
  root.appendChild(head);

  const statusLine = element(doc, "div", skin.statusLine?.className || "");
  setDataset(statusLine, skin.statusLine?.dataset);
  const statusPlacement = skin.statusLine?.placement === "stream-end" ? "stream-end" : "after-head";
  if (statusPlacement === "after-head") root.appendChild(statusLine);

  const stream = element(doc, "div", skin.streamClass || "");
  if (skin.streamAriaLive) stream.setAttribute("aria-live", skin.streamAriaLive);
  root.appendChild(stream);

  let pager = null;
  let prevButton = null;
  let nextButton = null;
  let pageInfo = null;
  let totalInfo = null;
  let setPage = noop;
  if (source.paged) {
    const config = skin.pager || {};
    pager = element(doc, "div", config.className || "");
    setDataset(pager, config.dataset);
    prevButton = element(doc, "button", config.buttonClass || "chip", "上一页");
    prevButton.type = "button";
    setDataset(prevButton, config.prevDataset || "pagePrev");
    pageInfo = element(doc, "span", config.infoClass || "");
    setDataset(pageInfo, config.infoDataset || "pageInfo");
    totalInfo = element(doc, "span", config.totalClass || "");
    setDataset(totalInfo, config.totalDataset);
    nextButton = element(doc, "button", config.buttonClass || "chip", "下一页");
    nextButton.type = "button";
    setDataset(nextButton, config.nextDataset || "pageNext");
    pager.append(prevButton, pageInfo, totalInfo, nextButton);
    root.appendChild(pager);
  }

  let form = null;
  let textarea = null;
  let chipNode = null;
  let chipLabel = null;
  let sendButton = null;
  if (input.enabled) {
    form = element(doc, "form", mergeClasses("composer conversation-surface-composer", skin.formClass));
    setDataset(form, skin.formDataset);
    textarea = doc.createElement("textarea");
    textarea.className = mergeClasses("conversation-surface-input", skin.inputClass);
    if (skin.inputRows) textarea.rows = skin.inputRows;
    form.appendChild(textarea);

    const bar = element(doc, "div", mergeClasses("composer-actions conversation-surface-actions", skin.barClass));
    const tools = element(doc, "div", "composer-tools conversation-surface-tools");
    if (skin.attach) {
      const attach = element(doc, "button", mergeClasses("icon-button composer-icon", skin.attach.className));
      attach.type = "button";
      attach.title = skin.attach.title || "";
      attach.setAttribute("aria-label", skin.attach.label || skin.attach.title || "");
      if (skin.attach.icon) attach.innerHTML = icon(skin.attach.icon, skin.attach.size ?? 14);
      tools.appendChild(attach);
    }

    if (input.chip) {
      chipNode = input.chip;
      chipNode.className = mergeClasses("chip composer-project-chip", chipNode.className);
    } else {
      const chipSkin = skin.chip || {};
      chipNode = element(doc, "span", mergeClasses("chip composer-project-chip", chipSkin.className));
      if (chipSkin.icon) {
        const glyph = element(doc, "span", "composer-project-chip-icon");
        if (glyph) glyph.innerHTML = icon(chipSkin.icon, chipSkin.iconSize ?? 12);
        chipNode.appendChild(glyph);
      }
      chipLabel = element(doc, "span", chipSkin.labelClass || "", NO_PROJECT_LABEL);
      chipLabel.setAttribute("data-project-chip-label", "");
      chipNode.appendChild(chipLabel);
    }
    tools.appendChild(chipNode);
    bar.appendChild(tools);

    const hasSendLabel = Boolean(clean(skin.send?.label)) && !clean(skin.send?.icon);
    sendButton = element(
      doc,
      "button",
      mergeClasses(
        "icon-button action-button primary-button conversation-surface-send",
        hasSendLabel ? "is-labeled" : "",
        skin.send?.className
      ),
      skin.send?.label || ""
    );
    if (skin.send?.icon) sendButton.innerHTML = icon(skin.send.icon, skin.send.iconSize ?? 14);
    bar.appendChild(sendButton);
    form.appendChild(bar);
    root.appendChild(form);
  }

  clear(host);
  host.appendChild(root);

  function pageCount() {
    if (!source.paged) return 1;
    const per = Math.max(1, Math.trunc(Number(source.turnsPerPage ?? source.pageSize ?? 1)) || 1);
    const total = Math.max(0, Math.trunc(Number(source.totalTurns?.() ?? 0)) || 0);
    return Math.max(1, Math.ceil(total / per));
  }

  // groupsForPage 兼容两种来源：回合组数组，或直接给记录数组（单组）。
  function groupsForPage(page) {
    const raw = source.recordsForPage?.(page);
    const list = Array.isArray(raw) ? raw : [];
    if (!list.length) return [];
    if (list.every(item => item && typeof item === "object" && Array.isArray(item.records))) return list;
    return [{ id: "", at: "", records: list }];
  }

  function signatureFor(page, groups, statusSpans, chipSpans, windowText, errorText) {
    return JSON.stringify([
      clean(valueOf(source.title, page) ?? options.title),
      clean(valueOf(source.projectName, page) ?? options.projectName),
      page,
      pageCount(),
      windowText,
      errorText,
      statusSpans.map(span => [span?.text, span?.className, span?.grow ? 1 : 0, span?.dataset]),
      chipSpans.map(chip => [chip?.text, chip?.className, chip?.dataset]),
      groups.map(group => [
        group.id,
        group.at,
        (group.records || []).map(record => [
          record?.id, clean(record?.kind), clean(record?.content).length,
          clean(record?.tool_name), clean(record?.status), clean(record?.error).length,
          recordTime(record)
        ])
      ])
    ]);
  }

  function appendRow(html, at, extraClass, group) {
    const row = element(doc, skin.turnTag || "section", skin.turnClass || "");
    setDataset(row, skin.turnDataset ? { key: skin.turnDataset, value: group?.id ?? "" } : null);
    for (const name of String(extraClass || "").split(/\s+/).filter(Boolean)) {
      row.classList?.add?.(name);
    }
    const body = element(doc, "div", skin.bodyClass || "");
    if (body) body.innerHTML = html;
    const clock = at ? element(doc, "div", skin.clockClass || "", clockLabel(at)) : null;
    if (skin.clockBeforeBody) {
      if (clock) row.appendChild(clock);
      row.appendChild(body);
    } else {
      row.appendChild(body);
      if (clock) row.appendChild(clock);
    }
    stream.appendChild(row);
  }

  function renderStatusLine(statusSpans) {
    clear(statusLine);
    for (const span of statusSpans) {
      const classes = [skin.statusSpanClass, span?.className].filter(Boolean).join(" ");
      const node = element(doc, "span", classes, span?.grow ? "" : span?.text || "");
      setDataset(node, span?.dataset);
      statusLine.appendChild(node);
    }
  }

  function renderChips(chipSpans) {
    clear(chipsNode);
    for (const chip of chipSpans) {
      const node = element(doc, "span", chip?.className || "chip", chip?.text || "");
      setDataset(node, chip?.dataset);
      chipsNode.appendChild(node);
    }
  }

  function render() {
    if (state.destroyed) return;
    const pages = pageCount();
    state.page = Math.min(Math.max(0, state.page), pages - 1);

    const page = state.page;
    const groups = groupsForPage(page);
    const titleText = clean(valueOf(source.title, page) ?? options.title);
    const projectText = clean(valueOf(source.projectName, page) ?? options.projectName);
    const windowText = source.window ? clean(valueOf(source.window, page)) : "";
    const errorText = source.error ? clean(valueOf(source.error, page)) : "";
    const statusSpans = typeof source.statusLine === "function" ? (source.statusLine(page) || []) : [];
    const chipSpans = typeof source.chips === "function" ? (source.chips(page) || []) : [];
    const signature = signatureFor(page, groups, statusSpans, chipSpans, windowText, errorText);
    if (signature === state.lastSignature) return;
    state.lastSignature = signature;

    titleNode.textContent = titleText;
    if (windowNode) windowNode.textContent = windowText;
    renderChips(chipSpans);
    renderStatusLine(statusSpans);

    const renderOptions = typeof source.renderOptions === "function" ? (source.renderOptions(page) || {}) : {};
    const chat = renderOptions.chat || {};
    const phase = renderOptions.phase || "idle";
    const rowPerItem = source.rowPerItem === true;
    let rows = 0;

    clear(stream);
    for (const group of groups) {
      const records = Array.isArray(group.records) ? group.records : [];
      const messages = typeof source.messages === "function" ? source.messages(records) : records;
      const model = renderConversationModel(messages, chat, "", null, phase);
      const items = Array.isArray(model?.items) ? model.items : [];
      if (rowPerItem) {
        const index = timeIndex(records);
        for (const item of items) {
          rows += 1;
          const extra = item?.meta?.kind === "message" && item?.meta?.role === "user"
            ? "is-user"
            : item?.meta?.kind === "tool" ? "is-tool" : "";
          appendRow(item.html, itemTime(item, index), extra, group);
        }
        continue;
      }
      if (!items.length) continue;
      rows += 1;
      appendRow(items.map(item => item.html).join(""), clean(group.at) || firstRecordTime(records), "", group);
    }

    if (!rows) {
      const loading = typeof source.loading === "function" ? source.loading(page) === true : source.loading === true;
      const text = loading
        ? clean(valueOf(source.loadingText, page)) || "正在读取…"
        : clean(valueOf(source.emptyText, page)) || "还没有对话内容";
      const noteClass = loading ? (skin.emptyClass || "") : (errorText ? skin.errorClass : skin.emptyClass);
      const note = errorText && !loading ? errorText : text;
      stream.appendChild(element(doc, "div", noteClass || "", note));
    }

    if (statusPlacement === "stream-end") stream.appendChild(statusLine);

    if (pager) {
      const totalTurns = Math.max(0, Math.trunc(Number(source.totalTurns?.() ?? 0)) || 0);
      prevButton.disabled = page <= 0;
      nextButton.disabled = page >= pages - 1;
      pageInfo.textContent = `${page + 1} / ${pages}`;
      totalInfo.textContent = `${totalTurns} 轮`;
    }

    if (textarea) {
      const placeholder = valueOf(input.placeholder, page);
      if (placeholder !== undefined && placeholder !== null) textarea.placeholder = String(placeholder);
      const ariaLabel = valueOf(input.ariaLabel, page);
      if (ariaLabel) textarea.setAttribute("aria-label", String(ariaLabel));
    }
    if (chipNode) {
      const label = projectText || NO_PROJECT_LABEL;
      if (chipLabel) chipLabel.textContent = label;
      else chipNode.textContent = label;
      chipNode.setAttribute("aria-label", `项目：${label}`);
    }
    if (sendButton) {
      const disabled = input.sendDisabled === true || skin.send?.disabled === true || typeof input.onSubmit !== "function";
      sendButton.disabled = disabled;
      sendButton.type = disabled ? "button" : "submit";
      const title = input.sendTitle || skin.send?.title || "";
      if (title) sendButton.title = title;
      const ariaLabel = input.sendAria || skin.send?.ariaLabel || "";
      if (ariaLabel) sendButton.setAttribute("aria-label", ariaLabel);
    }
  }

  setPage = nextPage => {
    if (state.destroyed) return;
    const pages = pageCount();
    const target = Math.min(Math.max(0, Math.trunc(Number(nextPage) || 0)), pages - 1);
    if (target === state.page) return;
    state.page = target;
    state.lastSignature = "";
    render();
  };

  if (prevButton) prevButton.addEventListener("click", () => setPage(state.page - 1));
  if (nextButton) nextButton.addEventListener("click", () => setPage(state.page + 1));
  if (form) {
    form.addEventListener("submit", event => {
      event.preventDefault?.();
      if (state.destroyed || input.readOnly === true) return;
      if (typeof input.onSubmit !== "function") return;
      const text = clean(textarea?.value);
      if (!text) return;
      const controls = {
        clear() {
          if (textarea) textarea.value = "";
        },
        note(noteText, className = "") {
          if (state.destroyed) return;
          stream.appendChild(element(doc, "div", className, noteText));
        }
      };
      input.onSubmit(text, controls);
    });
  }

  // update(model) 的 model 由页面消费（工厂不建第二份快照）；这里只按 source
  // 当前闭包重绘，签名不变时不做全量 DOM 重写。
  function update() {
    if (state.destroyed) return;
    render();
  }

  function destroy() {
    if (state.destroyed) return;
    state.destroyed = true;
    state.lastSignature = "";
    clear(host);
  }

  render();
  return { update, destroy, setPage };
}
