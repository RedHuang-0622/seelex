import test from "node:test";
import assert from "node:assert/strict";

import {
  collectActiveBackgroundJobs,
  collectActiveSubagents,
  collectRunningTools,
  deriveActivityStatus,
  formatToolActivity,
  renderActivityBanner
} from "./activity-status.js";

test("1. 等待模型首字：刚提交尚无 assistant delta/thinking/tool", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [{ id: "m1", role: "user", content: "帮我检查一下测试" }],
      runtime: {}
    },
    streamPhase: "waiting"
  });
  assert.equal(status.active, true);
  assert.equal(status.kind, "waiting");
  assert.equal(status.phase, "waiting");
  assert.equal(status.label, "等待模型首字…");
});

test("2. 正在思考：reasoning_content 流式阶段且尚无正文", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [
        { id: "m1", role: "user", content: "分析根因" },
        { id: "m2", role: "assistant", reasoning_content: "先看下 contract/dto/completion.go..." }
      ],
      runtime: {}
    },
    streamPhase: "receiving"
  });
  assert.equal(status.kind, "thinking");
  assert.equal(status.phase, "receiving");
  assert.equal(status.label, "正在思考…");
});

test("3. 正在生成回复：assistant 正文输出阶段", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [
        { id: "m1", role: "user", content: "写个总结" },
        { id: "m2", role: "assistant", reasoning_content: "思考完毕", content: "根因如下：" }
      ],
      runtime: {}
    },
    streamPhase: "receiving"
  });
  assert.equal(status.kind, "streaming");
  assert.equal(status.phase, "receiving");
  assert.equal(status.label, "正在生成回复…");
});

test("4. 正在执行工具：bash / read_file / edit_file / grep / 多工具并行", () => {
  assert.equal(
    formatToolActivity({ name: "bash", arguments: JSON.stringify({ command: "go test ./..." }) }),
    "正在执行 bash · go test ./..."
  );
  assert.equal(
    formatToolActivity({ name: "read_file", arguments: JSON.stringify({ path: "docs/README.md" }) }),
    "正在读取 README.md"
  );
  assert.equal(
    formatToolActivity({ name: "edit_file", arguments: JSON.stringify({ file_path: "contract/dto/completion.go" }) }),
    "正在编辑 completion.go"
  );
  assert.equal(
    formatToolActivity({ name: "grep_search", arguments: JSON.stringify({ query: "FilterSuggestions" }) }),
    "正在搜索 FilterSuggestions"
  );

  const singleTool = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [
        { id: "m1", role: "user", content: "跑单测" },
        {
          id: "m2",
          role: "tool",
          tool: { id: "t1", name: "bash", status: "running", arguments: "{\"command\":\"go test ./...\"}" }
        }
      ],
      runtime: {}
    }
  });
  assert.equal(singleTool.kind, "tool");
  assert.equal(singleTool.label, "正在执行 bash · go test ./...");
  assert.equal(singleTool.counts.tools, 1);

  const parallelTools = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [
        { id: "m1", role: "user", content: "查两处代码" },
        { id: "m2", role: "tool", tool: { id: "t1", name: "bash", status: "running" } },
        { id: "m3", role: "tool", tool: { id: "t2", name: "read_file", status: "running" } },
        { id: "m4", role: "tool", tool: { id: "t3", name: "grep", status: "running" } }
      ],
      runtime: {}
    }
  });
  assert.equal(parallelTools.kind, "tool");
  assert.equal(parallelTools.label, "正在并行执行 3 个工具 · bash, read_file…");
  assert.equal(parallelTools.counts.tools, 3);
});

test("5. 多个子代理运行中（嵌套 subagent_tree + 会话过滤 + work_table 去重）", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "main-1" },
      chat: { running: true },
      conversation: [{ id: "m1", role: "user", content: "并行排查" }],
      runtime: {
        subagent_tree: [
          {
            id: "sub-1",
            main_session_id: "main-1",
            status: "running",
            goal: "排查超时",
            children: [
              { id: "sub-2", main_session_id: "main-1", status: "running", goal: "查 hub" }
            ]
          },
          { id: "sub-3", main_session_id: "main-1", status: "pending", goal: "查 telemetry" },
          { id: "sub-4", main_session_id: "main-1", status: "running", goal: "写测试" },
          { id: "sub-done", main_session_id: "main-1", status: "completed", goal: "已完成" },
          { id: "sub-other", main_session_id: "main-2", status: "running", goal: "其他会话" }
        ],
        work_table: [
          // sub-1 已在 subagent_tree 中统计，不应重复计数
          { id: "subagent:sub-1", source_id: "sub-1", session_id: "main-1", kind: "subagent", status: "running", task: "排查超时" }
        ]
      }
    }
  });
  assert.equal(status.kind, "subagent");
  assert.equal(status.label, "4 个子代理运行中");
  assert.equal(status.badge, "4 subagents");
  assert.equal(status.counts.subagents, 4);
});

test("6. 单个子代理运行中：带目标摘要，即使主回合 chat.running=false 也持续显示", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "main-1" },
      chat: { running: false },
      conversation: [],
      runtime: {
        subagent_tree: [
          { id: "sub-1", main_session_id: "main-1", status: "running", goal: "验证跨进程 E2E" }
        ]
      }
    }
  });
  assert.equal(status.active, true);
  assert.equal(status.kind, "subagent");
  assert.equal(status.label, "等待 1 个子代理完成 · 验证跨进程 E2E");
});

test("7. 后台任务运行中：bg_jobs 与 work_table task", () => {
  const multiBg = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [],
      runtime: {
        bg_jobs: [
          { id: "bg-1", session_id: "s1", tool: "bash", status: "running", summary: "go test ./..." },
          { id: "bg-2", session_id: "s1", tool: "bash", status: "running", summary: "npm test" }
        ]
      }
    }
  });
  assert.equal(multiBg.kind, "bg_job");
  assert.equal(multiBg.label, "2 个后台任务运行中 (bash)");
  assert.equal(multiBg.counts.bgJobs, 2);

  const singleBg = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: false },
      conversation: [],
      runtime: {
        work_table: [
          { id: "task:1", session_id: "s1", kind: "task", status: "doing", task: "构建发行包" }
        ]
      }
    }
  });
  assert.equal(singleBg.active, true);
  assert.equal(singleBg.kind, "bg_job");
  assert.equal(singleBg.label, "1 个后台任务运行中 · 构建发行包");
});

test("8. 等待用户审批优先于工具与子代理", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      interaction: { id: "int-1", session_id: "s1", tool_name: "bash", title: "执行命令" },
      conversation: [
        { id: "m1", role: "tool", tool: { id: "t1", name: "bash", status: "running" } }
      ],
      runtime: {
        subagent_tree: [{ id: "sub-1", main_session_id: "s1", status: "running", goal: "x" }]
      }
    }
  });
  assert.equal(status.kind, "approval");
  assert.equal(status.label, "等待用户审批 · bash");
});

test("9. 上下文压缩：显式压缩与后台异步压缩区分", () => {
  const explicit = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: true }, runtime: {} },
    compactionProgress: { state: "running", origin: "explicit", gate: "assemble", index: 2, total: 7 }
  });
  assert.equal(explicit.kind, "compaction");
  assert.equal(explicit.label, "正在压缩上下文 · 装配压缩上下文");
  assert.equal(explicit.badge, "2/7");

  const asyncAuto = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: false }, runtime: {} },
    compactionProgress: { state: "running", origin: "auto", gate: "frame", index: 5, total: 7 }
  });
  assert.equal(asyncAuto.active, true);
  assert.equal(asyncAuto.kind, "compaction");
  assert.equal(asyncAuto.label, "后台异步压缩中 · 渲染 checkpoint 帧");
});

test("10. 空闲态、错误态与 HTML 安全转义", () => {
  const idle = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: false }, runtime: {} }
  });
  assert.equal(idle.active, false);
  assert.equal(idle.kind, "idle");
  assert.equal(renderActivityBanner(idle), "");

  const err = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: false, error: "<script>alert(1)</script>" }, runtime: {} }
  });
  assert.equal(err.kind, "error");
  const errHtml = renderActivityBanner(err);
  assert.match(errHtml, /role="alert"/);
  assert.ok(!errHtml.includes("<script>"));
  assert.ok(errHtml.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));

  const runningHtml = renderActivityBanner({
    active: true,
    kind: "subagent",
    phase: "waiting",
    label: "4 个子代理运行中",
    detail: "排查 <tag>"
  });
  assert.match(runningHtml, /data-activity-kind="subagent"/);
  assert.match(runningHtml, /data-shimmer-text="4 个子代理运行中"/);
  assert.ok(!runningHtml.includes("<tag>"));
});

test("11. 历史回合未收口的旧工具不污染当前新回合", () => {
  const tools = collectRunningTools([
    { id: "u1", role: "user", content: "第一轮" },
    { id: "t-old", role: "tool", tool: { id: "old", name: "bash", status: "running" } },
    { id: "u2", role: "user", content: "第二轮" }
  ]);
  assert.equal(tools.length, 0);
  assert.equal(collectActiveSubagents({}, "s1").length, 0);
  assert.equal(collectActiveBackgroundJobs({}, "s1").length, 0);
});
