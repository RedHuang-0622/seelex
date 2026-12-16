import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

import { createGUIClient } from "./client-state.js";

// Headless 回放（2026-11-14 用户指令）：用真板+真宿主+真驱动导出的 Bridge emit
// 全序列（DRAFT_FIRST_TURN_DUMP），逐条回放进前端 client，**每步之后**检测
// 「同内容用户行 ≥2」——直接回答"双行是后端给的还是前端画的"：
// - 后端快照里就有两条同文用户行 → 后端判据问题；
// - 后端每一步都单行、回放中出现双行 → 前端在该序列上的处理问题（并给出
//   精确的事件步号与形态）。

const normalize = value => String(value || "").replace(/\s+/g, " ").trim();

// 回放输入：本地抓取的真实 Bridge 序列（`.tmp/` 不入库，缺件时用例显式跳过）。
const HEADLESS_DUMP = new URL("../../../.tmp/headless-m2/dump2.json", import.meta.url);

function userRowReport(conversation) {
  const rows = (conversation || []).filter(m => m?.role === "user")
    .map(m => ({ id: String(m?.id || ""), text: normalize(m?.content) }));
  const byText = new Map();
  for (const row of rows) {
    byText.set(row.text, (byText.get(row.text) || 0) + 1);
  }
  const dup = [...byText.entries()].filter(([, n]) => n > 1);
  return { count: rows.length, dup, rows };
}

test("headless dump 回放：逐步检测同文用户行", async t => {
  let raw;
  try {
    raw = await readFile(HEADLESS_DUMP, "utf8");
  } catch (err) {
    if (err?.code !== "ENOENT") throw err;
    // 缺件即跳过：这份 dump 是真板+真宿主+真驱动在**本机**抓的 Bridge 序列，
    // 落在 `.tmp/`（未入库），仓库里没有它属于正常状态、不是缺陷。
    // 本地先抓 dump 再跑这个用例，才会真的逐步回放并判「同文双行」。
    t.skip(`缺本地 dump：${fileURLToPath(HEADLESS_DUMP)}（.tmp/ 不入库）`);
    return;
  }
  const dump = JSON.parse(raw);
  assert.ok(Array.isArray(dump) && dump.length > 0, "dump 应为非空数组");

  let snapshotSteps = 0, eventSteps = 0, skipped = 0;
  const findings = [];
  const timeline = [];

  const client = createGUIClient({
    loadSnapshot: async () => ({ protocol_version: 1, revision: 0, session: { id: "" }, conversation: [], chat: {}, runtime: {} }),
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: () => {},
  });

  // 按时间交织（快照 RPC 与事件同一条时间线），稳定排序保持同毫秒内的原序
  const ordered = dump.map((record, index) => ({ record, index }))
    .sort((a, b) => (a.record.at_ms - b.record.at_ms) || (a.index - b.index));
  for (const { record, index } of ordered) {
    const payload = record.summary;
    if (record.name === "seelex:ready") {
      snapshotSteps += 1;
      await client.acceptBaseline(payload);
    } else if (record.name === "seelex:snapshot-rpc") {
      snapshotSteps += 1;
      await client.acceptSnapshot(payload);
    } else if (record.name === "seelex:event") {
      eventSteps += 1;
      await client.handleEvent(payload);
    } else {
      skipped += 1;
      continue;
    }
    const report = userRowReport(client.current()?.conversation);
    const label = `#${index} ${record.name}${record.kind ? ":" + record.kind : ""}`;
    if (report.dup.length > 0) {
      findings.push({ step: label, dup: report.dup, rows: report.rows, payload: payload });
    }
    if (record.name === "seelex:snapshot-rpc") {
      const ids = (payload.conversation || []).filter(m => m?.role === "user")
        .map(m => `${m.id}|cmi=${(m.client_msg_ids || []).join(",") || "-"}|tid=${m.turn_id || "-"}`);
      nodeRepl_write(`${label} 权威用户行: ${ids.length} 条 ${ids.join(" ;; ").slice(0, 400)}
`);
    }
    timeline.push({ step: label, userRows: report.count, dupCount: report.dup.length });
  }

  nodeRepl_write(`dump ${dump.length} 条：ready=${snapshotSteps} event=${eventSteps} other=${skipped}\n`);
  for (const entry of timeline) {
    if (entry.dupCount > 0 || /turn\.started|snapshot|message\.added/.test(entry.step)) {
      nodeRepl_write(`${entry.step} userRows=${entry.userRows} dup=${entry.dupCount}\n`);
    }
  }
  if (findings.length > 0) {
    nodeRepl_write("\n== 双行现场 ==\n");
    for (const f of findings) {
      nodeRepl_write(`${f.step} dup=${JSON.stringify(f.dup)}\nrows=${JSON.stringify(f.rows)}\npayload=${JSON.stringify(f.payload).slice(0, 600)}\n---\n`);
    }
    assert.fail(`回放中出现 ${findings.length} 个同文双行步（见上方现场）`);
  } else {
    nodeRepl_write("\n回放全程无同文双行——后端序列在此形态下是干净的，闪出来自真实 API 时序形态\n");
  }
});

function nodeRepl_write(text) {
  // node --test 的输出通道：t.log 语义用 console.error 直达（-test-reporter spec 时可见）
  console.error(text);
}
