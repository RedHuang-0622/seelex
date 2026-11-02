import test from "node:test";
import assert from "node:assert/strict";
import {
  renderSubagentPanel,
  subagentCounts,
  subagentRows,
  subagentStateLabel,
  subsessionTime,
} from "./subagent-panel.js";

// 这两份回执是 `gui/subagent_list_wire_test.go` 打出来的**回执原文**
// （真板子 + 真宿主 + 真驱动）；这里只把字段名与形状拿过来做渲染判据。
const runningReceipt = {
  session_id: "sess-parent",
  subsessions: [
    {
      sub_id: "impl-1", pid: 4242, epoch: 1, role: "impl", kind: "subagent",
      parent_upid: "sess-parent|e1|p4242|2026-11-02T10:15:49Z", work_item_id: "wi-m3-front",
      state: "running", seq: 2, updated_at: "2026-11-02T10:16:49Z",
    },
    {
      sub_id: "arch-1", pid: 4243, epoch: 1, role: "arch", kind: "teammate",
      parent_upid: "sess-parent|e1|p4242|2026-11-02T10:15:49Z", work_item_id: "wi-m3-list",
      // state / seq 缺席：还没推进度（老宿主与"刚起还没报"都是这个形状）
      updated_at: "2026-11-02T10:16:49Z",
    },
  ],
};

test("list renders every SubsessionSummary field and no invented ones", () => {
  const html = renderSubagentPanel(runningReceipt);
  assert.match(html, /data-subagent-panel/);
  assert.match(html, /data-subagent-session="sess-parent"/);
  // 身份六格 + state + seq 全都在
  assert.match(html, /data-subagent-row="impl-1"/);
  assert.match(html, /impl/);
  assert.match(html, /subagent/);
  assert.match(html, /4242/);
  assert.match(html, /wi-m3-front/);
  assert.match(html, /运行/);
  assert.match(html, /class="subagent-cell-seq">2</);
  // 第二条的 kind 是 teammate，状态缺席时写"未上报"（不写成"运行"）
  assert.match(html, /data-subagent-row="arch-1"/);
  assert.match(html, /teammate/);
  assert.match(html, /未上报/);
  // 不自造字段：回执里没有的东西不许出现在面板里
  assert.doesNotMatch(html, /role_name/);
  assert.doesNotMatch(html, /host\.query/);
});

test("detail is the selected row's progress summary (state/seq/updated_at)", () => {
  const first = renderSubagentPanel(runningReceipt, { selectedIndex: 0 });
  assert.match(first, /data-subagent-detail="impl-1"/);
  assert.match(first, /class="subagent-detail-state">运行</);
  assert.match(first, /class="subagent-detail-seq">seq 2</);
  assert.match(first, /class="subagent-detail-updated">更新 2026-11-02 10:16</);

  const second = renderSubagentPanel(runningReceipt, { selectedIndex: 1 });
  assert.match(second, /data-subagent-detail="arch-1"/);
  assert.match(second, /class="subagent-detail-state">未上报</);
  assert.match(second, /class="subagent-detail-seq">seq 0</);
  // 选中行越界被钳住（不会渲染出 undefined）
  const clamped = renderSubagentPanel(runningReceipt, { selectedIndex: 99 });
  assert.match(clamped, /data-subagent-detail="arch-1"/);
});

test("updated_at 缺席（v6 起 nil 不落键）就写 —，不把零值时刻画出来", () => {
  // `SubsessionSummary.UpdatedAt` 从 v6 起是 `*time.Time`：nil → 整个 `updated_at`
  // 键不出现在回执里。渲染层必须把"键不在"说成"没上报"，而不是显示
  // `0001-01-01 00:00`（那是过去 `time.Time` + omitempty 的老毛病）。
  const noUpdatedAt = {
    session_id: "sess-parent",
    subsessions: [{ sub_id: "impl-1", pid: 4242, role: "impl", kind: "subagent", state: "running", seq: 2 }],
  };
  const rows = subagentRows(noUpdatedAt);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].updatedAt, "");
  const html = renderSubagentPanel(noUpdatedAt);
  assert.match(html, /class="subagent-detail-updated">更新 —</);
  assert.doesNotMatch(html, /0001-01-01/);
});

test("empty subsessions gets an explicit empty state, not a blank panel", () => {
  const html = renderSubagentPanel({ session_id: "sess-empty", subsessions: [] });
  assert.match(html, /data-subagent-empty/);
  assert.match(html, /名下没有子代理/);
  assert.match(html, /sess-empty/);
  assert.doesNotMatch(html, /data-subagent-row=/);
});

test("missing receipt and read failure are distinct from the empty state", () => {
  const unwired = renderSubagentPanel(null);
  assert.match(unwired, /data-subagent-unwired/);
  assert.match(unwired, /execution\.subagent_list/);
  assert.doesNotMatch(unwired, /名下没有子代理/);

  const failed = renderSubagentPanel({ error: "read pipe: timeout" });
  assert.match(failed, /data-subagent-error/);
  assert.match(failed, /read pipe: timeout/);
  assert.doesNotMatch(failed, /名下没有子代理/);
});

test("counts and labels follow the contract vocabulary only", () => {
  const rows = subagentRows(runningReceipt);
  assert.equal(rows.length, 2);
  assert.deepEqual(subagentCounts(rows), { running: 1, queued: 0, done: 0, failed: 0 });
  assert.equal(subagentStateLabel("queued"), "排队");
  assert.equal(subagentStateLabel("done"), "完成");
  assert.equal(subagentStateLabel("failed"), "失败");
  assert.equal(subagentStateLabel(""), "未上报");
  // 词表外的取值原样显示（吞掉它等于把板上异常藏起来）
  assert.equal(subagentStateLabel("paused"), "paused");
  // 进度前进之后重新读回执：面板跟着换（视图不自己累加）
  const advanced = renderSubagentPanel({
    session_id: "sess-parent",
    subsessions: [{ ...runningReceipt.subsessions[0], state: "done", seq: 7 }],
  });
  assert.match(advanced, /完成/);
  assert.match(advanced, /seq 7/);
  assert.match(advanced, /跑 0\/排 0\/完 1\/败 0/);
});

test("subsession time never invents a clock reading", () => {
  assert.equal(subsessionTime("2026-11-02T10:16:49.7516449Z"), "2026-11-02 10:16");
  assert.equal(subsessionTime(""), "—");
  assert.equal(subsessionTime(undefined), "—");
});
