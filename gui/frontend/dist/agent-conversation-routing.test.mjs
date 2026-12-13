// agent-conversation-routing.test.mjs — 代理树父/子会话重定向与右栏子代理拓扑边界契约。
//
// 判据：
//   1. 子代理拓扑只属于右侧栏「子代理」页，左栏严禁出现 left-nav-swarm / left-page-swarm，
//      且 LEFT_PAGE_IDS 不含 swarm，不自动抢切左/右栏标签；
//   2. 点击代理树子节点或右栏「查看会话」直接通过 resumeSessionFromList 重定向主会话区
//      （#conversation / #composer / 轨迹 / 状态栏），不再挂载 #agent-conversation-host 叠层；
//   3. 切入子会话前缓存父树血缘，使面包屑仍展示「项目 / 父会话 / (里程碑) / 当前子会话」，
//      点击父节点即可切回父会话；
//   4. 路由纯模型（buildAgentTree / findAgentNode）仍能准确解析有会话/无会话节点。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { buildAgentTree, findAgentNode } from "./agent-tree.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("子代理拓扑只属于右栏：左栏不含 left-nav-swarm / left-page-swarm，且无自动抢切", async () => {
  const html = await read("index.html");
  assert.doesNotMatch(html, /id="left-nav-swarm"/, "左栏不得有 left-nav-swarm 按钮");
  assert.doesNotMatch(html, /data-left-page="swarm"/, "左栏导航不得注册 swarm 页");
  assert.doesNotMatch(html, /id="left-page-swarm"/, "左栏不得有 left-page-swarm 面板");
  assert.doesNotMatch(html, /id="left-swarm-host"/, "左栏不得有 left-swarm-host 宿主");
  assert.match(html, /id="agent-tree-host"/, "主区顶部必须保留代理树面包屑宿主");
  assert.match(html, /id="agent-tree-toggle"/);

  const app = await read("app.js");
  assert.doesNotMatch(app, /LEFT_PAGE_IDS\s*=\s*\{[^}]*swarm\s*:/, "LEFT_PAGE_IDS 不得包含 swarm");
  assert.doesNotMatch(app, /LEFT_PAGE_LABELS\s*=\s*\{[^}]*swarm\s*:/, "LEFT_PAGE_LABELS 不得包含 swarm");
  assert.doesNotMatch(app, /swarmAutoActivated/, "不得存在自动抢切 swarm 页的状态");
  assert.doesNotMatch(app, /function\s+syncSwarmChrome\(/, "不得存在左栏 swarm 自动激活函数");
  assert.doesNotMatch(app, /showLeftPage\(\s*["']swarm["']\s*\)/, "不得自动切换到左栏 swarm 页");
  assert.doesNotMatch(app, /createElement\(\s*["']canvas["']\s*\)/, "app.js 不得自建拓扑 canvas");

  const pageSubagent = await read("page-subagent.js");
  assert.match(pageSubagent, /mountSubagentGraphCanvas/, "拓扑画布归右栏 page-subagent.js 唯一挂载");
});

test("主区子代理切换直接重定向主对话区，不再挂载 #agent-conversation-host 叠层", async () => {
  const html = await read("index.html");
  assert.doesNotMatch(html, /id="agent-conversation-host"/, "主区不得再挂覆盖式 #agent-conversation-host 叠层");
  assert.doesNotMatch(html, /id="agent-conversation-body"/, "主区不得再有第二份叠层会话宿主");

  const app = await read("app.js");
  assert.doesNotMatch(app, /mountSubagentConversation\(/, "app.js 不得再把子代理会话叠挂在主区上方");
  assert.match(
    app,
    /function openAgentConversation\([\s\S]*?resumeSessionFromList\(node\.sessionID\)/,
    "点击子代理节点必须直接经 resumeSessionFromList 重定向主会话"
  );
  assert.match(
    app,
    /function closeAgentConversation\([\s\S]*?resumeSessionFromList\(parentID\)/,
    "点击父节点必须直接经 resumeSessionFromList 切回父会话"
  );
  assert.match(
    app,
    /cachedParentAgentTree/,
    "切入子会话前必须缓存父代理树血缘以维持面包屑路径"
  );
  assert.match(
    app,
    /document\.addEventListener\(\s*SUBAGENT_OPEN_SESSION_EVENT/,
    "右栏「子代理」页点「查看会话」必须经事件通知 app.js 重定向主会话"
  );
});

test("路由模型：节点 key 能解析出会话，无会话节点不报错走详情", () => {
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
