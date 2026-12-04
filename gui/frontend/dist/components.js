import { renderMarkdown } from "./markdown.js";
import { presentTool } from "./tool-presenters.js";
import { toolPermissionIcon } from "./tool-permission-icon.js";

const ICONS = {
  command: '<path d="M4 6h16M4 12h10M4 18h7"/><path d="m17 16 3 2-3 2"/>',
  runtime: '<path d="M4 7h10M18 7h2M4 17h2M10 17h10"/><circle cx="16" cy="7" r="2"/><circle cx="8" cy="17" r="2"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .34 1.88l.06.06-2.12 2.12-.06-.06a1.7 1.7 0 0 0-1.88-.34 1.7 1.7 0 0 0-1.04 1.56V20.3h-3v-.08A1.7 1.7 0 0 0 10.66 18.66a1.7 1.7 0 0 0-1.88.34l-.06.06-2.12-2.12.06-.06A1.7 1.7 0 0 0 7 15a1.7 1.7 0 0 0-1.56-1.04h-.08v-3h.08A1.7 1.7 0 0 0 7 9.92a1.7 1.7 0 0 0-.34-1.88L6.6 7.98l2.12-2.12.06.06a1.7 1.7 0 0 0 1.88.34A1.7 1.7 0 0 0 11.7 4.7v-.08h3v.08a1.7 1.7 0 0 0 1.04 1.56 1.7 1.7 0 0 0 1.88-.34l.06-.06 2.12 2.12-.06.06a1.7 1.7 0 0 0-.34 1.88 1.7 1.7 0 0 0 1.56 1.04h.08v3h-.08A1.7 1.7 0 0 0 19.4 15Z"/>',
  send: '<path d="m5 12 14-7-4 14-3-6-7-1Z"/><path d="m12 13 7-8"/>',
  stop: '<rect x="7" y="7" width="10" height="10" rx="1"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  close: '<path d="m6 6 12 12M18 6 6 18"/>',
  // 窗口三键的图形（顶栏即标题栏时用）：最小化一条横线、最大化一个方框、
  // 还原是两个错开的方框。线条宽度与系统标题栏一致走 1.8，尺寸由调用方压到 12。
  minimise: '<path d="M5 12h14"/>',
  maximise: '<rect x="5.5" y="5.5" width="13" height="13" rx="1.4"/>',
  restore: '<rect x="4" y="8.5" width="11.5" height="11.5" rx="1.4"/><path d="M8.5 8.5V6a2 2 0 0 1 2-2h7.5a2 2 0 0 1 2 2v7.5a2 2 0 0 1-2 2h-2.5"/>',
  terminal: '<path d="m5 7 4 4-4 4M11 17h8"/>',
  copy: '<rect x="8" y="8" width="11" height="11" rx="2"/><path d="M16 8V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h3"/>',
  edit: '<path d="M4 20h4L19 9l-4-4L4 16z"/><path d="m13.5 6.5 4 4"/>',
  expand: '<path d="m8 3-5 5M3 3v5h5M16 3l5 5M21 3v5h-5M8 21l-5-5M3 21v-5h5M16 21l5-5M21 21v-5h-5"/>',
  file: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v5h5M9 13h6M9 17h5"/>',
  folder: '<path d="M3 6h7l2 2h9v11H3z"/>',
  source: '<circle cx="12" cy="12" r="3"/><path d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M18.4 5.6l-2.1 2.1M7.7 16.3l-2.1 2.1"/>',
  message: '<path d="M4 5h16v12H8l-4 4z"/>',
  skill: '<path d="M12 3 4 7v10l8 4 8-4V7z"/><path d="m4 7 8 4 8-4M12 11v10"/>',
  plugin: '<path d="M8 3v5H3v8h5v5h8v-5h5V8h-5V3z"/>',
  team: '<circle cx="9" cy="8" r="3"/><path d="M3 19a6 6 0 0 1 12 0"/><path d="M16 6.2a3 3 0 0 1 0 5.6M20 19a6 6 0 0 0-1.6-4.1"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>',
  table: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M12 3v18M3 12h18"/>',
  check: '<path d="m5 12 4 4L19 6"/>',
  error: '<circle cx="12" cy="12" r="9"/><path d="M12 7v6M12 17h.01"/>',
  grip: '<circle cx="9" cy="5" r="1"/><circle cx="15" cy="5" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="9" cy="19" r="1"/><circle cx="15" cy="19" r="1"/>',
  "arrow-up": '<path d="M12 19V5M5 12l7-7 7 7"/>',
  "arrow-down": '<path d="M12 5v14M5 12l7 7 7-7"/>',
  recall: '<path d="M9 14 4 9l5-5"/><path d="M4 9h10a6 6 0 0 1 0 12h-3"/>',
  "corner-down-right": '<path d="M4 4v7a4 4 0 0 0 4 4h12"/><path d="m15 10 5 5-5 5"/>',
  refresh: '<path d="M20 11a8 8 0 1 0-2.4 5.7"/><path d="M20 5v6h-6"/>',
  branch: '<circle cx="6" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="8" r="2.5"/><path d="M6 8.5v7M8.5 6h4a5.5 5.5 0 0 1 3 5v-0.5a5.5 5.5 0 0 1-3 5h-4"/>',
  "chevron-left": '<path d="m14.5 6-6 6 6 6"/>',
  "chevron-right": '<path d="m9.5 6 6 6-6 6"/>',
  "chevron-up": '<path d="m6 14.5 6-6 6 6"/>',
  "chevron-down": '<path d="m6 9.5 6 6 6-6"/>',
  circle: '<circle cx="12" cy="12" r="8"/>',
  dot: '<circle cx="12" cy="12" r="4.5" fill="currentColor" stroke="none"/>',
  more: '<circle cx="5" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1.6" fill="currentColor" stroke="none"/>',
  // grip：拖拽把手（两列竖点，队列条排序用）。`more` 是横三点，做成把手会被读成
  // "更多操作"，所以另立一枚。
  grip: '<circle cx="9" cy="6" r="1.5" fill="currentColor" stroke="none"/><circle cx="15" cy="6" r="1.5" fill="currentColor" stroke="none"/><circle cx="9" cy="12" r="1.5" fill="currentColor" stroke="none"/><circle cx="15" cy="12" r="1.5" fill="currentColor" stroke="none"/><circle cx="9" cy="18" r="1.5" fill="currentColor" stroke="none"/><circle cx="15" cy="18" r="1.5" fill="currentColor" stroke="none"/>',
  star: '<path d="m12 4 2.5 5.1 5.5.8-4 3.9.95 5.5L12 16.7l-4.95 2.6.95-5.5-4-3.9 5.5-.8z" fill="currentColor" stroke="none"/>',
  "star-outline": '<path d="m12 4 2.5 5.1 5.5.8-4 3.9.95 5.5L12 16.7l-4.95 2.6.95-5.5-4-3.9 5.5-.8z"/>',
  user: '<circle cx="12" cy="8" r="3.5"/><path d="M5 20a7 7 0 0 1 14 0"/>',
  layer: '<path d="m12 3 9 5-9 5-9-5z"/><path d="m3 13 9 5 9-5"/>',
  // 工具图标按**权限组**判形状（tool-permission-icon.js：工具名 → 快照目录 →
  // 权限组 → 图标键）。这里的形状键来自 lucide（ISC）的离线 stroke 子集，
  // 风格与本表一致（24 viewBox、currentColor）。判据本体在后端路由组表，
  // 本表只定「组 → 形状」的展示口径。
  "pen-line": '<path d="M13 21h8"/><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/>',
  "mouse-pointer-click": '<path d="M14 4.1 12 6"/><path d="m5.1 8-2.9-.8"/><path d="m6 12-1.9 2"/><path d="M7.2 2.2 8 5.1"/><path d="M9.037 9.69a.498.498 0 0 1 .653-.653l11 4.5a.5.5 0 0 1-.074.949l-4.349 1.041a1 1 0 0 0-.74.739l-1.04 4.35a.5.5 0 0 1-.95.074z"/>',
  hourglass: '<path d="M5 22h14"/><path d="M5 2h14"/><path d="M17 22v-4.172a2 2 0 0 0-.586-1.414L12 12l-4.414 4.414A2 2 0 0 0 7 17.828V22"/><path d="M7 2v4.172a2 2 0 0 0 .586 1.414L12 12l4.414-4.414A2 2 0 0 0 17 6.172V2"/>',
  globe: '<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>',
  puzzle: '<path d="M15.39 4.39a1 1 0 0 0 1.68-.474 2.5 2.5 0 1 1 3.014 3.015 1 1 0 0 0-.474 1.68l1.683 1.682a2.414 2.414 0 0 1 0 3.414L19.61 15.39a1 1 0 0 1-1.68-.474 2.5 2.5 0 1 0-3.014 3.015 1 1 0 0 1 .474 1.68l-1.683 1.682a2.414 2.414 0 0 1-3.414 0L8.61 19.61a1 1 0 0 0-1.68.474 2.5 2.5 0 1 1-3.014-3.015 1 1 0 0 0 .474-1.68l-1.683-1.682a2.414 2.414 0 0 1 0-3.414L4.39 8.61a1 1 0 0 1 1.68.474 2.5 2.5 0 1 0 3.014-3.015 1 1 0 0 1-.474-1.68l1.683-1.682a2.414 2.414 0 0 1 3.414 0z"/>',
  // 成员排 3×2 翻页页脚的 ‹ › 键（lucide ISC 离线子集，风格同上）。
  chevron_left: '<path d="m15 18-6-6 6-6"/>',
  chevron_right: '<path d="m9 18 6-6-6-6"/>',
  // Dot / 指针管辖面图标（lucide ISC 离线 stroke 子集，取代 emoji）。
  play: '<polygon points="6 4 20 12 6 20 6 4"/>',
  link: '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>',
  trash: '<path d="M3 6h18"/><path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/>',
  board: '<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M9 9h6M9 13h6M9 17h4"/>',
  "arrow-up-right": '<path d="M7 17 17 7"/><path d="M8 7h9v9"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  subagents: '<circle cx="9" cy="9" r="1.5" fill="currentColor" stroke="none"/><circle cx="15" cy="9" r="1.5" fill="currentColor" stroke="none"/><circle cx="9" cy="15" r="1.5" fill="currentColor" stroke="none"/><circle cx="15" cy="15" r="1.5" fill="currentColor" stroke="none"/>',
  "more-vertical": '<circle cx="12" cy="5" r="1.4" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none"/><circle cx="12" cy="19" r="1.4" fill="currentColor" stroke="none"/>',
  share: '<circle cx="18" cy="5" r="2.5"/><circle cx="6" cy="12" r="2.5"/><circle cx="18" cy="19" r="2.5"/><path d="m8.3 13.3 7.4 4.4M15.7 6.3 8.3 10.7"/>',
  milestone: '<path d="M12 3 21 12 12 21 3 12z"/>'
};

// Google Material Symbols Rounded 的离线路径子集。运行期没有网络，图标不引 CDN；
// 这里只登记团队看板实际使用的语义图标。路径数据来自 google/material-design-icons
// （Apache-2.0），viewBox 使用上游的 0 -960 960 960。
const MATERIAL_ICONS = {
  timeline: '<path d="M120-240q-33 0-56.5-23.5T40-320q0-33 23.5-56.5T120-400h10.5q4.5 0 9.5 2l182-182q-2-5-2-9.5V-600q0-33 23.5-56.5T400-680q33 0 56.5 23.5T480-600q0 2-2 20l102 102q5-2 9.5-2h21q4.5 0 9.5 2l142-142q-2-5-2-9.5V-640q0-33 23.5-56.5T840-720q33 0 56.5 23.5T920-640q0 33-23.5 56.5T840-560h-10.5q-4.5 0-9.5-2L678-420q2 5 2 9.5v10.5q0 33-23.5 56.5T600-320q-33 0-56.5-23.5T520-400v-10.5q0-4.5 2-9.5L420-522q-5 2-9.5 2H400q-2 0-20-2L198-340q2 5 2 9.5v10.5q0 33-23.5 56.5T120-240Z"/>',
  account_tree: '<path d="M600-200v-40h-80q-33 0-56.5-23.5T440-320v-320h-80v40q0 33-23.5 56.5T280-520H160q-33 0-56.5-23.5T80-600v-160q0-33 23.5-56.5T160-840h120q33 0 56.5 23.5T360-760v40h240v-40q0-33 23.5-56.5T680-840h120q33 0 56.5 23.5T880-760v160q0 33-23.5 56.5T800-520H680q-33 0-56.5-23.5T600-600v-40h-80v320h80v-40q0-33 23.5-56.5T680-440h120q33 0 56.5 23.5T880-360v160q0 33-23.5 56.5T800-120H680q-33 0-56.5-23.5T600-200ZM160-760v160-160Zm520 400v160-160Zm0-400v160-160Zm0 160h120v-160H680v160Zm0 400h120v-160H680v160ZM160-600h120v-160H160v160Z"/>',
  lock: '<path d="M240-80q-33 0-56.5-23.5T160-160v-400q0-33 23.5-56.5T240-640h40v-80q0-83 58.5-141.5T480-920q83 0 141.5 58.5T680-720v80h40q33 0 56.5 23.5T800-560v400q0 33-23.5 56.5T720-80H240Zm0-80h480v-400H240v400Zm240-120q33 0 56.5-23.5T560-360q0-33-23.5-56.5T480-440q-33 0-56.5 23.5T400-360q0 33 23.5 56.5T480-280ZM360-640h240v-80q0-50-35-85t-85-35q-50 0-85 35t-35 85v80ZM240-160v-400 400Z"/>',
  lock_open: '<path d="M240-80q-33 0-56.5-23.5T160-160v-400q0-33 23.5-56.5T240-640h360v-80q0-50-35-85t-85-35q-42 0-73.5 25.5T364-751q-4 14-16.5 22.5T320-720q-17 0-28.5-11t-8.5-26q14-69 69-116t128-47q83 0 141.5 58.5T680-720v80h40q33 0 56.5 23.5T800-560v400q0 33-23.5 56.5T720-80H240Zm0-80h480v-400H240v400Zm240-120q33 0 56.5-23.5T560-360q0-33-23.5-56.5T480-440q-33 0-56.5 23.5T400-360q0 33 23.5 56.5T480-280ZM240-160v-400 400Z"/>',
  task_alt: '<path d="M480-80q-83 0-156-31.5T197-197q-54-54-85.5-127T80-480q0-83 31.5-156T197-763q54-54 127-85.5T480-880q48 0 93.5 11t87.5 32q15 8 19.5 24t-5.5 30q-10 14-26.5 18t-32.5-4q-32-15-66.5-23t-69.5-8q-133 0-226.5 93.5T160-480q0 133 93.5 226.5T480-160q133 0 226.5-93.5T800-480q0-8-.5-15.5T798-511q-2-17 6.5-32.5T830-564q16-5 30 3t16 24q2 14 3 28t1 29q0 83-31.5 156T763-197q-54 54-127 85.5T480-80Zm-56-328 372-373q11-11 27.5-11.5T852-781q11 11 11 28t-11 28L452-324q-12 12-28 12t-28-12L282-438q-11-11-11-28t11-28q11-11 28-11t28 11l86 86Z"/>',
  pending_actions: '<path d="M680-80q-83 0-141.5-58.5T480-280q0-83 58.5-141.5T680-480q83 0 141.5 58.5T880-280q0 83-58.5 141.5T680-80Zm20-208v-92q0-8-6-14t-14-6q-8 0-14 6t-6 14v91q0 8 3 15.5t9 13.5l61 61q6 6 14 6t14-6q6-6 6-14t-6-14l-61-61ZM200-120q-33 0-56.5-23.5T120-200v-560q0-33 23.5-56.5T200-840h167q11-35 43-57.5t70-22.5q40 0 71.5 22.5T594-840h166q33 0 56.5 23.5T840-760v160q0 17-11.5 28.5T800-560q-17 0-28.5-11.5T760-600v-160h-80v80q0 17-11.5 28.5T640-640H320q-17 0-28.5-11.5T280-680v-80h-80v560h180q17 0 28.5 11.5T420-160q0 17-11.5 28.5T380-120H200Zm280-640q17 0 28.5-11.5T520-800q0-17-11.5-28.5T480-840q-17 0-28.5 11.5T440-800q0 17 11.5 28.5T480-760Z"/>',
  schedule: '<path d="M520-496v-144q0-17-11.5-28.5T480-680q-17 0-28.5 11.5T440-640v159q0 8 3 15.5t9 13.5l132 132q11 11 28 11t28-11q11-11 11-28t-11-28L520-496ZM480-80q-83 0-156-31.5T197-197q-54-54-85.5-127T80-480q0-83 31.5-156T197-763q54-54 127-85.5T480-880q83 0 156 31.5T763-763q54 54 85.5 127T880-480q0 83-31.5 156T763-197q-54 54-127 85.5T480-80Zm0-400Zm0 320q133 0 226.5-93.5T800-480q0-133-93.5-226.5T480-800q-133 0-226.5 93.5T160-480q0 133 93.5 226.5T480-160Z"/>',
  history: '<path d="M480-120q-126 0-223-76.5T131-392q-4-15 6-27.5t27-14.5q16-2 29 6t18 24q24 90 99 147t170 57q117 0 198.5-81.5T760-480q0-117-81.5-198.5T480-760q-69 0-129 32t-101 88h70q17 0 28.5 11.5T360-600q0 17-11.5 28.5T320-560H160q-17 0-28.5-11.5T120-600v-160q0-17 11.5-28.5T160-800q17 0 28.5 11.5T200-760v54q51-64 124.5-99T480-840q75 0 140.5 28.5t114 77q48.5 48.5 77 114T840-480q0 75-28.5 140.5t-77 114q-48.5 48.5-114 77T480-120Zm40-376 100 100q11 11 11 28t-11 28q-11 11-28 11t-28-11L452-452q-6-6-9-13.5t-3-15.5v-159q0-17 11.5-28.5T480-680q17 0 28.5 11.5T520-640v144Z"/>',
  group: '<path d="M40-272q0-34 17.5-62.5T104-378q62-31 126-46.5T360-440q66 0 130 15.5T616-378q29 15 46.5 43.5T680-272v32q0 33-23.5 56.5T600-160H120q-33 0-56.5-23.5T40-240v-32Zm800 112H738q11-18 16.5-38.5T760-240v-40q0-44-24.5-84.5T666-434q51 6 96 20.5t84 35.5q36 20 55 44.5t19 53.5v40q0 33-23.5 56.5T840-160ZM360-480q-66 0-113-47t-47-113q0-66 47-113t113-47q66 0 113 47t47 113q0 66-47 113t-113 47Zm400-160q0 66-47 113t-113 47q-11 0-28-2.5t-28-5.5q27-32 41.5-71t14.5-81q0-42-14.5-81T544-792q14-5 28-6.5t28-1.5q66 0 113 47t47 113ZM120-240h480v-32q0-11-5.5-20T580-306q-54-27-109-40.5T360-360q-56 0-111 13.5T140-306q-9 5-14.5 14t-5.5 20v32Zm240-320q33 0 56.5-23.5T440-640q0-33-23.5-56.5T360-720q-33 0-56.5 23.5T280-640q0 33 23.5 56.5T360-560Zm0 320Zm0-400Z"/>',
  person: '<path d="M480-480q-66 0-113-47t-47-113q0-66 47-113t113-47q66 0 113 47t47 113q0 66-47 113t-113 47ZM160-240v-32q0-34 17.5-62.5T224-378q62-31 126-46.5T480-440q66 0 130 15.5T736-378q29 15 46.5 43.5T800-272v32q0 33-23.5 56.5T720-160H240q-33 0-56.5-23.5T160-240Zm80 0h480v-32q0-11-5.5-20T700-306q-54-27-109-40.5T480-360q-56 0-111 13.5T260-306q-9 5-14.5 14t-5.5 20v32Zm240-320q33 0 56.5-23.5T560-640q0-33-23.5-56.5T480-720q-33 0-56.5 23.5T400-640q0 33 23.5 56.5T480-560Zm0-80Zm0 400Z"/>',
  folder: '<path d="M160-160q-33 0-56.5-23.5T80-240v-480q0-33 23.5-56.5T160-800h207q16 0 30.5 6t25.5 17l57 57h320q33 0 56.5 23.5T880-640v400q0 33-23.5 56.5T800-160H160Zm0-80h640v-400H447l-80-80H160v480Zm0 0v-480 480Z"/>',
  shield: '<path d="M480-84q-7 0-13-1t-12-3q-135-45-215-166.5T160-516v-189q0-25 14.5-45t37.5-29l240-90q14-5 28-5t28 5l240 90q23 9 37.5 29t14.5 45v189q0 140-80 261.5T505-88q-6 2-12 3t-13 1Zm0-80q104-33 172-132t68-220v-189l-240-90-240 90v189q0 121 68 220t172 132Zm0-316Z"/>',
  open_in_new: '<path d="M200-120q-33 0-56.5-23.5T120-200v-560q0-33 23.5-56.5T200-840h240q17 0 28.5 11.5T480-800q0 17-11.5 28.5T440-760H200v560h560v-240q0-17 11.5-28.5T800-480q17 0 28.5 11.5T840-440v240q0 33-23.5 56.5T760-120H200Zm560-584L416-360q-11 11-28 11t-28-11q-11-11-11-28t11-28l344-344H600q-17 0-28.5-11.5T560-800q0-17 11.5-28.5T600-840h200q17 0 28.5 11.5T840-800v200q0 17-11.5 28.5T800-560q-17 0-28.5-11.5T760-600v-104Z"/>',
  play_circle: '<path d="M426-330 621-455q14-9 14-25t-14-25L426-630q-15-10-30.5-1.5T380-605v250q0 18 15.5 26.5T426-330Zm54 250q-83 0-156-31.5T197-197q-54-54-85.5-127T80-480q0-83 31.5-156T197-763q54-54 127-85.5T480-880q83 0 156 31.5T763-763q54 54 85.5 127T880-480q0 83-31.5 156T763-197q-54 54-127 85.5T480-80Zm0-80q134 0 227-93t93-227q0-134-93-227t-227-93q-134 0-227 93t-93 227q0 134 93 227t227 93Zm0-320Z"/>',
  arrow_forward: '<path d="M647-440H200q-17 0-28.5-11.5T160-480q0-17 11.5-28.5T200-520h447L451-716q-12-12-11.5-28t12.5-28q12-11 28-11.5t28 11.5l264 264q6 6 8.5 13t2.5 15q0 8-2.5 15t-8.5 13L508-188q-11 11-27.5 11T452-188q-12-12-12-28.5t12-28.5l195-195Z"/>',
  calendar_month: '<path d="M200-80q-33 0-56.5-23.5T120-160v-560q0-33 23.5-56.5T200-800h40v-40q0-17 11.5-28.5T280-880q17 0 28.5 11.5T320-840v40h320v-40q0-17 11.5-28.5T680-880q17 0 28.5 11.5T720-840v40h40q33 0 56.5 23.5T840-720v560q0 33-23.5 56.5T760-80H200Zm0-80h560v-400H200v400Zm0-480h560v-80H200v80Zm0 0v-80 80Zm280 240q-17 0-28.5-11.5T440-440q0-17 11.5-28.5T480-480q17 0 28.5 11.5T520-440q0 17-11.5 28.5T480-400Zm-160 0q-17 0-28.5-11.5T280-440q0-17 11.5-28.5T320-480q17 0 28.5 11.5T360-440q0 17-11.5 28.5T320-400Zm320 0q-17 0-28.5-11.5T600-440q0-17 11.5-28.5T640-480q17 0 28.5 11.5T680-440q0 17-11.5 28.5T640-400ZM480-240q-17 0-28.5-11.5T440-280q0-17 11.5-28.5T480-320q17 0 28.5 11.5T520-280q0 17-11.5 28.5T480-240Zm-160 0q-17 0-28.5-11.5T280-280q0-17 11.5-28.5T320-320q17 0 28.5 11.5T360-280q0 17-11.5 28.5T320-240Zm320 0q-17 0-28.5-11.5T600-280q0-17 11.5-28.5T640-320q17 0 28.5 11.5T680-280q0 17-11.5 28.5T640-240Z"/>',
};

export function icon(name, size = 16) {
  const paths = ICONS[name] || ICONS.source;
  return `<svg class="icon" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths}</svg>`;
}

export function materialIcon(name, size = 16) {
  const paths = MATERIAL_ICONS[name] || MATERIAL_ICONS.account_tree;
  return `<svg class="icon material-icon" width="${size}" height="${size}" viewBox="0 -960 960 960" fill="currentColor" stroke="none" aria-hidden="true">${paths}</svg>`;
}

export function hydrateIcons(root = document) {
  root.querySelectorAll("[data-icon]").forEach(element => {
    element.innerHTML = icon(element.dataset.icon, Number(element.dataset.iconSize || 16));
  });
}

export function escapeHtml(value = "") {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}

export const markdown = renderMarkdown;

// renderSeqBadge 渲染「序号徽标」：一个大号等宽数字 + 下面一行小字单位。
//
// 出处是 goal 看板的 active seq（goal-board-view.js）：那里用同一形态说"这是本会话
// 第几个目标"。它的价值不在像素，而在**一种视觉只写一份**：字号/间距/大写单位一旦
// 两处各写一份，改配色时必然只改一处（本仓库反复防的漂移）。
//
// tone 只换颜色，不换结构：goal 看板用强调色（--accent），压缩条目用压缩帧那档灰
// （--compaction-frame-latest，与轨迹刻度、对话区分界同一份色）——同一个徽标在两块
// 面板里读起来仍然是同一件东西。
export function renderSeqBadge({ seq, unit, title = "", tone = "", failed = false } = {}) {
  const classes = ["seq-badge"];
  if (tone) classes.push(`is-${tone}`);
  if (failed) classes.push("is-failed");
  return `<span class="${classes.join(" ")}"${title ? ` title="${escapeHtml(title)}"` : ""}>
      <span class="seq-badge-num">${escapeHtml(String(seq ?? ""))}</span>
      <span class="seq-badge-unit">${escapeHtml(String(unit ?? ""))}</span>
    </span>`;
}

export function renderConversationComponent(messages = [], chat = {}, draft = "", anchor = null) {
  const model = renderConversationModel(messages, chat, draft, anchor);
  return { html: model.items.map(item => item.html).join(""), payloads: model.payloads };
}

// DRAFT_ROW_KEY 是页面 context 里「未发送草稿」那一行的稳定 key（渲染层据此对账
// DOM，见 conversation-view.js reconcile）。它不属于任何 message：草稿是投影、
// 不是消息，所以用独立的 chat: 前缀而不是 message:<id>。
export const DRAFT_ROW_KEY = "chat:draft";

// COMPACTION_FRONTIER_KEY 是对话页里「压缩分界」那一行的稳定 key。它不属于任何
// message：分界是会话级事实（单例），所以用独立的 chat: 前缀（同草稿行），渲染层
// 据此对账 DOM。
export const COMPACTION_FRONTIER_KEY = "chat:compaction-frontier";

// insertCompactionFrontier 在分界所在的那条消息之后插入一行「以上已压缩」虚线。
//
// anchor 是 compaction-format.js 里的 conversationCompactionAnchor 返回值（已算好
// 落点与文案；null = 本页不画线）。分界是**会话单例**，因此每个对话页最多一行——
// 历次压缩各插一行，读者会以为两条分界之间的对话还发给模型。
function insertCompactionFrontier(items, anchor) {
  if (!anchor || !anchor.messageID) return items;
  const at = items.findIndex(item => item.messageID && item.messageID === anchor.messageID);
  if (at < 0) return items;
  const rows = items.slice();
  rows.splice(at + 1, 0, { kind: "frontier", key: COMPACTION_FRONTIER_KEY, html: renderCompactionFrontierRow(anchor) });
  return rows;
}

// renderCompactionFrontierRow 渲染「以上已压缩」分界行：左右两条虚线夹一枚说明牌，
// 牌上是三件事——线在哪（label）、上方原文还能不能读（hint，明写不靠悬停）、帧正文
// 怎么打开（按钮）。入口只携带 data 属性（data-compact-frame-ref），由 app.js 的
// document 级委托接住——组件不持有 invoke 依赖（同排队卡片的动作按钮）。
function renderCompactionFrontierRow(anchor) {
  const frameRef = String(anchor.frameRef || "");
  const label = String(anchor.label || "");
  const note = String(anchor.note || "");
  return `<div class="conversation-compaction-frontier" data-conversation-key="${COMPACTION_FRONTIER_KEY}" data-wheel-kind="system" data-wheel-label="${escapeHtml(label)}" title="${escapeHtml(String(anchor.title || label))}">
      <span class="conversation-compaction-frontier-line" aria-hidden="true"></span>
      <span class="conversation-compaction-frontier-chip">
        <strong class="conversation-compaction-frontier-label">${escapeHtml(label)}</strong>
        <em class="conversation-compaction-frontier-hint">分界以上的原文仍在下方，可继续上翻阅读；只是不再随请求发给模型</em>
        ${note ? `<span class="conversation-compaction-frontier-note">${escapeHtml(note)}</span>` : ""}
        ${frameRef ? `<button type="button" class="conversation-compaction-frontier-open" data-compact-frame-ref="${escapeHtml(frameRef)}" title="按 ref ${escapeHtml(frameRef)} 读取压缩帧正文（弹出查看）">查看压缩帧正文</button>` : ""}
      </span>
      <span class="conversation-compaction-frontier-line" aria-hidden="true"></span>
    </div>`;
}

// ── F-6 消息块 / 工具过程块：按邻接决定顶底圆角（融合 vs 分割）─────────────
//
// 用户口径（2026-10-12 拍板）："没有 llm→llm；相同元素如果需要分割，那么就是圆角
// 相对；如果不分割，就是两边都没有圆角"。落成渲染层的判据只有三条：
//   · 不同类（llm 正文块 ↔ 工具过程块）**始终融合** ⇒ 交界两侧圆角都置 0、间距归零；
//   · 同类默认**不分割** ⇒ 同样是"两边都没有圆角"（外侧角保留圆角）；
//   · **分割判据必须显式**：换轮次（round_id）或换角色归属（role_name）＝ 分割
//     ⇒ 两枚块圆角相对（上块下圆角 + 下块上圆角）、中间保留间距。
//   （"没有 llm→llm"= llm→llm 不是一种**独立**情形，走的就是上面这条同类判据。）
//
// 这里写类名同时写 data-*：宿主与测试按数据判，而不是按像素量。
//   is-joined-above / is-joined-below / is-joined-both
//   ⇒ data-joined-above / data-joined-below（"true" / "false"，三枚类只出一枚）
//
// D4 信号条（已按"做不到就写明"的口径登记）：融合只作用于**顶/底圆角与间距**；
// `.message::before` / `.plan-card::before` 仍是按块各自画的信号点，按块保留
// （做成贯通竖条要把点改线，超出本次融合口径，见 styles.css 同段注释）。

// conversationBlockFamily 给出渲染行的"块族"：llm（LLM 正文块）/ tools（工具过程块）
// / other（压缩分界行、草稿行、运行时活动带——它们自成一段，不参与融合）。
function conversationBlockFamily(item) {
  if (item?.kind === "message") return "llm";
  if (item?.kind === "tool" || item?.kind === "tools" || item?.kind === "axis") return "tools";
  return "other";
}

// blockAttribution 取一块的"归属"：llm 块的归属 = 轮次 + 角色归属（round_id /
// role_name，两个字段都已长在元素上）；工具过程块没有这两样（恒为空），因此相邻两
// 段工具过程默认不分割（与同类判据一致）。
function blockAttribution(item) {
  if (item?.kind !== "message") return "";
  return `${Number(item.message?.round_id || 0)}|${String(item.message?.role_name || "")}`;
}

// blocksFuse 判定上下相邻两行是否融合（融合 = 交界处圆角置 0、块间距归零）。
function blocksFuse(previous, next) {
  const previousFamily = conversationBlockFamily(previous);
  const nextFamily = conversationBlockFamily(next);
  if (previousFamily === "other" || nextFamily === "other") return false;
  if (previousFamily !== nextFamily) return true; // 不同类：llm ↔ 工具过程始终融合
  return blockAttribution(previous) === blockAttribution(next); // 同类：默认不分割
}

// joinedAttrs 把"上 / 下是否融合"翻成类名后缀与 data-* 片段（无融合时两者都空，
// 块的既有属性一字不动）。
function joinedAttrs(above = false, below = false) {
  const className = above && below
    ? " is-joined-both"
    : above ? " is-joined-above" : below ? " is-joined-below" : "";
  return {
    className,
    dataAttrs: ` data-joined-above="${above ? "true" : "false"}" data-joined-below="${below ? "true" : "false"}"`
  };
}

export const TOOL_DOMAIN_WINDOW_SIZE = 20;
export const TOOL_DOMAIN_EXPAND_STEP = 30;

// renderConversationModel 把一页的内容组装成渲染行：既定 message + （可选）本页
// 未发送的草稿行 + 运行时活动带。draft 为空/全空白时绝不插行——页面不会凭空多出
// 一条空白草稿（判据同 draft-lifecycle.js composerDraftRows）。
// anchor 是会话单例压缩分界（conversationCompactionAnchor 的返回值；null = 本会话
// 没压缩过、或分界不在本页），只决定「以上已压缩」那一行的落点。
export function renderConversationModel(messages = [], chat = {}, draft = "", anchor = null, streamPhase = "receiving", options = {}) {
  const payloads = new Map();
  const domainLimits = options?.domainLimits instanceof Map ? options.domainLimits : null;
  const items = insertCompactionFrontier(
    buildConversationItems(messages, { turnRunning: chat?.running === true }), anchor);
  const grouped = groupConversationItems(items);
  const rendered = grouped.map((item, index) => {
    const key = item.key || `${item.kind}-${index}`;
    // F-6：邻接在渲染期算（只有这里同时看得见上一条与下一条的 kind + 归属）。
    const joinedAbove = index > 0 && blocksFuse(grouped[index - 1], item);
    const joinedBelow = index < grouped.length - 1 && blocksFuse(item, grouped[index + 1]);
    const visibleLimit = item.kind === "tools"
      ? (domainLimits?.get(item.key) ?? TOOL_DOMAIN_WINDOW_SIZE)
      : TOOL_DOMAIN_WINDOW_SIZE;
    const html = item.kind === "frontier"
      ? item.html
      : item.kind === "tools"
        ? renderToolCall(item.current, item.current.key, joinedAbove, joinedBelow, payloads, item.members.length, item.key, item.members, visibleLimit)
      : item.kind === "tool"
        ? renderToolCall(item, key, joinedAbove, joinedBelow, payloads)
        : cachedMessageHTML(item.message, key, joinedAbove, joinedBelow, payloads);
    const meta = item.kind === "message"
      ? {
        kind: "message",
        role: item.message?.role || "",
        hasReasoning: Boolean(String(item.message?.reasoning_content || "").trim()),
        hasContent: Boolean(String(item.message?.content || "").trim())
      }
      : item.kind === "tool" || item.kind === "tools"
        ? { kind: "tool", toolCount: item.kind === "tools" ? item.members.length : 1, motion: item.kind === "tools" ? "tool-update" : "" }
        : { kind: item.kind };
    return item.kind === "tools"
      ? { key, html, meta, domainMembers: item.members }
      : { key, html, meta };
  });
  // 页面 context = 既定 message + 本页未发送的草稿：草稿排在既有消息之后、
  // 运行时活动带之前——它是"这一页还没提交出去的那一份"（正文由壳层给出，判据
  // 见 draft-lifecycle.js composerDraftRows）。
  const draftText = String(draft ?? "");
  if (draftText.trim() !== "") {
    rendered.push({ key: DRAFT_ROW_KEY, html: renderDraftMessage(draftText, DRAFT_ROW_KEY), meta: { kind: "draft" } });
  }
  const hasRunningTool = grouped.some(item => item.kind === "tools"
    ? item.members.some(member => isToolRunningStatus(member.status))
    : item.kind === "tool" && isToolRunningStatus(item.status));
  const activity = renderChatActivity(chat, streamPhase, { hasRunningTool });
  if (activity) {
    const key = "chat:activity";
    rendered.push({ key, html: `<div class="chat-activity-tail" data-conversation-key="${key}" data-wheel-kind="system" data-wheel-label="${escapeHtml(chat.running ? "执行中" : chat.activation_pending ? "启动会话宿主" : "等待发送")}">${activity}</div>` });
  }
  return { items: rendered, payloads };
}

// renderChatActivity 渲染对话流尾部的「运行时活动带」——状态文字始终可读，
// 只有调度器确认已进入持续流（100ms 滞回）后才附加局部活动线。
// 排队叠**不在这里**，见 renderMessageQueue：队列是贴着输入框上沿的一叠，宿主是
// #message-queue（输入框正上方），不进对话滚动区。
export function renderChatActivity(chat = {}, streamPhase = "receiving", options = {}) {
  const running = Boolean(chat.running);
  const activating = Boolean(chat.activation_pending);
  // 终态失败的持续呈现（2026-11-13 QA 发现 4b）：非运行 + chat.error 在场 =
  // 后端已终态失败（ChatState.Error，随 chat.changed 整份到达，下一回合的
  // chat.changed 不带 error 即清）。对话尾部必须有一块 role=alert 的失败带，
  // 不能只靠一闪而过的 toast——错误生命周期归后端，前端不自造清除时机。
  const failure = !running && !activating ? String(chat.error || "").trim() : "";
  if (failure !== "") {
    return `<section class="runtime-activity is-error" role="alert" data-motion-purpose="feedback" data-motion-trigger="state-change">
      <strong class="runtime-activity-copy runtime-activity-error">${escapeHtml(failure)}</strong>
    </section>`;
  }
  if (!running && !activating) return "";
  const hasRunningTool = Boolean(options.hasRunningTool);
  const receiving = streamPhase === "receiving" && !hasRunningTool;
  const label = activating ? "正在确认会话宿主…"
    : hasRunningTool ? "Loading tool…" : (receiving ? "Thinking…" : "Loading…");
  return `<section class="runtime-activity" role="status" aria-live="polite" aria-busy="true" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${activating ? "waiting" : receiving ? "receiving" : "waiting"}">
    <strong class="runtime-activity-copy loading-shimmer" data-shimmer-text="${label}">${label}</strong>
  </section>`;
}

// renderConversationLoading 渲染会话切换/冷恢复时的局部结构占位。对话区已经
// 知道消息行的大致结构，因此使用 4 条与真实消息同宽的骨架，而不是通用 spinner
// 或整块空白；标题文字为无障碍与低动效环境提供确定的当前状态。
export function renderConversationLoading(mode = "switching") {
  const restoring = mode === "restoring";
  const label = restoring ? "正在恢复会话…" : "正在切换会话…";
  const rows = [
    "is-assistant is-long",
    "is-user is-short",
    "is-assistant is-medium",
    "is-assistant is-short"
  ].map((className, index) => `<div class="conversation-loading-row ${className}" style="--loading-index:${index}"><span></span><span></span></div>`).join("");
  return `<section class="conversation-switch-loading" data-session-loading="${restoring ? "restoring" : "switching"}" role="status" aria-label="${label}" aria-live="polite" aria-busy="true">
    <div class="conversation-loading-stack" aria-hidden="true">${rows}</div>
    <strong class="conversation-loading-caption loading-shimmer" data-shimmer-text="Loading…">Loading…</strong>
  </section>`;
}

// renderMessageQueue 渲染贴输入框上沿的「排队叠」：一行一条（拖拽把手 + 折返箭头
// + 单行正文 + 右侧动作），整叠底边压在输入框上沿上（宿主定位见 .message-queue-host）。
// 它必须跟着输入框走，所以不进对话流：留在滚动区里会被对话内容推走、随滚动跑掉，
// 与输入框之间还隔着一整段对话区底部留白（.conversation 给输入框让位的那一段），
// 读起来跟输入框没有关系（用户口径：间隔太宽，要贴着输入框）。
// 拖动把手与 ↑/↓ 动作都只携带纯数据（data-queue-drag / data-queue-action + 下标），
// 由渲染层（app.js）统一委托到 Bridge，组件本身不持有 invoke 依赖。
export function renderMessageQueue(chat = {}) {
  const items = Array.isArray(chat.input_queue_items)
    ? chat.input_queue_items
    : (Array.isArray(chat.input_queue) ? chat.input_queue : []).map(content => ({ content }));
  const queue = items.map(item => typeof item === "string" ? item : item?.content ?? "");
  if (!queue.length) return "";
  return `<section class="message-queue" aria-label="等待发送的消息">
    ${queue.map((input, index) => renderQueuedMessage(input, index, queue.length, items[index])).join("")}
  </section>`;
}

// queueDragTarget 把一次拖拽落点折算成后端 ReorderQueuedInput 要的 (from, to)。
// 后端口径是"条目最终落在 to 位置"（application/core/service_queue.go；测试钉住
// [second,third,fourth] --(0,2)--> [third,fourth,second]），而纸面上的落点是**插入缝**：
// 第 hoverIndex 条的上半 = 插到它前面，下半 = 插到它后面。两套口径差一层换算——
// 后端要的是"先把条目抽出去、再插回"的最终下标，抽出这一步会让缝之后的序号前移
// 一位，所以 from 在缝前面时 to 要减 1（否则会把条目往回多送一格）。
// 换算成缝的前一条（to === from，即原地落下）返回 null：不必产生一次真实搬家。
export function queueDragTarget(from, hoverIndex, length, after = false) {
  if (!Number.isInteger(from) || !Number.isInteger(hoverIndex) || !Number.isInteger(length)) return null;
  if (from < 0 || from >= length || hoverIndex < 0 || hoverIndex >= length) return null;
  const seam = after ? hoverIndex + 1 : hoverIndex;
  const to = from < seam ? seam - 1 : seam;
  if (to < 0 || to >= length || to === from) return null;
  return { from, to };
}

// renderQueuedMessage 渲染一条排队输入：**单行条**（用户口径：形状照 Qoder 的队列
// 做法——一行一条：拖拽把手 + 折返箭头 + 单行正文 + 右侧动作），不再是带表头与正文区的卡片。
// 把手（data-queue-drag）承担"拖拽换序"，两侧的 ↑/↓ 动作保留为键盘/无拖拽环境的
// 等价入口——两条路都汇到同一次 ReorderQueuedInput（见 app.js）。
// 正文走纯文本而非 markdown：单行省略号要求这段内容属于该元素本身，块级 <p> 会让
// text-overflow 失效；完整原文挂在 data-tip 上（悬停/聚焦出应用自己的提示，\n 会被
// paintTip 换成 <br>），撤回后原文回到输入框继续编辑。
// 动作按钮只携带纯数据（data-queue-action/index），由渲染层（app.js）统一委托到
// Bridge，组件本身不持有 invoke 依赖。
function renderQueuedMessage(input, index, length, item = null) {
  const label = String(index + 1).padStart(2, "0");
  const row = queueRowText(input);
  const clientIDs = Array.isArray(item?.client_msg_ids) ? item.client_msg_ids.join(" ") : "";
  const optimistic = item?.optimistic === true;
  const move = (action, disabled) => `<button type="button" class="queue-action" data-queue-action="${action}" data-queue-index="${index}"
        title="${action === "up" ? "上移" : "下移"}" aria-label="${action === "up" ? "上移" : "下移"}排队 ${label}"${disabled ? " disabled" : ""}>${icon(action === "up" ? "arrow-up" : "arrow-down", 13)}</button>`;
  return `<article class="queued-message${optimistic ? " is-optimistic" : ""}" data-queue-index="${index}"${clientIDs ? ` data-client-msg-ids="${escapeHtml(clientIDs)}"` : ""}${optimistic ? ' data-optimistic="true"' : ""} aria-label="排队 ${label}，等待发送">
      <span class="queued-drag-handle" draggable="true" data-queue-drag="${index}" title="拖拽调整排队顺序" aria-label="拖拽调整排队 ${label} 的顺序">${icon("grip", 13)}</span>
      <span class="queued-message-lead" aria-hidden="true">${icon("corner-down-right", 14)}</span>
      <span class="queued-message-text"${row.tip ? ` data-tip="${escapeHtml(row.tip)}"` : ""}>${escapeHtml(row.line)}</span>
      <span class="queued-message-actions">
        ${move("up", index === 0)}
        ${move("down", index === length - 1)}
        <button type="button" class="queue-action" data-queue-action="recall" data-queue-index="${index}"
          title="撤回编辑" aria-label="撤回排队 ${label} 到输入框">${icon("recall", 13)}</button>
      </span>
    </article>`;
}

// queueRowText 把排队正文压成单行条要的两份文本：line 是条上显示的那一行（连续
// 空白压缩成单个空格，免得换行把一行撕出空洞），tip 是完整原文（保留换行，交给
// data-tip）。两份都原样交给 escapeHtml，正文里的标签不会被当成 HTML。
function queueRowText(value) {
  const original = String(value ?? "");
  return { line: original.replace(/\s+/g, " ").trim(), tip: original.trim() };
}

// renderDraftMessage 渲染「未发送草稿」行：本会话当前还没提交出去的正文（仍活在
// 输入框里，生命周期见 draft-lifecycle.js）。形状与排队条同族（单行条），差别用
// 强调色 + 右侧「待发送」标签表达。身份有三处可判：meta.kind="draft"、`is-draft`
// 类、`data-draft`/`data-unsent` 标记——渲染层与测试都不靠正文猜。
// 它是投影：不进 conversation、不派 message id、也不回写输入框（输入框正文才是
// 本地事实源）。
function renderDraftMessage(text, key) {
  const row = queueRowText(text);
  return `<article class="queued-message draft-message is-draft" data-conversation-key="${escapeHtml(key)}" data-draft="true" data-unsent="true" aria-label="未发送草稿，待发送">
      <span class="queued-message-lead" aria-hidden="true">${icon("message", 14)}</span>
      <span class="queued-message-text"${row.tip ? ` data-tip="${escapeHtml(row.tip)}"` : ""}>${escapeHtml(row.line)}</span>
      <span class="queued-message-flag">待发送</span>
    </article>`;
}

// queueMoveTarget 把队列条目的 ↑/↓ 动作映射为一次调换（from → to）。边界
// 动作（首行上移 / 末行下移）与非法下标返回 null——与渲染层按钮 disabled
// 的判定同源，渲染层与测试共用这一份规则。
export function queueMoveTarget(action, index, length) {
  if (action !== "up" && action !== "down") return null;
  if (!Number.isInteger(index) || index < 0 || index >= length) return null;
  const to = action === "up" ? index - 1 : index + 1;
  if (to < 0 || to >= length) return null;
  return { from: index, to };
}

// settledToolStatus 是"没有结果的工具调用什么时候必须停止转圈"的唯一判据，
// 对话页（buildConversationItems）与轨迹页（buildTrajectory）共用这一份：
//   - 回合还在跑（turnRunning=true）→ 保持运行中（调用可能真的在执行）；
//   - 结果已配对（outputAttached=true）→ 原状态说话（success/error 不改写）；
//   - 其余（回合已结束、结果从没到）→ interrupted（已中断）。2026-11-12 事故：
//     被杀回合的调用在对话页/轨迹页永久显示"运行中"，用户无法判断卡死还是已结束。
// terminal 状态（success/error/cancelled/interrupted/unknown…）一律原样返回。
export function settledToolStatus(status, { outputAttached = true, turnRunning = false } = {}) {
  const value = String(status ?? "").trim().toLowerCase();
  if (value !== "running" && value !== "pending") return value;
  if (outputAttached || turnRunning) return value;
  return "interrupted";
}

export function buildConversationItems(messages = [], options = {}) {
  const turnRunning = options.turnRunning === true;
  const items = [];
  // 配对键 = 框架 tool-call id（tool.started 与 tool_result 同源）；不按名字回退
  // 猜配对，否则同名并发工具会被并成一行。
  const pendingByID = new Map();
  for (const [messageIndex, message] of messages.entries()) {
    if (isInternalConversationMessage(message)) continue;
    if (!message.tool) {
      // 历史快照可能残留没有 tool 身份的工具输出正文（role=tool/tool_result 或
      // kind=tool_output）。它从不是对话消息：渲染成安全的 error 工具占位卡，
      // 原始 payload 只留在轨迹数据，绝不外溢进对话区。
      const orphanRole = String(message.role || "").trim().toLowerCase();
      const orphanKind = String(message.kind || "").trim().toLowerCase();
      if (orphanKind === "tool_output" || orphanRole === "tool" || orphanRole === "tool_result") {
        const placeholderName = orphanRole === "tool_result" ? "tool_result"
          : orphanRole === "tool" ? "tool"
          : orphanKind === "tool_output" ? "tool_output" : "tool";
        items.push({
          kind: "tool",
          key: `tool-orphan:${message.id || messageIndex}`,
          messageID: String(message.id || ""),
          id: "",
          name: placeholderName,
          input: "",
          output: "工具结果缺少关联身份",
          error: "工具结果缺少关联身份",
          status: "error",
          duration: 0,
          outputAttached: false,
          resultRef: "",
          truncated: false,
          totalChars: 0
        });
        continue;
      }
      // messageID：分界行要按事件序号与消息行对位（判据见 compaction-format.js 的
      // messageOrdinal / conversationCompactionAnchor），
      // 因此每条渲染行都带上自己的消息 id，不靠渲染层回查 messages。
      items.push({ kind: "message", key: `message:${message.id || messageIndex}`, messageID: String(message.id || ""), message });
      continue;
    }
    const tool = message.tool;
    const isOutput = message.role === "tool_result";
    if (isOutput) {
      const target = tool.id ? pendingByID.get(tool.id) : null;
      if (target) {
        target.output = tool.error || tool.result || message.content || "";
        target.error = tool.error || "";
        target.status = tool.error ? "error" : (tool.status || "success");
        target.duration = tool.duration || target.duration;
        target.outputAttached = true;
        target.resultRef = tool.result_ref || "";
        target.truncated = Boolean(tool.truncated);
        target.totalChars = Number(tool.total_chars) || 0;
        continue;
      }
    }
    // tool.id 是框架调用身份。旧快照可能同时含 live start 与冷加载 start；
    // 同身份只保留第一条可见行，等待 result 合并，不把重复 start 计入工具域。
    if (!isOutput && tool.id && pendingByID.has(tool.id)) {
      const existing = pendingByID.get(tool.id);
      existing.input = existing.input || tool.arguments || "";
      if (!existing.outputAttached) {
        existing.status = tool.status || "pending";
        existing.duration = tool.duration || existing.duration;
      }
      continue;
    }
    const item = {
      kind: "tool",
      key: `tool:${tool.id || message.id || messageIndex}`,
      messageID: String(message.id || ""),
      id: tool.id || "",
      name: tool.name || "tool",
      // 工具分类不逐行携带（kind 已退役）：渲染层按 name 查快照目录
      // （tool-permission-icon.js）。item.kind 是渲染行类型（"tool"/"message"），
      // 与权限组互不相干。
      input: tool.arguments || "",
      output: tool.error || tool.result || (isOutput ? message.content || "" : ""),
      error: tool.error || "",
      status: tool.status || (isOutput ? "success" : "pending"),
      duration: tool.duration || 0,
      outputAttached: isOutput || Boolean(tool.result || tool.error),
      resultRef: tool.result_ref || "",
      truncated: Boolean(tool.truncated),
      totalChars: Number(tool.total_chars) || 0
    };
    items.push(item);
    if (item.id) pendingByID.set(item.id, item);
  }
  // 配对全部结束后统一收敛：没有结果行、回合也已结束的调用停在已中断，
  // 不再永久"正在运行"（判据唯一在 settledToolStatus，轨迹页同源）。
  for (const item of items) {
    if (item.kind !== "tool") continue;
    item.status = settledToolStatus(item.status, {
      outputAttached: item.outputAttached === true,
      turnRunning
    });
  }
  return items;
}

function isInternalConversationMessage(message) {
  if (!message) return false;
  if (message.kind === "internal") return true;
  return message.role === "system" && String(message.content || "").includes("⟦");
}

function hasVisibleAssistantOutput(message) {
  if (!message || message.role !== "assistant") return false;
  return String(message.content || "").trim().length > 0;
}

// 连续工具调用组成一个“工具域”：对话区只露出该域最新的那一条，历史工具仍在
// 轨迹页完整可查。消息、压缩分界与空 assistant 占位都会切断工具域。
function groupConversationItems(items) {
  const grouped = [];
  let pendingTools = [];
  const flushTools = () => {
    if (!pendingTools.length) return;
    if (pendingTools.length === 1) {
      grouped.push(pendingTools[0]);
    } else {
      const latest = pendingTools.at(-1);
      grouped.push({
        kind: "tools",
        key: `tools:${pendingTools[0].key}`,
        members: pendingTools.slice(),
        current: latest
      });
    }
    pendingTools = [];
  };
  for (const item of items) {
    if (item.kind === "frontier") {
      flushTools();
      grouped.push(item);
      continue;
    }
    if (item.kind === "tool") {
      pendingTools.push(item);
      continue;
    }
    if (item.kind !== "message") {
      flushTools();
      grouped.push(item);
      continue;
    }
    const message = item.message;
    if (message.role === "user") {
      flushTools();
      grouped.push(item);
      continue;
    }
    if (message.role === "assistant" && !hasVisibleAssistantOutput(message)) {
      // 结构性空 assistant 占位：正文到达前不显示，到达后按 LLM 输出渲染。
      continue;
    }
    flushTools();
    grouped.push(item);
  }
  flushTools();
  return grouped;
}

export function renderSources(sources = []) {
  if (!sources.length) return '<span class="muted list-empty">暂无 Agent 已读文件</span>';
  return sources.map(source => {
    const sourceIcon = source.kind === "capability" ? "folder" : "file";
    return `<article class="source-item">
      <span class="source-icon">${icon(sourceIcon, 15)}</span>
      <div><strong>${escapeHtml(source.name || source.path)}</strong><small title="${escapeHtml(source.path || "")}">${escapeHtml(source.path || "")}</small></div>
      <span class="source-kind">${escapeHtml(shortKind(source.kind))}</span>
    </article>`;
  }).join("");
}

// wheelSnippet 把消息正文压成轮轴标签用的一行摘要。
export function wheelSnippet(text = "", limit = 32) {
  const flat = String(text).replace(/\s+/g, " ").trim();
  if (!flat) return "（空）";
  return flat.length > limit ? `${flat.slice(0, limit)}…` : flat;
}

// renderMessageBody 渲染消息正文：**用户消息**把「用户附的文件引用」（`@路径` / 裸路径）
// 渲染成 chip（file-reference.js 的同一枚 chip，正文宿主），其余角色保持原样。
// chip 只是渲染层的识别：正文文本一个字都不改，roll/wheel/agent 看到的仍是完整路径
// （用户附的文件因此能在正文里被看见，agent 据此自己 read_file/grep）。
//
// `key` 是这一行的对话 key：随正文一起传给 markdown，让沙箱渲染块拿到稳定身份
// `<行 key>#<围栏序号>`（见 markdown.js 的 nextEmbedKey 与 embed-buffering.js）。
function renderMessageBody(message, role, key = "") {
  const content = message.content || "";
  const options = { rowKey: String(key || "") };
  return role === "user" ? markdown(content, { ...options, fileRefs: true }) : markdown(content, options);
}

// ── 行级渲染缓存（M5 + 2026-12-04 重定 key）──────────────────────────────────
// renderMessageBody 的 markdown 渲染是快照/增量重应用的热点：每条事件、每帧
// cadence 都会重建整页模型，长会话一页上百行、单行正文上万字符。
//
// **2026-12-04 修的是 key 的选法，不是"要不要缓存"**：旧实现按"行指纹"做 key，
// 于是同一行每来一个 delta 就多一条**新条目**（旧版本还占着位子），1050 行窗口
// 在 600 条上限里立刻开始互相淘汰——实测每帧有几百行 markdown 被重新渲染
// （CPU profile：isHorizontalRule 8.7% + renderInline 6.8% + escapeHtml 9.1%，
// 见 gui/frontend/bench/profile.mjs）。现在 key = **行身份**（message:<id>），
// 值里存指纹与 html：一行只占一条，指纹不变就命中，变了就地替换。容量因此有
// 明确上界（= 活着的行数），流式增长不再制造垃圾条目。
//
// 指纹仍必须覆盖 renderMessage 读取的全部输入（正文/推理/归属/图片/可编辑态/
// 邻接状态/行 key）；markdown() 对 (content, rowKey) 是纯函数（embed key =
// <行 key>#<n>，确定性），缓存不改变任何身份。
const messageHTMLCache = new Map();
// MESSAGE_HTML_CACHE_MAX 是行缓存条数上限（按**行**计，不再按版本计）。千行级
// 窗口要装得下，否则又退化成上面的互相淘汰；超出的按 LRU 逐出。
const MESSAGE_HTML_CACHE_MAX = 4000;
const messageHTMLCacheCounters = { hits: 0, misses: 0 };

// contentFingerprint 是正文的廉价指纹（长度 + djb2），按**正文串身份**记忆。
//
// 它每帧对每一行的正文各算一次，是 O(总字符) 的：千行会话里光这一项就是每帧
// 数十万次 charCodeAt（profile 里 9.3%）。记忆之后，未变的行直接复用上一次的
// 读数（同一字符串对象的哈希由运行时缓存，查表近似 O(1)）。
const contentFingerprintCache = new Map();
const CONTENT_FINGERPRINT_CACHE_MAX = 4096;

function contentFingerprint(value) {
  const text = String(value ?? "");
  const cached = contentFingerprintCache.get(text);
  if (cached !== undefined) return cached;
  let hash = 5381;
  for (let index = 0; index < text.length; index++) {
    hash = ((hash << 5) + hash + text.charCodeAt(index)) | 0;
  }
  const fingerprint = `${text.length}:${hash}`;
  if (contentFingerprintCache.size >= CONTENT_FINGERPRINT_CACHE_MAX) {
    contentFingerprintCache.delete(contentFingerprintCache.keys().next().value);
  }
  contentFingerprintCache.set(text, fingerprint);
  return fingerprint;
}

function messageHTMLFingerprint(message, key, above, below) {
  const images = message?.role === "user" ? messageImages(message) : [];
  const imageSignature = images
    .map(image => `${String(image.ref)}|${String(image.name)}|${Number(image.width) || 0}|${Number(image.height) || 0}`)
    .join(",");
  return [
    String(key), String(message?.role || ""),
    contentFingerprint(message?.content), contentFingerprint(message?.reasoning_content),
    String(message?.role_name || ""), Number(message?.round_id || 0), Number(message?.unit_seq || 0),
    String(message?.config_role || ""), String(message?.config_model || ""), String(message?.config_provider || ""),
    message?.editable === true ? "e" : "n", Number(message?.event_seq || 0),
    String(message?.edit_disabled_reason || ""), above ? "a" : "-", below ? "b" : "-", imageSignature
  ].join("~");
}

// cachedMessageHTML 返回 renderMessage 的缓存结果（key = 行身份，值 = 指纹 + html）。
// payloads 的副作用（用户行 copyKey）不参与缓存：命中时也必须重新登记，点击动作
// 读的是本次调用的 payloads。
function cachedMessageHTML(message, key, above, below, payloads) {
  const fingerprint = messageHTMLFingerprint(message, key, above, below);
  const cached = messageHTMLCache.get(key);
  if (cached !== undefined && cached.fingerprint === fingerprint) {
    // 命中即刷新 LRU 序（删了再插），保证热行不被冷行挤掉。
    messageHTMLCache.delete(key);
    messageHTMLCache.set(key, cached);
    messageHTMLCacheCounters.hits += 1;
    const content = String(message?.content ?? "");
    if (message?.role === "user" && content.trim() !== "") {
      payloads.set(`message-copy:${key}`, content);
    }
    return cached.html;
  }
  const html = renderMessage(message, key, above, below, payloads);
  messageHTMLCacheCounters.misses += 1;
  messageHTMLCache.delete(key);
  if (messageHTMLCache.size >= MESSAGE_HTML_CACHE_MAX) {
    messageHTMLCache.delete(messageHTMLCache.keys().next().value);
  }
  messageHTMLCache.set(key, { fingerprint, html });
  return html;
}

// messageRenderCacheStats 是渲染缓存的诊断面（live-diag 同款口径：只读、
// 不参与业务状态）：供测试与控制台核对命中率与容量边界。
export function messageRenderCacheStats() {
  return {
    size: messageHTMLCache.size,
    hits: messageHTMLCacheCounters.hits,
    misses: messageHTMLCacheCounters.misses,
    max: MESSAGE_HTML_CACHE_MAX
  };
}

function renderMessage(message, key, above = false, below = false, payloads = new Map()) {
  const role = message.role || "assistant";
  const joined = joinedAttrs(above, below);
  const label = roleIdentity(message, role);
  const reasoning = String(message.reasoning_content || "").trim();
  const roundID = Number(message.round_id || 0);
  const images = role === "user" ? messageImages(message) : [];
  const wheelKind = role === "user" ? "user" : role === "system" ? "system" : role === "assistant" ? (String(message.content || "").trim() ? "agent" : "think") : "other";
  // 轮轴标签：正文为空但带了图时不能写成「（空）」——用户确实发了东西，发的是图。
  const wheelText = String(message.content || "").trim() || reasoning || (images.length ? `图片 ×${images.length}` : "");
  const wheelLabel = `${role === "user" ? "你" : role === "system" ? "系统" : label} · ${wheelSnippet(wheelText)}`;
  const actions = renderUserMessageActions(message, key, payloads);
  const body = `<div class="message-body" data-message-body="true">${renderMessageBody(message, role, key)}</div><!--/seelex-message-body-->`;
  // 图片挂在正文**下面**：用户发出去的是「这句话 + 这几张图」，读的顺序也应当
  // 是"先说什么，再看给的是什么"。缩略图字节由 message-images.js 注水（一次
  // RPC 一张，按 ref 缓存），这里只画结构与 ref。
  const imageStrip = role === "user" ? renderMessageImages(images) : "";
  const content = role === "user"
    ? `<div class="message-user-cluster">${body}${imageStrip}${actions}</div>`
    : `${body}${actions}`;
  return `<article class="message ${escapeHtml(role)}${messageRoleClass(message)}${joined.className}" data-conversation-key="${escapeHtml(key)}" data-trajectory-key="${escapeHtml(key)}" data-wheel-kind="${wheelKind}" data-wheel-label="${escapeHtml(wheelLabel)}" data-role-name="${escapeHtml(String(message.role_name || ""))}" data-round-id="${roundID}"${joined.dataAttrs}>
    ${content}
  </article>`;
}

// messageImages 取一条消息随行的图片（只有用户行会有；其它角色一律空）。
//
// 判据只有一处：`message.images`（后端把用户消息随行图片写在这里，见
// protocol.Message.Images）。前端不从正文、不从队列、不从输入框状态猜"这条消息
// 是不是带了图"——猜出来的东西在刷新后一定对不上。
function messageImages(message) {
  const list = Array.isArray(message?.images) ? message.images : [];
  return list.filter(image => String(image?.ref ?? "") !== "");
}

// renderMessageImages 画用户消息的图片条；空列表整块收起（不吃高度、不吃指针）。
function renderMessageImages(images) {
  if (!images.length) return "";
  const figures = images.map(image => {
    const ref = String(image.ref);
    const name = String(image?.name ?? "") || "图片";
    const dimensions = Number(image?.width) > 0 && Number(image?.height) > 0
      ? `${Number(image.width)}×${Number(image.height)}`
      : "";
    const title = dimensions === "" ? name : `${name}（${dimensions}）`;
    return `<figure class="message-image" data-message-image-figure="${escapeHtml(ref)}">`
      + `<button type="button" class="message-image-open" data-message-image-open="${escapeHtml(ref)}"`
      + ` title="点击用系统默认查看器打开 ${escapeHtml(title)}" aria-label="打开图片 ${escapeHtml(title)}">`
      + `<img class="message-image-thumb" data-message-image="${escapeHtml(ref)}" alt="${escapeHtml(name)}" loading="lazy" draggable="false" />`
      + `</button>`
      + `</figure>`;
  }).join("");
  return `<div class="message-images" role="group" aria-label="随这条消息发送的图片">${figures}</div>`;
}

// renderUserMessageActions 只给真实用户行生成复制/编辑动作。复制正文进入既有
// payload Map（由 conversation-view 的 copyText 通道消费）；编辑是否可用只认
// 后端字段 editable/event_seq，前端不按窗口条数推断。
function renderUserMessageActions(message, key, payloads) {
  if (message?.role !== "user") return "";
  const content = String(message.content ?? "");
  if (!content.trim()) return "";
  const copyKey = `message-copy:${key}`;
  payloads.set(copyKey, content);
  const eventSeq = Number(message.event_seq || 0);
  const editable = message.editable === true && Number.isSafeInteger(eventSeq) && eventSeq > 0;
  const reason = String(message.edit_disabled_reason || "").trim();
  const editTitle = editable ? "编辑并分叉发送" : (reason || "这条消息不能编辑");
  return `<div class="message-actions" role="group" aria-label="用户消息操作">
    <button type="button" class="message-action" data-copy="${escapeHtml(copyKey)}" title="复制原文" aria-label="复制这条用户消息">${icon("copy", 14)}<span>复制</span></button>
    <button type="button" class="message-action" data-edit-message="${escapeHtml(key)}" data-event-seq="${eventSeq}" data-edit-disabled="${editable ? "false" : "true"}" title="${escapeHtml(editTitle)}" aria-label="${editable ? "编辑这条用户消息并分叉" : escapeHtml(`不能编辑：${editTitle}`)}" aria-disabled="${editable ? "false" : "true"}">${icon("edit", 14)}<span>${editable ? "编辑" : "不可编辑"}</span></button>
  </div><!--/seelex-message-actions-->`;
}

// messageRoleClass 给群聊归属加一层视觉分区（CSS class 后缀）：同一轮对话里
// EXEC（main）与 ADVISOR（tl）都是 provider role=assistant，光看 role 分不出来；
// 背景色于是成为"谁在说话"的第一线索。无归属的消息（普通 assistant）不加类，
// 保持既有观感不变。
export function messageRoleClass(message) {
  const roleName = String(message?.role_name || "").trim();
  if (roleName === "main") return " is-exec";
  if (roleName === "tl" || roleName === "techlead") return " is-advisor";
  if (roleName === "user") return " is-user";
  if (roleName) return " is-role";
  return "";
}

// roleIdentity 返回消息所属 agent 的展示身份：群聊角色归属优先
// （main → EXEC、tl/techlead → ADVISOR），无归属时回退到 provider role 文案。
// 两个 agent 都渲染成同一个 AGENT/Seelex 会让"主持该轮次的 agent"不可辨。
export function roleIdentity(message, role = message?.role || "assistant") {
  const roleName = String(message?.role_name || "").trim();
  if (roleName && roleName !== "user") {
    if (roleName === "main") return "EXEC";
    if (roleName === "tl" || roleName === "techlead") return "ADVISOR";
    return roleName.toUpperCase();
  }
  return role === "user" ? "YOU" : role === "assistant" ? "AGENT" : role.toUpperCase();
}

// renderToolDomainList 渲染工具域的抽屉列表：默认使用滑动窗口只渲染最近
// visibleLimit（20）条，更早的调用折叠在顶部的 .tool-domain-window-bar 中，
// 用户可按需本地展开（+30 / 全部），不触发后端 RPC 也不撑爆 DOM。
export function renderToolDomainList(members, payloads = new Map(), visibleLimit = TOOL_DOMAIN_WINDOW_SIZE, domainKey = "") {
  const list = Array.isArray(members) ? members : [];
  const limit = visibleLimit === Infinity
    ? Infinity
    : (Number.isFinite(Number(visibleLimit)) && Number(visibleLimit) > 0
      ? Math.trunc(Number(visibleLimit))
      : TOOL_DOMAIN_WINDOW_SIZE);
  const visibleMembers = list.length > limit ? list.slice(-limit) : list;
  const hiddenCount = list.length - visibleMembers.length;
  const resolvedDomainKey = domainKey || (list[0]?.key ? `tools:${list[0].key}` : "");
  const windowBar = hiddenCount > 0
    ? `<div class="tool-domain-window-bar" data-tool-domain-window="${escapeHtml(resolvedDomainKey)}">
      <span class="tool-domain-window-summary">更早 ${hiddenCount} 次调用已折叠（当前显示最近 ${visibleMembers.length}/${list.length}）</span>
      <div class="tool-domain-window-actions">
        <button type="button" class="tool-domain-window-btn" data-tool-domain-more="${escapeHtml(resolvedDomainKey)}">加载更早 ${Math.min(TOOL_DOMAIN_EXPAND_STEP, hiddenCount)} 次</button>
        <button type="button" class="tool-domain-window-btn" data-tool-domain-all="${escapeHtml(resolvedDomainKey)}">全部</button>
      </div>
    </div>`
    : "";
  return `<div class="tool-domain-list" data-scroll-window="tool-domain" tabindex="0">${windowBar}${visibleMembers.map(member => renderToolCall(member, member.key, false, false, payloads)).join("")}</div>`;
}

// renderToolCall 渲染一条工具调用：summary 是与左栏会话行同族的单行摘要，
// details 展开后才是入参/出参抽屉。摘要与抽屉共用一个 key，展开态由浏览器原生
// <details> 保存，增量重绘时由 conversation-view 的 UI state 原样恢复。
// 摘要行图标按**权限组**判形状（tool-permission-icon.js：工具名 → 快照目录 →
// 组 → 图标）；未分封 / 无目录回退 terminal。分组行取 current（最新一次）成员
// 的名字判组。行首刻意只有图标没有 caret：折叠箭头已去掉（2026-11-11），展开
// 意图由 hover 与抽屉本身呈现，图标是这一行唯一的形状通道。
function renderToolCall(tool, key, above = false, below = false, payloads = new Map(), toolCount = 1, nodeKey = key, domainMembers = null, domainVisibleLimit = TOOL_DOMAIN_WINDOW_SIZE) {
  const status = statusMeta(tool.status, tool.error);
  const joined = joinedAttrs(above, below);
  const running = status.phase === "running";
  const invocation = toolInvocationSummary(tool);
  const invocationLabel = invocation || "入参未记录";
  const inputKey = `${key}-in`;
  const outputKey = `${key}-out`;
  const groupLabel = toolCount > 1 ? ` · 最近 1/${toolCount}` : "";
  const wheelLabel = `${tool.name} · ${status.label} · ${invocationLabel}${groupLabel}`;
  const metrics = [formatDuration(tool.duration), chatChipSize(tool)].filter(Boolean).join(" · ");
  const isDomain = Array.isArray(domainMembers) && domainMembers.length > 1;
  const presented = isDomain ? null : presentTool(tool);
  const drawer = isDomain
    ? `<!--seelex-tool-domain-list-->${renderToolDomainList(domainMembers, payloads, domainVisibleLimit, nodeKey)}<!--/seelex-tool-domain-list-->`
    : presented
      ? renderToolPresenter(presented)
      : renderToolIODetail({
        input: tool.input,
        output: tool.output,
        inputKey,
        outputKey,
        record: tool,
        statusClass: status.className,
        payloads
      });
  return `<details class="tool-run ${status.className} tool-call-row${isDomain ? " tool-domain" : ""}${joined.className}" data-conversation-key="${escapeHtml(nodeKey)}" data-trajectory-key="${escapeHtml(key)}" data-tool-id="${escapeHtml(tool.id || key)}" data-tool-count="${toolCount}"${isDomain ? ' data-tool-domain="true"' : ""} data-wheel-kind="tools" data-wheel-label="${escapeHtml(wheelLabel)}" aria-busy="${running ? "true" : "false"}"${joined.dataAttrs}>
    <summary class="tool-call-summary" title="${running ? `正在运行 ${escapeHtml(tool.name)}` : `${escapeHtml(tool.name)} ${escapeHtml(status.label)}`}${toolCount > 1 ? `；最近 1/${toolCount} 次工具调用` : ""}；展开查看入参和出参">
      <span class="tool-symbol">${icon(toolPermissionIcon(tool.name), 13)}</span>
      <span class="tool-name-cluster"><strong class="chat-chip-name tool-call-name" data-tool-label="${escapeHtml(tool.name)}" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${running ? "running" : status.phase}">${escapeHtml(tool.name)}</strong>${toolCount > 1 ? `<span class="tool-group-count" title="这一工具域共 ${toolCount} 次调用；此处只显示最新一次">${toolCount}</span>` : ""}</span>
      <span class="tool-command${invocation ? "" : " is-missing"}" title="${escapeHtml(invocation ? invocation : "这条工具调用没有记录入参")}">${escapeHtml(invocationLabel)}</span>
      <span class="tool-state">${icon(status.icon, 11)} ${status.label}</span>
      <span class="tool-meta">${escapeHtml(metrics)}</span>
    </summary>
    <div class="tool-call-drawer${isDomain ? " tool-domain-drawer" : ""}">
      <header class="tool-call-drawer-head">
        <span>${isDomain ? `本段 ${toolCount} 次工具调用` : "工具调用"}</span>
        <code>${escapeHtml(isDomain ? "先选条目，再展开入参/出参" : (tool.id || key))}</code>
        <button type="button" class="tool-call-trajectory" data-tool-trajectory="${escapeHtml(key)}" title="在轨迹页查看并定位这条工具调用">${icon("source", 12)}<span>在轨迹中查看</span></button>
      </header>
      ${drawer}
    </div>
  </details>`;
}

// renderToolPresenter renders the bounded semantic view returned by
// tool-presenters.js. The presenter supplies data only; escaping and markup stay
// here so a tool-specific formatter cannot inject HTML.
function renderToolPresenter(view) {
  const title = escapeHtml(view.title || "工具结果");
  const summary = String(view.summary || "").trim();
  const stats = (view.stats || []).map(stat =>
    `<div class="tool-presenter-stat"><span>${escapeHtml(stat.label)}</span><strong>${escapeHtml(stat.value)}</strong></div>`
  ).join("");
  const details = (view.details || []).map(detail =>
    `<div class="tool-presenter-detail"><span>${escapeHtml(detail.label)}</span><p>${escapeHtml(detail.value)}</p></div>`
  ).join("");
  const checklist = (view.checklist || []).map(item =>
    `<li class="${item.done ? "is-done" : ""}">${icon(item.done ? "check" : "circle", 12)}<span>${escapeHtml(item.text)}</span></li>`
  ).join("");
  const checklistBlock = checklist ? `<ul class="tool-checklist">${checklist}</ul>` : "";
  const preview = String(view.preview || "").trim()
    ? `<pre class="tool-presenter-preview">${escapeHtml(view.preview)}</pre>`
    : "";
  return `<section class="tool-presenter" data-tool-presenter="true" aria-label="${title}">
    <header class="tool-presenter-head"><span>${title}</span><small>完整入参与出参请在轨迹页查看</small></header>
    ${summary ? `<p class="tool-presenter-summary">${escapeHtml(summary)}</p>` : ""}
    ${stats ? `<div class="tool-presenter-stats">${stats}</div>` : ""}
    ${details}
    ${checklistBlock}
    ${preview}
  </section>`;
}

// renderToolIODetail is the raw IN/OUT renderer for the trajectory inspector and
// the generic fallback for tools without a presenter. Recognized conversation
// tools use renderToolPresenter above, so their raw JSON exists only in the
// trajectory view.
export function renderToolIODetail({
  input,
  output,
  inputKey,
  outputKey,
  record = {},
  statusClass = "",
  payloads = new Map(),
  mode = "inline",
  defaultOpen = false
} = {}) {
  const inputText = toolPrettyValue(input);
  const outputText = toolPrettyValue(output);
  payloads.set(inputKey, inputText);
  payloads.set(outputKey, outputText);
  const think = String(record.reasoning || "").trim();
  if (think) payloads.set(`${outputKey}-think`, think);

  const inputView = toolLimitText(inputText, 1400, 28);
  const outputView = toolLimitText(outputText, 4000, 40);
  const ref = record.resultRef || "";
  const note = record.truncated && ref
    ? `<span class="io-note">预览 ${outputView.total} 字符 · 全文 ${record.totalChars} 字符（默认折叠，点击加载）</span>`
    : outputView.truncated
      ? `<span class="io-note">预览 ${outputView.total} 字符</span>`
      : "";
  const fullButton = ref && record.truncated
    ? `<button class="io-expand" type="button" data-load-ref="${escapeHtml(ref)}" title="加载完整输出（按需拉取，默认折叠）">${icon("expand", 12)} <span>加载完整输出</span></button>`
    : outputView.truncated
      ? `<button class="io-expand" type="button" data-expand="${escapeHtml(outputKey)}" title="展开完整内容">${icon("expand", 12)} <span>+${outputView.hidden} chars</span></button>`
      : "";
  // 抽屉打开即展示有界预览；超长全文由下面的 data-expand / data-load-ref
  // 再拉取，不再多嵌一层“查看输出”折叠，避免点开工具行后仍只看到空壳。
  const outBody = `<pre class="trajectory-json-value">${escapeHtml(outputView.preview || "（无出参）")}</pre>`;
  const drawer = mode === "drawer";
  const drawerOpen = drawer && defaultOpen === true;
  const closeButton = (key, title) => drawer
    ? `<button class="icon-button subtle io-drawer-close" type="button" data-io-drawer-close="${escapeHtml(key)}" title="关闭${escapeHtml(title)}" aria-label="关闭${escapeHtml(title)}">${icon("close", 13)}</button>`
    : "";
  const panelHeader = (label, key, total, title, open = drawerOpen) => drawer
    ? `<header>
        <button class="io-drawer-toggle" type="button" data-io-drawer="${escapeHtml(key)}" aria-expanded="${open}" title="${open ? "收起" : "展开"}${escapeHtml(title)}">
          <span class="io-drawer-chevron" aria-hidden="true"></span>
          <span class="io-label">${escapeHtml(label)}</span>
          <span class="io-meta">${total} chars</span>
        </button>
        <button class="icon-button subtle" type="button" data-copy="${escapeHtml(key)}" title="复制${escapeHtml(title)}" aria-label="复制${escapeHtml(title)}">${icon("copy", 13)}</button>
        ${closeButton(key, title)}
      </header>`
    : `<header><span class="io-label">${escapeHtml(label)}</span><span class="io-meta">${total} chars</span><button class="icon-button subtle" type="button" data-copy="${escapeHtml(key)}" title="复制${escapeHtml(title)}" aria-label="复制${escapeHtml(title)}">${icon("copy", 13)}</button></header>`;
  const panelBody = (body, key, open = drawerOpen) => drawer
    ? `<div class="io-drawer-content" data-io-drawer-content="${escapeHtml(key)}"${open ? "" : " hidden"}>${body}</div>`
    : body;
  const thinkPanel = think
    ? `<section class="io-panel trajectory-think" data-payload="${escapeHtml(`${outputKey}-think`)}">
        ${panelHeader("THINK", `${outputKey}-think`, toolLimitText(think, 4000, 40).total, "思考内容", false)}
        ${panelBody(`<pre>${escapeHtml(toolLimitText(think, 4000, 40).preview)}</pre>`, `${outputKey}-think`, false)}
      </section>`
    : "";

  return `${thinkPanel}<div class="trajectory-io-grid">
    <section class="io-panel${drawerOpen ? " is-drawer-open" : ""}" data-payload="${escapeHtml(inputKey)}" data-json-kind="input" aria-label="入参 JSON">
      ${panelHeader("入参 JSON", inputKey, inputView.total, "入参")}
      ${panelBody(`<pre class="trajectory-json-value">${escapeHtml(inputView.preview || "（无入参）")}</pre>`, inputKey)}
    </section>
    <section class="io-panel ${statusClass === "is-error" ? "io-error" : ""}${drawerOpen ? " is-drawer-open" : ""}" data-payload="${escapeHtml(outputKey)}" data-json-kind="output" aria-label="出参 JSON">
      ${panelHeader("出参 JSON", outputKey, outputView.total, "出参")}
      ${panelBody(`${outBody}${note}${fullButton}`, outputKey)}
    </section>
  </div>`;
}

function toolPrettyValue(value) {
  const text = String(value || "").trim();
  if (!text) return "";
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function toolLimitText(value, maxChars, maxLines) {
  const text = String(value || "");
  const lines = text.split("\n");
  let preview = lines.slice(0, maxLines).join("\n");
  if (preview.length > maxChars) preview = preview.slice(0, maxChars);
  const truncated = preview.length < text.length;
  return { preview, truncated, hidden: Math.max(text.length - preview.length, 0), total: text.length };
}

// structuredInvocationSummary 翻译已知结构化工具的入参形态：列表和作业操作
// payload 必须折成单句人话，绝不允许 JSON.stringify 整对象进折叠摘要。
// 返回空串表示该入参不属于已识别的已知形态，调用方退回通用摘要路径。
// 判据按工具名 + 关键入参键共同锚定，未知工具不进入任何分支。
function structuredInvocationSummary(name, parsed) {
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return "";
  if (name === "read_batch" && Array.isArray(parsed.paths)) {
    return `读取 ${parsed.paths.length} 个路径`;
  }
  if (name === "bg_manage" || name === "jobs_manage") {
    if (parsed.op === undefined && parsed.handle === undefined && !Array.isArray(parsed.handles)) return "";
    const op = String(parsed.op ?? "").trim();
    const handle = String(parsed.handle ?? "").trim();
    const handles = Array.isArray(parsed.handles) ? `${parsed.handles.length} 个句柄` : "";
    const tail = [handle, handles].filter(Boolean).join(" · ");
    return [op, tail].filter(Boolean).join(" · ");
  }
  if (name === "fork_subagents" && Array.isArray(parsed.subagents)) {
    return `派发 ${parsed.subagents.length} 个子代理`;
  }
  return "";
}

export function toolInvocationSummary(tool) {
  const raw = String(tool.input || "").trim();
  if (!raw) return "";
  let summary = "";
  try {
    const parsed = JSON.parse(raw);
    const name = String(tool.name || "").trim().toLowerCase();
    summary = structuredInvocationSummary(name, parsed);
    if (!summary) {
      summary = String(
        parsed?.command || parsed?.cmd || parsed?.path || parsed?.file_path ||
        parsed?.pattern || parsed?.query || parsed?.url || ""
      ).trim();
    }
  } catch {
    // Non-JSON tool arguments remain visible as their original compact text.
  }
  if (!summary) summary = raw;
  summary = summary.replace(/\s+/g, " ").trim();
  return summary.length > 180 ? `${summary.slice(0, 177)}…` : summary;
}

function chatChipSize(tool) {
  const chars = Number(tool.totalChars) || String(tool.output || "").length;
  if (chars <= 0) return "";
  return chars < 1024 ? `${chars} B` : `${(chars / 1024).toFixed(chars < 10240 ? 1 : 0)} KB`;
}

function statusMeta(status, error) {
  if (error || status === "error" || status === "failed") return { phase: "error", label: "失败", icon: "error", className: "is-error" };
  if (status === "cancelled" || status === "canceled" || status === "aborted") {
    return { phase: "cancelled", label: "已取消", icon: "stop", className: "is-cancelled" };
  }
  // interrupted 是 settledToolStatus 给"回合已结束、结果从没到"的终态；
  // unknown 是 Go 历史投影（kernel/session 投影）给"没有结果行"的终态。
  // 两者都不是完成态，绝不落进"已完成"。
  if (status === "interrupted") {
    return { phase: "cancelled", label: "已中断", icon: "stop", className: "is-cancelled" };
  }
  if (status === "unknown") {
    return { phase: "cancelled", label: "状态未知", icon: "stop", className: "is-cancelled" };
  }
  if (isToolRunningStatus(status)) return { phase: "running", label: "正在运行", icon: "source", className: "is-running" };
  return { phase: "success", label: "已完成", icon: "check", className: "is-success" };
}

function isToolRunningStatus(status) {
  return status === "running" || status === "pending";
}

function formatDuration(duration) {
  const milliseconds = Number(duration) / 1e6;
  if (!Number.isFinite(milliseconds) || milliseconds <= 0) return "";
  return milliseconds >= 1000 ? `${(milliseconds / 1000).toFixed(1)}s` : `${Math.round(milliseconds)}ms`;
}

function shortKind(kind = "source") {
  return ({ documentation: "DOC", configuration: "CFG", capability: "CAP", read: "READ" })[kind] || String(kind).slice(0, 3).toUpperCase();
}
