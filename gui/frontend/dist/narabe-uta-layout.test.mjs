import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { TEAM_BOARD_CSS } from "./team-board-view.js";

const STYLES = readFileSync(new URL("./styles.css", import.meta.url), "utf8");

test("Narabe-uta わける：--panel-solid 与 --code-bg 桥接皮肤表面色，消除抹茶/深色皮肤下的异色灰块", () => {
  const lightRoot = STYLES.match(/:root\s*\{([\s\S]*?)\n\}/)[1];
  const darkRoot = STYLES.match(/:root\[data-theme="dark"\]\s*\{([\s\S]*?)\n\}/)[1];
  assert.match(lightRoot, /--panel-solid:\s*var\(--skin-panel-light,/);
  assert.match(darkRoot, /--panel-solid:\s*var\(--skin-panel-dark,/);
  assert.match(lightRoot, /--code-bg:\s*var\(--skin-bg-light,/);
  assert.match(darkRoot, /--code-bg:\s*var\(--skin-bg-dark,/);
});

test("Narabe-uta そろえる：甘特图按槽位数自适应最小宽度，不再硬编码 520px 撑出横向裁切", () => {
  assert.doesNotMatch(TEAM_BOARD_CSS, /minmax\(520px,\s*1fr\)/, "不得把单槽甘特图硬撑到 520px");
  assert.doesNotMatch(TEAM_BOARD_CSS, /\+\s*520px/, "不得在甘特图容器硬加 520px");
  assert.match(TEAM_BOARD_CSS, /--team-gantt-slot-min:\s*92px/);
  assert.match(TEAM_BOARD_CSS, /var\(--team-gantt-columns,\s*1\)\s*\*\s*var\(--team-gantt-slot-min/);
});

test("Narabe-uta あける + わける：团队详情与全站二级页共用统一顶栏、下划线页签与规格属性表", () => {
  assert.match(TEAM_BOARD_CSS, /\.team-page-top\s*\{[^}]*background:\s*var\(--panel\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-tab\.is-active\s*\{[^}]*border-bottom-color:\s*var\(--accent\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-kv\s*\{[^}]*border-top:\s*1px solid var\(--border-hairline\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-event\s*\{[^}]*grid-template-columns:\s*82px 54px minmax\(140px, 220px\) minmax\(0, 1fr\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-roster-session\s*\{[^}]*white-space:\s*nowrap/);
  assert.match(STYLES, /\.goal-detail\[data-goal-frames="1"\] \.goal-detail-frame-title\s*\{\s*display:\s*none;\s*\}/);
  assert.match(STYLES, /\.node-tab\.is-active\s*\{[^}]*border-bottom-color:\s*var\(--accent\)/);
  assert.match(STYLES, /\.goal-detail-card\s*>\s*\.modal-header\s*\{[^}]*background:\s*var\(--panel\)/);
  assert.match(STYLES, /\.role-session-card\s*>\s*\.modal-header\s*\{[^}]*background:\s*var\(--panel\)/);
  assert.match(STYLES, /\.subagent-table\s*\{/);
});

test("Narabe-uta そろえる：历史目标改为网格对齐，避免窄栏横向溢出", () => {
  assert.match(STYLES, /\.goal-history-row\s*\{[^}]*display:\s*grid/);
  assert.match(STYLES, /\.goal-history-meta\s*\{[^}]*grid-column:\s*1\s*\/\s*-1/);
});

test("Narabe-uta 工作台：图标化状态、全宽任务卡、去框留白 Todo、静默冗余治理条", () => {
  assert.match(STYLES, /\.workbench-run-row \.workbench-run-main\[type="button"\]/);
  assert.match(STYLES, /\.workbench-todo-row\s*\{[^}]*padding:\s*9px 4px/);
  assert.match(STYLES, /\.goal-governance\[data-goal-governance-quiet="true"\]\s*\{\s*display:\s*none;\s*\}/);
  assert.match(STYLES, /\.seq-badge\.is-goal-board \.seq-badge-unit\s*\{[^}]*clip-path:\s*inset\(50%\)/);
});

test("Narabe-uta 目标二级页分 Tab、团队二级页强弱重构、灵活全宽表格与 Todo 划掉动效", () => {
  assert.match(STYLES, /\.goal-detail-tab\.is-active\s*\{[^}]*border-bottom-color:\s*var\(--accent\)/);
  assert.match(STYLES, /\.goal-detail-table--split/);
  assert.match(STYLES, /\.workbench-todo-title::after\s*\{[^}]*scaleX\(0\)/);
  assert.match(STYLES, /\.workbench-todo-row\.is-done \.workbench-todo-title::after\s*\{[^}]*scaleX\(1\)/);
  assert.match(STYLES, /table\.team-table\s*\{[^}]*display:\s*table;\s*width:\s*100%/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-kind\s*\{\s*display:\s*none;\s*\}/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-root\s*\{\s*display:\s*none;\s*\}/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-name\s*\{[^}]*font-size:\s*var\(--text-2xl\)/);
  assert.match(STYLES, /\.goal-detail-mark\s*\{[^}]*grid-template-columns:\s*136px 88px minmax\(0, 1fr\)/);
});
