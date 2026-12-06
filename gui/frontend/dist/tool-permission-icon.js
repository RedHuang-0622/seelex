// tool-permission-icon.js — 工具图标的**前端消费面**：工具名 → 权限组 → 语义图标名。
//
// 判据唯一落在后端权限路由组表（backend/limit/policy.RoutePermissionGroup，
// LMRW glob 路由）；后端把判据读数整份下发进 runtime 快照的
// `tool_permission_groups`（与 permission_profiles 同层，进程级目录），本模块只在
// 快照到达时收一次，渲染层按工具名查组、按组查语义名。前端不复制任何"工具名
// 前缀猜测"——目录里没有的名字（未分封的动态 MCP 工具、旧后端）一律回退
// terminal，与"未分封按框架默认走审批"的诚实口径一致。
//
// GROUP_ICONS 是「权限组 → **语义名**」的唯一展示判据表：组词表 = contract/dto 的
// 权限组（ro | rw | rw_session | rw_desktop | ctl | adm | bash | sched）。
// 语义名交给 icon-registry.js 渲染——这里**不出现任何路径数据**，也不再有
// "某个组返回 Material 键、另一个组返回描边键"的混用（那会让定时任务组静默
// 渲染成一枚语义错的图形）。
//   - ro 不改共享状态 → search（只读/检索）；
//   - rw / rw_session 都写（项目文件 / 本会话工作台）→ pen-line；
//   - rw_desktop 写共享外设 → mouse-pointer-click；
//   - bash 执行命令 → terminal；
//   - ctl 叫停 loop / 派生 / 治理 → hourglass（编排控制流）；
//   - sched 定时任务运维（调度台账）→ calendar（时间/日程语义）；
//   - adm 改能力面本身（插件 / MCP / 模式开关）→ puzzle。
const GROUP_ICONS = {
  ro: "search",
  rw: "pen-line",
  rw_session: "pen-line",
  rw_desktop: "mouse-pointer-click",
  bash: "terminal",
  ctl: "hourglass",
  sched: "calendar",
  adm: "puzzle"
};

// 未分封 / 目录缺失 / 未知组的一律回退 terminal（形状兜底，不猜类别）。
const FALLBACK_ICON = "terminal";

// permissionGroups 是快照下发的「工具名 → 权限组」目录；null = 未收到
// （旧后端 / 极简宿主），所有名字都走回退。
let permissionGroups = null;

// setToolPermissionGroups 收快照下发的目录（幂等：同一份反复设置无副作用）。
// 非对象输入（缺字段 / 旧后端）一律重置为"未收到"。
export function setToolPermissionGroups(groups) {
  permissionGroups = groups && typeof groups === "object" && !Array.isArray(groups) ? groups : null;
}

// toolPermissionGroup 返回工具名判到的权限组（未分封 / 无目录回空串）。
export function toolPermissionGroup(name) {
  if (!permissionGroups) return "";
  return String(permissionGroups[String(name || "")] || "");
}

// toolPermissionIcon 返回工具名应显示的**语义图标名**（供 components.js 的 icon() 消费）。
export function toolPermissionIcon(name) {
  return GROUP_ICONS[toolPermissionGroup(name)] || FALLBACK_ICON;
}
