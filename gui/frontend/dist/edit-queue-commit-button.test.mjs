import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { cssRules } from "./css-constitution-gates.mjs";
import {
  createEditQueue,
  createEditQueueItem,
  queueCommitVisible,
  renderEditQueueSegment
} from "./edit-queue.js";

// ── 编辑段「提交」按钮的可见性：一条判据，一个结果 ─────────────────────────────
//
// 缺陷（用户口径）：「提交」按钮有时在、有时不在——同一会话、同一队列状态下表现不
// 一致。复核后，这颗按钮的"在/不在"被**三层各自判过一次**：
//   ① 渲染层：队列长度（edit-queue.js renderEditQueueSegment）；
//   ② 重画层：内容签名（chat-view.js messageQueueSignature，见 queue-signature.test.mjs）；
//   ③ 宿主层：CSS（styles.css 的 :empty / dots 空态 / 工作表模式）。
// 三层不同源，于是同一份状态可以在两帧之间给出两个画面。
//
// 本文件钉住收口后的口径：
//   判据唯一 —— queueCommitVisible(queueState, capabilities)；
//   DOM 有无 = 判据说什么（不生成节点，不靠 CSS 再藏一次）；
//   判据的输入变了，签名必须跟着变（否则 DOM 会停在上一帧）；
//   同一份状态连画两帧，逐字节一致（不忽隐忽现）。

const EMPTY = [];
const ONE = [createEditQueueItem({ clientMsgID: "eq-1", content: "待提交的第一条" })];
const ABSENT = undefined;

// 四格（队列空/非空 × capabilities 有/无）再加一格"能力位显式关闭"。
const CELLS = [
  { label: "队列空 × 能力位缺省（桥面没有这个能力位）", items: EMPTY, capabilities: ABSENT, visible: false },
  { label: "队列空 × 能力位允许", items: EMPTY, capabilities: { queueCommit: true }, visible: false },
  { label: "队列空 × 能力位关闭", items: EMPTY, capabilities: { queueCommit: false }, visible: false },
  { label: "队列非空 × 能力位缺省（桥面没有这个能力位）", items: ONE, capabilities: ABSENT, visible: true },
  { label: "队列非空 × 能力位允许", items: ONE, capabilities: { queueCommit: true }, visible: true },
  { label: "队列非空 × 能力位关闭", items: ONE, capabilities: { queueCommit: false }, visible: false }
];

function renderCell(items, capabilities) {
  return renderEditQueueSegment(items, capabilities === ABSENT ? {} : { capabilities });
}

function commitButtonTag(html) {
  return (html.match(/<button[^>]*data-queue-action="commit"[^>]*>/) || [""])[0];
}

test("四格真值表：队列空/非空 × capabilities 有/无，可见性只有一个结果", () => {
  for (const cell of CELLS) {
    assert.equal(
      queueCommitVisible({ items: cell.items }, cell.capabilities),
      cell.visible,
      `queueCommitVisible 判错：${cell.label}`
    );
  }
  // 队列长度那一格既认 items 也认 editCount（两个入口同一判据，不许各算一次）。
  assert.equal(queueCommitVisible({ editCount: 0 }, {}), false);
  assert.equal(queueCommitVisible({ editCount: 2 }, {}), true);
  assert.equal(queueCommitVisible({}, {}), false, "没有任何队列事实 = 队列空");
  assert.equal(queueCommitVisible(undefined, undefined), false);
});

test("DOM 有无 = 判据：每一格的按钮存在性与 queueCommitVisible 逐格一致", () => {
  for (const cell of CELLS) {
    const html = renderCell(cell.items, cell.capabilities);
    assert.equal(
      html.includes('data-queue-action="commit"'),
      cell.visible,
      `按钮的 DOM 存在性与判据不一致：${cell.label}`
    );
    assert.equal(
      commitButtonTag(html) !== "",
      cell.visible,
      `按钮标签的存在性与判据不一致：${cell.label}`
    );
  }
});

test("只有一条判据：不可见时不得留 DOM 再用 CSS 藏一次", () => {
  const hidden = renderCell(ONE, { queueCommit: false });
  assert.equal(hidden.includes("queue-commit-button"), false, "判据说不可见：节点就不该生成");
  assert.equal(hidden.includes('data-queue-action="commit"'), false);
  // 编辑段本体（折叠头 + 条目）照旧在：收掉的只是那一颗按钮，不是整段。
  assert.match(hidden, /1 条待提交/);
  assert.match(hidden, /data-queue-edit-index="0"/);
  assert.equal(/display\s*:\s*none/.test(hidden), false, "不得用内联 display:none 兜底");

  // 反过来：判据说可见时，按钮标签上不许带任何会隐藏自己的东西（hidden / display /
  // visibility / 内联 style / 状态类）——否则就是第二处判可见性。
  const visible = renderCell(ONE, ABSENT);
  const tag = commitButtonTag(visible);
  assert.ok(tag, "判据说可见：按钮必须在");
  for (const hiding of [/hidden/, /display\s*:/, /visibility\s*:/, /opacity\s*:/, /\bstyle\s*=/]) {
    assert.equal(hiding.test(tag), false, `按钮标签不得带隐藏手段：${hiding}`);
  }
  assert.match(tag, /class="queue-action queue-commit-button"/);
});

test("CSS 不许再判一次：没有任何规则藏 .queue-commit-button", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const rules = cssRules(css);
  const buttonRules = rules.filter(rule => /\.queue-commit-button\b/.test(rule.selector));
  assert.ok(buttonRules.length > 0, "按钮的视觉规则（尺寸/配色）必须还在");
  for (const rule of buttonRules) {
    for (const hiding of [/\bdisplay\s*:/, /\bvisibility\s*:/, /\bopacity\s*:\s*0/, /\bcontent-visibility\s*:/]) {
      assert.equal(
        hiding.test(rule.body),
        false,
        `styles.css 不得再判一次按钮可见性（${rule.selector} → ${hiding}）`
      );
    }
  }
  // 反向也钉：不许有专门针对这颗按钮的隐藏规则（含 :has() / [data-queue-action="commit"]）。
  assert.equal(
    /queue-commit-button[^{}]*\{[^{}]*(display\s*:\s*none|visibility\s*:\s*hidden)/.test(css),
    false,
    "styles.css 不得出现藏 .queue-commit-button 的规则"
  );
  assert.equal(
    /data-queue-action="commit"[^{}]*\{[^{}]*(display\s*:\s*none|visibility\s*:\s*hidden)/.test(css),
    false,
    "styles.css 不得按 data-queue-action=\"commit\" 藏按钮"
  );
});

test("队列清空：按钮随编辑段一起消失，不留半颗", () => {
  const queue = createEditQueue();
  queue.setSession("sess-1");
  queue.append(createEditQueueItem({ clientMsgID: "eq-1", content: "待提交" }));
  assert.equal(renderEditQueueSegment(queue.items).includes('data-queue-action="commit"'), true);

  const taken = queue.takeAll();
  assert.equal(taken.taken.length, 1);
  assert.equal(queue.size(), 0);
  const html = renderEditQueueSegment(queue.items);
  assert.equal(html, "", "队列空 → 整段不渲染（连同按钮，不留空段头）");
  assert.equal(html.includes('data-queue-action="commit"'), false);
});

test("连画两帧状态不变：DOM 逐字节一致，不忽隐忽现", () => {
  // 渲染本身必须幂等：同一份 items 连画两次给同一个字符串（否则 innerHTML 比较会每帧
  // 都认为"变了"，按钮节点被反复重建）。
  for (const cell of CELLS) {
    const first = renderCell(cell.items, cell.capabilities);
    const second = renderCell(cell.items, cell.capabilities);
    assert.equal(second, first, `同一状态两帧渲染结果必须一致：${cell.label}`);
    assert.equal(
      second.includes('data-queue-action="commit"'),
      first.includes('data-queue-action="commit"'),
      `两帧之间按钮不得时有时无：${cell.label}`
    );
  }
  // 渲染不得改 store：判据是只读的。
  const queue = createEditQueue();
  queue.setSession("sess-1");
  queue.append(createEditQueueItem({ clientMsgID: "eq-1", content: "待提交" }));
  const before = JSON.stringify(queue.items);
  renderEditQueueSegment(queue.items, { capabilities: { queueCommit: false } });
  renderEditQueueSegment(queue.items);
  assert.equal(JSON.stringify(queue.items), before, "渲染队列区不得改编辑队列");
  assert.equal(queue.size(), 1);
});

test("签名与可见性判据同源：判据翻面必定换签名（DOM 不会停在上一帧）", async () => {
  const { messageQueueSignature } = await signatureHarness();
  const chat = { input_queue_items: [{ content: "排队中", client_msg_ids: ["srv-1"] }] };

  // 能力位缺省（今天桥面的真实口径）：签名与既有格式逐字节一致，不多写一格。
  assert.equal(messageQueueSignature({}, []), "edit:0|#ready:0|", "空队列的签名不可变");
  assert.equal(
    messageQueueSignature(chat, ONE),
    messageQueueSignature(chat, ONE, {}),
    "能力位缺省不得改变签名（否则每帧都重画）"
  );
  // 同一状态连算两帧：签名必须相同（不重画）。
  assert.equal(messageQueueSignature(chat, ONE, {}), messageQueueSignature(chat, ONE, {}));

  // 判据翻面（能力位关掉）→ 签名必须变，否则按钮永远撤不掉。
  assert.notEqual(
    messageQueueSignature(chat, ONE, { queueCommit: false }),
    messageQueueSignature(chat, ONE, {}),
    "「提交」按钮判据翻面必须换签名"
  );
  // 判据不翻面（队列空时能力位关不关都不可见）→ 签名不许多变一格。
  assert.equal(
    messageQueueSignature(chat, [], { queueCommit: false }),
    messageQueueSignature(chat, []),
    "队列空时能力位不影响可见性，签名不该漂"
  );

  // 用签名做变更检测的宿主循环连跑两帧：DOM 必定一致。
  let lastSignature = "";
  let dom = "";
  const frame = (items, capabilities) => {
    const signature = messageQueueSignature(chat, items, capabilities);
    if (signature === lastSignature) return { redrew: false, dom };
    lastSignature = signature;
    dom = renderCell(items, capabilities ?? ABSENT);
    return { redrew: true, dom };
  };
  const first = frame(ONE, {});
  assert.equal(first.redrew, true);
  assert.equal(first.dom.includes('data-queue-action="commit"'), true);
  const second = frame(ONE, {});
  assert.equal(second.redrew, false, "同一状态第二帧不得重画");
  assert.equal(second.dom, first.dom, "第二帧的 DOM 必须与第一帧一致（不忽隐忽现）");
});

// chat-view.js 的 data: URL 桩（与 queue-signature.test.mjs 同款）：队列签名要按真的
// queueCommitVisible 算，所以那个导出必须指向真实现。
async function signatureHarness() {
  const dataURL = source => `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
  const editQueueURL = new URL("./edit-queue.js", import.meta.url).href;
  const source = (await readFile(new URL("./chat-view.js", import.meta.url), "utf8"))
    .replace('"./components.js"', `"${dataURL("export function renderConversationModel() { return { items: [] }; } export function renderConversationLoading() { return ''; } export function renderMessageQueue() { return ''; }")}"`)
    .replace('"./compaction-format.js"', `"${dataURL("export function conversationCompactionAnchor() { return null; }")}"`)
    .replace('"./activity-status.js"', `"${dataURL("export function deriveActivityStatus() { return null; } export function renderActivityBanner() { return ''; }")}"`)
    .replace('"./edit-queue.js"', `"${dataURL(`export { queueCommitVisible } from "${editQueueURL}"; export function renderEditQueueSegment() { return ''; }`)}"`)
    .replace('"./protocol.js"', `"${dataURL("export function historyWindowed() { return false; }")}"`);
  return import(dataURL(source));
}
