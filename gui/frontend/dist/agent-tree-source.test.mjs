// agent-tree-source.test.mjs — 代理树数据源的唯一判据（D23，里程碑 B8-2）。
//
// 判据（plan §4.9 B8 / §1.6）：代理树不再读上级进程内存树 `runtime.subagent_tree`，
// 唯一数据源是 hub 的 `execution.subagent_list` 回执（每会话一份，B6-2 起合并图子
// 会话并带 `milestone_id`）+ 权威会话目录（`snapshot.sessions`）。里程碑分组规则：
//   · 条目 `milestone_id` 非空 → 挂到该里程碑节点下；
//   · 为空 → 直接挂上级会话。
// 本文件同时钉住结构门禁：整个前端生产代码（dist/*.js、*.html）对 `subagent_tree`
// 零引用。
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";

import {
  AGENT_TREE_SOURCE_RUNTIME_KEY,
  agentTreeSourceOf,
  buildAgentTreeSource,
  collectActiveAgentTreeSessions,
  countAgentTreeSessions,
  findAgentTreeSourceNode,
  flattenAgentTreeSource
} from "./agent-tree-source.js";

const SESSION = { id: "main-1", name: "实现代理树", status: "pending" };

function receipt(sessionID, subsessions) {
  return { session_id: sessionID, subsessions };
}

function summary(overrides = {}) {
  return {
    sub_id: "sub-1",
    session_id: "sub-1",
    title: "子代理一",
    status: "running",
    last_turn_status: "running",
    milestone_id: "",
    ...overrides
  };
}

test("不带里程碑的下级直接挂在上级会话下", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [receipt("main-1", [summary({ sub_id: "sub-1", session_id: "sub-1" })])]
  });
  assert.equal(tree.kind, "session");
  assert.equal(tree.sessionID, "main-1");
  assert.equal(tree.children.length, 1, "空里程碑的条目必须直接挂在上级会话下");
  const child = tree.children[0];
  assert.equal(child.kind, "session");
  assert.equal(child.sessionID, "sub-1");
  assert.equal(child.milestoneID, "");
  assert.equal(child.label, "子代理一");
  assert.equal(child.status, "running");
});

test("带 milestone_id 的条目挂到里程碑节点，里程碑挂上级会话", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "sub-a", session_id: "sub-a", milestone_id: "M1", title: "A" }),
        summary({ sub_id: "sub-b", session_id: "sub-b", milestone_id: "M1", title: "B" }),
        summary({ sub_id: "sub-c", session_id: "sub-c", milestone_id: "", title: "C" })
      ])
    ]
  });
  const milestone = tree.children.find(node => node.kind === "milestone");
  assert.ok(milestone, "必须出现里程碑层");
  assert.equal(milestone.id, "M1");
  assert.equal(milestone.key, "ms:M1");
  assert.deepEqual(milestone.children.map(node => node.sessionID), ["sub-a", "sub-b"]);
  const loose = tree.children.find(node => node.kind === "session");
  assert.equal(loose.sessionID, "sub-c", "无里程碑的条目直接挂上级会话");
});

test("同一子会话重复条目去重（按 session_id / sub_id）", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "sub-1", session_id: "sub-1", title: "先到" }),
        summary({ sub_id: "sub-1", session_id: "sub-1", title: "后到" })
      ])
    ]
  });
  assert.equal(tree.children.length, 1);
  assert.equal(tree.children[0].label, "先到", "去重保留首条事实");
});

test("空列表产出空树但保留上级节点", () => {
  const tree = buildAgentTreeSource({ session: SESSION, sessions: [SESSION], subagentLists: [] });
  assert.ok(tree, "上级会话节点必须保留");
  assert.equal(tree.sessionID, "main-1");
  assert.deepEqual(tree.children, []);
  assert.equal(countAgentTreeSessions(tree), 0);
  // 回执缺席（会话没有下级）与空回执等价
  const noReceipt = buildAgentTreeSource({ session: SESSION, sessions: [SESSION], subagentLists: [receipt("other", [summary()])] });
  assert.deepEqual(noReceipt.children, [], "别的会话的回执不得混入本会话的树");
});

test("权威会话目录补标题与状态，回执字段优先", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [
      SESSION,
      { id: "sub-1", name: "目录标题", status: "done", is_subsession: true },
      { id: "sub-2", name: "目录标题二", status: "running", is_subsession: true }
    ],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "sub-1", session_id: "sub-1", title: "", status: "" }),
        summary({ sub_id: "sub-2", session_id: "sub-2", title: "回执标题", status: "pending" })
      ])
    ]
  });
  const first = findAgentTreeSourceNode(tree, "subagent:sub-1");
  assert.equal(first.label, "目录标题");
  assert.equal(first.status, "done");
  const second = findAgentTreeSourceNode(tree, "subagent:sub-2");
  assert.equal(second.label, "回执标题");
  assert.equal(second.status, "pending");
});

test("role 只从 execution.subagent_list 回执透传：缺席留空，不去会话目录猜", () => {
  // role 的唯一来源是回执（hub 侧由图索引的 Launch.Profile 补回来）。
  // 权威会话目录（snapshot.sessions[] = protocol.SessionInfo）**没有 role 字段**，
  // 即使有人往里塞 role 也不得被读——留空由渲染层显示成「—」，不在数据层造假。
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [
      SESSION,
      { id: "sub-1", name: "目录标题", role: "directory-role", is_subsession: true },
      { id: "sub-2", name: "目录标题二", role: "directory-role", is_subsession: true }
    ],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "sub-1", session_id: "sub-1", title: "", status: "", role: "backend-coding" }),
        summary({ sub_id: "sub-2", session_id: "sub-2", title: "", status: "" })
      ])
    ]
  });
  const withRole = findAgentTreeSourceNode(tree, "subagent:sub-1");
  assert.equal(withRole.role, "backend-coding", "回执带的 role 必须原样透传到节点");
  const withoutRole = findAgentTreeSourceNode(tree, "subagent:sub-2");
  assert.equal(withoutRole.role, "", "回执缺 role 时留空（不是「—」，也不读会话目录里的 role）");
});

test("每会话一份回执：下级自己的下级按回执递归展开", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [
      receipt("main-1", [summary({ sub_id: "sub-1", session_id: "sub-1" })]),
      receipt("sub-1", [summary({ sub_id: "sub-2", session_id: "sub-2", title: "孙代理" })])
    ]
  });
  const child = tree.children[0];
  assert.equal(child.sessionID, "sub-1");
  assert.equal(child.children.length, 1);
  assert.equal(child.children[0].sessionID, "sub-2");
  assert.equal(child.children[0].label, "孙代理");
});

test("里程碑状态由名下下级汇总，标题缺省用里程碑 ID", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "s1", session_id: "s1", milestone_id: "M9", status: "done" }),
        summary({ sub_id: "s2", session_id: "s2", milestone_id: "M9", status: "failed" })
      ])
    ]
  });
  const milestone = tree.children[0];
  assert.equal(milestone.label, "M9");
  assert.equal(milestone.status, "failed", "失败优先于完成");
});

test("agentTreeSourceOf 只从 runtime.subagent_lists 与权威目录取数", () => {
  const snapshot = {
    session: SESSION,
    sessions: [SESSION],
    runtime: {
      [AGENT_TREE_SOURCE_RUNTIME_KEY]: [receipt("main-1", [summary()])]
    }
  };
  const tree = agentTreeSourceOf(snapshot);
  assert.equal(tree.children.length, 1);
  assert.equal(tree.children[0].sessionID, "sub-1");
  // 旧进程内存树即使仍出现在 runtime 里也不得被读取
  const legacy = {
    ...snapshot,
    runtime: { ...snapshot.runtime, subagent_tree: [{ id: "legacy", status: "running" }] }
  };
  assert.equal(agentTreeSourceOf(legacy).children.length, 1);
  assert.equal(flattenAgentTreeSource(agentTreeSourceOf(legacy)).some(node => node.id === "legacy"), false);
});

test("buildAgentTreeSource 从拓扑表 milestones 读取里程碑标题、依赖与缺失补全", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [{
      session_id: "main-1",
      milestones: [
        { id: "M1", title: "需求澄清", depends_on: [] },
        { id: "M2", title: "集成验收", depends_on: ["M1"], status: "pending" }
      ],
      subsessions: [
        summary({ sub_id: "s1", session_id: "s1", title: "调研", milestone_id: "M1", status: "done" })
      ]
    }]
  });
  const m1 = tree.children.find(node => node.kind === "milestone" && node.id === "M1");
  const m2 = tree.children.find(node => node.kind === "milestone" && node.id === "M2");
  assert.ok(m1 && m2, "拓扑表声明的里程碑（含未派发子代理的后续里程碑）均应建组");
  assert.equal(m1.label, "需求澄清");
  assert.equal(m1.status, "done");
  assert.equal(m2.label, "集成验收");
  assert.deepEqual(m2.dependsOn, ["M1"]);
  assert.equal(m2.status, "pending");
});

test("collectActiveAgentTreeSessions 只收活跃下级并按会话归属过滤", () => {
  const tree = buildAgentTreeSource({
    session: SESSION,
    sessions: [SESSION],
    subagentLists: [
      receipt("main-1", [
        summary({ sub_id: "s1", session_id: "s1", status: "running" }),
        summary({ sub_id: "s2", session_id: "s2", status: "done" })
      ])
    ]
  });
  assert.deepEqual(collectActiveAgentTreeSessions(tree).map(node => node.sessionID), ["s1"]);
  assert.deepEqual(collectActiveAgentTreeSessions(tree, { sessionID: "other" }).map(node => node.sessionID), []);
});

test("结构门禁：整个前端生产代码对 subagent_tree 零引用", async () => {
  const dir = new URL(".", import.meta.url);
  const entries = await readdir(dir);
  const offenders = [];
  for (const name of entries) {
    if (!/\.(?:js|html)$/i.test(name) || /\.test\.mjs$/i.test(name)) continue;
    const source = await readFile(new URL(name, dir), "utf8");
    source.split("\n").forEach((line, index) => {
      if (line.includes("subagent_tree")) offenders.push(`${name}:${index + 1}: ${line.trim()}`);
    });
  }
  assert.deepEqual(offenders, [], `前端仍读 subagent_tree：\n${offenders.join("\n")}`);
});

test("结构门禁：树构建与里程碑分组只在 agent-tree-source.js 一份", async () => {
  const dir = new URL(".", import.meta.url);
  const entries = await readdir(dir);
  const offenders = [];
  for (const name of entries) {
    if (!/\.js$/i.test(name) || /\.test\.mjs$/i.test(name)) continue;
    const source = await readFile(new URL(name, dir), "utf8");
    if (name === "agent-tree-source.js") continue;
    // 只有数据源模块可以读回执集合；其它模块一律经 agentTreeSourceOf 拿树，
    // 不得再解析一次 `execution.subagent_list` 回执。
    if (/AGENT_TREE_SOURCE_RUNTIME_KEY|subagentLists/.test(source)) offenders.push(name);
  }
  assert.deepEqual(
    offenders,
    [],
    `树构建与里程碑分组必须只在 agent-tree-source.js 一份：${offenders.join(", ")}`
  );
});
