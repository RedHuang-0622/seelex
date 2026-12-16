// agent-profile-labels.js — 子代理 role（Agent Profile id）→ 展示名 的唯一翻译处。
//
// 用户裁决（2026-12）：role 一律写 id（`backend-coding`），名字只在前端翻译。
// 后端线上/存储里不再出现显示名，所以「把 id 翻成人能读的名字」是渲染层自己的事。
//
// 目录来源与漂移边界：
//   · 这张表对齐的是出厂 Agent Profile 目录 `agents/<id>/agent.md` 的 name 字段
//     （与后端 `agent_list` 工具给的是同一份）。对齐关系由
//     `agent-profile-labels.test.mjs` 读仓库 agents/ 逐个钉住——后端改真名而这里
//     没跟上，会在 `node --test` 里红，不靠人记。
//   · 认不出的串（用户自建 profile / 后端新加的 profile / 老会话里存的显示名）
//     **原样返回**：宁可显示 `backend-coding`，也不许显示空白或 undefined。
//   · 已知代价：前端只认自己这张表。用户自建的 profile（agent_create 写进
//     <数据根>/agents）在前端认不出 → 显示 id。这一条明确接受，等有后端下发的目录
//     读面（现在没有，`ProcessRuntime` 与 hub 读面都不带 agent profile 列表）再换成
//     那份；为此改线缆形状/加 RPC 不在本次改动范围。
export const AGENT_PROFILE_NAMES = Object.freeze({
  "art-direction": "Art Direction",
  "backend-coding": "Backend Coding",
  "code-reviewer": "Code Reviewer",
  "de-ai-writing": "De-AI Writing",
  "figma-operator": "Figma Operator",
  "firmware-embedded": "Firmware Embedded",
  "frontend-taste-review-coding": "Frontend Taste & Coding",
  "general-purpose": "General Purpose Subagent",
  "hardware-cad": "Hardware CAD",
  "literature-verification": "Literature Verification",
  "main-agent": "Main Agent",
  "paper-review": "Paper Review",
  "paper-writing": "Paper Writing",
  "pdf-review": "PDF Review",
  "poster-design": "Poster Design",
  "product-manager": "Product Manager",
  "prompt-optimizer": "Prompt Optimizer",
  "teacher": "Teacher",
  "test-case-building": "Test Case Building",
  "ux-researcher": "UX Researcher",
  "video-editing": "Video Editing",
  "video-production": "Video Production",
  "word-review": "Word Review"
});

// agentProfileLabel 把 role 串翻成展示名：认得出这个 id 就给名字，认不出原样返回。
// 空串返回空串（「没有角色」的调用点自己决定写不写占位符，这里不编词）。
export function agentProfileLabel(role) {
  const raw = String(role ?? "").trim();
  if (!raw) return "";
  return AGENT_PROFILE_NAMES[raw] || raw;
}
