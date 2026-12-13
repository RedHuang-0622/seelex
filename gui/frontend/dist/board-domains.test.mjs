import assert from "node:assert/strict";
import test from "node:test";

import { applyEvent } from "./protocol.js";

function snapshot() {
  return {
    protocol_version: 1,
    revision: 1,
    session: { id: "s-1" },
    conversation: [],
    chat: {},
    runtime: { work_table: [], work_table_batches: [] }
  };
}

function boardEvent(board, rows, deliverySeq, extra = {}) {
  return {
    protocol_version: 1,
    delivery_seq: deliverySeq,
    revision: deliverySeq + 1,
    session_id: "s-1",
    kind: "board.changed",
    payload: {
      session_id: "s-1",
      board,
      revision: deliverySeq,
      active_seq: 7,
      persisted_seq: 6,
      mutation: "reset",
      rows,
      ...extra
    }
  };
}

test("board.changed composes WorkTableView from domain boards", () => {
  const todo = applyEvent(snapshot(), boardEvent("todo", [
    { id: "todo:1", task: "todo", status: "doing" }
  ], 1));
  assert.equal(todo.needsRefresh, false);
  assert.equal(todo.snapshot.runtime.work_table.length, 1);

  const task = applyEvent(todo.snapshot, boardEvent("task", [
    { id: "task:1", task: "task", status: "running" }
  ], 2));
  assert.deepEqual(task.snapshot.runtime.work_table.map(row => row.id), ["todo:1", "task:1"]);
  assert.equal(task.snapshot.boards.todo.persisted_seq, 6);
  assert.equal(task.snapshot.boards.task.active_seq, 7);
});

test("board.changed upsert and remove update only their board rows", () => {
  const first = applyEvent(snapshot(), boardEvent("task", [
    { id: "task:1", task: "one", status: "running" },
    { id: "task:2", task: "two", status: "pending" }
  ], 1));
  const upsert = applyEvent(first.snapshot, boardEvent("task", [
    { id: "task:1", task: "one", status: "completed" }
  ], 2, { mutation: "upsert", active_seq: 8, persisted_seq: 8 }));
  assert.equal(upsert.snapshot.runtime.work_table[0].status, "completed");
  assert.equal(upsert.snapshot.runtime.work_table.length, 2);

  const removed = applyEvent(upsert.snapshot, boardEvent("task", [
    { id: "task:2" }
  ], 3, { mutation: "remove", active_seq: 9, persisted_seq: 9 }));
  assert.deepEqual(removed.snapshot.runtime.work_table.map(row => row.id), ["task:1"]);
});

test("board.changed envelope revision is independent from board-local revision", () => {
  const base = snapshot();
  base.revision = 100;
  const event = boardEvent("todo", [
    { id: "todo:1", task: "todo", status: "doing" }
  ], 1);
  event.revision = 101;

  const applied = applyEvent(base, event, 0, 100);
  assert.equal(applied.needsRefresh, false);
  assert.deepEqual(applied.snapshot.runtime.work_table.map(row => row.id), ["todo:1"]);
  assert.equal(applied.snapshot.boards.todo.revision, 1);
});

test("runtime.changed recomposes WorkTableView from domain boards", () => {
  const base = applyEvent(snapshot(), boardEvent("todo", [
    { id: "todo:1", task: "todo", status: "doing" }
  ], 1));
  const runtime = {
    ...base.snapshot.runtime,
    work_table: [],
    boards: [
      {
        session_id: "s-1", board: "todo", revision: 2, active_seq: 8, persisted_seq: 7,
        rows: [{ id: "todo:1", task: "todo", status: "done" }]
      },
      {
        session_id: "s-1", board: "task", revision: 1, active_seq: 8, persisted_seq: 7,
        rows: [{ id: "task:1", task: "task", status: "running" }]
      }
    ]
  };
  const result = applyEvent(base.snapshot, {
    protocol_version: 1,
    delivery_seq: 2,
    revision: 9,
    session_id: "s-1",
    kind: "runtime.changed",
    payload: runtime
  }, 1);

  assert.equal(result.needsRefresh, false);
  assert.deepEqual(result.snapshot.runtime.work_table.map(row => row.id), ["todo:1", "task:1"]);
  assert.equal(result.snapshot.runtime.work_table[0].status, "done");
  assert.equal(result.snapshot.runtime.board_watermarks.todo.persisted_seq, 7);
});

test("retired teamwork board event is ignored without disturbing WorkTableView", () => {
  const before = applyEvent(snapshot(), boardEvent("task", [
    { id: "task:1", task: "task", status: "running" }
  ], 1));
  const team = applyEvent(before.snapshot, boardEvent("teamwork", [], 2, {
    payload: { team_id: "team-1", members: [] }
  }));
  assert.deepEqual(team.snapshot.runtime.work_table.map(row => row.id), ["task:1"]);
  assert.equal(team.snapshot.runtime.teamwork_board, undefined);
});
