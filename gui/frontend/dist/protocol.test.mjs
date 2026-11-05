import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const source = await readFile(new URL("./protocol.js", import.meta.url), "utf8");
const { applyEvent, historyWindowed, validateSnapshot } = await import(`data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);

function snapshot() {
  return {
    protocol_version: 1,
    revision: 1,
    conversation: [{ id: "assistant-1", role: "assistant", content: "A" }],
    chat: { running: false },
    runtime: { model: "test" },
    conversation_window: 50,
    total_messages: 1,
    history_offset: 0,
    has_more_history: false
  };
}

test("validates snapshot protocol versions", () => {
  assert.equal(validateSnapshot(snapshot()).protocol_version, 1);
  assert.throws(() => validateSnapshot({ ...snapshot(), protocol_version: 2 }), /不受支持/);
  assert.throws(() => validateSnapshot({ protocol_version: 1 }), /conversation/);
});

test("applies message additions and deltas without a snapshot refresh", () => {
  const added = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 10, revision: 2, request_id: "chat-1", kind: "message.added",
    payload: { id: "user-1", role: "user", content: "question" }
  });
  assert.equal(added.needsRefresh, false);
  assert.equal(added.snapshot.conversation.at(-1).id, "user-1");
  // 运行态只由后端下发：增量事件到达不等于"在跑"。
  assert.equal(added.snapshot.chat.running, false);

  const delta = applyEvent(added.snapshot, {
    protocol_version: 1, delivery_seq: 11, revision: 3, request_id: "chat-1", kind: "message.delta",
    payload: JSON.stringify({ message_id: "assistant-1", delta: "B" })
  }, added.lastSeq);
  assert.equal(delta.needsRefresh, false);
  assert.equal(delta.snapshot.conversation[0].content, "AB");
  assert.equal(delta.snapshot.chat.running, false);
});

test("applies authoritative chat state from chat.changed", () => {
  const running = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 12, revision: 0, request_id: "chat-1", kind: "chat.changed",
    payload: { running: true, request_id: "chat-1", queued_count: 2, input_queue: ["a", "b"] }
  }, 11);
  assert.equal(running.needsRefresh, false);
  assert.equal(running.snapshot.chat.running, true);
  assert.equal(running.snapshot.chat.request_id, "chat-1");
  assert.deepEqual(running.snapshot.chat.input_queue, ["a", "b"]);

  // 停止态同样由后端下发；revision=0 不受 revision floor 抑制。
  const idle = applyEvent(running.snapshot, {
    protocol_version: 1, delivery_seq: 13, revision: 0, kind: "chat.changed",
    payload: { running: false }
  }, running.lastSeq, 99);
  assert.equal(idle.needsRefresh, false);
  assert.equal(idle.snapshot.chat.running, false);
});

test("host turn.started and item.delta paint immediately before the final snapshot", () => {
  const base = snapshot();
  base.session = { id: "session-a" };
  const started = applyEvent(base, {
    protocol_version: 1,
    seq: 1,
    delivery_seq: 1,
    kind: "turn.started",
    session_id: "session-a",
    payload: { turn_id: "turn-1", input: "请调用工具后长文本输出" }
  });
  assert.equal(started.needsRefresh || false, false);
  assert.equal(started.snapshot.chat.running, true);
  assert.equal(started.snapshot.chat.request_id, "turn-1");
  assert.ok(started.snapshot.conversation.some(message =>
    message.id === "turn:turn-1:user" && message.content === "请调用工具后长文本输出"));

  const delta = applyEvent(started.snapshot, {
    protocol_version: 1,
    seq: 2,
    delivery_seq: 2,
    kind: "item.delta",
    session_id: "session-a",
    payload: { turn_id: "turn-1", delta: "第一段" }
  }, started.lastSeq, 0);
  assert.equal(delta.needsRefresh || false, false);
  assert.ok(delta.snapshot.conversation.some(message =>
    message.id === "turn:turn-1:assistant" && message.content === "第一段"));

  const terminal = applyEvent(delta.snapshot, {
    protocol_version: 1,
    seq: 3,
    delivery_seq: 3,
    kind: "turn.completed",
    session_id: "session-a",
    payload: { turn_id: "turn-1" }
  }, delta.lastSeq, 0);
  assert.equal(terminal.needsRefresh, true,
    "终局必须刷新权威快照，让临时流式行替换成持久 message_id");
});

test("applies reasoning_content deltas without touching visible content", () => {
  const delta = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 11, revision: 3, request_id: "chat-1", kind: "message.delta",
    payload: JSON.stringify({ message_id: "assistant-1", reasoning_content: "thinking steps" })
  }, 10);
  assert.equal(delta.needsRefresh, false);
  assert.equal(delta.snapshot.conversation[0].reasoning_content, "thinking steps");
  assert.equal(delta.snapshot.conversation[0].content, "A");
});

// G2/M2：订阅键含 sid 后前端做硬校验——带 sid 的会话级事件必须归属当前
// 视图会话，不匹配直接丢弃（不推进水位）；进程级事件不得带 sid。
test("drops events that do not belong to the current view session", () => {
  const current = { ...snapshot(), session: { id: "session-b" } };
  // 视图外事件（会话切换竞态中旧订阅的迟到事件）：丢弃且**不推进水位**——
  // 推进会把本订阅从 1 重计的 delivery_seq 吞成重复（切换后正文冻结，
  // 见 session-switch-stale-event.test.mjs）。
  const foreign = applyEvent(current, {
    protocol_version: 1, delivery_seq: 12, revision: 3, request_id: "chat-a", kind: "message.added",
    session_id: "session-a",
    payload: { id: "msg-a", role: "assistant", content: "foreign" }
  }, 11);
  assert.equal(foreign.dropped, true);
  assert.equal(foreign.needsRefresh, false);
  assert.equal(foreign.lastSeq, 11, "视图外事件不得推进本订阅水位");
  assert.equal(foreign.snapshot.conversation.length, 1);

  // 视图外事件不占用本订阅编号：紧随其后的本会话事件 seq=12 仍是连续的，
  // 正常应用（若被误判为旧序号则会整份刷新或静默丢弃）。
  const own = applyEvent(current, {
    protocol_version: 1, delivery_seq: 12, revision: 3, kind: "message.added",
    session_id: "session-b",
    payload: { id: "msg-b", role: "assistant", content: "own" }
  }, 11);
  assert.equal(own.dropped, undefined);
  assert.equal(own.needsRefresh, false);
  assert.equal(own.snapshot.conversation.length, 2);

  // 过渡期：缺 sid 的会话事件信任投递端过滤（G4 早分配 SID 后收紧）。
  const missing = applyEvent(current, {
    protocol_version: 1, delivery_seq: 13, revision: 3, kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  }, own.lastSeq);
  assert.equal(missing.dropped, undefined);
  assert.equal(missing.needsRefresh, false);
  assert.equal(missing.snapshot.conversation[0].content, "AB");

  // 进程级事件（resync.required / app.exit_requested）以空 sid 全投。
  const resync = applyEvent(current, {
    protocol_version: 1, delivery_seq: 14, kind: "resync.required"
  }, missing.lastSeq);
  assert.equal(resync.dropped, undefined);
  assert.equal(resync.needsRefresh, true);
});

test("global seq jumps are normal; only delivery_seq gaps mean loss", () => {
  const current = { ...snapshot(), session: { id: "session-b" } };
  // 两次投递之间别会话产生了事件：全局 seq 跳号、投递序号连续 → 不得 resync。
  const jumped = applyEvent(current, {
    protocol_version: 1, seq: 40, delivery_seq: 12, revision: 3, kind: "message.added",
    session_id: "session-b",
    payload: { id: "msg-b", role: "user", content: "hello" }
  }, 11);
  assert.equal(jumped.needsRefresh, false);
  assert.equal(jumped.lastSeq, 12);
  assert.equal(jumped.snapshot.conversation.length, 2);

  const lost = applyEvent(jumped.snapshot, {
    protocol_version: 1, seq: 44, delivery_seq: 14, revision: 4, kind: "task.changed",
    session_id: "session-b",
    payload: { task_id: "task-1", task: { id: "task-1", status: "pending" } }
  }, jumped.lastSeq);
  assert.equal(lost.needsRefresh, true);
});

test("resync.required is an instruction: it must beat delivery_seq dedup", () => {
  // 场景：宿主补不齐缺口时发 resync.required，其 delivery_seq 是本订阅的投递水位，
  // 可能等于甚至小于渲染层已应用的水位（例如刚换过订阅、或渲染层已应用更高序号）。
  // 若先走"seq<=lastSeq 即重复"的判定，这条指令会被静默吞掉：整份重拉永不发生，
  // 视图停在旧内容上，而回执还会把"不需要补投"坐实给宿主。
  const applied = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 6, kind: "resync.required"
  }, 20);
  assert.equal(applied.dropped, undefined);
  assert.equal(applied.needsRefresh, true);
  assert.equal(applied.lastSeq, 6, "水位要对齐到宿主给的值，缺口到此收敛");

  // 缺口起点下发来的对齐指令同理（seq 远小于已应用水位）。
  const behind = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 3, kind: "resync.required"
  }, 9);
  assert.equal(behind.needsRefresh, true);
  assert.equal(behind.lastSeq, 3);
});

test("flags sequence gaps for incremental replay and unknown events for resync", () => {
  // 缺口刻意不推进 lastSeq：宿主先按 delivery_seq 增量补取（C4），补不齐才整份
  // 重拉，重拉后落到 gapSeq。
  const gap = applyEvent(snapshot(), { protocol_version: 1, delivery_seq: 4, kind: "message.delta" }, 2);
  assert.equal(gap.needsRefresh, true);
  assert.equal(gap.gap, true);
  assert.equal(gap.lastSeq, 2);
  assert.equal(gap.gapSeq, 4);

  // 未知事件类型不是缺口，补取补不回来：直接整份重拉并把水位推到该处。
  const unknown = applyEvent(snapshot(), { protocol_version: 1, delivery_seq: 5, kind: "future.event" }, 4);
  assert.equal(unknown.needsRefresh, true);
  assert.equal(unknown.gap, undefined);
  assert.equal(unknown.lastSeq, 5);

  // 没有 delivery_seq 的事件无法定位区间：按缺口上报，但水位只能停在已知处。
  const unnumbered = applyEvent(snapshot(), { protocol_version: 1, kind: "message.delta" }, 3);
  assert.equal(unnumbered.gap, true);
  assert.equal(unnumbered.lastSeq, 3);
  assert.equal(unnumbered.gapSeq, 3);
});

test("rejects incompatible events without mutating state", () => {
  const current = snapshot();
  const result = applyEvent(current, { protocol_version: 9, delivery_seq: 1, kind: "message.added" });
  assert.equal(result.snapshot, current);
  assert.match(result.error.message, /不受支持/);
});

test("ignores events already represented by an authoritative snapshot", () => {
  const current = { ...snapshot(), revision: 4, conversation: [{ id: "assistant-1", role: "assistant", content: "AB" }] };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 7, revision: 4, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  }, 6, 4);

  assert.equal(result.needsRefresh, false);
  assert.equal(result.lastSeq, 7);
  assert.equal(result.changed, undefined);
  assert.equal(result.snapshot.conversation[0].content, "AB");
});

test("applies sibling events sharing a revision above the snapshot floor", () => {
  const first = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "chat-1", kind: "message.added",
    payload: { id: "user-1", role: "user", content: "question" }
  }, 0, 1);
  const second = applyEvent(first.snapshot, {
    protocol_version: 1, delivery_seq: 2, revision: 2, request_id: "chat-1", kind: "message.added",
    payload: { id: "assistant-2", role: "assistant", content: "" }
  }, first.lastSeq, 1);

  assert.equal(second.needsRefresh, false);
  assert.deepEqual(second.snapshot.conversation.slice(-2).map(message => message.id), ["user-1", "assistant-2"]);
});

test("applies runtime and interaction events", () => {
  const runtime = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "runtime.changed", payload: {
      model: "next",
      plan: { name: "build", status: "running", progress: 0.5, nodes: [{ id: "test", status: "running" }] }
    }
  });
  assert.equal(runtime.snapshot.runtime.model, "next");
  assert.equal(runtime.snapshot.runtime.plan.nodes[0].status, "running");
  assert.equal(runtime.changed, "runtime.changed");

  const opened = applyEvent(runtime.snapshot, {
    protocol_version: 1, delivery_seq: 2, revision: 3, kind: "interaction.opened", payload: { id: "approval-1" }
  }, runtime.lastSeq);
  assert.equal(opened.snapshot.interaction.id, "approval-1");

  const closed = applyEvent(opened.snapshot, {
    protocol_version: 1, delivery_seq: 3, revision: 4, kind: "interaction.closed"
  }, opened.lastSeq);
  assert.equal(closed.snapshot.interaction, null);
});

test("applies worktable.changed without deep-cloning the plan", () => {
  const current = {
    ...snapshot(),
    runtime: {
      model: "test",
      plan: { status: "running", progress: 0, nodes: [{ id: "n1", status: "running" }], edges: [] },
      work_table: [{ id: "plan:n1", phase: "plan", task: "旧", status: "pending" }]
    }
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "worktable.changed",
    payload: { items: [
      { id: "plan:n1", phase: "plan", task: "新", status: "running", trace: [{ status: "running", operation: "node.lifecycle" }] },
      { id: "todo:0", phase: "tasklist", task: "a", status: "doing" }
    ], batches: [
      { id: "chat-1", label: "2026-08-23 09:15", created_at: "2026-08-23T09:15:00Z", counts: { all: 2, todo: 1, plan: 1 } }
    ] }
  });
  assert.equal(result.needsRefresh, false);
  assert.equal(result.changed, "worktable.changed");
  assert.equal(result.snapshot.runtime.work_table.length, 2);
  assert.equal(result.snapshot.runtime.work_table[0].task, "新");
  assert.equal(result.snapshot.runtime.work_table_batches.length, 1);
  assert.equal(result.snapshot.runtime.work_table_batches[0].id, "chat-1");
  // 结构共享：worktable.changed 只替换 work_table，plan 对象引用不变（无深拷贝）。
  assert.equal(result.snapshot.runtime.plan, current.runtime.plan);
  assert.equal(current.runtime.work_table[0].task, "旧");
});

test("worktable.changed without batches keeps existing batch headers", () => {
  const current = {
    ...snapshot(),
    runtime: {
      work_table: [],
      work_table_batches: [{ id: "chat-1", label: "批次A", counts: { all: 0 } }]
    }
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "worktable.changed",
    payload: {
      items: [{ id: "task:1", phase: "task", task: "t", status: "pending", kind: "task", batch_id: "chat-1" }]
    }
  });
  assert.equal(result.needsRefresh, false);
  assert.equal(result.snapshot.runtime.work_table.length, 1);
  assert.equal(result.snapshot.runtime.work_table_batches.length, 1);
  assert.equal(result.snapshot.runtime.work_table_batches[0].id, "chat-1");
});

test("worktable.changed carries subagent tree only when the payload includes it", () => {
  const current = {
    ...snapshot(),
    runtime: {
      work_table: [],
      subagent_tree: [{ id: "main", status: "running", children: [{ id: "old", status: "running" }] }]
    }
  };
  // 带树：子代理树随表格增量刷新（运行中"行先到、树未到"的修复面）。
  const withTree = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "worktable.changed",
    payload: {
      items: [{ id: "subagent:s1", phase: "subagent", task: "调研", status: "running", kind: "subagent", source_id: "s1" }],
      subagent_tree: [{ id: "main", status: "running", children: [{ id: "s1", status: "running", goal: "调研" }] }]
    }
  });
  assert.equal(withTree.needsRefresh, false);
  assert.equal(withTree.snapshot.runtime.subagent_tree[0].children[0].id, "s1");
  // 结构共享：树以外不变，且旧快照未被就地改写。
  assert.equal(current.runtime.subagent_tree[0].children[0].id, "old");

  // 缺省 / null：保留既有树（表格增量不一定携带树）。
  for (const payload of [
    { items: [] },
    { items: [], subagent_tree: null }
  ]) {
    const kept = applyEvent(withTree.snapshot, {
      protocol_version: 1, delivery_seq: 2, revision: 3, kind: "worktable.changed", payload
    });
    assert.equal(kept.needsRefresh, false);
    assert.equal(kept.snapshot.runtime.subagent_tree[0].children[0].id, "s1");
  }

  // 空数组：树已清空（后端 ClearSubagentTree / 会话切换的显式增量）。
  const cleared = applyEvent(withTree.snapshot, {
    protocol_version: 1, delivery_seq: 3, revision: 4, kind: "worktable.changed",
    payload: { items: [], subagent_tree: [] }
  });
  assert.deepEqual(cleared.snapshot.runtime.subagent_tree, []);
});

test("applies task.changed as a single-row upsert", () => {
  const current = {
    ...snapshot(),
    runtime: {
      work_table: [
        { id: "plan:n1", phase: "plan", task: "旧", status: "pending" },
        { id: "todo:0", phase: "tasklist", task: "a", status: "doing" }
      ]
    }
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "task.changed",
    payload: { task_id: "plan:n1", task: { id: "plan:n1", phase: "plan", task: "新", status: "retry", retry_count: 2 } }
  });
  assert.equal(result.needsRefresh, false);
  assert.equal(result.changed, "task.changed");
  assert.equal(result.snapshot.runtime.work_table.length, 2);
  assert.equal(result.snapshot.runtime.work_table[0].status, "retry");
  assert.equal(result.snapshot.runtime.work_table[0].retry_count, 2);
  assert.equal(result.snapshot.runtime.work_table[1].task, "a");
  assert.equal(current.runtime.work_table[0].status, "pending"); // 旧快照不变

  // 未知 task_id → 插入新行（add 语义）。
  const added = applyEvent(result.snapshot, {
    protocol_version: 1, delivery_seq: 2, revision: 3, kind: "task.changed",
    payload: { task_id: "task:9", task: { id: "task:9", phase: "task", task: "新任务", status: "pending" } }
  }, result.lastSeq);
  assert.equal(added.snapshot.runtime.work_table.length, 3);
  assert.equal(added.snapshot.runtime.work_table[2].id, "task:9");
});

test("subagent updates share unchanged sibling nodes instead of cloning the whole plan", () => {
  const sibling = { id: "sibling", status: "pending", tool_events: [] };
  const current = {
    ...snapshot(),
    runtime: {
      plan: {
        status: "running", progress: 0,
        nodes: [{ id: "root", status: "running", children: [{ id: "worker", status: "queued", tool_events: [] }, sibling] }],
        edges: []
      }
    }
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "subagent.changed",
    payload: {
      node_id: "worker", plan_status: "running", progress: 0.5,
      node: { id: "worker", label: "Worker", status: "running", tool_events: [], children: [] }
    }
  });
  // 未命中的兄弟节点保持同一对象引用（路径级结构共享，非整树克隆）。
  assert.equal(result.snapshot.runtime.plan.nodes[0].children[1], sibling);
  assert.equal(current.runtime.plan.nodes[0].children[0].status, "queued");
});

test("applies recursive subagent lifecycle and tool events without mutating the previous snapshot", () => {
  const current = {
    ...snapshot(),
    runtime: {
      plan: {
        status: "running", progress: 0,
        nodes: [{ id: "root", status: "running", children: [{ id: "worker", status: "queued", tool_events: [] }] }],
        edges: []
      }
    }
  };
  const lifecycle = applyEvent(current, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "subagent.changed",
    payload: {
      node_id: "worker", plan_status: "running", progress: 0.5,
      node: { id: "worker", label: "Worker", status: "worktree_creating", tool_events: [], children: [] }
    }
  });
  const started = applyEvent(lifecycle.snapshot, {
    protocol_version: 1, delivery_seq: 2, revision: 3, kind: "subagent.tool.started",
    payload: { id: "subtool-1", node_id: "worker", name: "read_file", status: "running" }
  }, lifecycle.lastSeq);
  const completed = applyEvent(started.snapshot, {
    protocol_version: 1, delivery_seq: 3, revision: 4, kind: "subagent.tool.completed",
    payload: { id: "subtool-1", node_id: "worker", name: "read_file", status: "success", result: "done" }
  }, started.lastSeq);

  const worker = completed.snapshot.runtime.plan.nodes[0].children[0];
  assert.equal(worker.status, "worktree_creating");
  assert.equal(worker.tool_events.length, 1);
  assert.equal(worker.tool_events[0].status, "success");
  assert.equal(completed.snapshot.runtime.plan.progress, 0.5);
  assert.equal(current.runtime.plan.nodes[0].children[0].status, "queued");
  assert.deepEqual(current.runtime.plan.nodes[0].children[0].tool_events, []);
});

// 状态 owner 到显示面的集成：后台会话的状态变化没有自己的视图订阅，
// 后端发进程级 sessions.changed（空 sid）通知所有显示面重拉权威快照。
test("sessions.changed is process-level and forces a refresh", () => {
  const result = applyEvent(snapshot(), {
    protocol_version: 1, delivery_seq: 1, revision: 0, kind: "sessions.changed"
  }, 0);
  assert.equal(result.needsRefresh, true);
  assert.equal(result.dropped, undefined);
});

// 窗口投影属于后端 view_state：reducer 只追加消息，不再本地截断或推算
// total_messages / history_offset / has_more_history（旧实现在 JS 里复刻了同一
// 套规则，两边一旦漂移就出现"客户端少显示历史"）。权威游标随下一次
// snapshot.changed 重拉到达。
test("leaves window counters and array bounds to the authoritative snapshot", () => {
  let result = {
    snapshot: {
      ...snapshot(),
      conversation_window: 2,
      total_messages: 1,
      history_offset: 0,
      has_more_history: false,
      conversation: [{ id: "m1", role: "assistant", content: "one" }]
    },
    lastSeq: 0
  };
  for (const [index, id] of ["m2", "m3"].entries()) {
    result = applyEvent(result.snapshot, {
      protocol_version: 1, delivery_seq: index + 1, revision: index + 2, kind: "message.added",
      payload: { id, role: "assistant", content: id }
    }, result.lastSeq);
    assert.equal(result.needsRefresh, false);
  }
  assert.deepEqual(result.snapshot.conversation.map(message => message.id), ["m1", "m2", "m3"]);
  assert.equal(result.snapshot.total_messages, 1);
  assert.equal(result.snapshot.history_offset, 0);
  assert.equal(result.snapshot.has_more_history, false);
});

// 回看更早历史（后端把窗口锚定在更早位置）时，尾部新消息不属于可见窗口：
// 无条件 upsert 会把它追加到窗口末尾，视觉上表现为「窗口与尾巴之间缺了一
// 大段」的断层。此时只把事件记为已应用，内容由「回到最新」的基线刷新带回。
test("drops out-of-window messages while browsing earlier history", () => {
  const windowed = {
    ...snapshot(),
    conversation_window: 2,
    total_messages: 6,
    history_offset: 0,
    has_more_history: true,
    conversation: [
      { id: "m1", role: "user", content: "one" },
      { id: "m2", role: "assistant", content: "two" }
    ]
  };
  assert.equal(historyWindowed(windowed), true);

  const added = applyEvent(windowed, {
    protocol_version: 1, delivery_seq: 1, revision: 2, kind: "message.added",
    payload: { id: "m6", role: "assistant", content: "six" }
  }, 0);
  assert.equal(added.needsRefresh, false);
  assert.deepEqual(added.snapshot.conversation.map(message => message.id), ["m1", "m2"]);

  // 窗口内已有消息的 upsert 仍然生效（同一条消息的状态回写不能被吞掉）。
  const updated = applyEvent(added.snapshot, {
    protocol_version: 1, delivery_seq: 2, revision: 3, kind: "tool.completed",
    payload: { id: "m2", role: "assistant", content: "two-updated" }
  }, added.lastSeq);
  assert.equal(updated.snapshot.conversation[1].content, "two-updated");
  assert.equal(updated.snapshot.conversation.length, 2);
});

test("historyWindowed is false while the window still reaches the tail", () => {
  const tail = {
    ...snapshot(),
    total_messages: 3,
    history_offset: 1,
    conversation: [
      { id: "m2", role: "assistant", content: "two" },
      { id: "m3", role: "assistant", content: "three" }
    ]
  };
  assert.equal(historyWindowed(tail), false);
  // system 引导消息不占 durable 序号空间（与后端同一口径）。
  assert.equal(historyWindowed({ ...tail, conversation: [{ id: "s", role: "system", content: "已恢复" }, ...tail.conversation] }), false);
  // 缺游标字段（旧宿主）时不启用窗口判定，保持原 upsert 语义。
  assert.equal(historyWindowed({ ...snapshot(), total_messages: 0 }), false);
  assert.equal(historyWindowed(null), false);
});

// team.changed 的载荷不在快照里（团队事实按需 RPC 拉取），因此后端按 revision=0 发布：
// revision floor 比它新也不能把它丢掉——前端那条**角色会话只读观察面**的读数不随快照
// 翻转（Agent Team 面板已退场，2026-10-12 J-1a；这条事件在前端只剩这一个消费方），
// 丢了就等于视图停在被召唤前的成员表。
test("dispatches team.changed without a snapshot refresh, even above the revision floor", () => {
  const current = { ...snapshot(), revision: 9 };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 12, revision: 0, kind: "team.changed"
  }, 11, 9);
  assert.equal(result.needsRefresh, false);
  assert.equal(result.changed, "team.changed");
  // 事件不携带快照事实：不能把 revision 往下拉。
  assert.equal(result.snapshot.revision, 9);

  // 反面：带 revision 且低于 floor 会被判为"已由权威快照表示"而静默丢弃——这正是
  // 发布端必须用 revision=0 的原因（同 chat.changed）。
  const stale = applyEvent(current, {
    protocol_version: 1, delivery_seq: 13, revision: 3, kind: "team.changed"
  }, 12, 9);
  assert.equal(stale.changed, undefined);
  assert.equal(stale.needsRefresh, false);
});

// teammate.tool.started/completed（员工做工的实时工具活动）与 team.changed 同口径：
// 载荷不进快照（员工的权威记录在角色会话里），后端按 revision=0 发布。丢了它，前端又
// 回到"等这一轮跑完才看得到员工在干什么"；带 revision 则会被"快照已表示"的陈旧判据吃掉。
test("dispatches teammate tool-activity frames without a snapshot refresh", () => {
  const current = { ...snapshot(), revision: 9 };
  const payload = {
    id: "read_file#1#0a1b2c3d", main_session_id: "main-1",
    role_name: "tl", role_session_id: "goal-a2a-tl",
    name: "read_file", status: "running", turn: 1
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 21, revision: 0, kind: "teammate.tool.started", payload
  }, 20, 9);
  assert.equal(result.needsRefresh, false);
  assert.equal(result.changed, "teammate.tool.started");
  assert.equal(result.payload.role_session_id, "goal-a2a-tl");
  assert.equal(result.snapshot.revision, 9);

  // 形状不全（缺调用 ID / 缺角色会话）的帧不认：认了就是让视图按一条不完整的读数重绘。
  const broken = applyEvent(current, {
    protocol_version: 1, delivery_seq: 22, revision: 0, kind: "teammate.tool.completed",
    payload: { name: "read_file" }
  }, 21, 9);
  assert.notEqual(broken.changed, "teammate.tool.completed");
});

// compaction.progress（压缩门禁进度）与 team.changed 同口径：载荷不进快照、按
// revision=0 发布，reducer 只校验形状并把载荷透传给视图侧的进度条。丢了它，用户
// 只看得到"压缩完了"，看不到"压到哪一关"；带 revision 则会被中途的权威快照判成
// 陈旧事件丢掉——一轮压缩的六条进度正是发在快照修订不断上涨的窗口里。
test("dispatches compaction.progress with its payload to the view", () => {
  const current = { ...snapshot(), revision: 9 };
  const payload = {
    state: "running", gate: "assemble", index: 2, total: 6, version: 4, origin: "explicit",
    detail: "assembled=12000 target=9000 autonomous=false"
  };
  const result = applyEvent(current, {
    protocol_version: 1, delivery_seq: 12, revision: 0, kind: "compaction.progress",
    payload: JSON.stringify(payload)
  }, 11, 9);
  assert.equal(result.needsRefresh, false);
  assert.equal(result.changed, "compaction.progress");
  assert.deepEqual(result.payload, payload);
  assert.equal(result.snapshot.revision, 9);
  // 进度不改任何快照事实：换到新快照的只有 revision 之外的一层浅拷贝。
  assert.deepEqual(result.snapshot.conversation, current.conversation);
  assert.equal(current.revision, 9);

  // 反面：形状不合（缺 total/state）无法判进度，退回权威快照——与其他带载荷
  // 的 kind 同一条兜底路径，不静默画一条假进度。
  const broken = applyEvent(current, {
    protocol_version: 1, delivery_seq: 13, revision: 0, kind: "compaction.progress",
    payload: { state: "running" }
  }, 12, 9);
  assert.equal(broken.needsRefresh, true);
  assert.equal(broken.changed, undefined);
});

// ── message.added 的 config 路由元信息（随真相源回填）────────────────────────
//
// 口径：config_role / config_model / config_provider 是消息本体字段（响应落地时
// 由请求解析中间件回填真相源），随 message.added / 快照自然到达——没有独立的
// 瞬态事件，也没有 pending 粘合逻辑。

test("message.added carries config route metadata on the message itself", () => {
  const base = snapshot();
  const added = applyEvent(base, {
    protocol_version: 1, delivery_seq: 20, revision: 2, kind: "message.added",
    payload: { id: "assistant-2", role: "assistant", content: "answer", config_role: "agent", config_model: "glm-5.3-flash", config_provider: "openai" }
  }, 19);
  const attached = added.snapshot.conversation.find(message => message.id === "assistant-2");
  assert.equal(attached.config_role, "agent");
  assert.equal(attached.config_model, "glm-5.3-flash");
  assert.equal(attached.config_provider, "openai");

  // 旧数据/非 assistant 行没有路由字段：缺省 undefined，渲染面按缺省折叠。
  const plain = applyEvent(added.snapshot, {
    protocol_version: 1, delivery_seq: 21, revision: 3, kind: "message.added",
    payload: { id: "user-2", role: "user", content: "next" }
  }, added.lastSeq);
  assert.equal(plain.snapshot.conversation.find(message => message.id === "user-2").config_model, undefined);
});
