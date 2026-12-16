// agent-tree-source.js — 代理树**唯一**的数据源与里程碑分组判据（D23，B8-2）。
//
// 生态位：前端所有"子代理树"读面（agent-tree / 左栏 swarm 画布 / 右栏子代理页 /
// 状态页计数 / 活动条 / 右栏胶囊 / 节点详情兜底）都只消费本模块的输出，不再各自
// 归一化一棵树。判据（docs/2026-12-12-child-session-management/plan.md §4.9 B8）：
//
//   · 数据源是 hub 的 `execution.subagent_list` 回执（每会话一份；B6-2 起合并图索引
//     在册子会话，逐条带 `sub_id/session_id/title/status/last_turn_status/milestone_id`）
//     加**权威会话目录**（`snapshot.sessions`，E11 后包含 `is_subsession` 行）；
//   · 条目 `milestone_id` 非空 → 挂到该里程碑节点；为空 → 直接挂上级会话；
//   · 里程碑节点是树里的一层（与旧进程内内存树的四层路径一致）。
//
// 回执到达前端的位置是快照的运行投影 `runtime.subagent_lists`（数组，每会话一份
// `{session_id, subsessions}`）；接线在 GUI 桥（`execution.subagent_list`）。本模块
// 是**唯一**读这个键的地方，消费点只拿树。
//
// 边界：纯函数、零 DOM、零 import；import 期不访问 window/document。
// 同一件事不许有第二份实现（AGENTS §8）：树构建、去重、里程碑分组、活跃判定
// 都只在这里，消费点不得再写第二套遍历或分组。

// AGENT_TREE_SOURCE_RUNTIME_KEY 是快照运行投影里承载 `execution.subagent_list`
// 回执集合的键。消费点不得直接读它，统一走 `agentTreeSourceOf`。
export const AGENT_TREE_SOURCE_RUNTIME_KEY = "subagent_lists";

// ACTIVE_AGENT_TREE_STATUSES 是"下级仍在跑"的词表（与 activity-status 的活跃词表
// 同一口径；空状态按非活跃）。只在本文件维护一份。
export const ACTIVE_AGENT_TREE_STATUSES = Object.freeze(new Set([
  "running", "pending", "queued", "starting", "working", "doing", "in_progress", "retry"
]));

function clean(value) {
  return String(value ?? "").trim();
}

function sessionLabel(session, sessions, fallback = "主会话") {
  const direct = clean(session?.meta?.alias) || clean(session?.name);
  if (direct) return direct;
  const id = clean(session?.id);
  const rows = Array.isArray(sessions) ? sessions : [];
  const row = id ? rows.find(item => clean(item?.id) === id) : null;
  return clean(row?.meta?.alias) || clean(row?.name) || id || fallback;
}

function sessionRow(sessions, id) {
  const key = clean(id);
  if (!key) return null;
  const rows = Array.isArray(sessions) ? sessions : [];
  return rows.find(item => item && clean(item.id) === key) || null;
}

// milestoneStatus 是里程碑节点状态的唯一汇总判据：名下下级的运行态势。
// 顺序：running > failed > interrupted > done（全完成才算完成，空名下按 pending）。
function milestoneStatus(children) {
  const statuses = children.map(child => clean(child.status).toLowerCase());
  if (statuses.some(status => status === "running" || status === "in_progress" || status === "active" || status === "working")) {
    return "running";
  }
  if (statuses.some(status => status === "failed" || status === "error" || status === "killed" || status === "canceled" || status === "cancelled")) {
    return "failed";
  }
  if (statuses.some(status => status === "interrupted")) return "interrupted";
  if (statuses.length > 0 && statuses.every(status => status === "done" || status === "completed" || status === "success" || status === "skipped")) {
    return "done";
  }
  return "pending";
}

function makeSessionNode({ sessionID, nodeID, label, status, milestoneID = "", role = "", elapsed = "", interrupted = false, children = [] }) {
  return {
    kind: "session",
    key: `subagent:${sessionID}`,
    id: sessionID,
    sessionID,
    nodeID: nodeID || sessionID,
    label,
    status: status || "pending",
    milestoneID,
    // 回执/目录里带了这三格就原样透传（当前 hub 回执没有 role/elapsed 时留空，
    // 页面如实显示「—」，不由前端猜角色）。
    role,
    elapsed,
    interrupted,
    children
  };
}

function makeMilestoneNode(milestoneID, meta, children) {
  const list = Array.isArray(children) ? children : [];
  const dependsOn = Array.isArray(meta?.depends_on)
    ? meta.depends_on.map(clean).filter(Boolean)
    : [];
  return {
    kind: "milestone",
    key: `ms:${milestoneID}`,
    id: milestoneID,
    sessionID: "",
    nodeID: "",
    label: clean(meta?.title) || milestoneID,
    status: clean(meta?.status) || milestoneStatus(list),
    dependsOn,
    milestoneID,
    children: list
  };
}

// buildAgentTreeSource 把"每会话一份 `execution.subagent_list` 回执 + 权威会话目录"
// 折成代理树（根 = 上级会话节点）。
//
// 结构：
//   session 根
//   ├─ milestone（`milestone_id` 非空的下级按里程碑分组）
//   │   └─ session 下级（可继续递归它自己的回执）
//   └─ session 下级（不带里程碑，直接挂上级会话）
export function buildAgentTreeSource({ session = null, sessions = [], subagentLists = [] } = {}) {
  const rootID = clean(session?.id);
  const root = {
    kind: "session",
    key: rootID ? `session:${rootID}` : "session:current",
    id: rootID,
    sessionID: rootID,
    nodeID: "",
    label: sessionLabel(session, sessions),
    status: clean(session?.status) || "pending",
    milestoneID: "",
    children: []
  };
  if (!rootID) return root;

  const receipts = new Map();
  const milestoneMetaByParent = new Map();
  for (const receipt of Array.isArray(subagentLists) ? subagentLists : []) {
    const parentID = clean(receipt?.session_id);
    if (!parentID || receipts.has(parentID)) continue;
    receipts.set(parentID, Array.isArray(receipt.subsessions) ? receipt.subsessions : []);
    const metaMap = new Map();
    for (const ms of Array.isArray(receipt.milestones) ? receipt.milestones : []) {
      const msID = clean(ms?.id);
      if (msID && !metaMap.has(msID)) metaMap.set(msID, ms);
    }
    milestoneMetaByParent.set(parentID, metaMap);
  }

  const seenSessions = new Set([rootID]);
  const seenSubIDs = new Set();

  const attach = parent => {
    const entries = receipts.get(parent.sessionID) || [];
    const metaMap = milestoneMetaByParent.get(parent.sessionID) || new Map();
    const milestoneByID = new Map();
    for (const entry of entries) {
      if (!entry || typeof entry !== "object") continue;
      const subID = clean(entry.sub_id);
      const sessionID = clean(entry.session_id) || subID;
      if (!sessionID) continue;
      if (seenSessions.has(sessionID)) continue;
      if (subID && seenSubIDs.has(subID)) continue;
      seenSessions.add(sessionID);
      if (subID) seenSubIDs.add(subID);

      const row = sessionRow(sessions, sessionID);
      const milestoneID = clean(entry.milestone_id);
      const node = makeSessionNode({
        sessionID,
        nodeID: subID || sessionID,
        label: clean(entry.title) || clean(row?.meta?.alias) || clean(row?.name) || sessionID,
        status: clean(entry.status) || clean(row?.status) || clean(entry.last_turn_status),
        milestoneID,
        // role 的**唯一**来源是 `execution.subagent_list` 回执（hub 侧由派发写进图的
        // provenance 的 Agent Profile id 补回来）。这里不再回落权威会话目录
        // （`snapshot.sessions[]` = protocol.SessionInfo）：那一形状**没有 role 字段**，
        // 回落恒为 undefined，是一句读不出事实的死代码——留着只会让人误以为目录里
        // 有第二份 role 来源。
        role: clean(entry.role),
        elapsed: clean(entry.elapsed),
        interrupted: entry.interrupted === true
      });

      if (!milestoneID) {
        parent.children.push(node);
      } else {
        let milestone = milestoneByID.get(milestoneID);
        if (!milestone) {
          milestone = makeMilestoneNode(milestoneID, metaMap.get(milestoneID), []);
          milestoneByID.set(milestoneID, milestone);
          parent.children.push(milestone);
        }
        milestone.children.push(node);
      }
      attach(node);
    }
    // 拓扑表里已声明但暂未派生子会话的里程碑也同步建组，保持依赖链完整可见。
    for (const [msID, meta] of metaMap.entries()) {
      if (milestoneByID.has(msID)) continue;
      const milestone = makeMilestoneNode(msID, meta, []);
      milestoneByID.set(msID, milestone);
      parent.children.push(milestone);
    }
    // 里程碑状态按名下下级的最终事实汇总（挂完再算一次，避免中途 pending 定格）。
    for (const milestone of milestoneByID.values()) {
      const meta = metaMap.get(milestone.milestoneID);
      milestone.status = clean(meta?.status) || milestoneStatus(milestone.children);
    }
  };

  attach(root);
  return root;
}

// agentTreeSourceOf 是**唯一**读快照的入口：`runtime.subagent_lists` 回执集合 +
// `sessions` 权威目录 + `session` 当前会话。旧进程内存树不在读数范围内。
export function agentTreeSourceOf(snapshot = null) {
  const runtime = snapshot?.runtime && typeof snapshot.runtime === "object" ? snapshot.runtime : {};
  return buildAgentTreeSource({
    session: snapshot?.session || null,
    sessions: Array.isArray(snapshot?.sessions) ? snapshot.sessions : [],
    subagentLists: Array.isArray(runtime[AGENT_TREE_SOURCE_RUNTIME_KEY])
      ? runtime[AGENT_TREE_SOURCE_RUNTIME_KEY]
      : []
  });
}

// flattenAgentTreeSource 深度优先给出全部节点（先序，含根）。
export function flattenAgentTreeSource(tree, out = []) {
  if (!tree || typeof tree !== "object") return out;
  out.push(tree);
  for (const child of Array.isArray(tree.children) ? tree.children : []) {
    flattenAgentTreeSource(child, out);
  }
  return out;
}

// countAgentTreeSessions 数下级会话节点总数（含嵌套，不含根与里程碑节点）。
// 状态页的「子代理」读数与子代理页计数徽标共用这一份。
export function countAgentTreeSessions(tree) {
  if (!tree) return 0;
  const root = tree;
  return flattenAgentTreeSource(tree).filter(node => node.kind === "session" && node !== root).length;
}

// findAgentTreeSourceNode 按节点 key / 会话号 / 节点号查找（详情与路由的唯一入口）。
export function findAgentTreeSourceNode(tree, key) {
  const target = clean(key);
  if (!tree || !target) return null;
  return flattenAgentTreeSource(tree).find(node =>
    node.key === target || node.id === target || node.sessionID === target || node.nodeID === target
  ) || null;
}

// collectActiveAgentTreeSessions 收集仍在跑的下级会话（活动条与右栏摘要共用）。
// 回执按会话分份：`sessionID` 与树根不同即视为别的会话，返回空。
export function collectActiveAgentTreeSessions(tree, { sessionID = "", statuses = ACTIVE_AGENT_TREE_STATUSES } = {}) {
  if (!tree) return [];
  const owner = clean(sessionID);
  if (owner && clean(tree.sessionID) && owner !== clean(tree.sessionID)) return [];
  return flattenAgentTreeSource(tree).filter(node =>
    node.kind === "session" && node !== tree && statuses.has(clean(node.status).toLowerCase())
  );
}
