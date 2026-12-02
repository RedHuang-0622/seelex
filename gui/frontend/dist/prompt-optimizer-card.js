// prompt-optimizer-card.js —— 可编辑对比预览优化卡（v30 M4/D11，S17）。
//
// 设计事实源：docs/arch/dots-v2-session-centric-im.md §1.5「双向联动预览卡片」/
// §2.5.1 Composer 行。交互契约：卡是**弹出层**，双栏（原文 | 优化稿）都可编辑；
// 点确认 = 卡内草稿回填目标输入框；点取消 = 恢复打开时的原文——优化器绝不盲改
// 用户文本。本文件只做状态机与"状态 → HTML"，Bridge 调用与 DOM 挂载在 app.js
// （openPromptOptimizerCard）。

import { icon } from "./components.js";

export const OPTIMIZER_TARGET_LABELS = {
  dot_system: "Dot 提示词",
  subagent_role: "Role 提示词",
  user_composer: "指令草稿"
};

// createOptimizerCardState 建卡状态：targetKind 是目标词表（dto.PromptOptimizeTargetKind
// 的 JS 镜像）；original 是打开时的原文（取消语义的恢复点）；optimized/rationale
// 是优化回执（未优化时为空 = 卡显示"尚未优化"）。
export function createOptimizerCardState({ targetKind, original, optimized = "", rationale = "", streaming = false, streamID = "" }) {
  return {
    targetKind: String(targetKind || ""),
    original: String(original ?? ""),
    // openingOriginal 是不可变的"打开时原文"：取消的恢复点。original 会随用户
    // 在原文栏编辑而变（双向联动），但"恢复原状"必须回到卡片打开那一刻——
    // 否则用户在原文栏的编辑会让取消变成一个 no-op（半途编辑无法撤回）。
    openingOriginal: String(original ?? ""),
    optimized: String(optimized ?? ""),
    rationale: String(rationale ?? ""),
    streaming: Boolean(streaming),
    streamID: String(streamID || ""),
    // dirtyCard / dirtyOriginal 记录双栏各自是否被用户改过（双向联动的展示判据）。
    dirtyCard: false,
    dirtyOriginal: false
  };
}

// applyOptimizerStreamDelta 接收宿主经 @board 推送的实时流式片段（单调全文快照），
// 仅在用户尚未手动改写右栏（!dirtyCard）且 streamID 匹配时更新 optimized。
export function applyOptimizerStreamDelta(state, text, streamID = "") {
  if (!state || typeof text !== "string" || !text) return false;
  if (streamID && state.streamID && streamID !== state.streamID) return false;
  if (state.dirtyCard) return false;
  state.optimized = text;
  return true;
}

// applyOptimizerResult 把一次优化回执写进卡（右栏初值 = 优化稿；原文栏不动——
// 用户可能已经在原文栏编辑过，回执的 original 语义由服务端回传，这里以打开时的
// original 为恢复点）。
export function applyOptimizerResult(state, result) {
  if (!state || !result) return state;
  state.streaming = false;
  state.optimized = String(result.optimized ?? "");
  state.rationale = String(result.rationale ?? "");
  if (!state.dirtyOriginal && typeof result.original === "string" && result.original !== "") {
    state.original = result.original;
  }
  return state;
}

// confirmOptimizerCard 是确认回填：以卡内草稿（用户可再编辑后的 optimized）为
// 回填文本。无优化稿且未编辑 = 拒绝（没有可回填的东西）。
export function confirmOptimizerCard(state) {
  if (!state) return null;
  const text = String(state.optimized ?? "").trim();
  if (!text) return null;
  return { text: state.optimized, targetKind: state.targetKind };
}

// cancelOptimizerCard 是取消恢复：回填**打开时**的原文（openingOriginal 是唯一
// 恢复点——用户在原文栏的编辑也一并丢弃，恢复原状）。回填后把 original 也拉回
// 恢复点，卡片内外重新对齐（下一次打开从对齐后的值起算）。
export function cancelOptimizerCard(state) {
  if (!state) return null;
  const restored = state.openingOriginal ?? state.original;
  state.original = restored;
  state.dirtyOriginal = false;
  state.streaming = false;
  return { text: restored, targetKind: state.targetKind };
}

// renderPromptOptimizerCard 渲染卡（状态 → HTML）。双栏都是 <textarea>：
//   data-optimizer-field="original|optimized" 是双向联动的机器键（app.js 的
//   input 委托按它更新 state 的 original/optimized，再回写另一侧不受影响的栏）。
export function renderPromptOptimizerCard(state) {
  const label = OPTIMIZER_TARGET_LABELS[state.targetKind] || state.targetKind || "提示词";
  const streaming = Boolean(state.streaming);
  const rationale = state.rationale
    ? `<div class="optimizer-rationale">${escapeCardText(state.rationale)}</div>`
    : "";
  const streamBadge = streaming
    ? `<span class="optimizer-stream-badge"><span class="optimizer-stream-dot" aria-hidden="true"></span>流式生成中</span>`
    : "";
  const placeholder = streaming ? "正在流式生成优化稿…" : "尚未优化";
  const canConfirm = !streaming && Boolean(String(state.optimized || "").trim());
  return `<div class="prompt-optimizer-card${streaming ? " is-streaming" : ""}" role="dialog" aria-modal="true" aria-label="提示词优化预览">
    <div class="optimizer-card-head">
      <div class="optimizer-card-title-group">
        <span class="optimizer-card-title">${icon("prompt", 15)}<span>提示词优化预览 · ${escapeCardText(label)}</span></span>
        ${streamBadge}
      </div>
      <button type="button" class="dot-icon-btn" data-optimizer-action="close" title="关闭" aria-label="关闭">${icon("close", 14)}</button>
    </div>
    <div class="optimizer-card-columns">
      <label class="optimizer-column">
        <span class="optimizer-col-label">原文</span>
        <textarea data-optimizer-field="original" rows="11" spellcheck="false">${escapeCardText(state.original)}</textarea>
      </label>
      <label class="optimizer-column">
        <span class="optimizer-col-label">优化稿</span>
        <textarea data-optimizer-field="optimized" rows="11" spellcheck="false" placeholder="${placeholder}">${escapeCardText(state.optimized)}</textarea>
      </label>
    </div>
    ${rationale}
    <div class="optimizer-card-actions">
      <button type="button" class="dot-btn" data-optimizer-action="optimize" ${streaming ? "disabled" : ""}>${icon("refresh", 13)}<span>${streaming ? "优化中…" : "重新优化"}</span></button>
      <button type="button" class="dot-btn" data-optimizer-action="cancel">${icon("close", 13)}<span>取消</span></button>
      <button type="button" class="dot-btn is-primary" data-optimizer-action="confirm" ${canConfirm ? "" : "disabled"}>${icon("check", 13)}<span>确认回填</span></button>
    </div>
  </div>`;
}

function escapeCardText(text) {
  return String(text ?? "")
    .replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}
