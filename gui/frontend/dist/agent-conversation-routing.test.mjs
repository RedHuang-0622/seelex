// agent-conversation-routing.test.mjs — swarm 左页与「节点 → 主区子代理会话」路由契约（M2）。
//
// 判据（docs/2026-12-11-main-agent-tree-and-region-pages/plan.md §1.4 / §3 D2）：
//   1. swarm 左页只在存在 subagent/里程碑时出现，首次出现只自动激活一次；
//   2. 左栏拓扑复用 subagent-graph.js 的 mountSubagentGraphCanvas，
//      canvas 的 onSelectNode 落到 openAgentConversation（不另写拓扑/画布）；
//   3. 主区会话宿主用 page-subagent.js 的 mountSubagentConversation 挂载
//      （没有第二份对话渲染）；
//   4. 「详细对话查看」经 requestPage 打开 chat:<id> 副页；
//   5. 「返回主会话」销毁挂载 handle 并收起宿主。
//
// app.js 是 DOM 装配文件，node:test 不启动整页；这里用源码契约 + agent-tree 纯模型
// 验证路由判据（与 page-subagent.test.mjs 的源码断言同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { buildAgentTree, findAgentNode } from "./agent-tree.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("canvas onSelectNode 落到 openAgentConversation，且只 import mountSubagentGraphCanvas", async () => {
  const app = await read("app.js");
  const graphImport = /import\s*\{([^}]*)\}\s*from\s*"\.\/subagent-graph\.js"/.exec(app);
  assert.ok(graphImport, "app.js 必须从 subagent-graph.js 导入拓扑件");
  assert.match(graphImport[1], /mountSubagentGraphCanvas/, "swarm 画布必须复用 mountSubagentGraphCanvas");
  assert.match(graphImport[1], /buildSubagentGraphDSL/, "投影必须复用 buildSubagentGraphDSL");
  assert.match(
    app,
    /mountSubagentGraphCanvas\([\s\S]*?onSelectNode\s*:\s*(?:payload|node)\s*=>\s*openAgentConversation\(/,
    "canvas 选中节点必须打开主区子代理会话"
  );
  assert.doesNotMatch(app, /createElement\(\s*["']canvas["']\s*\)/, "不得自建第二个 canvas");
  assert.doesNotMatch(app, /getContext\(\s*["']2d["']\s*\)/, "不得自写 Canvas 2D 绘制");

  const tree = await read("agent-tree.js");
  assert.doesNotMatch(tree, /createElement\(\s*["']canvas["']\s*\)/, "代理树模块不得持有拓扑画布");
  assert.doesNotMatch(tree, /getContext\(\s*["']2d["']\s*\)/);
});

test("主区会话宿主复用 mountSubagentConversation，没有第二份对话渲染", async () => {
  const app = await read("app.js");
  const pageImport = /import\s*\{([^}]*)\}\s*from\s*"\.\/page-subagent\.js"/.exec(app);
  assert.ok(pageImport, "app.js 必须从 page-subagent.js 导入会话详情渲染件");
  assert.match(pageImport[1], /mountSubagentConversation/);
  assert.match(
    app,
    /mountSubagentConversation\(\s*elements\["agent-conversation-body"\]/,
    "主区会话必须挂到 #agent-conversation-body"
  );
  assert.match(app, /agentConversationHandle\s*=\s*mountSubagentConversation\(/, "挂载必须保存 handle 供销毁");
  assert.doesNotMatch(
    app,
    /function\s+\w*(?:render|mount)\w*Subagent\w*Conversation\s*\(/,
    "不得在 app.js 里写第二份子代理对话渲染"
  );
  const pageSource = await read("page-subagent.js");
  assert.match(pageSource, /export function mountSubagentConversation\(/, "唯一实现在 page-subagent.js");
});

test("「详细对话查看」经 requestPage 打开 chat:<id> 副页", async () => {
  const app = await read("app.js");
  assert.match(
    app,
    /requestPage\(\s*`chat:\$\{[^}]+\}`/,
    "详细对话必须走右栏页面体系（chat:<id> 可 × 副页）"
  );
  assert.match(
    app,
    /mount\s*:\s*\w*[Hh]ost\w*\s*=>\s*mountSubagentConversation\(/,
    "副页 mount 必须复用同一会话渲染件"
  );
  assert.match(app, /agent-conversation-detail/, "主区宿主必须有「详细对话查看」入口");
});

test("「返回主会话」销毁挂载 handle 并收起宿主", async () => {
  const app = await read("app.js");
  assert.match(app, /function closeAgentConversation\(/, "必须有唯一的关闭/返回实现");
  assert.match(app, /agentConversationHandle\?\.destroy\?\.\(\)/, "返回主会话必须销毁挂载 handle");
  assert.match(app, /agent-conversation-host[^\n]*classList\.add\("hidden"\)/, "返回主会话必须收起宿主");
  assert.match(app, /agent-conversation-back/, "必须有「返回主会话」按钮接线");
});

test("swarm 左页：注册、可见性、唯一自动激活判据", async () => {
  const html = await read("index.html");
  assert.match(html, /data-left-page="swarm"/, "左栏导航必须注册 swarm 页");
  assert.match(html, /id="left-page-swarm"/);
  assert.match(html, /id="left-swarm-host"/);
  assert.match(html, /data-icon="subagents"[^>]*><\/span>\s*<span class="left-nav-copy">子代理拓扑/, "swarm 导航图标与文案");
  assert.match(html, /id="agent-tree-host"/, "主区左上角必须有代理树宿主");
  assert.match(html, /id="agent-tree-toggle"/);
  assert.match(html, /id="agent-conversation-host"/);
  assert.match(html, /id="agent-conversation-body"/);

  const app = await read("app.js");
  assert.match(app, /LEFT_PAGE_IDS\s*=\s*\{[^}]*swarm:\s*"left-page-swarm"/, "swarm 必须是左栏页面之一");
  assert.match(app, /agentTreeHasSwarm\(/, "swarm 判据必须复用代理树的唯一判定");
  assert.equal(
    (app.match(/swarmAutoActivated\s*=\s*true/g) || []).length,
    1,
    "自动激活只允许一个判据/一个写点"
  );
  assert.match(app, /showLeftPage\("swarm"\)/, "swarm 首次出现必须自动激活该页");
  assert.match(app, /if\s*\(active\s*===\s*"swarm"\)[\s\S]{0,180}mountSwarmGraph\(/, "手动切到 swarm 页必须挂载拓扑");

  const tree = await read("agent-tree.js");
  assert.equal(
    (tree.match(/export function agentTreeHasSwarm\(/g) || []).length,
    1,
    "swarm 判据只允许一份实现"
  );
});

test("路由模型：canvas 节点 key 能解析出会话，无会话节点不报错走详情", () => {
  const tree = buildAgentTree({
    workspace: { id: "ws", name: "seelex" },
    session: { id: "main-1", name: "主会话" },
    agentTree: buildAgentTreeSource({
      session: { id: "main-1", name: "主会话" },
      sessions: [{ id: "main-1", name: "主会话" }],
      subagentLists: [{
        session_id: "main-1",
        milestones: [{ id: "M1", title: "里程碑", status: "running" }],
        subsessions: [
          { sub_id: "wi-1", session_id: "sess-1", milestone_id: "M1", title: "有会话", status: "running" }
        ]
      }]
    })
  });
  const withSession = findAgentNode(tree, "subagent:sess-1");
  assert.equal(withSession.sessionID, "sess-1");
  assert.equal(withSession.nodeID, "sess-1");
  const withoutSession = findAgentNode(tree, "ms:M1");
  assert.equal(withoutSession.sessionID, "", "无会话节点必须如实留空");
  assert.equal(withoutSession.nodeID, "M1", "无会话节点仍能走既有 node 详情页");
  assert.equal(findAgentNode(tree, "missing"), null);
});
