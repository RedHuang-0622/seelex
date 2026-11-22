import test from "node:test";
import assert from "node:assert/strict";

import {
  setToolPermissionGroups,
  toolPermissionGroup,
  toolPermissionIcon
} from "./tool-permission-icon.js";

// tool-permission-icon.test.mjs — 钉住「工具名 → 权限组 → 图标」的前端消费口径：
// 目录是唯一数据源（后端权限路由组表的读数），前端不复制任何名字判断；
// 未分封名 / 目录缺失 / 未知组一律回退 terminal。

test("组词表按权限组语义映射图标", () => {
  setToolPermissionGroups({
    read_file: "ro",
    grep_search: "ro",
    write_file: "rw",
    edit_file: "rw",
    todo_done: "rw",
    compact_context: "rw_session",
    computer_click: "rw_desktop",
    bash: "bash",
    task_complete: "ctl",
    scheduled_task_manage: "sched",
    switch_plugin: "adm"
  });
  assert.equal(toolPermissionIcon("read_file"), "search");
  assert.equal(toolPermissionIcon("edit_file"), "pen-line");
  assert.equal(toolPermissionIcon("todo_done"), "pen-line");
  assert.equal(toolPermissionIcon("compact_context"), "pen-line");
  assert.equal(toolPermissionIcon("computer_click"), "mouse-pointer-click");
  assert.equal(toolPermissionIcon("bash"), "terminal");
  assert.equal(toolPermissionIcon("task_complete"), "hourglass");
  // 定时任务运维（调度台账）走日程图标，与 ctl 的编排沙漏分开。
  assert.equal(toolPermissionIcon("scheduled_task_manage"), "calendar_month");
  assert.equal(toolPermissionIcon("switch_plugin"), "puzzle");
});

// 组集合的唯一事实是后端：contract/dto.PermissionGroup* + backend/limit/policy 的
// DefaultPermissionGroupList。2026-11-22 的现状是 8 个组（ssh 已随远端能力删除；
// ro / rw / rw_session / rw_desktop / ctl / sched / adm / bash），这里逐个钉图标，
// 防止新增组只加后端不加前端（图标静默退化成 terminal）。
test("后端当前每个路由组都有专用图标（旧 ssh 组不得残留）", () => {
  const groups = ["ro", "rw", "rw_session", "rw_desktop", "ctl", "sched", "adm", "bash"];
  setToolPermissionGroups(Object.fromEntries(groups.map(group => [`tool_of_${group}`, group])));
  assert.deepEqual(
    groups.map(group => toolPermissionIcon(`tool_of_${group}`)),
    ["search", "pen-line", "pen-line", "mouse-pointer-click", "hourglass", "calendar_month", "puzzle", "terminal"]
  );
  // 已删除的 ssh 通道组不再是合法组词：读到它（旧后端残留目录）按未知组回退。
  setToolPermissionGroups({ old_ssh_tool: "ssh" });
  assert.equal(toolPermissionGroup("old_ssh_tool"), "ssh");
  assert.equal(toolPermissionIcon("old_ssh_tool"), "terminal");
});

test("未分封名与未知组回退 terminal，不猜类别", () => {
  setToolPermissionGroups({ bash: "bash" });
  assert.equal(toolPermissionIcon("some_server__some_tool"), "terminal");
  assert.equal(toolPermissionIcon("definitely_not_a_tool"), "terminal");
  assert.equal(toolPermissionIcon(""), "terminal");
  // 未知组词（目录读数超出前端词表）同样回退，不崩。
  setToolPermissionGroups({ weird_tool: "future_group" });
  assert.equal(toolPermissionIcon("weird_tool"), "terminal");
});

test("目录缺失（旧后端 / 未收到）时整块回退", () => {
  setToolPermissionGroups(null);
  assert.equal(toolPermissionGroup("edit_file"), "");
  assert.equal(toolPermissionIcon("edit_file"), "terminal");
  setToolPermissionGroups(undefined);
  assert.equal(toolPermissionIcon("bash"), "terminal");
  // 数组形态不是合法目录，同样视为未收到。
  setToolPermissionGroups(["bash"]);
  assert.equal(toolPermissionIcon("bash"), "terminal");
});

test("重复设置幂等，后到覆盖先到", () => {
  setToolPermissionGroups({ edit_file: "rw" });
  assert.equal(toolPermissionIcon("edit_file"), "pen-line");
  setToolPermissionGroups({ edit_file: "ro" });
  assert.equal(toolPermissionGroup("edit_file"), "ro");
  assert.equal(toolPermissionIcon("edit_file"), "search");
  setToolPermissionGroups({ edit_file: "rw" });
  assert.equal(toolPermissionIcon("edit_file"), "pen-line");
});
