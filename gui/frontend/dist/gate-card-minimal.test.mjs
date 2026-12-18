// gate-card-minimal.test.mjs —— **对话区门禁卡极简化**的回归判据。
//
// 用户口径（2026-12-18）：「所有的拦截门禁卡包括询问和阻塞还有权限卡交互拦截区域
// 仅限于对话区域的大小，需要极简对应的门禁卡片尤其是权限卡，那个权限卡老鼻子长了
// 又臭又长，啥都往上写。」
//
// 这组用例钉三件事：
//   1. **尺寸**：门禁卡的宽度来源是**对话区实测宽度**（不是写死像素），卡片不撑破
//      对话区、不引起横向滚动；窄宽度下内容换行/省略。
//   2. **极简**：权限卡 / 询问卡 / 阻塞卡可见部分只有三行——标题行（工具名 + 动作
//      类型 + 风险徽标）、关键信息行（≤2 条）、操作行（在 #interaction-options，
//      由 app.js 渲染）。十字段证据面**下沉**进折叠详情（不删）。
//   3. **可访问性**：删掉弹窗头部的 chrome 不等于删掉可访问名称——#interaction-title
//      仍被写入（role=dialog 的 aria-labelledby 指向它），图标是 aria-hidden 的已
//      注册语义名。
//
// 设计说明：docs/2026-12-18-gate-card-minimal/plan.md（第 3 章缺陷表 → 用例名）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import * as gate from "./interaction-card.js";
import { ICON_NAMES } from "./icon-registry.js";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");

// 一张权限卡（bash）：命令面有值，影响面其余格 unknown。
function permissionInteraction(overrides = {}) {
  return {
    id: "int-1",
    kind: "approval",
    tool_name: "bash",
    risk: "high",
    question: "允许执行 bash 吗",
    preview: "npm test -- --run",
    options: [
      { id: "allow", label: "允许执行", style: "primary" },
      { id: "deny", label: "拒绝", style: "danger" }
    ],
    proposal: {
      intent: "调用工具 bash：npm test -- --run",
      lineage: ["fact:tool:bash", "fact:session-sha256:8f2c"],
      touches: {
        commands: ["npm test -- --run"],
        paths: [],
        unknown: ["paths", "hosts", "permissions"],
        grades: { commands: "fact", paths: "fog", hosts: "fog", permissions: "fog" }
      },
      blast_radius: "未申报具体影响面：bash 可能改动工作区文件或外部状态。",
      reversibility: "unknown",
      rollback_plan: "未申报回滚方案（可逆性 unknown）。",
      evidence_refs: ["proof:args-sha256:9883fa5a", "fact:permission-gate:bash"],
      cost: "1 次工具调用（bash）",
      expires_at: "2026-12-18T09:32:00Z",
      idempotency_key: "tool:bash|session:sess-7|args:9883fa5a"
    },
    ...overrides
  };
}

// 一张询问卡（ask_approve）：没有触面，关键信息就是问题本身。
function askInteraction(overrides = {}) {
  return {
    id: "int-2",
    kind: "approval",
    tool_name: "ask_approve",
    risk: "low",
    question: "要继续改写这份 README 吗",
    options: [{ id: "yes", label: "继续" }, { id: "no", label: "停" }],
    proposal: {
      intent: "调用工具 ask_approve：要继续改写这份 README 吗",
      lineage: ["fact:tool:ask_approve"],
      touches: { unknown: ["commands", "paths", "hosts", "permissions"] },
      blast_radius: "unknown",
      reversibility: "unknown",
      rollback_plan: "unknown",
      evidence_refs: ["fact:tool-preview:ask_approve"],
      cost: "1 次工具调用（ask_approve）",
      expires_at: "2026-12-18T09:32:00Z",
      idempotency_key: "tool:ask_approve|session:sess-7"
    },
    ...overrides
  };
}

// 一张阻塞卡（等人给信号）：没有提案、没有风险档。
function blockingInteraction(overrides = {}) {
  return {
    id: "int-3",
    kind: "approval",
    tool_name: "browser_handoff",
    question: "请在浏览器里完成登录后继续",
    options: [{ id: "resume", label: "继续" }, { id: "abort", label: "取消" }],
    ...overrides
  };
}

// visiblePart 取折叠区之外的可见部分：极简判据只看默认视野。
function visiblePart(html) {
  const at = html.indexOf("<details");
  return at < 0 ? html : html.slice(0, at);
}

function countOf(html, needle) {
  return (html.split(needle).length - 1);
}

// countClass 数"恰好带这个类名"的元素个数（class="x" 逐字匹配，
// 不会把 gate-card-detail-summary 这类同前缀的类算进来）。
function countClass(html, name) {
  return countOf(html, 'class="' + name + '"');
}

// D1：默认视野只有三行——标题行 + 关键信息行（操作行在 #interaction-options）。
test("门禁卡默认视野只有三行（标题 / 关键信息 / 操作）", () => {
  assert.equal(typeof gate.gateCardHtml, "function",
    "门禁卡渲染入口缺失：interaction-card.js 必须导出 gateCardHtml");
  const html = gate.gateCardHtml(permissionInteraction());
  assert.ok(html !== "", "门禁卡不该渲染成空串");
  assert.equal(countClass(html, "gate-card-head"), 1, "标题行必须恰好一处");
  assert.equal(countClass(html, "gate-card-args"), 1, "关键信息行必须恰好一处");
  assert.equal(countClass(html, "gate-card-detail"), 1, "证据面必须收敛进一处折叠详情");
  assert.doesNotMatch(html, /<details[^>]*\sopen/, "折叠详情默认必须是收起的");

  const visible = visiblePart(html);
  // 长篇说明不得出现在默认视野里：它们下沉进折叠区，不是删掉。
  for (const long of ["最坏如何", "怎么撤", "能不能退", "幂等键", "超时默认不执行", "依据档位"]) {
    assert.ok(!visible.includes(long),
      "默认视野不该再出现长篇说明「" + long + "」：它属于折叠详情");
  }
  // 证据面一个字段都没删：折叠区里仍然读得到。
  assert.match(html, /最坏如何/);
  assert.match(html, /幂等键/);
  assert.match(html, /超时默认不执行/);
});

// D2：关键信息最多两条，其余折叠或省略。
test("关键信息最多两条，其余折叠或省略", () => {
  assert.equal(typeof gate.gateCardArgs, "function", "关键信息判据缺失：必须导出 gateCardArgs");
  const many = permissionInteraction({
    proposal: {
      ...permissionInteraction().proposal,
      touches: {
        commands: ["npm test -- --run"],
        paths: ["docs/a.md", "docs/b.md", "docs/c.md"],
        unknown: ["hosts", "permissions"],
        grades: { commands: "fact", paths: "fact", hosts: "fog", permissions: "fog" }
      }
    }
  });
  const args = gate.gateCardArgs(many);
  assert.ok(Array.isArray(args.items), "gateCardArgs 必须返回 items 数组");
  assert.ok(args.items.length <= 2, "关键信息最多两条，实际 " + args.items.length + " 条");
  assert.equal(args.more, 2, "多出来的条目必须折叠成「另有 N 项」，而不是倾倒");
  const html = gate.gateCardHtml(many);
  assert.equal(countClass(html, "gate-card-arg-item"), 2, "关键信息最多两条");
  assert.equal(countClass(html, "gate-card-arg-more"), 1, "多出来的折叠成一条提示");
  assert.match(html, /另有 2 项/);
});

// 标题行：工具名 + 动作类型（图标是 icon-registry 已注册的语义名）。
test("标题行是工具名 + 动作类型，图标走已注册语义名", () => {
  assert.equal(typeof gate.gateCardTitle, "function", "标题判据缺失：必须导出 gateCardTitle");
  assert.equal(typeof gate.gateCardActionType, "function", "动作类型判据缺失：必须导出 gateCardActionType");
  assert.equal(gate.gateCardActionType(permissionInteraction()).label, "执行命令");
  assert.equal(gate.gateCardActionType(askInteraction()).label, "人工确认");
  const title = gate.gateCardTitle(permissionInteraction());
  assert.ok(title.includes("bash"), "标题行必须点名工具：" + title);
  assert.ok(title.includes("执行命令"), "标题行必须给出动作类型：" + title);

  const html = gate.gateCardHtml(permissionInteraction());
  const icon = /class="gate-card-icon"[^>]*>([\s\S]*?)<\/svg>/.exec(html);
  assert.ok(icon, "标题行必须有一枚图标");
  assert.match(icon[1], /aria-hidden="true"/, "图标必须对读屏隐藏（可访问名称由文字承担）");
  const names = [...html.matchAll(/data-gate-icon="([^"]+)"/g)].map(match => match[1]);
  for (const name of names) {
    assert.ok(ICON_NAMES.includes(name), "图标名必须已注册：" + name);
  }
});

// D5：权限卡 / 询问卡 / 阻塞卡共用同一套结构。
test("三类门禁卡共用同一套结构与类名", () => {
  const shapes = [permissionInteraction(), askInteraction(), blockingInteraction()];
  for (const interaction of shapes) {
    const html = gate.gateCardHtml(interaction);
    assert.equal(countClass(html, "gate-card-head"), 1, interaction.tool_name + "：标题行结构不一致");
    assert.equal(countClass(html, "gate-card-args"), 1, interaction.tool_name + "：关键信息行结构不一致");
    assert.equal(countClass(html, "gate-card-detail"), 1, interaction.tool_name + "：折叠区结构不一致");
  }
  // 询问卡的关键信息是问题本身（没有触面可摊）。
  const ask = gate.gateCardArgs(askInteraction());
  assert.equal(ask.items.length, 1);
  assert.equal(ask.items[0].label, "问题");
  assert.ok(ask.items[0].value.includes("README"));
});

// D6：没有提案时仍是同一套三行结构，并显式说明信息不完整。
test("没有提案时仍给出同一套三行结构并显式说明", () => {
  const html = gate.gateCardHtml(blockingInteraction());
  assert.equal(countClass(html, "gate-card-head"), 1);
  assert.equal(countClass(html, "gate-card-args"), 1);
  assert.match(html, /本卡没有提案/, "提案缺席必须显式说明，不许编一张看着完整的卡");
  assert.equal(gate.gateCardHtml(null), "", "没有交互就没有卡（不编卡）");
  assert.equal(gate.gateCardHtml("bash"), "", "没有交互就没有卡（不编卡）");
});

// D3：宽度来源是对话区实测宽度，不是写死像素。
test("门禁卡宽度来源是对话区实测宽度", () => {
  assert.match(css, /#interaction-modal \.interaction-modal-card\s*\{[^}]*width:\s*min\(var\(--gate-card-max-width[^;]*;/s,
    "门禁卡宽度必须取对话区实测宽度（--gate-card-max-width）");
  assert.match(css, /#interaction-modal \.interaction-modal-card\s*\{[^}]*max-width:\s*100%/s,
    "门禁卡不得宽过对话区");
  assert.match(css, /\.gate-card-args\s*\{[^}]*overflow-wrap:\s*anywhere/s,
    "窄宽度下关键信息必须换行而不是越界");
  // 宽度口径的实现只有一处：app.js 实测对话列宽度写进这个变量。
  assert.match(app, /function syncGateCardWidth\(/, "app.js 必须有唯一一处宽度实测");
  assert.match(app, /setProperty\("--gate-card-max-width"/, "实测宽度必须写进 --gate-card-max-width");
  assert.match(app, /elements\["interaction-modal"\]/, "宽度变量写在门禁卡宿主上");
  assert.match(app, /elements\["conversation"\]/, "宽度必须取自对话区（#conversation）");
});

// D4：弹窗头部 chrome 不再与卡正文重复（风险 / 问题 / 预览进卡面）。
test("弹窗头部 chrome 不再与卡正文重复", () => {
  assert.doesNotMatch(app, /elements\["interaction-risk"\]\.textContent/,
    "风险档已进标题行徽标，弹窗头部不再单独写一份");
  assert.doesNotMatch(app, /elements\["interaction-question"\]\.textContent/,
    "问题已进卡面（询问卡的关键信息 / 折叠详情），弹窗头部不再单独写一份");
  assert.doesNotMatch(app, /elements\["interaction-preview"\]\.textContent/,
    "预览已进折叠详情，弹窗头部不再单独写一份");
  assert.match(app, /elements\["interaction-title"\]\.textContent/,
    "#interaction-title 必须继续写：它是 role=dialog 的 aria-labelledby 指向的可访问名称");
});

// 可访问性：弹窗头部被 sr-only 化（不是 display:none，否则 aria-labelledby 悬空）。
test("弹窗头部的可访问名称不丢（sr-only 而不是 display:none）", () => {
  // 可访问名称沿用既有 .sr-only 工具类（视觉隐藏、留在可访问性树里）——
  // display:none 会让 role=dialog 的 aria-labelledby 指向一个不在树里的节点。
  assert.match(app, /elements\["interaction-title"\]\.classList\.add\("sr-only"\)/,
    "#interaction-title 必须走 .sr-only（视觉隐藏但保留在可访问性树里）");
  assert.match(app, /elements\["interaction-title"\]\.textContent = gateCardTitle\(/,
    "#interaction-title 的文本必须来自门禁卡标题（工具名 + 动作类型）");
  assert.match(css, /#interaction-question\s*\{[^}]*display:\s*none/s,
    "弹窗头部的问题行不再单独渲染（内容已进卡面）");
  assert.match(css, /#interaction-preview\s*\{[^}]*display:\s*none/s,
    "弹窗头部的预览行不再单独渲染（内容已进折叠详情）");
  assert.match(css, /#interaction-risk\s*\{[^}]*display:\s*none/s,
    "弹窗头部的风险 chip 不再单独渲染（风险已进标题行徽标）");
});
