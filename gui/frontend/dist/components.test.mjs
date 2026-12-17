import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { setToolPermissionGroups } from "./tool-permission-icon.js";
import { cssRules } from "./css-constitution-gates.mjs";

const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
// markdown.js 现在也 import ./file-reference.js（引用 chip 的渲染）：data: URL 模块
// 解析不了相对路径，两个 specifier 都要换成可解析的 URL。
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
  // 作业完成通知的判据模块（components.js 的新 import）：data: URL 里解析不了相对
  // 路径，换成真实 URL——该模块自身不 import 任何东西，直接引用即可。
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderChatActivity, renderConversationComponent, renderConversationLoading, renderConversationModel, renderMessageQueue, renderToolDomainList, renderToolIODetail, formatToolDomainSummary, messageRoleClass, roleIdentity, DRAFT_ROW_KEY, COMPACTION_FRONTIER_KEY, TOOL_DOMAIN_WINDOW_SIZE, TOOL_DOMAIN_EXPAND_STEP, icon, messageRenderCacheStats } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);

test("icon() renders the offline Google Material Symbols path pipeline", () => {
  const html = icon("lock", 14);
  assert.match(html, /class="icon material-icon"/);
  assert.match(html, /viewBox="0 -960 960 960"/);
  assert.match(html, /fill="currentColor"/);
  assert.match(html, /<path d="/);
  assert.doesNotMatch(html, /https?:\/\/|🔒/);
});

test("assigns each message the identity of the agent that owns the round", () => {
  assert.equal(roleIdentity({ role: "assistant", role_name: "main" }), "EXEC");
  assert.equal(roleIdentity({ role: "assistant", role_name: "tl" }), "ADVISOR");
  assert.equal(roleIdentity({ role: "assistant", role_name: "techlead" }), "ADVISOR");
  assert.equal(roleIdentity({ role: "assistant", role_name: "reviewer" }), "REVIEWER");
  assert.equal(roleIdentity({ role: "assistant" }), "AGENT");
  assert.equal(roleIdentity({ role: "user", role_name: "user" }), "YOU");

  const rendered = renderConversationComponent(
    [{ id: "m-1", role: "assistant", role_name: "tl", round_id: 3, content: "verdict: done" }],
    { running: false }
  );
  assert.match(rendered.html, /data-role-name="tl"/);
  assert.match(rendered.html, /data-round-id="3"/);
  assert.match(rendered.html, /data-wheel-label="ADVISOR · verdict: done"/);
  assert.doesNotMatch(rendered.html, /message-head|message-route-meta|>ADVISOR<|>R3</);
});

test("user messages expose copy and edit only when the backend marks them editable", () => {
  const rendered = renderConversationComponent([
    {
      id: "user-editable", role: "user", role_name: "user", content: "原始输入",
      event_seq: 7, editable: true
    },
    {
      id: "user-compressed", role: "user", role_name: "user", content: "已压缩输入",
      event_seq: 1, editable: false, edit_disabled_reason: "该消息已在上下文压缩前缀中"
    },
    { id: "assistant", role: "assistant", content: "回答" }
  ], { running: false });

  const editable = rendered.html.match(/<article class="message user[\s\S]*?<\/article>/)?.[0] || "";
  const compressed = rendered.html.match(/<article class="message user[\s\S]*?<\/article>/g)?.[1] || "";
  const assistant = rendered.html.match(/<article class="message assistant[\s\S]*?<\/article>/)?.[0] || "";

  assert.match(editable, /data-copy="message-copy:message:user-editable"/);
  assert.match(editable, /data-edit-message="message:user-editable"/);
  assert.match(editable, /aria-label="复制这条用户消息"/);
  assert.match(editable, /aria-label="编辑这条用户消息并分叉"/);

  assert.match(compressed, /aria-label="复制这条用户消息"/);
  assert.match(compressed, /data-edit-disabled="true"/);
  assert.match(compressed, /上下文压缩前缀/);

  assert.doesNotMatch(assistant, /data-edit-message=/);
  assert.doesNotMatch(assistant, /data-copy=/);
});

test("用户消息正文和小型操作组成同一个右对齐气泡集群", () => {
  const rendered = renderConversationComponent([
    { id: "u1", role: "user", content: "检查这个文件", event_seq: 3, editable: true }
  ], { running: false });
  assert.match(rendered.html, /class="message-user-cluster"/);
  const cluster = rendered.html.match(/<div class="message-user-cluster">[\s\S]*?<\/article>/)?.[0] || "";
  assert.match(cluster, /class="message-body"/);
  assert.match(cluster, /class="message-actions"/);
  assert.ok(cluster.indexOf("message-body") < cluster.indexOf("message-actions"));
});

test("用户消息随行图片画在正文下面（发送后看得见自己发了哪张图）", () => {
  const rendered = renderConversationComponent([
    {
      id: "u-img", role: "user", content: "看这张截图", event_seq: 5, editable: true,
      images: [
        { ref: "media:aaa", name: "shot.png", mime_type: "image/png", bytes: 12, width: 800, height: 600 },
        { ref: "media:bbb", name: "clip.png", mime_type: "image/png", bytes: 9 }
      ]
    }
  ], { running: false });

  const article = rendered.html.match(/<article class="message user[\s\S]*?<\/article>/)?.[0] || "";
  assert.match(article, /class="message-images"/, "用户消息必须带图片条");
  assert.match(article, /data-message-image="media:aaa"/, "缩略图节点必须带 ref（注水靠它）");
  assert.match(article, /data-message-image-open="media:aaa"/, "缩略图必须可点开原图");
  assert.match(article, /alt="shot.png"/, "无图时也要可读：alt 用原始文件名");
  assert.match(article, /800×600/, "尺寸进 title（点开前的唯一线索）");
  // 顺序：正文 → 图片 → 操作按钮（用户读的顺序是"先说什么，再看给的是什么"）。
  assert.ok(article.indexOf("message-body") < article.indexOf("message-images"));
  assert.ok(article.indexOf("message-images") < article.indexOf("message-actions"));
  // 没有 images 字段的消息一个节点都不多画（旧数据/助手行不背这个负担）。
  const plain = renderConversationComponent([{ id: "u0", role: "user", content: "纯文字" }], { running: false });
  assert.doesNotMatch(plain.html, /message-images/);
});

test("用户消息只有图没有字时，轮轴标签写图片张数而不是「（空）」", () => {
  const model = renderConversationModel([
    { id: "u-only-image", role: "user", content: "", images: [{ ref: "media:aaa", name: "shot.png" }] }
  ]);
  assert.match(model.items[0].html, /data-wheel-label="你 · 图片 ×1"/);
});

test("user copy payload is the original content, not rendered markdown", () => {
  const model = renderConversationModel([
    { id: "u1", role: "user", content: "**原文** <script>x</script>", event_seq: 2, editable: true }
  ]);
  assert.equal(model.payloads.get("message-copy:message:u1"), "**原文** <script>x</script>");
  assert.match(model.items[0].html, /&lt;script&gt;x&lt;\/script&gt;/);
});

test("distinguishes EXEC and ADVISOR rounds by their own background band", () => {
  const rendered = renderConversationComponent([
    { id: "m-1", role: "assistant", role_name: "tl", content: "裁决：not_done" },
    { id: "m-2", role: "assistant", role_name: "main", content: "本轮由 EXEC 主持" },
    { id: "m-3", role: "assistant", content: "普通回复" }
  ], { running: false });
  // 两个 agent 的 provider role 都是 assistant：靠归属 class 分开上色。
  assert.match(rendered.html, /class="message assistant is-advisor"/);
  assert.match(rendered.html, /class="message assistant is-exec"/);
  // 无归属的普通 assistant 不套背景带（既有观感不变）。
  assert.match(rendered.html, /class="message assistant" data-conversation-key/);
  assert.equal(messageRoleClass({ role: "assistant" }), "");
  assert.equal(messageRoleClass({ role_name: "tl" }), " is-advisor");
  assert.equal(messageRoleClass({ role_name: "main" }), " is-exec");
  assert.equal(messageRoleClass({ role_name: "reviewer" }), " is-role");
});

test("renders runtime activity only from active chat state", () => {
  assert.equal(renderChatActivity({ running: false }), "");
  const html = renderChatActivity({ running: true });
  assert.match(html, /class="runtime-activity"/);
  assert.match(html, /data-shimmer-text="Thinking…"/);
  assert.match(html, /aria-busy="true"/);
  const activating = renderChatActivity({ running: false, activation_pending: true });
  assert.match(activating, /正在确认会话宿主…/);
  assert.match(activating, /aria-busy="true"/);
});

test("会话切换使用局部骨架而不是空白或通用 spinner", () => {
  const html = renderConversationLoading("switching");
  assert.match(html, /class="conversation-switch-loading"/);
  assert.match(html, /正在切换会话/);
  assert.match(html, /aria-busy="true"/);
  assert.equal((html.match(/class="conversation-loading-row/g) || []).length, 4);
  assert.doesNotMatch(html, /spinner/i);
  assert.doesNotMatch(html, /conversation-loading-head/, "加载态不显示左上角说明文字");
});

test("会话切换骨架使用整行 Shimmer 流光", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /\.conversation-loading-row::after\s*\{[^}]*transform:\s*translateX\(-100%\)[^}]*animation:\s*conversation-skeleton-sheen/s);
  assert.match(css, /@keyframes conversation-skeleton-sheen\s*\{[\s\S]*?translateX\(-100%\)[\s\S]*?translateX\(100%\)/);
});

test("审批弹窗在视口内滚动，操作按钮不会被挤出窗口", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const markup = await readFile(new URL("./index.html", import.meta.url), "utf8");
  assert.match(markup, /class="modal-card interaction-modal-card"[\s\S]*interaction-modal-scroll[\s\S]*interaction-options/);
  assert.match(css, /\.interaction-modal-card\s*\{[^}]*max-height:\s*calc\(100vh\s*-\s*48px\)[^}]*overflow:\s*hidden/s);
  assert.match(css, /\.interaction-modal-scroll\s*\{[^}]*min-height:\s*0[^}]*overflow:\s*auto/s);
});

test("renders queued inputs as one-line rows", () => {
  const html = renderMessageQueue({
    running: true,
    input_queue: ["**follow up**", "<script>alert(1)</script>"]
  });

  // 一行一条（Qoder 形状）：单行正文 + 折返箭头；序号进可访问名，不占纸面。
  // 就绪段是服务端权威队列、append-only：条目上**没有**拖拽把手与动作按钮
  // （可编辑的那一段是编辑队列，见 edit-queue.js）。
  assert.equal((html.match(/class="queued-message-text"/g) || []).length, 2);
  assert.equal((html.match(/class="queued-message-lead"/g) || []).length, 2);
  assert.equal((html.match(/class="queued-drag-handle"/g) || []).length, 0);
  assert.match(html, /aria-label="排队 01，等待发送"/);
  assert.match(html, /aria-label="排队 02，等待发送"/);
  // 正文是纯文本：单行省略号要求这段行内内容属于该元素本身，markdown 的块级 <p> 会让
  // text-overflow 失效——所以 `**` 原样显示，不再是 <strong>。
  assert.match(html, /\*\*follow up\*\*/);
  assert.doesNotMatch(html, /<strong>follow up<\/strong>/);
  // 逃逸仍成立（正文里的标签只以文本出现），且完整原文留给悬停提示（data-tip）。
  assert.doesNotMatch(html, /<script>/);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
  assert.match(html, /data-tip="&lt;script&gt;alert\(1\)&lt;\/script&gt;"/);
});

test("renders the identity-preserving queue projection without showing client ids", () => {
  const html = renderMessageQueue({
    running: true,
    queued_count: 1,
    input_queue: ["server"],
    input_queue_items: [
      { content: "server", client_msg_ids: ["client-server"] }
    ],
    // 乐观桥接行只在「commit 已发出、回执未到」这一小段窗口里存在。
    optimistic_queue_items: [
      { content: "optimistic", client_msg_ids: ["client-pending"], optimistic: true }
    ]
  });
  assert.match(html, /data-client-msg-ids="client-server"/);
  assert.match(html, /data-client-msg-ids="client-pending"/);
  assert.match(html, /data-optimistic="true"/);
  assert.equal(html.includes("client-pending</"), false, "client identity is metadata, not visible queue text");
});

test("appends activity after conversation without changing tool payloads", () => {
  const rendered = renderConversationComponent(
    [{ role: "assistant", content: "answer" }],
    { running: true, input_queue: ["next"] }
  );

  // 对话流里只剩"执行中"活动带：排队条自成一叠、宿主是输入框上沿的
  // #message-queue（app.js/chat-view.js），不再随对话滚动跑掉。
  assert.match(rendered.html, /class="message assistant"[\s\S]*runtime-activity/);
  assert.doesNotMatch(rendered.html, /排队 01/);
  assert.equal(rendered.payloads.size, 0);
  assert.match(renderMessageQueue({ running: true, input_queue: ["next"] }), /排队 01/);
});

test("uses stable message and tool keys for incremental rendering", () => {
  const model = renderConversationModel([
    { id: "assistant-1", role: "assistant", content: "answer" },
    { id: "tool-start", role: "tool", tool: { id: "call-1", name: "read", arguments: "{}" } },
    { id: "tool-end", role: "tool_result", tool: { id: "call-1", name: "read", result: "done" } }
  ], { running: true });

  assert.deepEqual(model.items.map(item => item.key), ["message:assistant-1", "tool:call-1", "chat:activity"]);
  assert.equal(model.items[1].meta.kind, "tool");
  assert.match(model.items[1].html, /<details class="tool-run is-success tool-call-row/);
  assert.match(model.items[1].html, /data-conversation-key="tool:call-1"/);
  assert.match(model.items[1].html, /data-trajectory-key="tool:call-1"/);
  assert.match(model.items[1].html, /class="tool-call-summary"/);
  assert.doesNotMatch(model.items[1].html, /conversation-axis/);
});

test("unknown tools keep the generic IN/OUT fallback and trajectory jump", () => {
  const model = renderConversationModel([
    { id: "tool-start", role: "tool", tool: { id: "call-big", name: "custom_tool", arguments: "{\"path\":\"a\"}" } },
    { id: "tool-end", role: "tool_result", tool: {
      id: "call-big", name: "custom_tool", result: "preview",
      result_ref: "tr-abc123", truncated: true, total_chars: 9000
    } }
  ]);

  const item = model.items.find(entry => entry.html.includes('data-conversation-key="tool:call-big"'));
  assert.ok(item, "tool item must be present");
  assert.match(item.html, /<details class="tool-run is-success tool-call-row/);
  assert.match(item.html, /class="tool-call-summary"/);
  assert.match(item.html, /class="tool-call-drawer"/);
  assert.match(item.html, /data-trajectory-key="tool:call-big"/);
  assert.match(item.html, /data-tool-trajectory="tool:call-big"/);
  assert.match(item.html, /8\.8 KB/);
  assert.match(item.html, /data-load-ref="tr-abc123"/);
  assert.match(item.html, /io-panel/);
  assert.match(item.html, /入参 JSON/);
  assert.match(item.html, /出参 JSON/);
  assert.match(item.html, /class="trajectory-json-value">preview<\/pre>/);
  assert.doesNotMatch(item.html, /class="io-collapse"/);
  assert.match(item.html, /data-tool-id="call-big"/);
  assert.match(item.html, /class="tool-command"/);
  assert.equal(model.payloads.get("tool:call-big-in"), '{\n  "path": "a"\n}');
  assert.equal(model.payloads.get("tool:call-big-out"), "preview");
});

test("duplicate starts with the same tool id do not inflate the tool domain", () => {
  const model = renderConversationModel([
    { id: "live-start", role: "tool", tool: { id: "call-dup", name: "bash", arguments: "{\"command\":\"pwd\"}", status: "running" } },
    { id: "cold-start", role: "tool", tool: { id: "call-dup", name: "bash", arguments: "{\"command\":\"pwd\"}", status: "success" } },
    { id: "result", role: "tool_result", tool: { id: "call-dup", name: "bash", result: "/repo", status: "success" } }
  ], { running: false });
  const toolItems = model.items.filter(item => item.html?.includes('data-tool-id="call-dup"'));
  assert.equal(toolItems.length, 1);
  assert.match(toolItems[0].html, /data-tool-count="1"/);
});

test("keeps the closed tool summary to a single line with status", () => {
  const model = renderConversationModel([
    { id: "tool-start", role: "tool", tool: { id: "call-small", name: "read_file", arguments: "{}" } },
    { id: "tool-end", role: "tool_result", tool: { id: "call-small", name: "read_file", result: "small" } }
  ]);
  const item = model.items.find(entry => entry.html.includes('data-conversation-key="tool:call-small"'));
  assert.ok(item);
  assert.match(item.html, /class="tool-call-summary"/);
  assert.match(item.html, /class="tool-state">.*已完成/);
  assert.match(item.html, /class="tool-call-drawer"/);
  assert.match(item.html, /data-tool-presenter="true"/);
  assert.doesNotMatch(item.html, /入参 JSON|出参 JSON|data-copy/);
});

test("tool presenters render semantic results and keep raw JSON in trajectory only", () => {
  const cases = [
    {
      name: "get_time",
      input: "{}",
      output: '"2026-11-06 12:34:56"',
      expected: /2026-11-06 12:34:56/,
      forbidden: /&quot;2026-11-06 12:34:56&quot;|入参 JSON|出参 JSON/,
    },
    {
      name: "todo_status",
      input: "{}",
      output: '{"items":[{"text":"inspect","done":true},{"text":"implement","done":false}],"done":1,"total":2}',
      expected: /1\/2 已完成[\s\S]*inspect[\s\S]*implement/,
      forbidden: /入参 JSON|出参 JSON/,
    },
    {
      name: "task_add",
      input: '{"goal":"ship recovery"}',
      output: '{"task_id":"task:9","status":"pending","created":true,"duplicate":false,"hint":"registered"}',
      expected: /ship recovery[\s\S]*task:9[\s\S]*pending[\s\S]*已创建/,
      forbidden: /入参 JSON|出参 JSON/,
    },
    {
      name: "read_file",
      input: '{"path":"README.md"}',
      output: "# Title\nsecond line",
      expected: /读取文件[\s\S]*README\.md[\s\S]*# Title/,
      forbidden: /入参 JSON|出参 JSON/,
    },
    {
      name: "grep_search",
      input: '{"pattern":"needle"}',
      output: "src/a.go:1:needle\nsrc/b.go:2:needle",
      expected: /搜索[\s\S]*needle[\s\S]*匹配\/输出行/,
      forbidden: /入参 JSON|出参 JSON/,
    },
    {
      name: "glob",
      input: '{"pattern":"**/*.go"}',
      output: "a.go\nb.go",
      expected: /查找文件[\s\S]*\*\*\/\*\.go[\s\S]*结果行/,
      forbidden: /入参 JSON|出参 JSON/,
    },
    {
      name: "bash",
      input: '{"command":"go test ./..."}',
      output: "ok example",
      expected: /命令[\s\S]*go test \.\/\.\.\.[\s\S]*ok example/,
      forbidden: /入参 JSON|出参 JSON/,
    },
  ];
  for (const item of cases) {
    const html = renderConversationModel([
      { id: `start-${item.name}`, role: "tool", tool: { id: `call-${item.name}`, name: item.name, arguments: item.input } },
      { id: `end-${item.name}`, role: "tool_result", tool: {
        id: `call-${item.name}`, name: item.name, result: item.output, status: "success"
      } }
    ]).items.find(entry => entry.meta?.kind === "tool")?.html || "";
    assert.match(html, /data-tool-presenter="true"/, item.name);
    assert.match(html, item.expected, item.name);
    assert.doesNotMatch(html, item.forbidden, item.name);
  }
  const raw = renderToolIODetail({
    input: '{"path":"README.md"}',
    output: '{"ok":true}',
    inputKey: "in",
    outputKey: "out",
    mode: "drawer",
    defaultOpen: true,
  });
  assert.match(raw, /入参 JSON/);
  assert.match(raw, /出参 JSON/);
});

test("keeps restored tool steps in message order instead of piling tools then replies", () => {
  // 恢复路径（sessionstore 派生 conversation）产出的事实形状：助手步骤只有
  // 思考，工具调用与结果各自成条，回合末尾才是正文。
  const model = renderConversationModel([
    { id: "message-1", role: "user", content: "长会话问题" },
    { id: "seq-2", role: "assistant", reasoning_content: "先读文件" },
    { id: "seq-2#tool-1", role: "tool", tool: { id: "call-1", name: "read", arguments: "{}", status: "success" } },
    { id: "message-3", role: "tool_result", content: "package a", tool: { id: "call-1", name: "read", result: "package a", status: "success" } },
    { id: "message-4", role: "assistant", content: "结论" }
  ]);

  // 顺序 = 问题 → 工具最新状态 → 正文；只有思考的 assistant 步骤不再单独出行。
  assert.deepEqual(model.items.map(item => item.meta.kind), ["message", "tool", "message"]);
  assert.doesNotMatch(model.items.map(item => item.html).join(""), /先读文件/);
  assert.match(model.items[1].html, /tool-call-row/);
  assert.match(model.items[1].html, /read/);
  assert.match(model.items[2].html, /结论/);
  // 工具调用夹在旧思考步骤与正文之间，而不是被堆到整段对话末尾。
  const html = model.items.map(item => item.html).join("");
  assert.ok(html.indexOf("tool-call-row") < html.indexOf("结论"));
});

test("multi-turn conversation follows sessiond order exactly: user, tools, assistant, then next user", () => {
  const model = renderConversationModel([
    { id: "u1", role: "user", content: "第一问" },
    { id: "t1-start", role: "tool", tool: { id: "call-1", name: "bash", arguments: "{}" } },
    { id: "t1-end", role: "tool_result", content: "ok", tool: { id: "call-1", name: "bash", result: "ok" } },
    { id: "a1", role: "assistant", content: "第一答" },
    { id: "u2", role: "user", content: "第二问" },
    { id: "t2-start", role: "tool", tool: { id: "call-2", name: "read_file", arguments: "{}" } },
    { id: "t2-end", role: "tool_result", content: "done", tool: { id: "call-2", name: "read_file", result: "done" } },
    { id: "a2", role: "assistant", content: "第二答" }
  ]);
  assert.deepEqual(model.items.map(item => item.key), [
    "message:u1",
    "tool:call-1",
    "message:a1",
    "message:u2",
    "tool:call-2",
    "message:a2"
  ], "前端不得把工具轮或新消息头插；最新一轮必须在尾部");
});

test("internal provider material and unpaired rich placeholders never become conversation rows", () => {
  const model = renderConversationModel([
    { id: "internal-1", kind: "internal", role: "system", content: "⟦toolset⟧ internal" },
    { id: "internal-2", role: "system", content: "⟦toolset⟧ old persisted internal row" },
    { id: "u1", role: "user", content: "真实问题" },
    { id: "a1", role: "assistant", content: "真实回答" }
  ]);
  assert.deepEqual(model.items.map(item => item.key), ["message:u1", "message:a1"]);
  assert.doesNotMatch(model.items.map(item => item.html).join(""), /toolset|internal/);
});

test("hides thinking from the conversation and keeps it in the trajectory", () => {
  const model = renderConversationModel([
    { id: "a1", role: "assistant", content: "reply", reasoning_content: "thinking steps" }
  ]);
  const item = model.items[0];
  assert.ok(item);
  assert.match(item.html, /data-trajectory-key="message:a1"/);
  assert.doesNotMatch(item.html, /reasoning-block|thinking steps|item-id/);
  assert.equal(item.meta.hasReasoning, true, "轨迹页仍知道这段消息有思考");
  assert.match(item.html, />reply<\/p>/);
});

// 一段连续的工具调用可以长到几十甚至上百次（后台测试轮询 / 大目录扫描 / 修复循环）。
// 判据：默认采用滑动窗口只渲染最近 TOOL_DOMAIN_WINDOW_SIZE（20）条，更早的调用
// 通过顶部的 .tool-domain-window-bar 本地按需展开（+30 / 全部），不撑爆 DOM。
test("keeps an oversized tool domain in one scrollable window", async () => {
  assert.equal(TOOL_DOMAIN_WINDOW_SIZE, 20);
  assert.equal(TOOL_DOMAIN_EXPAND_STEP, 30);
  const total = 42;
  const messages = Array.from({ length: total }, (_, index) => ({
    id: `tool-${index + 1}`,
    role: "tool",
    tool: {
      id: `call-${index + 1}`, name: "bash", arguments: "{\"command\":\"go test ./...\"}",
      status: "success", result: `run ${index + 1}`
    }
  }));
  const model = renderConversationModel(messages);
  const tools = model.items.filter(item => item.meta?.kind === "tool");
  assert.equal(tools.length, 1, "仍然只有一条可见摘要");
  const html = tools[0].html;
  // 默认滑动窗口：外层摘要 1 + 窗口内最近 20 条 = 21 个 data-tool-id。
  assert.equal((html.match(/data-tool-id="call-\d+"/g) || []).length, TOOL_DOMAIN_WINDOW_SIZE + 1);
  assert.match(html, /class="tool-domain-list" data-scroll-window="tool-domain"/);
  assert.match(html, /class="tool-domain-window-bar"/);
  assert.match(html, /更早 22 次调用已折叠（当前显示最近 20\/42）/);
  assert.match(html, /data-tool-domain-more="tools:tool:call-1"/);
  assert.match(html, /加载更早 22 次/);
  assert.match(html, /data-tool-domain-all="tools:tool:call-1"/);
  const windowStart = html.indexOf('data-scroll-window="tool-domain"');
  assert.ok(html.lastIndexOf(`data-tool-id="call-${total}"`) > windowStart, "最新一条也在窗口内");
  assert.doesNotMatch(html, /data-tool-id="call-1"/, "第 1 条已折叠出默认 20 条窗口");

  // 展开到全部后：全部 42 条都渲染且不再显示折叠条。
  const expanded = renderConversationModel(messages, {}, "", null, "receiving", {
    domainLimits: new Map([["tools:tool:call-1", Infinity]])
  });
  const expandedHTML = expanded.items.find(item => item.meta?.kind === "tool")?.html || "";
  assert.equal((expandedHTML.match(/data-tool-id="call-\d+"/g) || []).length, total + 1);
  assert.doesNotMatch(expandedHTML, /class="tool-domain-window-bar"/);

  // 窗口是固定高度的 scroll 容器：高度有界 + 自己的细滚动条 + 滚到边界不外溢。
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const rule = css.match(/\.tool-domain-list\s*\{[^}]*\}/s)?.[0] || "";
  assert.match(rule, /max-height:\s*\d+px/, "窗口高度必须有界");
  assert.match(rule, /overflow-y:\s*auto/);
  assert.match(rule, /overscroll-behavior:\s*contain/);
  assert.match(css, /\.tool-domain-list::-webkit-scrollbar\s*\{[^}]*width:\s*6px/, "细滚动条");
  const barRule = css.match(/\.tool-domain-window-bar\s*\{[^}]*\}/s)?.[0] || "";
  assert.match(barRule, /background:\s*var\(--surface-2\)/);
  assert.match(barRule, /border-bottom:\s*1px solid var\(--border\)/);
  assert.match(barRule, /font-size:\s*12px/);
});

test("tool-domain sliding window handles 153 tool calls + dialogue turns", () => {
  const totalTools = 153;
  const messages = [
    { id: "u-1", role: "user", content: "请运行全量检查" },
    ...Array.from({ length: totalTools }, (_, index) => ({
      id: `tool-${index + 1}`,
      role: "tool",
      tool: {
        id: `call-${index + 1}`,
        name: "bash",
        arguments: `{"step":${index + 1}}`,
        status: "success",
        result: `ok ${index + 1}`
      }
    })),
    { id: "a-1", role: "assistant", content: "全部 153 次工具调用已完成。" }
  ];
  const model = renderConversationModel(messages);
  const toolItem = model.items.find(item => item.meta?.kind === "tool");
  assert.ok(toolItem, "存在工具域项");
  assert.equal(toolItem.domainMembers.length, 153);
  assert.match(toolItem.html, /更早 133 次调用已折叠（当前显示最近 20\/153）/);
  assert.match(toolItem.html, /加载更早 30 次/);
  assert.match(toolItem.html, /data-tool-id="call-153"/);
  assert.doesNotMatch(toolItem.html, /data-tool-id="call-133"/);

  const step2 = renderToolDomainList(toolItem.domainMembers, model.payloads, 50, toolItem.key);
  assert.match(step2, /更早 103 次调用已折叠（当前显示最近 50\/153）/);
  assert.match(step2, /加载更早 30 次/);
  assert.match(step2, /data-tool-id="call-104"/);
  assert.doesNotMatch(step2, /data-tool-id="call-103"/);

  const all = renderToolDomainList(toolItem.domainMembers, model.payloads, Infinity, toolItem.key);
  assert.doesNotMatch(all, /tool-domain-window-bar/);
  assert.equal((all.match(/data-tool-id="call-\d+"/g) || []).length, 153);
});

test("consecutive tools expose the latest summary, then all calls, then each call's IN/OUT", () => {
  const model = renderConversationModel([
    { id: "tool-1", role: "tool", tool: { id: "call-1", name: "read_file", arguments: "{\"path\":\"a\"}", status: "success", result: "a" } },
    { id: "tool-2", role: "tool", tool: { id: "call-2", name: "grep", arguments: "{\"pattern\":\"x\"}", status: "success", result: "x" } },
    { id: "tool-3", role: "tool", tool: { id: "call-3", name: "bash", arguments: "{\"command\":\"pwd\"}", status: "success", result: "/repo" } }
  ]);
  const tools = model.items.filter(item => item.meta?.kind === "tool");
  assert.equal(tools.length, 1, "连续工具调用只保留一条可见摘要");
  assert.equal(tools[0].meta.toolCount, 3);
  assert.match(tools[0].html, /data-tool-domain="true"/);
  assert.match(tools[0].html, /data-tool-count="3"/);
  assert.match(tools[0].html, /data-conversation-key="tools:tool:call-1"/);
  assert.match(tools[0].html, /data-trajectory-key="tool:call-3"/);
  assert.match(tools[0].html, /class="tool-call-summary"/);
  assert.match(tools[0].html, /class="chat-chip-name tool-call-name tool-domain-summary-text"/);
  assert.match(tools[0].html, /read_file 了 1 次、grep 了 1 次、bash 了 1 次/);
  assert.match(tools[0].html, /pwd/);
  assert.match(tools[0].html, /class="tool-domain-list"/);
  assert.match(tools[0].html, /本段 3 次工具调用/);
  for (const id of ["call-1", "call-2", "call-3"]) {
    assert.match(tools[0].html, new RegExp(`data-tool-id="${id}"`));
  }
  assert.equal((tools[0].html.match(/class="tool-call-drawer(?:\s|")/g) || []).length, 4, "外层抽屉 + 三条各自抽屉");

  const two = renderConversationModel([
    { id: "tool-1", role: "tool", tool: { id: "call-1", name: "read_file", arguments: "{}", status: "success" } },
    { id: "tool-2", role: "tool", tool: { id: "call-2", name: "grep", arguments: "{}", status: "success" } }
  ]);
  assert.equal(two.items.find(item => item.meta?.kind === "tool")?.key, tools[0].key, "工具域 key 必须稳定，才能做滚动更新而不是重建");
});

test("formatToolDomainSummary 按工具名汇总调用次数，支持单种、多种与超限截断", () => {
  // 单种工具重复调用
  const bash24 = Array.from({ length: 24 }, (_, i) => ({ name: "bash", id: `b-${i}` }));
  assert.equal(formatToolDomainSummary(bash24), "bash 了 24 次");

  // 多种工具混合（按频次降序，同频次按首次出现序）
  const mixed = [
    ...Array.from({ length: 6 }, () => ({ name: "read_file" })),
    ...Array.from({ length: 18 }, () => ({ name: "bash" }))
  ];
  assert.equal(formatToolDomainSummary(mixed), "bash 了 18 次、read_file 了 6 次");

  // 超过 3 种工具时展示前 3 项 + 等 N 项工具
  const many = [
    { name: "bash" }, { name: "bash" }, { name: "bash" },
    { name: "read_file" }, { name: "read_file" },
    { name: "grep" }, { name: "grep" },
    { name: "glob" },
    { name: "write_file" }
  ];
  assert.equal(formatToolDomainSummary(many), "bash 了 3 次、read_file 了 2 次、grep 了 2 次等 5 项工具");
});

test("expanded tool domains render every member's invocation and mark missing input", async () => {
  const model = renderConversationModel([
    { id: "tool-1", role: "tool", tool: { id: "call-1", name: "read_file", arguments: "{\"path\":\"a.go\"}", status: "success" } },
    { id: "tool-2", role: "tool", tool: { id: "call-2", name: "bash", arguments: "{\"command\":\"pwd\"}", status: "running" } },
    { id: "tool-3", role: "tool", tool: { id: "call-3", name: "grep_search", status: "success" } }
  ]);
  const html = model.items.find(item => item.meta?.kind === "tool")?.html || "";
  assert.match(html, /class="tool-command"[^>]*>a\.go/);
  assert.match(html, /class="tool-command"[^>]*>pwd/);
  assert.match(html, /class="tool-command is-missing"[^>]*>入参未记录/);

  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const layoutRule = css.match(/\.tool-domain\[open\][^{]*\.tool-domain-list[^{]*\.tool-call-row:not\(\[open\]\)[^{]*\.tool-call-summary\s*\{[^}]*grid-template-columns:[^}]*\}/s)?.[0] || "";
  const visibilityRule = css.match(/\.tool-domain\[open\][^{]*\.tool-domain-list[^{]*\.tool-call-row:not\(\[open\]\)[^{]*\.tool-command[^{]*\{[^}]*display:\s*block[^}]*\}/s)?.[0] || "";
  assert.match(layoutRule, /grid-template-columns:/, "展开工具域后，子工具行必须使用完整摘要列");
  assert.match(visibilityRule, /\.tool-state/, "展开工具域后，子工具状态也必须可见");
  assert.match(visibilityRule, /\.tool-meta/, "展开工具域后，子工具耗时和体积也必须可见");
  assert.match(css, /\.tool-domain-list\s*\{[^}]*max-height:\s*min\(46vh,\s*420px\)/s, "工具域列表必须有视口自适应上限");
  assert.match(css, /\.tool-domain-list\s+\.tool-call-summary\s+\.tool-state\s*\{[^}]*display:\s*inline-flex[^}]*white-space:\s*nowrap/s, "工具域内状态徽标不能被 display:block 折成两行");
  assert.match(css, /\.tool-domain-list\s+\.tool-call-summary\s+\.tool-meta\s*\{[^}]*white-space:\s*nowrap/s, "工具域内耗时与体积必须保持单行");
});

test("正文使用无外框 article", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(
    css,
    /\.message\s*\{[^}]*border:\s*0[^}]*background:\s*transparent[^}]*box-shadow:\s*none/s,
    "Pico 给 article 的外框、底色和阴影必须在 .message 上归零",
  );
});

// 草稿行的 helper：只关心模型层（页面 context 的第二半），渲染细节交给上面的
// renderConversationComponent 用例。
function renderedModel(messages, chat, draft) {
  return renderConversationModel(messages, chat, draft);
}

test("页面 context = 既定 message + 一条可区分的未发送草稿行", () => {
  const rendered = renderConversationComponent(
    [{ id: "m-1", role: "user", role_name: "user", content: "既定消息" }],
    { running: false },
    "还没发出去的字"
  );
  // 两半在同一页上，且草稿排在既定消息之后。
  assert.match(rendered.html, /既定消息/);
  assert.match(rendered.html, /还没发出去的字/);
  assert.ok(
    rendered.html.indexOf("既定消息") < rendered.html.indexOf("还没发出去的字"),
    "草稿是这一页的最后一条（还没提交出去的那一份）"
  );
  // 身份可判：kind=draft + is-draft 类 + data-draft/data-unsent 标记，不靠正文猜。
  const draftItem = renderedModel([], {}, "还没发出去的字").items.at(-1);
  assert.equal(draftItem.key, DRAFT_ROW_KEY);
  assert.equal(draftItem.meta.kind, "draft");
  assert.match(draftItem.html, /class="queued-message draft-message is-draft"/);
  assert.match(draftItem.html, /data-draft="true"/);
  assert.match(draftItem.html, /data-unsent="true"/);
  assert.match(draftItem.html, /未发送草稿/);
  // 草稿是投影：不派 message id（否则会被当成会话里的一条消息）。
  assert.doesNotMatch(draftItem.html, /data-trajectory-key="message:/);
});

test("空草稿不留行：页面 context 只剩既定消息，既有 key 不受影响", () => {
  for (const empty of ["", "   ", "\n", "\t ", undefined, null]) {
    const model = renderConversationModel([{ id: "m-1", role: "user", content: "既有" }], {}, empty);
    assert.equal(
      model.items.some(item => item.meta?.kind === "draft"),
      false,
      `草稿=${JSON.stringify(empty)} 不该出行`
    );
    assert.equal(model.items.length, 1);
    assert.match(model.items[0].html, /data-conversation-key="message:m-1"/);
  }
});

test("草稿行是单行纯文本并 escape 危险文本", () => {
  const item = renderedModel([], {}, "<img src=x onerror=alert(1)> **粗体**").items.at(-1);
  // 与排队条同形（单行条）：正文是纯文本，标签只以文本出现；原文与提示都不含标签。
  assert.doesNotMatch(item.html, /<img/);
  assert.match(item.html, /&lt;img/);
  assert.match(item.html, /data-tip="&lt;img src=x onerror=alert\(1\)&gt; \*\*粗体\*\*"/);
  assert.match(item.html, /class="queued-message-text"/);
  assert.doesNotMatch(item.html, /<strong>粗体<\/strong>/);
});

// ── 压缩分界（会话单例）在对话区的那一行 ─────────────────────────
// 落点与文案由 compaction-format.conversationCompactionAnchor 判定；这里只钉渲染
// 与落点：一行、插在被折出的最后一条消息之后、锚点不在本页就不插。

test("分界行插在被折出保留窗口的最后一条消息之后", () => {
  const messages = [
    { id: "message-1", role: "user", content: "一" },
    { id: "message-2", role: "assistant", content: "二" },
    { id: "message-3", role: "user", content: "三" }
  ];
  const anchor = { messageID: "message-2", label: "以上 消息 message-1..message-2已被压缩", title: "t", note: "", frameRef: "tr-1" };
  const model = renderConversationModel(messages, {}, "", anchor);
  const index = model.items.findIndex(item => item.key === COMPACTION_FRONTIER_KEY);
  assert.equal(index, 2);
  assert.equal(model.items[index - 1].key, "message:message-2");
  assert.equal(model.items[index + 1].key, "message:message-3");
  assert.equal(model.items[index].meta.kind, "frontier");
  assert.match(model.items[index].html, /class="conversation-compaction-frontier"/);
  assert.match(model.items[index].html, /以上 消息 message-1\.\.message-2已被压缩/);
  // 2026-12：前端不再提供帧正文入口（压缩栈组件与帧读取能力下线）。
  assert.doesNotMatch(model.items[index].html, /data-compact-frame-ref/);
  assert.doesNotMatch(model.items[index].html, /查看压缩帧正文/);
  // 分界不是消息：不带轨迹 key，免得被当成会话里的一条。
  assert.doesNotMatch(model.items[index].html, /data-trajectory-key/);
});

test("锚点不在本页或没有锚点时绝不插行", () => {
  const messages = [{ id: "message-9", role: "user", content: "九" }];
  const none = renderConversationModel(messages, {}, "");
  assert.doesNotMatch(none.items.map(item => item.html).join(""), /conversation-compaction-frontier/);
  // 记录刷新/换会话导致锚点消息不在本页：宁可少一行，也不插在错的位置。
  const stale = renderConversationModel(messages, {}, "", { messageID: "message-1", label: "x", title: "t", note: "", frameRef: "" });
  assert.doesNotMatch(stale.items.map(item => item.html).join(""), /conversation-compaction-frontier/);
});

test("分界行 escape 说明文字，且不再渲染帧 ref 入口", () => {
  const anchor = {
    messageID: "message-1",
    label: "以上 <script>alert(1)</script>已被压缩",
    title: "<b>tip</b>",
    note: "<i>2 次</i>",
    frameRef: "tr-\"1\""
  };
  const html = renderConversationModel([{ id: "message-1", role: "user", content: "一" }], {}, "", anchor)
    .items.map(item => item.html).join("");
  assert.doesNotMatch(html, /<script>/);
  assert.match(html, /&lt;script&gt;/);
  // 帧正文入口已下线：ref 不得出现在 DOM 里（前端不保留读取能力）。
  assert.doesNotMatch(html, /data-compact-frame-ref/);
  assert.doesNotMatch(html, /tr-&quot;1&quot;/);
});

test("关闭的工具抽屉不让详情参与布局，展开后才提供细滚动条", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(
    css,
    /\.tool-run:not\(\[open\]\)\s*>\s*\.tool-call-drawer\s*\{\s*display:\s*none/s,
    "关闭的工具抽屉必须显式移出布局；隐藏行仍参与 scrollHeight 会把会话滚进空白区",
  );
  assert.match(css, /\.tool-call-drawer pre\s*\{[^}]*overflow:\s*auto/s);
  assert.match(css, /\.tool-call-drawer:hover\s+pre\s*\{[^}]*scrollbar-color:/s);
  assert.match(css, /\.tool-call-drawer\s*\{[^}]*border-radius:\s*var\(--r-md\)[^}]*background:\s*var\(--surface-2\)/s);
  assert.match(css, /\.tool-domain-list \.tool-run\s*\{[^}]*border-radius:\s*var\(--r-md\)/s);
  assert.match(
    css,
    /\.trajectory-io-grid\s*\{[^}]*grid-template-columns:\s*1fr[^}]*border:\s*1px solid var\(--border\)[^}]*border-radius:\s*var\(--r-md\)/s,
    "入参/出参必须共用一个圆角容器，上下两个区域各自滚动",
  );
  assert.match(
    css,
    /\.tool-call-summary \.tool-state,\s*\.tool-call-summary \.tool-meta\s*\{[^}]*grid-column:\s*auto/s,
    "摘要的 status/meta 必须留在同一行，不能被旧 tool-meta 网格占位挤到第二行",
  );
});

test("message 不渲染 EXEC/轮次/时间或 agent/model 路由角标", () => {
  const rendered = renderConversationComponent([
    {
      id: "message-836", role: "assistant", content: "回答",
      config_role: "agent", config_model: "glm-5.3-flash", config_provider: "openai"
    }
  ], { running: false });
  assert.doesNotMatch(rendered.html, /class="message-head"|class="message-route-meta"/);
  assert.doesNotMatch(rendered.html, /<code class="item-id">|>message-836</);
  assert.doesNotMatch(rendered.html, />EXEC<|>AGENT<|>R\d+</);
  assert.doesNotMatch(rendered.html, />agent<|openai\/glm-5\.3-flash/);
});

test("message blocks without route metadata stay visually clean", () => {
  const rendered = renderConversationComponent([
    { id: "a-1", role: "assistant", content: "历史回放的旧块" }
  ], { running: false });
  // 旧块没有路由段：不再显示 message id / seq id 调试角标。
  assert.doesNotMatch(rendered.html, /class="message-head"|class="message-route-meta"/);
  assert.doesNotMatch(rendered.html, /<code class="item-id">|>a-1</);
  assert.doesNotMatch(rendered.html, /route-meta-role/);
  assert.doesNotMatch(rendered.html, /route-meta-model/);
  // 没有 id 的消息（罕见形状）不渲染空元数据行。
  const anonymous = renderConversationComponent([
    { role: "assistant", content: "无 id" }
  ], { running: false });
  assert.doesNotMatch(anonymous.html, /message-head|message-route-meta/);
});

// ── F-6 邻接圆角：融合 vs 分割 ────────────────────────────────────
// 判据在 components.js 的 blocksFuse：不同类（llm 正文块 ↔ 工具调用行）**始终融合**；
// 同类**默认不分割**，换轮次（round_id）或换角色归属（role_name）＝分割。中介类同
// 时写 data-*（三枚类只出一枚），因此断言既有类也有数据。

test("llm 块紧邻工具调用行：交界两侧圆角置零（融合）", () => {
  const model = renderConversationModel([
    { id: "m-1", role: "assistant", round_id: 4, role_name: "main", content: "先看一眼" },
    { id: "t-1", role: "tool", tool: { id: "call-1", name: "read", arguments: "{}", status: "success" } },
    { id: "t-2", role: "tool_result", content: "done", tool: { id: "call-1", name: "read", result: "done", status: "success" } }
  ]);
  assert.deepEqual(model.items.map(item => item.meta.kind), ["message", "tool"]);
  const [message, tool] = model.items;

  // 上块（llm）只接住下一条：外侧（上）角保留圆角 ⇒ 只有 is-joined-below。
  assert.match(message.html, /class="message assistant is-exec is-joined-below"/);
  assert.match(message.html, /data-joined-below="true"/);
  assert.match(message.html, /data-joined-above="false"/);
  // 下块（工具调用行）只接住上一条。
  assert.match(tool.html, /class="tool-run is-success tool-call-row is-joined-above"/);
  assert.match(tool.html, /data-joined-above="true"/);
  assert.match(tool.html, /data-joined-below="false"/);
  // 融合只加中介类：工具 key 与轮轴数据一字不动。
  assert.equal(tool.key, "tool:call-1");
  assert.match(tool.html, /data-conversation-key="tool:call-1"/);
  assert.match(tool.html, /data-wheel-kind="tools"/);
});

test("工具调用夹在两枚同归属 llm 块之间：中段出 is-joined-both", () => {
  const model = renderConversationModel([
    { id: "m-1", role: "assistant", round_id: 2, role_name: "tl", content: "第一段" },
    { id: "t-1", role: "tool", tool: { id: "call-9", name: "bash", arguments: "{}", status: "success" } },
    { id: "t-2", role: "tool_result", content: "ok", tool: { id: "call-9", name: "bash", result: "ok", status: "success" } },
    { id: "m-2", role: "assistant", round_id: 2, role_name: "tl", content: "第二段" }
  ]);
  assert.deepEqual(model.items.map(item => item.meta.kind), ["message", "tool", "message"]);
  const [first, tool, last] = model.items;

  assert.match(first.html, /data-joined-above="false"/);
  assert.match(first.html, /data-joined-below="true"/);
  assert.doesNotMatch(first.html, /is-joined-above|is-joined-both/);
  // 中段：上下都融合。交界两侧都置 0，中段块自己的外侧被邻居的圆角接手。
  assert.match(tool.html, /class="tool-run is-success tool-call-row is-joined-both"/);
  assert.match(tool.html, /data-joined-above="true"/);
  assert.match(tool.html, /data-joined-below="true"/);
  // 末块只接住上面一条 ⇒ 融合组的下外侧角仍是圆角。
  assert.match(last.html, /class="message assistant is-advisor is-joined-above"/);
  assert.match(last.html, /data-joined-above="true"/);
  assert.match(last.html, /data-joined-below="false"/);
});

test("同类 llm 块：同轮次同归属默认不分割，换轮次 / 换归属则分割", () => {
  // 同一轮、同一归属：默认不分割 ⇒ 两块在交界处都没有圆角。
  const same = renderConversationModel([
    { id: "a-1", role: "assistant", round_id: 7, role_name: "main", content: "上半" },
    { id: "a-2", role: "assistant", round_id: 7, role_name: "main", content: "下半" }
  ]);
  assert.deepEqual(same.items.map(item => item.meta.kind), ["message", "message"]);
  assert.match(same.items[0].html, /class="message assistant is-exec is-joined-below"/);
  assert.match(same.items[1].html, /class="message assistant is-exec is-joined-above"/);

  // 换轮次 = 分割：两边都不加融合类（两枚块圆角相对、中间保留间距）。
  const nextRound = renderConversationModel([
    { id: "b-1", role: "assistant", round_id: 7, role_name: "main", content: "上" },
    { id: "b-2", role: "assistant", round_id: 8, role_name: "main", content: "下" }
  ]);
  for (const item of nextRound.items) {
    assert.doesNotMatch(item.html, /is-joined/);
    assert.match(item.html, /data-joined-above="false"/);
    assert.match(item.html, /data-joined-below="false"/);
  }

  // 同一轮里换角色归属（EXEC 主持 → ADVISOR 裁决）= 分割。
  const roleSwap = renderConversationModel([
    { id: "c-1", role: "assistant", round_id: 9, role_name: "main", content: "主持" },
    { id: "c-2", role: "assistant", round_id: 9, role_name: "tl", content: "裁决" }
  ]);
  for (const item of roleSwap.items) assert.doesNotMatch(item.html, /is-joined/);
  assert.match(roleSwap.items[1].html, /class="message assistant is-advisor"/);
});

test("自成一段的行（运行时活动带）不参与融合", () => {
  const model = renderConversationModel([
    { id: "d-1", role: "assistant", round_id: 3, role_name: "main", content: "答" }
  ], { running: true });
  const tail = model.items.find(item => item.key === "chat:activity");
  assert.ok(tail, "活动带必须还在");
  // 活动带不是块：既没有中介类，也不带邻接数据。
  assert.doesNotMatch(tail.html, /is-joined/);
  assert.doesNotMatch(tail.html, /data-joined/);
  // 它也不把上面的 llm 块拖进"融合"。
  assert.match(model.items[0].html, /data-joined-below="false"/);
  assert.doesNotMatch(model.items[0].html, /is-joined/);
});

// cssRules 剥掉注释后展开「选择器 → 声明体」（口径同 style-baseline.test.mjs）。
test("styles.css 消费邻接中介类：交界圆角与间距归零，外侧角不动", async () => {
  const rules = cssRules(await readFile(new URL("./styles.css", import.meta.url), "utf8"));
  const joinedRules = rules.filter(rule => rule.selector.includes("is-joined"));
  assert.ok(joinedRules.length >= 2, "styles.css 必须有邻接中介类的规则");
  const declares = (selector, property) => joinedRules.some(rule =>
    rule.selector.split(",").map(part => part.trim()).includes(selector) &&
    new RegExp(property).test(rule.body));

  // 交界侧：上块的底圆角 / 下块的顶圆角置 0，且间距归零（融合成一块）。
  for (const block of [".message", ".tool-run"]) {
    assert.ok(declares(`${block}.is-joined-below`, "margin-bottom:\\s*0"), `${block} 融合下侧要归零间距`);
    assert.ok(declares(`${block}.is-joined-below`, "border-bottom-left-radius:\\s*0"), `${block} 下圆角要置 0`);
    assert.ok(declares(`${block}.is-joined-below`, "border-bottom-right-radius:\\s*0"), `${block} 下圆角要置 0`);
    assert.ok(declares(`${block}.is-joined-above`, "margin-top:\\s*0"), `${block} 融合上侧要归零间距`);
    assert.ok(declares(`${block}.is-joined-above`, "border-top-left-radius:\\s*0"), `${block} 上圆角要置 0`);
    assert.ok(declares(`${block}.is-joined-above`, "border-top-right-radius:\\s*0"), `${block} 上圆角要置 0`);
  }
  // llm 块的"框"长在 .message-body 上（user 气泡取 --r-xl）：交界那一侧同样置 0。
  assert.ok(declares(".message.is-joined-above .message-body", "border-top-left-radius:\\s*0"));
  assert.ok(declares(".message.is-joined-below .message-body", "border-bottom-right-radius:\\s*0"));

  // 融合规则只许"置 0"：不写死半径（半径只取 --r-*，B0 规则 1），也不把外侧角改成
  // 别的半径——外侧角继续吃基础规则的圆角。
  for (const rule of joinedRules) {
    assert.doesNotMatch(rule.body, /border-radius:\s*[0-9.]+px/, `邻接规则不得写死像素半径：${rule.selector}`);
    assert.doesNotMatch(rule.body, /border-(top|bottom)-(left|right)-radius:\s*var\(/, `外侧角不许被改写：${rule.selector}`);
  }
});

// 工具调用图标：**权限组** → 形状（tool-permission-icon.js 的唯一展示判据表）。
// 渲染层按工具名查快照下发的 tool_permission_groups 目录，前端不猜工具名前缀；
// 未分封 / 目录缺失 / 未知组一律回退 terminal。
// 断言特征路径子串 = ICONS 各键独有的 path 签名，避免依赖完整 SVG 文本。
const GROUP_ICON_SIGNATURES = {
  ro: "m21 21-4.3-4.3",           // search
  rw: "M21.174 6.812",            // pen-line
  rw_session: "M21.174 6.812",    // pen-line
  rw_desktop: "M14 4.1 12 6",     // mouse-pointer-click
  bash: "m5 7 4 4-4 4",           // terminal
  ctl: "M17 22v-4.172",           // hourglass
  adm: "M15.39 4.39"              // puzzle
};

function toolSymbolForGroup(group, name = "some_tool") {
  setToolPermissionGroups({ [name]: group });
  const model = renderConversationModel([
    { id: `t-${name}-${group}`, role: "tool", tool: { id: `call-${name}-${group}`, name, arguments: "{}" } },
    { id: `t-end-${name}-${group}`, role: "tool_result", tool: { id: `call-${name}-${group}`, name, result: "ok" } }
  ]);
  const item = model.items.find(entry => entry.html.includes(`data-tool-id="call-${name}-${group}"`));
  assert.ok(item, `group=${group} 的工具行必须渲染出来`);
  const symbol = item.html.match(/<span class="tool-symbol">([\s\S]*?)<\/span>/);
  assert.ok(symbol, `group=${group} 的工具行必须有 tool-symbol 图标位`);
  return symbol[1];
}

test("权限组各渲染对应的分类图标", () => {
  for (const [group, signature] of Object.entries(GROUP_ICON_SIGNATURES)) {
    assert.match(
      toolSymbolForGroup(group, `tool_${group}`),
      new RegExp(signature.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")),
      `group=${group} 应渲染出签名 ${signature} 对应的图标`
    );
  }
});

test("未分封名与目录缺失回退 terminal 图标", () => {
  // 未分封：目录里没有这个名字。
  setToolPermissionGroups({ bash: "bash" });
  assert.match(toolSymbolForGroup(undefined, "some_server__some_tool"), /m5 7 4 4-4 4/);
  // 未知组词（目录读数超出前端词表）同样回退。
  assert.match(toolSymbolForGroup("future_group", "weird_tool"), /m5 7 4 4-4 4/);
  // 目录缺失（旧后端）整块回退；回退态不得误命中任何一张组图标签名。
  setToolPermissionGroups(null);
  const fallback = (() => {
    const model = renderConversationModel([
      { id: "t-fallback", role: "tool", tool: { id: "call-fallback", name: "edit_file", arguments: "{}" } },
      { id: "t-end-fallback", role: "tool_result", tool: { id: "call-fallback", name: "edit_file", result: "ok" } }
    ]);
    const item = model.items.find(entry => entry.html.includes('data-tool-id="call-fallback"'));
    const symbol = item.html.match(/<span class="tool-symbol">([\s\S]*?)<\/span>/);
    assert.ok(symbol, "回退态工具行必须有 tool-symbol 图标位");
    return symbol[1];
  })();
  assert.match(fallback, /m5 7 4 4-4 4/);
  for (const [group, signature] of Object.entries(GROUP_ICON_SIGNATURES)) {
    if (group === "bash") continue;
    assert.doesNotMatch(fallback, new RegExp(signature.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")));
  }
});

test("工具域分组行显示该域最新一次调用的组图标", () => {
  setToolPermissionGroups({ read_file: "ro", edit_file: "rw" });
  const model = renderConversationModel([
    { id: "g-1", role: "tool", tool: { id: "call-g1", name: "read_file", arguments: "{}" } },
    { id: "g-2", role: "tool", tool: { id: "call-g2", name: "edit_file", arguments: "{}" } }
  ]);
  const group = model.items.find(item => item.meta.kind === "tool" && item.html.includes('data-tool-count="2"'));
  assert.ok(group, "连续两次调用必须并成工具域分组行");
  // 分组行展示 current（最新一次）成员的名字判组：edit_file → rw → pen-line。
  const symbol = group.html.match(/<span class="tool-symbol">([\s\S]*?)<\/span>/);
  assert.ok(symbol, "分组行必须有 tool-symbol 图标位");
  assert.match(symbol[1], /M21\.174 6\.812/, "分组行应渲染最新成员的权限组图标");
});

test("收束态工具行显示类型与入参摘要，不带行框、状态和元数据", async () => {
  const rules = cssRules(await readFile(new URL("./styles.css", import.meta.url), "utf8"));
  const summaryRule = rules.find(rule =>
    rule.selector.split(",").map(part => part.trim()).includes(".tool-call-row:not([open]) > .tool-call-summary")
  );
  assert.ok(summaryRule, "收束态摘要必须有单独的布局规则");
  assert.match(summaryRule.body, /grid-template-columns:\s*14px\s+minmax\(5\.5rem,\s*max-content\)\s+minmax\(0,\s*1fr\)/);
  assert.match(summaryRule.body, /border-color:\s*transparent/);
  assert.match(summaryRule.body, /background:\s*transparent/);

  const hiddenRule = rules.find(rule =>
    rule.selector.includes(".tool-call-row:not([open])") &&
    rule.selector.includes(".tool-state") &&
    rule.selector.includes(".tool-meta")
  );
  assert.ok(hiddenRule, "收束态必须隐藏工具名与入参之后的状态/元数据");
  assert.doesNotMatch(hiddenRule.selector, /\.tool-command/, "入参摘要必须留在收束态可见");
  assert.match(hiddenRule.body, /display:\s*none/);
});

// ── M5：行级渲染缓存 ─────────────────────────────────────────────────────────
test("行级缓存：指纹未变的行复用 HTML，正文变化立即重渲染（M5）", async () => {
  const messages = [
    { id: "message-1", role: "user", content: "看看这个仓库，是干啥的" },
    { id: "message-2", role: "assistant", content: "## 仓库综述\n\n一句话定位。" }
  ];
  const before = messageRenderCacheStats();
  const first = renderConversationModel(messages.slice(), {}, "", null);
  const afterFirst = messageRenderCacheStats();
  assert.ok(afterFirst.misses >= before.misses + 2, "首轮两行都应走渲染（miss）");

  // 同一页再渲染：全部命中缓存，HTML 字符串与首轮逐行相同。
  const second = renderConversationModel(messages.slice(), {}, "", null);
  const afterSecond = messageRenderCacheStats();
  assert.ok(afterSecond.hits >= afterFirst.hits + 2, "指纹未变的行必须命中缓存");
  assert.deepEqual(
    second.items.map(item => item.html),
    first.items.map(item => item.html),
    "缓存命中必须返回与首轮逐字节相同的 HTML"
  );

  // 正文增长（流式）：该行立即 miss 并渲染出正文，邻接行不受影响。
  const grown = renderConversationModel(
    [messages[0], { ...messages[1], content: messages[1].content + " 追加。" }],
    {}, "", null
  );
  const grownAssistant = grown.items.find(item => item.meta.kind === "message" && item.meta.role === "assistant");
  assert.match(grownAssistant.html, /追加。/, "正文变化必须立即反映到渲染结果");
  const third = renderConversationModel(messages.slice(), {}, "", null);
  assert.deepEqual(
    third.items.map(item => item.html),
    first.items.map(item => item.html),
    "正文回退后缓存返回原 HTML（指纹含正文哈希）"
  );
});

test("行级缓存：payloads 副作用在命中时也必须登记（复制动作可用）（M5）", async () => {
  const messages = [{ id: "message-9", role: "user", content: "复制我" }];
  const first = renderConversationModel(messages.slice(), {}, "", null);
  const second = renderConversationModel(messages.slice(), {}, "", null);
  const copyKey = "message-copy:" + second.items.find(item => item.meta.kind === "message").key;
  assert.equal(first.payloads.get(copyKey), "复制我", "首轮登记 copy payload");
  assert.equal(second.payloads.get(copyKey), "复制我", "缓存命中轮也必须登记 copy payload（点击动作读本次 payloads）");
});

test("行级缓存：容量有界，超出后淘汰最旧条目（M5）", async () => {
  const stats = messageRenderCacheStats();
  assert.ok(stats.max > 0, "缓存必须声明容量上限");
  for (let index = 0; index < stats.max + 40; index++) {
    renderConversationModel([{ id: `message-fill-${index}`, role: "assistant", content: `填充 ${index}` }], {}, "", null);
  }
  const after = messageRenderCacheStats();
  assert.ok(after.size <= after.max, `缓存必须封顶（size=${after.size} > max=${after.max}）`);
});

// ── 2026-11-12 事故回归：对话页工具卡片永久"正在运行" ──────────────────
// 回合结束后（chat.running=false）仍处于 pending/running 且没有挂上结果的
// 工具行必须收敛为已中断；回合在跑或结果已配对的保持原状。
// settledToolStatus 是这条判据的唯一实现（components.js 导出，trajectory.js
// 同一份导入），两页不许各写一份。
test("settledToolStatus：回合结束后未配对的运行中调用收敛为已中断", async () => {
  const { settledToolStatus } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);
  assert.equal(settledToolStatus("running", { outputAttached: false, turnRunning: false }), "interrupted");
  assert.equal(settledToolStatus("pending", { outputAttached: false, turnRunning: false }), "interrupted");
  assert.equal(settledToolStatus("running", { outputAttached: false, turnRunning: true }), "running", "回合在跑：保持运行中");
  assert.equal(settledToolStatus("running", { outputAttached: true, turnRunning: false }), "running", "已配对结果：原状态说话");
  assert.equal(settledToolStatus("success", { outputAttached: false, turnRunning: false }), "success", "终态不改动");
  assert.equal(settledToolStatus("", {}), "");
});

test("buildConversationItems：冷历史里未配对的运行中工具行渲染为已中断", async () => {
  const { renderConversationModel } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);
  const messages = [
    { id: "m2", role: "assistant", created_at: "2026-11-12T21:06:45+08:00", tool: { id: "call-orphan", name: "bash", arguments: "{}", status: "running" } }
  ];
  const model = renderConversationModel(messages, { running: false }, "", null);
  const html = model.items.map(item => item.html).join("");
  assert.match(html, /已中断/, "回合已结束还转圈的工具卡必须显示已中断");
  assert.doesNotMatch(html, /正在运行/);

  const live = renderConversationModel(messages, { running: true }, "", null);
  assert.match(live.items.map(item => item.html).join(""), /正在运行/, "回合在跑：保持正在运行");
});

test("statusMeta：unknown（历史投影的状态未知）渲染为终态而不是已完成", async () => {
  const { renderConversationModel } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);
  const messages = [
    { id: "m2", role: "assistant", created_at: "2026-11-12T21:06:45+08:00", tool: { id: "call-x", name: "bash", arguments: "{}", status: "unknown" } }
  ];
  const model = renderConversationModel(messages, { running: false }, "", null);
  const html = model.items.map(item => item.html).join("");
  assert.match(html, /状态未知/, "Go 投影的 unknown 必须呈现'状态未知'");
  assert.doesNotMatch(html, /已完成/, "unknown 不是完成态，不许谎报已完成");
});

test("工具域边界：上方已封口工具域不吸收下方新工具（assistant 可见输出 / turn_id 切分）", () => {
  const upperTools = [
    { id: "u-t1", role: "tool", turn_id: "t1", tool: { id: "c1", name: "bash", status: "success", result: "1" } },
    { id: "u-t2", role: "tool", turn_id: "t1", tool: { id: "c2", name: "read_file", status: "success", result: "2" } },
    { id: "u-t3", role: "tool", turn_id: "t1", tool: { id: "c3", name: "write_file", status: "success", result: "3" } }
  ];
  const midAssistant = { id: "m-mid", role: "assistant", turn_id: "t1", content: "阶段总结" };
  const lowerTools = [
    { id: "l-t1", role: "tool", turn_id: "t1", tool: { id: "c4", name: "bash", status: "running" } },
    { id: "l-t2", role: "tool", turn_id: "t1", tool: { id: "c5", name: "read_file", status: "running" } }
  ];
  const model1 = renderConversationModel([...upperTools, midAssistant, ...lowerTools], { running: true }, "", null);
  const toolDomains1 = model1.items.filter(item => item.meta?.kind === "tool");
  assert.equal(toolDomains1.length, 2);
  assert.equal(toolDomains1[0].meta.toolCount, 3);
  assert.equal(toolDomains1[1].meta.toolCount, 2);

  // 下方继续新增工具时，上方工具域计数必须保持 3 不变
  const model2 = renderConversationModel([
    ...upperTools,
    midAssistant,
    ...lowerTools,
    { id: "l-t3", role: "tool", turn_id: "t1", tool: { id: "c6", name: "grep", status: "success", result: "ok" } }
  ], { running: true }, "", null);
  const toolDomains2 = model2.items.filter(item => item.meta?.kind === "tool");
  assert.equal(toolDomains2.length, 2);
  assert.equal(toolDomains2[0].meta.toolCount, 3);
  assert.equal(toolDomains2[1].meta.toolCount, 3);

  // 不同 turn_id 的连续工具必须切分，即使中间没有 assistant 文本
  const crossTurn = renderConversationModel([
    { id: "ct-1", role: "tool", turn_id: "turn-a", tool: { id: "ct1", name: "bash", status: "success", result: "a" } },
    { id: "ct-2", role: "tool", turn_id: "turn-a", tool: { id: "ct2", name: "bash", status: "success", result: "b" } },
    { id: "ct-3", role: "tool", turn_id: "turn-b", tool: { id: "ct3", name: "read_file", status: "running" } },
    { id: "ct-4", role: "tool", turn_id: "turn-b", tool: { id: "ct4", name: "read_file", status: "running" } }
  ], { running: true }, "", null);
  const crossDomains = crossTurn.items.filter(item => item.meta?.kind === "tool");
  assert.equal(crossDomains.length, 2);
  assert.equal(crossDomains[0].meta.toolCount, 2);
  assert.equal(crossDomains[1].meta.toolCount, 2);

  // 仅含 reasoning_content 的隐藏思考步骤不切分工具域：一次 ReAct 里跨步骤的
  // 工具调用必须收敛进同一个容器（用户可见面没有分隔，容器也不该被隐式切开）。
  const reasoningSplit = renderConversationModel([
    { id: "r-1", role: "tool", tool: { id: "rc1", name: "bash", status: "success", result: "1" } },
    { id: "r-2", role: "tool", tool: { id: "rc2", name: "bash", status: "success", result: "2" } },
    { id: "r-msg", role: "assistant", content: "", reasoning_content: "思考下一步" },
    { id: "r-3", role: "tool", tool: { id: "rc3", name: "read_file", status: "running" } },
    { id: "r-4", role: "tool", tool: { id: "rc4", name: "read_file", status: "running" } }
  ], { running: true }, "", null);
  const reasoningDomains = reasoningSplit.items.filter(item => item.meta?.kind === "tool");
  assert.equal(reasoningDomains.length, 1);
  assert.equal(reasoningDomains[0].meta.toolCount, 4);
  assert.match(reasoningDomains[0].html, /bash 了 2 次、read_file 了 2 次/);
});
