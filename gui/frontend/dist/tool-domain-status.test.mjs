// gui/frontend/dist/tool-domain-status.test.mjs —— 工具轮（工具域）的轮级状态语义。
//
// 缺陷（2026-12-18，只读审查已确认）：工具域容器用**最后一条成员**的状态给整轮
// 染色（旧实现：renderToolCall 取 groupConversationItems 的 `current` =
// pendingTools.at(-1)，把它的 is-error / is-success / is-running 写到域行的
// <details class="tool-run …"> 容器上）。后果：
//   1) 轮级状态随最后一条的顺序**静默翻转**：[success, error] → 整轮红，
//      [error, success] → 整轮绿（"最后一条失败就整轮红"）；
//   2) styles.css 的后代选择器（.tool-run.is-error .tool-state /
//      .tool-run.is-error .tool-symbol / .tool-call-row.is-error .tool-call-summary）
//      会把展开区里**成功子条目**的状态字与图标一起染红——父容器抢走了子条目的
//      状态（违反 FRONTEND-CONSTITUTION §1.4「状态变化在状态所属的最小元素上
//      完成」与 §5.2「父工具域不得让子条目继承」）。
//
// 判据：
//   1) 轮级状态由成员**聚合**得出，与成员顺序无关；
//   2) 轮级容器不承载成员状态类，成功子条目不被父域的失败态污染；
//   3) 单条工具失败仍保留失败态（失败信息不许被抹掉）；
//   4) running 只落在自己那条成员行上（父域与其它成员不得像在跑）；
//   5) 折叠摘要给出本轮失败计数（失败信息不从摘要里消失）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { cssRules } from "./css-constitution-gates.mjs";

const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
const fileReferenceURL = new URL("./file-reference.js", import.meta.url).href;
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${embedURL}"`)
  .replace('"./file-reference.js"', `"${fileReferenceURL}"`);
const markdownURL = `data:text/javascript;base64,${Buffer.from(markdownSource).toString("base64")}`;
const toolPresentersURL = new URL("./tool-presenters.js", import.meta.url).href;
const toolPermissionIconURL = new URL("./tool-permission-icon.js", import.meta.url).href;
const iconRegistryURL = new URL("./icon-registry.js", import.meta.url).href;
const composerAttachmentsURL = new URL("./composer-attachments.js", import.meta.url).href;
const componentSource = (await readFile(new URL("./components.js", import.meta.url), "utf8"))
  .replace('"./markdown.js"', `"${markdownURL}"`)
  .replace('"./tool-presenters.js"', `"${toolPresentersURL}"`)
  .replace('"./tool-permission-icon.js"', `"${toolPermissionIconURL}"`)
  .replace('"./icon-registry.js"', `"${iconRegistryURL}"`)
  .replace('"./composer-attachments.js"', `"${composerAttachmentsURL}"`)
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderConversationModel } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);

// 成员状态类：轮级容器一律不得携带（否则父域的 class 会命中成员节点）。
const MEMBER_STATUS_CLASSES = ["is-error", "is-success", "is-running", "is-cancelled"];

function toolMessages(statuses) {
  const messages = [{ id: "m-1", role: "user", content: "跑工具" }];
  statuses.forEach((status, index) => {
    messages.push({
      id: `m-tool-${index + 1}`,
      role: "tool",
      tool: { id: `call-${index + 1}`, name: "bash", status, result: `r${index + 1}` }
    });
  });
  return messages;
}

function domainHTML(statuses) {
  const model = renderConversationModel(toolMessages(statuses));
  const item = model.items.find(entry => entry.meta?.kind === "tool");
  return item?.html || "";
}

function tagsOf(html, tagName) {
  return [...String(html).matchAll(new RegExp(`<${tagName}\\b[^>]*>`, "g"))].map(match => match[0]);
}

function attrOf(tag, name) {
  const match = new RegExp(`\\b${name}="([^"]*)"`).exec(String(tag));
  return match ? match[1] : "";
}

function classesOf(tag) {
  return attrOf(tag, "class").split(/\s+/).filter(Boolean);
}

// domainTag 取工具域那一行的 <details> 外壳（data-tool-domain="true"）。
function domainTag(html) {
  return tagsOf(html, "details").find(tag => attrOf(tag, "data-tool-domain") === "true") || "";
}

// memberTags 取工具域抽屉里的成员行（成员 key 形如 tool:call-1；域行是 tools:…）。
function memberTags(html) {
  return tagsOf(html, "details")
    .filter(tag => attrOf(tag, "data-conversation-key").startsWith("tool:"));
}

test("轮级状态由成员聚合得出，不随最后一条成员顺序翻转", () => {
  const successThenError = domainTag(domainHTML(["success", "error"]));
  const errorThenSuccess = domainTag(domainHTML(["error", "success"]));
  assert.ok(successThenError && errorThenSuccess, "连续工具调用收敛成一个工具域");
  assert.equal(attrOf(successThenError, "data-tool-domain-phase"), "error", "任一成员失败 → 轮级失败");
  assert.equal(attrOf(errorThenSuccess, "data-tool-domain-phase"), "error", "轮级状态与成员顺序无关");
  assert.deepEqual(
    classesOf(successThenError),
    classesOf(errorThenSuccess),
    "两种顺序的轮级 class 必须完全一致（不得随最后一条静默翻转）"
  );
  assert.equal(attrOf(successThenError, "data-tool-domain-failures"), "1");
  assert.equal(attrOf(successThenError, "data-tool-domain-count"), "2");
});

test("轮级容器不承载成员状态类：成功子条目不被父域的失败态污染", () => {
  const html = domainHTML(["success", "error"]);
  const domain = domainTag(html);
  const classes = classesOf(domain);
  for (const name of MEMBER_STATUS_CLASSES) {
    assert.ok(!classes.includes(name), `轮级容器不得携带成员状态类 ${name}`);
  }
  const members = memberTags(html);
  assert.equal(members.length, 2, "工具域内两条成员行");
  assert.ok(classesOf(members[0]).includes("is-success"), "成功成员保留自己的状态类");
  assert.ok(!classesOf(members[0]).includes("is-error"), "成功成员不得被父域染成失败态");
  assert.ok(classesOf(members[1]).includes("is-error"), "失败成员保留自己的失败态");
  // 污染机制：styles.css 的失败染色是**后代**选择器，只要祖先带 is-error 就会命中
  // 展开区里所有子条目的 .tool-state / .tool-symbol。轮级容器不带 is-error，
  // 成功子条目就没有 is-error 祖先 → 不会被染红。
  assert.ok(!classesOf(domain).includes("is-error"), "父域不带 is-error → 成功子条目不会被染红");
});

test("失败染色规则仍是后代选择器（收紧为直接子代也兼容本用例）", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const bleeding = cssRules(css).filter(rule =>
    /is-error/.test(rule.selector) && /\.tool-state|\.tool-symbol|\.tool-call-summary/.test(rule.selector)
  );
  assert.ok(bleeding.length > 0, "失败染色规则仍在（若将来收紧为直接子代，选择器仍含这两项）");
});

test("单条工具失败仍保留失败态", () => {
  const html = domainHTML(["error"]);
  const row = tagsOf(html, "details")[0];
  assert.ok(row, "单条工具渲染成一行");
  assert.ok(classesOf(row).includes("is-error"), "单条失败工具行仍是 is-error");
  assert.match(html, /失败/, "失败信息不许被抹掉");
  assert.ok(!classesOf(row).includes("tool-domain"), "单条工具不构成工具域");
});

test("running 只落在自己那条成员行上", () => {
  const html = domainHTML(["success", "running"]);
  const domain = domainTag(html);
  const members = memberTags(html);
  assert.ok(!classesOf(domain).includes("is-running"), "轮级容器不带 is-running（父域不得像在跑）");
  assert.ok(!classesOf(members[0]).includes("is-running"), "成功成员不得像在跑");
  assert.ok(classesOf(members[1]).includes("is-running"), "运行中的成员保留自己的 running 态");
  assert.equal(
    members.filter(tag => classesOf(tag).includes("is-running")).length,
    1,
    "只有那一条成员在跑"
  );
  assert.match(html, /aria-busy="true"/, "轮级仍有成员在跑时保留无障碍 busy 语义");
});

test("折叠摘要给出本轮失败计数，失败信息不从摘要里消失", () => {
  const html = domainHTML(["success", "error"]);
  assert.match(html, /失败 1\/2/, "摘要角标给出本轮失败计数");
  assert.match(html, /data-tool-domain-phase="error"/);
  assert.match(html, /data-tool-domain-failures="1"/);
  assert.doesNotMatch(html, /class="tool-domain-status[^"]*\bis-error\b/, "摘要角标不得借成员状态类染色");
});

test("全部成功时轮级保持中性，摘要不挂失败角标", () => {
  const html = domainHTML(["success", "success"]);
  const domain = domainTag(html);
  assert.equal(attrOf(domain, "data-tool-domain-phase"), "success");
  assert.equal(attrOf(domain, "data-tool-domain-failures"), "0");
  for (const name of MEMBER_STATUS_CLASSES) {
    assert.ok(!classesOf(domain).includes(name), `轮级容器不得携带成员状态类 ${name}`);
  }
  assert.doesNotMatch(html, /失败 \d+\/\d+/, "没有失败就不显示失败角标");
});
