import { test } from "node:test";
import assert from "node:assert/strict";
import { agentOnlyDockPages, agentOnlySelectors, isDotsMode, renderWorkerJumpBreadcrumb } from "./dot-chat-shell.js";

// dot-chat-shell.test.mjs —— 双形态界面切分判据（v30 M4/D13，S19）：
//   dots 页隐藏终端/权限四档/允许操作电脑/思考强度/轨迹与右栏工程两页；
//   agent 页全量恢复；K→Worker 跨态跳转面包屑。

test("S19：工程专属控件清单覆盖终端/权限四档/桌面开关/思考强度", () => {
  const selectors = agentOnlySelectors();
  for (const id of ["#terminal-button", "#perm-profile-group", "#perm-desktop-toggle", "#reasoning-effort-control"]) {
    assert.ok(selectors.includes(id), `清单必须含 ${id}`);
  }
});

test("S19：右栏工程两页（资源管理器/终端）在 dots 形态隐藏", () => {
  assert.deepEqual(agentOnlyDockPages(), ["explorer-page", "terminal-page"]);
});

test("S19：isDotsMode 读 dataset.workspaceMode（唯一事实源）", () => {
  assert.equal(isDotsMode({ dataset: { workspaceMode: "dots" } }), true);
  assert.equal(isDotsMode({ dataset: { workspaceMode: "agent" } }), false);
  assert.equal(isDotsMode(null), false);
});

test("S19：K→Worker 面包屑带返回键与原指令摘要；无来路不渲染", () => {
  const html = renderWorkerJumpBreadcrumb({ keySessionID: "cs-group-1", summary: "把导出链路提速" });
  assert.ok(html.includes("← 返回原聊天窗口"));
  assert.ok(html.includes("把导出链路提速"));
  assert.ok(html.includes('data-worker-jump-back="cs-group-1"'), "返回键带原会话锚");
  // 无摘要：仍渲染返回键（不含空括号）。
  const bare = renderWorkerJumpBreadcrumb({ keySessionID: "cs-x" });
  assert.ok(bare.includes("← 返回原聊天窗口"));
  assert.ok(!bare.includes("指令：）"));
  // 无来路 = null。
  assert.equal(renderWorkerJumpBreadcrumb(null), null);
  assert.equal(renderWorkerJumpBreadcrumb({}), null);
});

test("S19：面包屑对摘要做 HTML 转义（防注入）", () => {
  const html = renderWorkerJumpBreadcrumb({ keySessionID: "cs-1", summary: '<img src=x onerror="alert(1)">' });
  assert.ok(!html.includes("<img"));
  assert.ok(html.includes("&lt;img"));
});
