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

test("1. Waiting：刚提交尚无 assistant delta/thinking/tool", () => {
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
  assert.equal(status.label, "Waiting…");
  assert.equal(status.detail, "");
});

test("2. Thinking：reasoning_content 流式阶段且尚无正文", () => {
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
  assert.equal(status.label, "Thinking…");
  assert.equal(status.detail, "");
});

test("3. Generating：assistant 正文输出阶段", () => {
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
  assert.equal(status.label, "Generating…");
  assert.equal(status.detail, "");
});

test("4. 正在执行工具：仅简洁英文动词短语，不拼接命令/文件路径/参数", () => {
  assert.equal(
    formatToolActivity({ name: "bash", arguments: JSON.stringify({ command: "Get-ChildItem -Recurse" }) }),
    "Running bash…"
  );
  assert.equal(
    formatToolActivity({ name: "run_command", arguments: JSON.stringify({ command: "go test ./..." }) }),
    "Running bash…"
  );
  assert.equal(
    formatToolActivity({ name: "read_file", arguments: JSON.stringify({ path: "docs/README.md" }) }),
    "Reading file…"
  );
  assert.equal(
    formatToolActivity({ name: "edit_file", arguments: JSON.stringify({ file_path: "contract/dto/completion.go" }) }),
    "Editing file…"
  );
  assert.equal(
    formatToolActivity({ name: "grep_search", arguments: JSON.stringify({ query: "FilterSuggestions" }) }),
    "Searching…"
  );
  assert.equal(
    formatToolActivity({ name: "web_search", arguments: JSON.stringify({ query: "golang context" }) }),
    "Searching web…"
  );
  assert.equal(
    formatToolActivity({ name: "fetch_url", arguments: JSON.stringify({ url: "https://example.com" }) }),
    "Searching web…"
  );
  assert.equal(
    formatToolActivity({ name: "custom_tool", arguments: JSON.stringify({ target: "foo" }) }),
    "Running custom_tool…"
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
      runtime: {
        subagent_lists: [{
          session_id: "s1",
          subsessions: [{ sub_id: "sub-1", session_id: "sub-1", status: "running", title: "长目标说明" }]
        }]
      }
    }
  });
  assert.equal(singleTool.kind, "tool");
  assert.equal(singleTool.label, "Running bash…");
  assert.equal(singleTool.detail, "");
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
  assert.equal(parallelTools.label, "Running 3 tools…");
  assert.equal(parallelTools.detail, "");
  assert.equal(parallelTools.counts.tools, 3);
});

test("5. 多个子代理运行中（嵌套回执 + 会话过滤 + work_table 去重）", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "main-1" },
      chat: { running: true },
      conversation: [{ id: "m1", role: "user", content: "并行排查" }],
      runtime: {
        subagent_lists: [
          {
            session_id: "main-1",
            subsessions: [
              { sub_id: "sub-1", session_id: "sub-1", status: "running", title: "排查超时" },
              { sub_id: "sub-3", session_id: "sub-3", status: "pending", title: "查 telemetry" },
              { sub_id: "sub-4", session_id: "sub-4", status: "running", title: "写测试" },
              { sub_id: "sub-done", session_id: "sub-done", status: "completed", title: "已完成" }
            ]
          },
          {
            session_id: "sub-1",
            subsessions: [{ sub_id: "sub-2", session_id: "sub-2", status: "running", title: "查 hub" }]
          },
          {
            session_id: "main-2",
            subsessions: [{ sub_id: "sub-other", session_id: "sub-other", status: "running", title: "其他会话" }]
          }
        ],
        work_table: [
          // sub-1 已在回执中统计，不应重复计数
          { id: "subagent:sub-1", source_id: "sub-1", session_id: "main-1", kind: "subagent", status: "running", task: "排查超时" }
        ]
      }
    }
  });
  assert.equal(status.kind, "subagent");
  assert.equal(status.label, "4 subagents running");
  assert.equal(status.detail, "");
  assert.equal(status.badge, "4 subagents");
  assert.equal(status.counts.subagents, 4);
});

test("6. 单个子代理运行中：不附带目标长文，即使主回合 chat.running=false 也持续显示", () => {
  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "main-1" },
      chat: { running: false },
      conversation: [],
      runtime: {
        subagent_lists: [{
          session_id: "main-1",
          subsessions: [{ sub_id: "sub-1", session_id: "sub-1", status: "running", title: "验证跨进程 E2E" }]
        }]
      }
    }
  });
  assert.equal(status.active, true);
  assert.equal(status.kind, "subagent");
  assert.equal(status.label, "1 subagent running");
  assert.equal(status.detail, "");
});

test("7. 后台任务运行中：bg_jobs 与 work_table task（不附带命令/摘要）", () => {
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
  assert.equal(multiBg.label, "2 background jobs running");
  assert.equal(multiBg.detail, "");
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
  assert.equal(singleBg.label, "1 background job running");
  assert.equal(singleBg.detail, "");
});

test("8. 会话激活与等待用户审批优先于工具与子代理", () => {
  const activating = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: false, activation_pending: true },
      runtime: {}
    }
  });
  assert.equal(activating.kind, "activating");
  assert.equal(activating.label, "Starting session…");
  assert.equal(activating.detail, "");

  const status = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      interaction: { id: "int-1", session_id: "s1", tool_name: "bash", title: "执行命令", question: "是否允许执行？" },
      conversation: [
        { id: "m1", role: "tool", tool: { id: "t1", name: "bash", status: "running" } }
      ],
      runtime: {
        subagent_lists: [{
          session_id: "s1",
          subsessions: [{ sub_id: "sub-1", session_id: "sub-1", status: "running", title: "x" }]
        }]
      }
    }
  });
  assert.equal(status.kind, "approval");
  assert.equal(status.label, "Awaiting approval…");
  assert.equal(status.detail, "");
});

test("9. 上下文压缩：显式压缩与后台异步压缩区分（不附带门禁解释）", () => {
  const explicit = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: true }, runtime: {} },
    compactionProgress: { state: "running", origin: "explicit", gate: "assemble", index: 2, total: 7, detail: "门禁说明" }
  });
  assert.equal(explicit.kind, "compaction");
  assert.equal(explicit.label, "Compacting context…");
  assert.equal(explicit.detail, "");
  assert.equal(explicit.badge, "2/7");

  const asyncAuto = deriveActivityStatus({
    snapshot: { session: { id: "s1" }, chat: { running: false }, runtime: {} },
    compactionProgress: { state: "running", origin: "auto", gate: "frame", index: 5, total: 7, detail: "异步门禁" }
  });
  assert.equal(asyncAuto.active, true);
  assert.equal(asyncAuto.kind, "compaction");
  assert.equal(asyncAuto.label, "Async compacting…");
  assert.equal(asyncAuto.detail, "");
});

test("10. 空闲态、错误态与 HTML 安全转义（蓝色状态条不渲染 detail 论证）", () => {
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
    label: "4 subagents running",
    detail: ""
  });
  assert.match(runningHtml, /data-activity-kind="subagent"/);
  assert.match(runningHtml, /data-shimmer-text="4 subagents running"/);
  assert.doesNotMatch(runningHtml, /runtime-activity-detail/);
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

test("12. 已配对 tool_result 或回合已结束时不再误报 Running N tools…（后台任务优先显示）", () => {
  // 场景 A：回合还在跑，t1 已有 tool_result，只剩 t2 在跑
  const pairedStatus = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: true },
      conversation: [
        { id: "u1", role: "user", content: "执行" },
        { id: "m1", role: "tool", tool: { id: "t1", name: "bash", status: "running" } },
        { id: "m2", role: "tool_result", tool: { id: "t1", name: "bash", status: "success", result: "ok" } },
        { id: "m3", role: "tool", tool: { id: "t2", name: "read_file", status: "running" } }
      ],
      runtime: {}
    }
  });
  assert.equal(pairedStatus.kind, "tool");
  assert.equal(pairedStatus.label, "Reading file…");
  assert.equal(pairedStatus.counts.tools, 1);

  // 场景 B：主回合已结束 (chat.running=false)，即使残留未配对的 running 工具，
  // 状态条也不得显示 Running N tools…，而应准确反映后台任务
  const bgStatus = deriveActivityStatus({
    snapshot: {
      session: { id: "s1" },
      chat: { running: false },
      conversation: [
        { id: "u1", role: "user", content: "执行" },
        { id: "m1", role: "tool", tool: { id: "t1", name: "bash", status: "running" } },
        { id: "m2", role: "tool", tool: { id: "t2", name: "read_file", status: "running" } }
      ],
      runtime: {
        bg_jobs: [
          { id: "bg-1", session_id: "s1", status: "running", summary: "全量单元测试" }
        ]
      }
    }
  });
  assert.equal(bgStatus.kind, "bg_job");
  assert.equal(bgStatus.label, "1 background job running");
  assert.equal(bgStatus.counts.tools, 0);
});
