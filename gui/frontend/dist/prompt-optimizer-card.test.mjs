import { test } from "node:test";
import assert from "node:assert/strict";
import {
  applyOptimizerResult,
  applyOptimizerStreamDelta,
  cancelOptimizerCard,
  confirmOptimizerCard,
  createOptimizerCardState,
  renderPromptOptimizerCard
} from "./prompt-optimizer-card.js";

// prompt-optimizer-card.test.mjs —— 可编辑对比预览优化卡判据（v30 M4/D11，S17）：
//   三处目标共用一张卡；双栏可编辑；确认回填卡内草稿；取消恢复打开时原文；
//   优化回执写入右栏而不覆盖用户在原文栏的编辑。

test("S17：三处目标共用同一张卡（标签按目标分化）", () => {
  for (const [kind, label] of [
    ["dot_system", "Dot 提示词"],
    ["subagent_role", "Role 提示词"],
    ["user_composer", "指令草稿"]
  ]) {
    const html = renderPromptOptimizerCard(createOptimizerCardState({ targetKind: kind, original: "原稿" }));
    assert.ok(html.includes(label), `${kind} 标签`);
    assert.ok(html.includes('data-optimizer-field="original"'));
    assert.ok(html.includes('data-optimizer-field="optimized"'));
  }
});

test("S17：确认回填卡内草稿（用户可在右栏再编辑后确认）", () => {
  const state = createOptimizerCardState({ targetKind: "user_composer", original: "原稿" });
  applyOptimizerResult(state, { original: "原稿", optimized: "优化稿", rationale: "去掉冗余" });
  assert.equal(confirmOptimizerCard(state).text, "优化稿");
  // 用户在右栏继续改：确认回填的是改后的值。
  state.optimized = "用户再编辑过的稿";
  assert.equal(confirmOptimizerCard(state).text, "用户再编辑过的稿");
  // 空草稿拒绝回填。
  state.optimized = "   ";
  assert.equal(confirmOptimizerCard(state), null);
});

test("S17：取消恢复打开时的原文（含原文栏被用户编辑过也一并丢弃）", () => {
  const state = createOptimizerCardState({ targetKind: "dot_system", original: "打开时原文" });
  applyOptimizerResult(state, { original: "打开时原文", optimized: "优化稿" });
  state.original = "用户在原文栏乱改的";
  assert.equal(cancelOptimizerCard(state).text, "打开时原文");
});

test("S17：优化回执不覆盖用户在原文栏的编辑（dirtyOriginal）", () => {
  const state = createOptimizerCardState({ targetKind: "subagent_role", original: "原文 A" });
  state.dirtyOriginal = true;
  state.original = "用户已编辑的原文";
  applyOptimizerResult(state, { original: "服务端回传的原文 A", optimized: "优化稿 B" });
  assert.equal(state.original, "用户已编辑的原文", "原文栏用户编辑不被回执覆盖");
  assert.equal(state.optimized, "优化稿 B");
});

test("S17：卡渲染对提示词做 HTML 转义（防注入）", () => {
  const html = renderPromptOptimizerCard(createOptimizerCardState({
    targetKind: "dot_system",
    original: '<script>alert(1)</script>',
    optimized: "a & b"
  }));
  assert.ok(!html.includes("<script>"));
  assert.ok(html.includes("&lt;script&gt;"));
  assert.ok(html.includes("a &amp; b"));
  assert.ok(html.includes("确认回填"), "有优化稿时确认键可用");
  assert.ok(!html.includes('class="action-button'), "底栏按钮不得复用正方形 .action-button（防止竖排折行）");
  assert.ok(html.includes('class="dot-btn is-primary"'), "主确认键应使用横向 .dot-btn.is-primary");
});

test("S17：流式增量更新 optimized 且尊重 streamID 与 dirtyCard", () => {
  const state = createOptimizerCardState({ targetKind: "dot_system", original: "原稿", streaming: true, streamID: "opt-1" });
  const streamingHtml = renderPromptOptimizerCard(state);
  assert.ok(streamingHtml.includes("流式生成中"), "流式态应展示流式生成徽标");
  assert.ok(streamingHtml.includes("优化中…"), "流式态重新优化按钮应显示优化中");
  assert.equal(applyOptimizerStreamDelta(state, "误入的旧流", "opt-old"), false);
  assert.equal(applyOptimizerStreamDelta(state, "第一段优化", "opt-1"), true);
  assert.equal(state.optimized, "第一段优化");
  state.dirtyCard = true;
  assert.equal(applyOptimizerStreamDelta(state, "继续流式", "opt-1"), false, "用户手动编辑右栏后不得再覆盖");
});
