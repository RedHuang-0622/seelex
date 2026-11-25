import { escapeHtml, icon, materialIcon } from "./components.js";
import { ROLE_SLOT_COUNT, identiconModel, renderAvatar } from "./identicon.js";
import { renderAgentConversationPanel } from "./agent-conversation-view.js";

// team-board-view.js 是「团队（Teamwork）」看板的**纯渲染件**（不碰 DOM，便于 node:test）。
//
// 形状（2026-10-08 · 侧边栏瘦身 + 详情页下钻）：侧边栏只报**最小可读集**，细节一律交给
// **详情页**（用户点开才看）。
//
//   ┌ 侧边栏（#team-board-view）──────────────────────────────────────┐
//   │ 看板头      team_id · 版本 · 一行计数                            │
//   │ 槽位甘特图  左表 = 头像 / 名字（零小字），右图 = 依赖槽位覆盖        │
//   │             1 格 = 1 层依赖，不把 started/finished 读成工期        │
//   │ 团队成员    identicon 头像 + 状态点 + 队列徽标（零文字，全文在 title）│
//   │ 审计        最近 4 条（一行一条）                                 │
//   └──────────────────────────────────────────────────────────────────┘
//
// 注意力分层（2026-11-07 静态稿口径，形状唯一事实 = teammate-glance-board.html）：
// 工作台只回答"安危 / 大概"，小字全部退场——条内零文字零图标，行尾状态图标替状态词，
// 行首 identicon 头像替角色名，里程碑抬头只剩状态图标 + 名字 + 依赖徽标 + 进度环 + n/m。
// 被撤下的每一项小字都在固定去处：条 title（悬停全文）→ 详情页（逐条落位），本文件内
// "同一句话只写一次"。
//
// 四条**必须写下来**的口径（不写下来，形状会自己长回去）：
//
//  1. **横轴仍是依赖槽位，不是执行时间**：一格 = 一层依赖；work_item.started_at /
//     finished_at 不进入看板几何，也不被解释成工期。右侧甘特的视觉只改变信息组织，
//     不改变既有的依赖语义。
//  2. **不画箭头**：依赖关系不画成几何。里程碑的屏障（depends_on）与工作项的 DAG 在详情页的
//     「依赖」页签里逐条列全（每条前驱带**状态**，并且反向列出**被谁依赖**）。一句话说得清
//     的事不画成折线——尤其在只有 ~360px 的产品右栏里，折线只会把行挤没。
//     里程碑行上留下的唯一提示是锁图标（含"等 X + Y"）：它回答"这一块现在进不进得去"，
//     那正是屏上要一眼看到的那件事。图标走共享 Material 图标管线，不用 emoji。
//  3. **三种详情页共用一套壳**（页签 + 返回栈）：里程碑 / Work Item / teammate。
//     **Work Item 详情页被另外两种页复用**（里程碑页的「Work Item」页签、teammate 页的
//     「负责的 Work Item」页签都点进**同一个** renderWorkItemDetail）——一处定义，两处下钻，
//     不各写一份"差不多"的页面。
//  4. **判定只有一个判据**：状态折算（effStatus / milestoneEff）、槽位（slotOf）、屏障放行
//     （hasUndoneDep）在这份文件里各只有一处；侧边栏行与详情页都读它，不各算一遍。
//
// 数据源三份，全部是后端只读投影——前端**没有任何写入口**（渲染结果不回写后端）：
//   1. plan   计划本体：sessionstore.TeamworkPlan（team_id / version / members /
//              milestones / work_items）。**顺序的唯一事实是 depends_on**（里程碑之间看
//              milestones[].depends_on，里程碑内部看 work_items[].depends_on），本件不从
//              调用姿势猜顺序。
//   2. jobs   作业投影：与工作表格同源的作业行（handle / state / exit_code / bytes /
//              node / scope.subject）。注意 jobs I-4：**句柄只是投影**，进程重启后一律视为过期，
//              真值以 Observe 的返回为准。（本件用它画详情页的「作业」页签。）
//   3. events 审计流水：sessionstore.TeamworkEvent[]（plan / dispatch / join / milestone / retire）。
//
// **没有阶段（stages）这个概念**（2026-10-04）：计划里只有里程碑 + 工作项，看板也只按
// 这两层画。老口径的计划即便在 JSON 里还带着 stages，它也不会被当成编排形状。

const TEXT_LIMIT = 160;
const CONTENT_LIMIT = 240;

// LINK_ICON / INFO_ICON 是两枚内联 SVG（lucide ISC 子集，24 viewBox stroke，与其余 stroke
// 图标同一风格）。为什么内联：components.js 的 MATERIAL_ICONS 注册表没有 link / info 两个键，
// 而该文件正由并行车道维护（本任务禁改）；materialIcon 对未注册键会**静默回退**成
// account_tree（"看起来有图标其实语义错"）。各只此一处定义、一处使用；注册表日后补上键名时
// 应删掉内联、改回 materialIcon。
const LINK_ICON = '<svg class="icon" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>';
const INFO_ICON = '<svg class="icon" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>';
// AUDIT_LIMIT 是侧边栏审计节的行数：审计是"最近发生了什么"的尾巴，不是台账——全量在
// 详情页的「动态」页签里（按里程碑 / 工作项 / teammate 各自过滤过）。
const AUDIT_LIMIT = 6;

// 身份色槽的唯一判据在本文件之外：identicon.js 把 role 名折成 6 个色槽之一
// （SHA-256 摘要，见那里的算法说明）。这里只做一次转发，不另算一套。
//
// 为什么**不再是**"按首次出现的次序登记"（上一版口径）：
//   · 头像必须**绑定稳定身份**——登记序会把颜色绑到"进入渲染的次序"上，计划里增减一位，
//     后面所有人换色，头像跟着变（任务书明确禁止）；
//   · 唯一的输入只剩 role 名本身，因此同一 role 跨刷新、跨会话、跨进程都同一色槽。
// 代价（明确接受）：6 个色槽装不下任意多个 role，撞槽时不再有"第 7 位起叠斜纹"这条
// 第二通道——识别冗余改由**头像几何**承担（图案取 15 位网格 + 5 种形状，区分度远高于斜纹）。
export function roleSlotOf(role) {
  const name = String(role ?? "");
  if (!name) return 0;
  return identiconModel("agent", name).roleSlot;
}

// roleColorVar 把 role 折成身份色族里的令牌名（--role-0..5，深浅两轴由 styles.css 映射）。
export function roleColorVar(role) {
  return `--role-${roleSlotOf(role) % ROLE_SLOT_COUNT}`;
}

// memberKindOf 是「这位是人还是 Agent」的**唯一判据**。
//
// 数据侧没有 kind 字段（contract/dto/teamwork_board.go 的 TeamworkMemberView 只有 role），
// 但契约里有两个内建角色常量：TeamworkRoleMain = "main"、TeamworkRoleUser = "user"
// （contract/dto/teamwork_plan.go）。`team_plan` 拒绝把内建角色编进 members[]，所以
// 在编 teammate 一定是 Agent；只有 role 恰好是 "user" 时才是人类成员。
// 不认识的 role 一律按 Agent 处理（队友都是 Agent），不猜第三种类型。
const TEAMWORK_ROLE_USER = "user";

export function memberKindOf(role) {
  return String(role ?? "").trim() === TEAMWORK_ROLE_USER ? "human" : "agent";
}

// memberAvatar 给出这一位的稳定头像：人类走 user 命名空间，Agent 走 agent 命名空间。
// 同一 role 在列表、详情页、任务条色点上永远同一图案（seed 只吃命名空间 + role）。
export function memberAvatar(role, size = 28) {
  const name = String(role ?? "").trim();
  if (!name) return "";
  return renderAvatar(memberKindOf(name), name, size, { decorative: true });
}

// ── 里程碑（屏障）与工作项（格栅节点）：纯函数 ────────────────────────

// milestonesOf 取里程碑数组；milestoneStatus 缺省 pending（空 = pending，见 sessionstore）。
export function milestonesOf(plan) {
  return Array.isArray(plan?.milestones) ? plan.milestones.filter(item => item && item.id) : [];
}

export function milestoneStatus(milestone) {
  const status = String(milestone?.status || "").trim().toLowerCase();
  return status || "pending";
}

// milestoneEff 是**里程碑线框色的唯一判据**。里程碑的状态字面量只有三个
// （sessionstore：""=pending / active / done，见 teamwork.go 的校验白名单），比工作项少一个
// review 与 interrupted —— 后者是"某件事被中断"，里程碑没有这件事。
//
// 为什么不复用 effStatus：effStatus 认的字面量是工作项那一族（running/review/failed），
// 里程碑的 active 落进去会被判成 pending —— 一块正在推进的里程碑会被画成"还没开始"。
export function milestoneEff(milestone) {
  const status = milestoneStatus(milestone);
  if (status === "done") return "done";
  if (status === "active" || status === "running") return "running";
  if (status === "review") return "review";
  if (status === "failed" || status === "killed") return "failed";
  return "pending";
}

// milestoneDepsOf 取里程碑之间的**屏障**依赖（去空白、去空项）。
export function milestoneDepsOf(milestone) {
  return (Array.isArray(milestone?.depends_on) ? milestone.depends_on : [])
    .map(dep => String(dep || "").trim())
    .filter(Boolean);
}

// milestoneAfterOf 取里程碑的**判据**（after；leader 写的验收边，与屏障是两回事）。
export function milestoneAfterOf(milestone) {
  return (Array.isArray(milestone?.after) ? milestone.after : [])
    .map(dep => String(dep || "").trim())
    .filter(Boolean);
}

// workItemsOf 取计划里的工作项（扁平数组，每条自带 milestone）。
export function workItemsOf(plan) {
  return Array.isArray(plan?.work_items) ? plan.work_items.filter(item => item && item.id) : [];
}

// itemStatus 读工作项状态（空 = pending，与 sessionstore 同口径）。
export function itemStatus(item) {
  return String(item?.status || "").trim().toLowerCase() || "pending";
}

// effStatus 是**工作项线框色的唯一判据**（口径 2）：interrupted 先抬成红，再按 status 取色。
//
// 一条红不裂成两条：failed 与 killed 同色；interrupted === true 也走这条红——被中断是
// 「需要恢复、可以重派」，与「跑失败了」在颜色上是同一件事（文案上才分开）。
// 为什么必须有这一个判据：颜色若在几处各算一遍，格子、色点、chip 就会各说各话。
export function effStatus(item) {
  if (item?.interrupted === true) return "failed";
  const status = itemStatus(item);
  if (status === "failed" || status === "killed") return "failed";
  if (status === "review") return "review";
  if (status === "done") return "done";
  if (status === "running") return "running";
  return "pending";
}

// itemDepsOf 取工作项的**里程碑内**依赖（去空白、去空项）。
export function itemDepsOf(item) {
  return (Array.isArray(item?.depends_on) ? item.depends_on : [])
    .map(dep => String(dep || "").trim())
    .filter(Boolean);
}

// itemsOfMilestone 取一个里程碑名下的工作项（按后端给的顺序）。
export function itemsOfMilestone(plan, milestoneID) {
  const id = String(milestoneID || "");
  return workItemsOf(plan).filter(item => String(item.milestone || "") === id);
}

// orderMilestones 按 depends_on 屏障做拓扑排序 + 层号（层 = 最长依赖链上的位置）。
// 依赖指向不存在的里程碑时忽略该边；成环时把剩下的里程碑按原顺序接在末尾（层号归 0，
// cyclic=true）——宁可在看板上显形，也不静默丢里程碑。
export function orderMilestones(plan) {
  const milestones = milestonesOf(plan);
  const ids = new Set(milestones.map(milestone => String(milestone.id)));
  const deps = new Map(milestones.map(milestone => [String(milestone.id), milestoneDepsOf(milestone)]));
  const depth = new Map();
  const ordered = [];
  let frontier = milestones.filter(milestone => deps.get(String(milestone.id)).filter(dep => ids.has(dep)).length === 0);
  for (const milestone of frontier) depth.set(String(milestone.id), 0);
  while (frontier.length) {
    for (const milestone of frontier) ordered.push(milestoneEntry(plan, milestone, depth.get(String(milestone.id))));
    const next = [];
    for (const milestone of milestones) {
      const id = String(milestone.id);
      if (depth.has(id)) continue;
      const pending = deps.get(id).filter(dep => ids.has(dep) && !depth.has(dep));
      if (pending.length) continue;
      const level = Math.max(0, ...deps.get(id).filter(dep => ids.has(dep)).map(dep => (depth.get(dep) ?? 0) + 1));
      depth.set(id, level);
      next.push(milestone);
    }
    frontier = next;
  }
  for (const milestone of milestones) {
    if (!depth.has(String(milestone.id))) ordered.push(milestoneEntry(plan, milestone, 0, true));
  }
  return ordered;
}

function milestoneEntry(plan, milestone, depth, cyclic = false) {
  const id = String(milestone.id);
  const known = new Set(milestonesOf(plan).map(item => String(item.id)));
  return {
    id,
    name: String(milestone.name || "").trim(),
    depends_on: milestoneDepsOf(milestone),
    missing_deps: milestoneDepsOf(milestone).filter(dep => !known.has(dep)),
    after: milestoneAfterOf(milestone),
    content: String(milestone.content || "").trim(),
    status: milestoneStatus(milestone),
    // depth = 屏障**深度**（依赖链最长路径）；layer 由 ganttModel 另写成**拓扑序号**。
    // 两者在链式计划里恰好相同，在「两个互不依赖的里程碑」或成环时会分叉 —— 两个数都留着，
    // 详情页的「屏障层号」读 depth，格栅的逐块配色读 layer。
    depth,
    cyclic,
    items: itemsOfMilestone(plan, id),
  };
}

// orderWorkItems 按**里程碑内**依赖做拓扑排序 + 层号；blocked = 前置还没验收通过。
//
// blocked 不是"不能派"，而是"现在派会被闸门拒"——它与后端的判据同源（依赖必须 done），
// 于是看板说"被卡住"与编排面真的拒收是同一条事实，不会各说各话。
//
// `allByID` 是**全计划**的工作项索引（ganttModel 传进来；单独调用时缺省退回本里程碑）。
// 三个字段各说各的那一件事（独立验证 ③：以前一个 byID 身兼三职，"在别的里程碑里"被读成
// "不存在"——既写「依赖缺失」，又永久 `blocked`，而几何那边 `slotOf` 用的是全计划索引、
// 明明按跨里程碑算了槽位，同一件事三个说法）：
//   missing_deps = **全计划里根本不存在**的 id（真写错了，只有这一类才配叫"依赖缺失"）；
//   cross_deps   = 全计划里存在、但**不在本里程碑**的 id（编排口径只允许同里程碑内）；
//   blocked      = 按**全计划**的状态判：存在且 done 才算放行（取不到 = 没 done = 卡住）。
export function orderWorkItems(items, allByID = null) {
  const list = (Array.isArray(items) ? items : []).filter(item => item && item.id);
  const ids = new Set(list.map(item => String(item.id)));
  const byID = new Map(list.map(item => [String(item.id), item]));
  const scope = allByID instanceof Map ? allByID : byID;
  const depth = new Map();
  const ordered = [];
  let frontier = list.filter(item => itemDepsOf(item).filter(dep => ids.has(dep)).length === 0);
  for (const item of frontier) depth.set(String(item.id), 0);
  while (frontier.length) {
    for (const item of frontier) ordered.push(workItemEntry(item, byID, depth.get(String(item.id)), false, scope));
    const next = [];
    for (const item of list) {
      const id = String(item.id);
      if (depth.has(id)) continue;
      const pending = itemDepsOf(item).filter(dep => ids.has(dep) && !depth.has(dep));
      if (pending.length) continue;
      const level = Math.max(0, ...itemDepsOf(item).filter(dep => ids.has(dep)).map(dep => (depth.get(dep) ?? 0) + 1));
      depth.set(id, level);
      next.push(item);
    }
    frontier = next;
  }
  for (const item of list) {
    if (!depth.has(String(item.id))) ordered.push(workItemEntry(item, byID, 0, true, scope));
  }
  return ordered;
}

function workItemEntry(item, byID, depth, cyclic = false, scope = byID) {
  const deps = itemDepsOf(item);
  return {
    item,
    id: String(item.id),
    depth,
    cyclic,
    depends_on: deps,
    missing_deps: deps.filter(dep => !scope.has(dep)),
    cross_deps: deps.filter(dep => !byID.has(dep) && scope.has(dep)),
    blocked: deps.some(dep => itemStatus(scope.get(dep)) !== "done"),
  };
}

// slotOf 是 FS（finish→start）语义的槽位：无依赖 = 0，否则 max(slot(d) + dur(d))，dur 恒 1
// ——紧贴最后一个前驱的右端。成环走 seen 集合兜底当 0（不假造槽位）；**自指依赖不占槽位**
// ——它不表示任何先后关系，占一格只会让这一行凭空右移一格。
function slotOf(id, byID, seen = new Set()) {
  const key = String(id);
  const item = byID.get(key);
  if (!item || seen.has(key)) return 0;
  const deps = itemDepsOf(item).filter(dep => dep !== key && byID.has(dep));
  if (!deps.length) return 0;
  const next = new Set(seen);
  next.add(key);
  return Math.max(...deps.map(dep => slotOf(dep, byID, next) + 1));
}

// hasUndoneDep 是**屏障**的单一判据：depends_on 里只要有一个不是 done（含指向不存在的
// 里程碑）就算没放行。锁/解锁由它决定，详情页的「屏障」读数也由它决定——一处判定，两处显示。
function hasUndoneDep(frames, deps) {
  return (Array.isArray(deps) ? deps : []).some(dep => {
    const owner = frames.find(frame => frame.id === dep);
    return !owner || owner.status !== "done";
  });
}

// memberQueueOf 取某位 teammate 的工作项名称队列：优先用后端算好的 queue，缺失时按
// 工作项自行派生（**同一条判据**：未完成的工作项才占队列）。两种来源读法一致，
// 所以后端降级（旧投影）时看板不会显示成"这个人无事可做"。
export function memberQueueOf(plan, role) {
  const name = String(role || "");
  const member = (Array.isArray(plan?.members) ? plan.members : []).find(entry => entry && String(entry.role || "") === name);
  if (member && Array.isArray(member.queue)) return member.queue.map(entry => String(entry || "")).filter(Boolean);
  return workItemsOf(plan)
    .filter(item => String(item.role || "") === name && itemStatus(item) !== "done")
    .map(item => String(item.name || item.id));
}

// memberWorkOf 取某位 teammate **名下全部**工作项（含已销项）：侧边栏那行报的是"这个人负责
// 几件事、做完几件"，不是"还剩几件"——两个问题两个数，缺一个就读不出进度。
export function memberWorkOf(plan, role) {
  const name = String(role || "");
  return workItemsOf(plan).filter(item => String(item.role || "") === name);
}

// memberMessagesOf 取某位 teammate 的消息队列（尾插回执；后端给多少读多少）。
export function memberMessagesOf(plan, role) {
  const name = String(role || "");
  const member = (Array.isArray(plan?.members) ? plan.members : []).find(entry => entry && String(entry.role || "") === name);
  return Array.isArray(member?.messages) ? member.messages.filter(message => message && message.text) : [];
}

// memberStatusOf 取某位 teammate 的实时状态：**只有 running / free 两个值**
// （2026-10-04 用户口径）。
//
// 后端给什么认什么，但取值收敛到这两个：一个"没在干活的人"不该有 done / idle / review
// 三种写法（前端各写一遍就是三份口径）。后端缺失时按 free —— 缺状态字段是降级输入，
// 而"这个人此刻没在跑"是降级下最诚实的读法。
export function memberStatusOf(plan, role) {
  const name = String(role || "");
  const member = (Array.isArray(plan?.members) ? plan.members : []).find(entry => entry && String(entry.role || "") === name);
  const status = String(member?.status || "").trim().toLowerCase();
  if (status === "running") return "running";
  return "free";
}

// memberOf 取某位 teammate 的成员行（拿不到 = 这位不在编；调用方据此退场而不是画空壳）。
export function memberOf(plan, role) {
  const name = String(role || "");
  return (Array.isArray(plan?.members) ? plan.members : []).find(entry => entry && String(entry.role || "") === name) || null;
}

// memberCurrentSessionOf 反解"这位 teammate 此刻那件事的会话"：优先在跑的工作项，
// 其次等验收的，都没有就退到它最近开过工的那件事；一件都没开过 → 全空（**调用方不挂
// 入口**：teammate 的角色会话读面是群聊车道形状——main 车道 = 主会话整段，而它自己的
// 行从来不写在那里，退过去就是把主代理的会话冒充成这位的会话，见 renderTeamQueue）。
//
// 为什么前端也要算一份：后端已经给了 current_session_id / current_work_item（权威），
// 这里在同一条口径上做**降级兜底**——老快照（没有这两个字段）仍然要能点出正确的入口，
// 而不是退回"员工的长期历史会话"。两处都读同一份事实（工作项 + 状态），不存在第二份口径。
export function memberCurrentSessionOf(plan, role) {
  const name = String(role || "");
  const member = (Array.isArray(plan?.members) ? plan.members : []).find(entry => entry && String(entry.role || "") === name);
  const provided = String(member?.current_session_id || "").trim();
  if (provided) {
    return { session_id: provided, work_item: String(member?.current_work_item || ""), name: "" };
  }
  let running = null;
  let review = null;
  let last = null;
  for (const item of workItemsOf(plan)) {
    if (String(item.role || "") !== name) continue;
    const session = String(item.session_id || "").trim();
    if (!session) continue;
    const status = itemStatus(item);
    if (status === "running") running = item;
    else if (status === "review" && !review) review = item;
    else last = item;
  }
  const chosen = running || review || last;
  if (!chosen) return { session_id: "", work_item: "", name: "" };
  return { session_id: String(chosen.session_id || ""), work_item: String(chosen.id || ""), name: String(chosen.name || "") };
}

// teammateSessionEntry 决定"这位的会话"该开什么——**两条入口共用这一份判定**
// （看板的 teammate 行 + Agent Team 面板成员行）。
//
// 判据只有一条事实：这位是不是这份团队计划里的 teammate。
//   - 是，且有"这件事自己的会话" → `{kind:"live", session_id, work_item}`：开实时读面
//     （一 Work Item 一套 Session，那一轮活跑在**进程内执行面**上，正文只能实时读）；
//   - 是，但没有（还没派活 / 已验收销项）→ `{kind:"none", reason}`：**不打开**。
//     为什么"不打开"而不是"退回角色会话"（2026-10-04 用户口径修正：查看 teammate 的
//     会话"总是看到主代理的会话"）：teammate 的角色会话读面是**群聊车道**形状——main
//     车道 = **主会话整段**，而 teammate 自己那条车道在存储里从来没有行（worker 回合不写
//     存储）。退过去，用户看到的就是主代理的会话被当成这位的会话。宁可不给入口。
//   - 不是 teammate（goal-a2a 的 tl 等真有自己角色的会话）→ `{kind:"role"}`：照旧走角色会话。
export function teammateSessionEntry(plan, role) {
  const name = String(role || "").trim();
  if (!name) return { kind: "none", reason: "角色名为空" };
  const current = memberCurrentSessionOf(plan, name);
  if (current.session_id) {
    return { kind: "live", session_id: current.session_id, work_item: current.work_item, name: current.name };
  }
  if (memberOf(plan, name)) {
    return { kind: "none", reason: noOwnSessionNote(name) };
  }
  return { kind: "role" };
}

// noOwnSessionNote 是"这一位此刻没有自己的会话"的同一句话（看板上是 title，详情页上是提示）：
// 一句话只写一次，用户在两处读到的是同一份解释。
function noOwnSessionNote(role) {
  return `${role} 这一位此刻没有自己的会话：teammate 的每一件事各自一套 Session（一 Work Item 一套），没有在跑或待验收的工作项就没有可看的正文`;
}

// summarizeTeam 是看板头部的一行计数（里程碑 / 工作项 / 在编 / 作业）。
//
// 只报事实，不给阶段数——阶段口径已退场，工作项才是"排了多少活、走了多少"的单位。
export function summarizeTeam(plan, jobs) {
  const members = Array.isArray(plan?.members) ? plan.members.filter(Boolean) : [];
  const milestones = milestonesOf(plan);
  const items = workItemsOf(plan);
  const statuses = items.map(itemStatus);
  const jobList = (Array.isArray(jobs) ? jobs : []).filter(Boolean);
  return {
    members: members.length,
    milestones_total: milestones.length,
    milestones_done: milestones.filter(milestone => milestoneStatus(milestone) === "done").length,
    items_total: items.length,
    items_done: statuses.filter(status => status === "done").length,
    items_running: statuses.filter(status => status === "running").length,
    items_review: statuses.filter(status => status === "review").length,
    items_failed: statuses.filter(status => status === "failed").length,
    jobs_running: jobList.filter(job => jobState(job) === "running").length,
    jobs_failed: jobList.filter(jobFailed).length,
    jobs_done: jobList.filter(job => jobState(job) === "done").length,
  };
}

// 作业终态：failed / killed 都算「这条作业没走通」，不把被杀当成还在跑。
const FAILED_JOB_STATES = new Set(["failed", "killed"]);

// jobState / jobFailed 是作业行的状态读法：缺字段一律当未知，不当作 done。
export function jobState(job) {
  return String(job?.state || "").trim().toLowerCase();
}

export function jobFailed(job) {
  return FAILED_JOB_STATES.has(jobState(job));
}

const AXIS_TICK_INTERVALS = 6;
const MIN_BAR_SPAN = 0.012;

function sequenceAxis(slots) {
  const ticks = Array.from({ length: slots + 1 }, (_, index) => ({
    fraction: slots > 0 ? index / slots : 0,
    at: 0,
    label: String(index),
  }));
  return { mode: "sequence", start: 0, end: slots, duration: slots, ticks };
}

function geometry(offset, span) {
  const safeSpan = Math.max(0, Math.min(1, Number(span) || 0));
  const safeOffset = Math.max(0, Math.min(1 - Math.min(MIN_BAR_SPAN, safeSpan), Number(offset) || 0));
  return {
    offset: safeOffset,
    span: Math.max(Math.min(MIN_BAR_SPAN, 1 - safeOffset), safeSpan),
  };
}

// ── 依赖槽位甘特图（不是时间轴）────────────────────────────────
//
// 几何只有两份事实：`slot / slots` 给横向起点与一格宽度，CSS 再把它们乘成百分比。
// 渲染件不量 rect、不写像素；横轴一格恒等于一层依赖，不读取 started_at / finished_at。

// ganttModel 把计划排成“里程碑分组 + 工作项任务行”的槽位模型。`slot / dur` 是工作项
// 在依赖链上的起点与长度（恒 1 格），里程碑 `sum` = 名下工作项的 min(slot)..max(end)。
//
// 行序 = 里程碑屏障的拓扑序（orderMilestones）；里程碑内工作项按里程碑内 DAG 排
// （orderWorkItems），WI 编号串按这个序读，才与"被依赖者在前"一致。
export function ganttModel(plan) {
  const byID = new Map(workItemsOf(plan).map(item => [String(item.id), item]));
  const ordered = orderMilestones(plan);
  const frames = ordered.map((frame, layer) => ({
    ...frame,
    layer,
    locked: hasUndoneDep(ordered, frame.depends_on),
    rows: [],
    sum: { s: 0, e: 0, empty: true },
    window: null,
    done: 0,
    total: 0,
  }));
  for (const frame of frames) {
    // 全计划 byID 传进去：行上的「依赖缺失 / 跨里程碑依赖 / 被卡住」三条判据都要看全计划
    // （几何那边的 slotOf 用的也是它），否则同一件事会被说成三个样（独立验证 ③）。
    frame.rows = orderWorkItems(frame.items, byID).map(entry => {
      const slot = slotOf(entry.id, byID);
      return {
        ...entry,
        milestone_id: frame.id,
        layer: frame.layer,
        slot,
        dur: 1,
        end: slot + 1,
        depth: slot,
        offset: 0,
        span: 0,
      };
    });
    frame.total = frame.rows.length;
    frame.done = frame.rows.filter(row => itemStatus(row.item) === "done").length;
  }
  const rows = frames.flatMap(frame => frame.rows);
  const frameByID = new Map(frames.map(frame => [frame.id, frame]));
  for (const frame of frames) {
    if (!frame.rows.length) continue;
    frame.sum = {
      s: Math.min(...frame.rows.map(row => row.slot)),
      e: Math.max(...frame.rows.map(row => row.end)),
      empty: false,
    };
  }
  // 空里程碑不画零宽条：它落在屏障前驱汇总条的**右端**（无前驱 → 槽 0）——那一格正是
  // 「这一块还没排活、但它接在谁后面」读得出来的地方。
  for (const frame of frames) {
    if (!frame.sum.empty) continue;
    let at = 0;
    for (const dep of frame.depends_on) {
      const owner = frameByID.get(dep);
      if (owner) at = Math.max(at, owner.sum.e);
    }
    frame.sum = { s: at, e: at, empty: true };
  }
  let slots = 1;
  for (const row of rows) slots = Math.max(slots, row.end);
  for (const frame of frames) slots = Math.max(slots, frame.sum.e);
  const axis = sequenceAxis(slots);
  for (const row of rows) {
    const bar = geometry(row.slot / slots, 1 / slots);
    row.offset = bar.offset;
    row.span = bar.span;
  }
  for (const frame of frames) {
    if (!frame.rows.length) continue;
    const startOffset = Math.min(...frame.rows.map(row => row.offset));
    const endOffset = Math.max(...frame.rows.map(row => row.offset + row.span));
    frame.window = geometry(startOffset, endOffset - startOffset);
  }
  return { frames, rows, slots, axis };
}

// renderTeamGantt 是**里程碑**那一节：刻度尺（sticky）→ 一块一个里程碑（抬头行读状态图标 /
// 名字 / 依赖徽标 / 进度环 / n/m，名下**每件工作项各一行**，行右侧是这一件自己那一格）。横轴是
// **依赖槽位，不是时间**；这句话不再印在刻度尺上（2026-11-07 注意力分层口径：刻度尺零文字），
// 收进一枚 info 图标的 title / aria-label，全文仍在详情页的「依赖槽位」字段里。
export function renderTeamGantt(plan) {
  const model = ganttModel(plan);
  if (!model.frames.length) return "";
  const ticks = model.axis.ticks.map(tick =>
    `<span class="team-gantt-tick" data-tick="${escapeHtml(String(tick.fraction))}" style="--tick:${tick.fraction}"><i></i><b>${escapeHtml(tick.label)}</b></span>`
  ).join("");
  const basis = "横轴 = 依赖槽位（非时间）· 1 格 = 1 层依赖";
  return `<section class="team-section" data-team-gantt data-axis-mode="${model.axis.mode}">
      <div class="team-section-title"><span class="team-section-icon">${materialIcon("timeline", 15)}</span><span>依赖槽位甘特图</span><span class="team-section-count" title="共 ${model.frames.length} 个里程碑">${model.frames.length}</span></div>
      <div class="team-gantt-scroll">
        <div class="team-gantt-content" style="--team-gantt-columns:${model.slots}">
          <div class="team-gantt-ruler" data-role="ruler">
            <span class="team-gantt-ruler-label"><span class="team-gantt-ruler-info" role="img" aria-label="${basis}" title="${basis}">${INFO_ICON}</span></span>
            <div class="team-gantt-ruler-plot">
              ${ticks}
            </div>
          </div>
          <div class="team-gantt-rows">${model.frames.map(renderMilestoneRow).join("")}</div>
        </div>
      </div>
    </section>`;
}

// lockChip 画屏障标记（详情页 chips 与抬头行 locked 分支共用）：**只画图标**，字留在
// aria-label / title 里。
function lockChip(frame) {
  if (frame.locked) {
    return `<span class="team-dag-lock" role="img" aria-label="屏障未放行" title="屏障未放行：depends_on 里还有没完成的里程碑">${materialIcon("lock", 13)}</span>`;
  }
  const done = milestoneStatus(frame) === "done";
  const label = done ? "已完成" : "屏障已放行";
  return `<span class="team-dag-lock is-open" role="img" aria-label="${label}" title="${label}：依赖的里程碑都已放行">${materialIcon(done ? "task_alt" : "lock_open", 13)}</span>`;
}

// progressRing 是里程碑抬头的进度环（小 SVG donut）：done=绿满环 / 已有完成份额=黄 / 空=灰。
// 颜色只引语义 token（--status-*），轨道是 --border-strong；环不承载文字（n/m 数字在旁边），
// aria-hidden——读数由旁边的 done/total 文本承担，不重复报第二遍。
function progressRing(done, total) {
  const ratio = total > 0 ? done / total : 0;
  const r = 5.5;
  const circumference = 2 * Math.PI * r;
  const color = total > 0 && done === total
    ? "var(--status-done)"
    : ratio > 0 ? "var(--status-running)" : "var(--status-idle)";
  return `<svg class="team-gantt-ring" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="${r}" fill="none" stroke="var(--border-strong)" stroke-width="2.5"></circle><circle cx="8" cy="8" r="${r}" fill="none" stroke="${color}" stroke-width="2.5" stroke-dasharray="${(ratio * circumference).toFixed(2)} ${circumference.toFixed(2)}" stroke-linecap="round" transform="rotate(-90 8 8)"></circle></svg>`;
}

// renderMilestoneRow 渲染**一个里程碑 = 一块**：抬头行 + 名下每件工作项各一行。
//
// 抬头行（2026-11-07 注意力分层口径，形状唯一事实 = teammate-glance-board.html）：
//   状态图标（locked→lock / done→task_alt / active→play_circle，色彩由 data-eff 通道给）
//   + 人类名字（加粗，唯一可读文字）+ 依赖徽标（link 图标 + 个数）+ 进度环 + done/total。
//   id / deps 文字（"等 X + Y"）/ 内容摘要全部退场：id 与摘要进 data-tip，逐条依赖在详情页
//   的「依赖」页签。没有名字的里程碑退回 id——按钮不能没有可读名。
//
// 一行一件事（2026-10-08 口径校正）：一件工作项一行，同槽并行 = 两行同列，格子宽度恒等于一层，
// 任何形状都不切、不叠、不挤。里程碑汇总条同理零文字：进度是**真实**的 done/total（不是估算），
// 填充层宽度与抬头数字同源，全文在 title。
function renderMilestoneRow(frame) {
  const status = milestoneStatus(frame);
  const eff = milestoneEff(frame);
  const ratio = frame.total > 0 ? frame.done / frame.total : 0;
  const percent = Math.round(ratio * 100);
  const headIcon = frame.locked
    ? lockChip(frame)
    : `<span class="team-gantt-item-state" data-eff="${escapeHtml(eff)}" role="img" aria-label="${escapeHtml(stateText(status))}" title="${escapeHtml(stateText(status))}">${stateIcon(eff)}</span>`;
  const depBadge = frame.depends_on.length
    ? `<span class="team-dag-ms-dep-badge" title="屏障：等 ${escapeHtml(frame.depends_on.join(" + "))} 全部完成才放行">${LINK_ICON}${frame.depends_on.length}</span>`
    : "";
  // 依赖缺失 / 成环是异常读数：抬头只留一枚警示图标，全文进 title，详情页依赖页签逐条列全。
  const warns = [
    frame.missing_deps.length
      ? `<span class="team-dag-warn" role="img" aria-label="依赖缺失" title="depends_on 指向计划里不存在的里程碑：${escapeHtml(frame.missing_deps.join("、"))}">${icon("error", 12)}</span>`
      : "",
    frame.cyclic
      ? `<span class="team-dag-warn" role="img" aria-label="依赖成环" title="depends_on 成环，层号归 0 并接在末尾">${icon("error", 12)}</span>`
      : "",
  ].join("");
  // 里程碑内容是**一整句正文**：只挂悬停说明（data-tip），正文归详情页。
  const contentTip = frame.content ? ` · 内容：${escapeHtml(frame.content)}` : "";
  const headTip = `打开里程碑详情页：${escapeHtml(frame.id)}（基本信息 / Work Item / 成员 / 依赖 / 动态）${contentTip}`;
  const name = String(frame.name || "").trim() || frame.id;
  const summaryBar = frame.window
    ? `<span class="team-gantt-summary-bar" data-eff="${escapeHtml(eff)}" style="--slot:${frame.sum.s + 1};--slot-span:${Math.max(1, frame.sum.e - frame.sum.s)};--progress:${ratio}" title="里程碑进度：名下 ${frame.total} 件工作项已完成 ${frame.done} 件（${percent}%）">
          <span class="team-gantt-summary-progress"></span>
          <span class="team-gantt-bar-label">${escapeHtml(`已完成 ${frame.done}/${frame.total}`)}</span>
        </span>`
    : '<span class="team-gantt-empty-plot">尚未排活</span>';
  const wiRows = frame.rows.map(row => renderWorkItemRow(frame, row)).join("");
  return `<section class="team-gantt-group" data-milestone-id="${escapeHtml(frame.id)}" data-status="${escapeHtml(status)}" data-eff="${escapeHtml(eff)}" data-locked="${frame.locked ? "true" : "false"}" data-layer="${escapeHtml(String(frame.layer))}" data-sum-start="${frame.sum.s}" data-sum-end="${frame.sum.e}" data-empty="${frame.sum.empty ? "true" : "false"}" data-items="${frame.rows.length}">
      <div class="team-gantt-group-row">
        <div class="team-gantt-group-label">
          <button type="button" class="team-dag-ms-open is-openable" data-team-ms-open="${escapeHtml(frame.id)}" data-tip="${headTip}">
            ${headIcon}
            <b class="team-gantt-group-name">${escapeHtml(name)}</b>
            ${depBadge}${warns}
            ${progressRing(frame.done, frame.total)}
            <span class="team-dag-ms-count" title="名下工作项：${frame.done} 已完成 / 共 ${frame.total}">${frame.done}/${frame.total}</span>
          </button>
        </div>
        <div class="team-gantt-group-plot">${summaryBar}</div>
      </div>
      ${wiRows}
    </section>`;
}

function stateText(status) {
  const map = {
    active: "进行中",
    running: "执行中",
    done: "已完成",
    review: "待验收",
    failed: "异常",
    killed: "异常",
    pending: "待开始",
    free: "待命",
  };
  return map[String(status || "").toLowerCase()] || String(status || "待开始");
}

function stateIcon(eff) {
  // 图标名必须来自 components.js 已注册的键，否则 materialIcon 会**静默回退**成 account_tree
  // （"看起来有图标其实语义错"）。MATERIAL_ICONS 现有注册键里：done=task_alt / running=
  // play_circle / review=pending_actions（待验收）/ pending=schedule 都在；failed 的 error
  // **不在** MATERIAL_ICONS（上一版用 materialIcon("error") 实际渲染的是回退的组织树图标——
  // 一处潜伏的语义错），改用 stroke 注册表里真实存在的 error（icon() 对已注册键不回退）。
  if (eff === "done") return materialIcon("task_alt", 13);
  if (eff === "running") return materialIcon("play_circle", 13);
  if (eff === "review") return materialIcon("pending_actions", 13);
  if (eff === "failed") return icon("error", 13);
  return materialIcon("schedule", 13);
}

// itemProgress 是任务条填充的**唯一判据**。
//
// 事实边界（重要）：`TeamworkWorkItemView` **没有 progress 字段**（见
// contract/dto/teamwork_board.go）。真实可得的分数只有两个**端点**：
//   · done    → 已完成 = 100%（终态事实）
//   · pending → 未开始 = 0%（未开工事实）
// running / review / failed 的"做到几成"在数据里不存在——任务书要求"进度数据必须来自真实
// 任务数据、不要为了视觉效果随意设置进度"，所以这三种状态返回 kind="none"，任务条**不填**
// 进度层、也不显示百分数；状态本身由描边色 + 状态词 + 行首图标表达。
//
// 真实分数在别处仍然照实显示：里程碑抬头行 `done/total · %`、成员行 `done/owned · %`。
export function itemProgress(item) {
  const status = itemStatus(item);
  if (status === "done") return { kind: "exact", value: 1 };
  if (status === "pending" || status === "") return { kind: "exact", value: 0 };
  return { kind: "none", value: 0 };
}

// barTooltip 是任务条的悬停全文：编号 / 名字 / 状态 / 归属 / 位置 / 进度口径。
// 窄条被省略号截断时，读的人靠它拿到没被截掉的信息（任务书"Hover 显示完整信息"）。
function barTooltip({ id, name, status, role, position, progress }) {
  const parts = [id, name || "（未命名）", stateText(status)];
  if (progress.kind === "exact") parts.push(`${Math.round(progress.value * 100)}%`);
  if (role) parts.push(`@${role}`);
  parts.push(position);
  return parts.join(" · ");
}

function policyText(policy) {
  if (policy === "readonly") return "只读";
  if (policy === "readwrite") return "读写";
  return policy;
}

function rowPositionText(frame, row) {
  const parallel = frame.rows.filter(peer => peer.slot === row.slot).length;
  return `依赖槽 ${row.slot}${parallel > 1 ? ` · 同槽 ${parallel} 件并行` : ""}`;
}

// renderWorkItemRow 画**一件事一行**（2026-11-07 注意力分层口径）：左列（可点）= 行首头像 +
// 事项名 + 行尾状态图标，右列（可点）= 纯几何任务条。
//
// 条内**零文字零图标**（静态稿口径）：状态全部由描边 / 填充 / 虚实表达（data-eff 单一通道：
// done 实心、running/review 描边+浅底、failed 描边加粗、pending 虚线），条长 = 依赖槽位几何
// （slot / offset / span 事实不变）。被撤下的小字去处：编号与归属 → 条 title（悬停全文）与
// 详情页；状态词 → 行尾图标的 aria-label / title 与详情页；百分数 → 只在详情页（且仅有
// itemProgress 的真实分数时）。归属由**行首头像**承担（memberAvatar identicon，算法不改）；
// 没有归属就不画头像——身份通道在无主体时退场，而不是随便挑一个槽。
function renderWorkItemRow(frame, row) {
  const item = row.item;
  const id = String(item.id || "");
  const name = String(item.name || "").trim();
  const role = String(item.role || "").trim();
  const status = itemStatus(item);
  const eff = effStatus(item);
  const position = rowPositionText(frame, row);
  const tip = barTooltip({ id, name, status, role, position, progress: itemProgress(item) });
  const openTip = `打开 ${escapeHtml(id)} 的详情页（基本信息 / 依赖 / 执行会话 / 作业与回执 / 动态）`;
  const avatar = role ? `<span class="team-gantt-item-avatar">${memberAvatar(role, 18)}</span>` : "";
  // 行内唯一可读文字 = 事项名；没有名字的工作项退回 id（按钮不能没有可读名）。
  const displayName = name || id;
  const bar = `<span class="team-gantt-bar" data-eff="${escapeHtml(eff)}" data-item="${escapeHtml(id)}" style="--slot:${row.slot + 1}" title="${escapeHtml(tip)}"><span class="team-gantt-bar-label">${escapeHtml(stateText(status))}</span></span>`;
  const attrs = `data-item="${escapeHtml(id)}" data-slot="${row.slot}"`;
  return `<div class="team-gantt-item-row" ${attrs} data-eff="${escapeHtml(eff)}">
      <div class="team-gantt-item-label">
        ${avatar}
        <button type="button" class="team-dag-wi-open is-openable" data-team-page-open="${escapeHtml(teamPageRef("item", id))}" data-tip="${openTip}" title="${escapeHtml(tip)}">${escapeHtml(displayName)}</button>
        <span class="team-gantt-item-state" data-eff="${escapeHtml(eff)}" role="img" aria-label="${escapeHtml(stateText(status))}" title="工作项状态：${escapeHtml(status)}">${stateIcon(eff)}</span>
      </div>
      <div class="team-gantt-item-plot is-openable" ${attrs} data-team-page-open="${escapeHtml(teamPageRef("item", id))}" data-tip="${openTip}">
        ${bar}
      </div>
    </div>`;
}

// ── 详情页（里程碑 / Work Item / teammate 三种，共用一套壳）───────────────
//
// 壳的形状：一行页签 + 一层返回。**返回栈归 app.js 管**（它才知道用户从哪儿点进来的），
// 渲染件只认两件事：当前页 ref、以及"上一层是什么"（画返回键上的字）。
//
// 为什么要页签而不是把字段堆成一长条：三种页的字段数量差一个量级（里程碑 5 个字段 +
// 一张表 + 两条反向依赖），堆在一起就是一条读不完的流水账；页签把"用户此刻要回答的那个
// 问题"隔离出来（这块是什么 / 它依赖谁 / 谁在做 / 做到哪了）。

// parseTeamPageRef 解析页 ref（"milestone:M1" / "item:WI-3" / "teammate:impl"）。
// 认不出来就返回 null —— 调用方据此不打开（不猜一个默认页出来）。
export function parseTeamPageRef(ref) {
  const text = String(ref || "");
  const at = text.indexOf(":");
  if (at <= 0) return null;
  const kind = text.slice(0, at);
  const id = text.slice(at + 1).trim();
  if (!id) return null;
  if (kind !== "milestone" && kind !== "item" && kind !== "teammate") return null;
  return { kind, id, ref: `${kind}:${id}` };
}

// teamPageRef 拼页 ref（与 parseTeamPageRef 互逆，两处只有一个写法）。
export function teamPageRef(kind, id) {
  return `${String(kind || "")}:${String(id || "")}`;
}

// teamPageTitle 是详情页标题（弹窗头 + 页内头共用**同一句话**）。
export function teamPageTitle(input = {}) {
  const ref = parseTeamPageRef(input.ref);
  if (!ref) return "团队详情";
  const plan = input.plan || null;
  if (ref.kind === "milestone") {
    const milestone = milestonesOf(plan).find(item => String(item.id) === ref.id);
    const name = String(milestone?.name || "").trim();
    return name ? `${ref.id} · ${name}` : ref.id;
  }
  if (ref.kind === "item") {
    const item = workItemsOf(plan).find(entry => String(entry.id) === ref.id);
    const name = String(item?.name || "").trim();
    return name ? `${ref.id} · ${name}` : ref.id;
  }
  return ref.id;
}

// renderTeamPage 是详情页的**唯一入口**：三种页在这里分发，app.js 只搬数据、不分支。
//
// input:
//   plan / jobs / events  同 renderTeamBoard 的三份只读投影；
//   ref                   页 ref（parseTeamPageRef 认的三种之一）；
//   tab                   当前页签 key（缺省第一页；刷新时由调用方原样带回，不把用户
//                         翻到一半的页签拽回第一页）；
//   live                  Work Item 页「执行会话」页签的实时执行面读数（拿不到就是 null）；
//   liveLoading           true = 正在读那一段正文（页面显示"读取中"，而不是把"还没读到"
//                         说成"执行面不在本进程"——那两句话是两件事）；
//   parent                上一层页（画返回键；没有就不画）。
export function renderTeamPage(input = {}) {
  const ref = parseTeamPageRef(input.ref);
  if (!ref) return '<div class="team-page is-empty">这一页认不出来（ref 必须是 milestone:… / item:… / teammate:…）</div>';
  const args = { ...input, spec: ref };
  if (ref.kind === "milestone") return renderMilestoneDetail(args);
  if (ref.kind === "item") return renderWorkItemDetail(args);
  return renderTeammateDetail(args);
}

// teamPageShell 是详情页的公共壳：**上栏**（抬头 + 切换行）+ 逐页签一块面板。
// 面板**全部渲染出来**（不是按需再算）：切页签只是 DOM 上加一个类，没有第二次计算、
// 也没有"切回去要重算"的路径 —— 纯渲染件的幂等性因此不会被切页签这类交互破坏。
//
// 上栏由 teamPageHead 与 teamPageTab 两件**唯一**的画法组成（三种页共用）：
// 抬头两行（类种 + 标题 / 状态与标记 chips），切换行一行（返回 + 页签，窄栏横向滚动不换行）。
function teamPageShell({ ref, head, tabs, active, parent }) {
  const first = tabs[0]?.key || "";
  const current = tabs.some(tab => tab.key === active) ? active : first;
  const bar = tabs.map(tab => teamPageTab(tab, current)).join("");
  const panels = tabs.map(tab =>
    `<section class="team-page-panel${tab.key === current ? " is-active" : ""}" data-team-panel="${escapeHtml(tab.key)}" role="tabpanel">${tab.html}</section>`
  ).join("");
  const back = parent?.ref
    ? `<button type="button" class="team-page-back is-openable" data-team-page-back="${escapeHtml(parent.ref)}" data-tip="返回 ${escapeHtml(parent.label || parent.ref)}" aria-label="返回 ${escapeHtml(parent.label || parent.ref)}">← ${escapeHtml(parent.label || parent.ref)}</button>`
    : '<span class="team-page-root" title="这一页是从团队看板直接打开的（没有上一层）">团队看板</span>';
  return `<div class="team-page" data-team-page="${escapeHtml(ref)}">
      <div class="team-page-top">
        ${head}
        <div class="team-page-bar">
          ${back}
          <div class="team-page-tabs" role="tablist" aria-label="子页">${bar}</div>
        </div>
      </div>
      <div class="team-page-panels">${panels}</div>
    </div>`;
}

// teamPageHead 是三种详情页**唯一**的抬头写法（2026-10-08 统一）：
//   第一行 = 类种 chip（里程碑 / Work Item / teammate）+ 标题（等宽 id · 名字，一个 <h3>）；
//   第二行 = 状态与标记 chips（**状态永远排第一**，其后才是计数与各种标记）。
// 统一之前三页各拼一串：teammate 页连标题元素都没有（名字直接塞在一枚 <code> 里），
// "标题在哪、状态在哪"三页三个样 —— 每换一页都要重新找一遍。
// role 只在 teammate 页给：标题前加一枚**归属色点**（颜色说的是"这是谁"，不是"这是第几页"）。
function teamPageHead({ kind, id, name, role = "", chips = [] }) {
  const title = String(name || "").trim();
  const dot = role ? `<i class="team-dag-dot" style="--team-dag-role-color:var(${roleColorVar(role)})"></i>` : "";
  return `<div class="team-page-head">
      <div class="team-page-head-line">
        <span class="team-page-kind">${escapeHtml(kind)}</span>
        <h3 class="team-page-name">${dot}<code class="team-dag-id">${escapeHtml(id)}</code>${title ? ` · ${escapeHtml(title)}` : ""}</h3>
      </div>
      <div class="team-page-head-chips">${chips.filter(Boolean).join("")}</div>
    </div>`;
}

// teamPageTab 是页签的**唯一**写法：标签 + 计数徽标。
// 计数不拼进标签文本（不写 "Work Item(3)"），而是一枚定型的徽标——三页的页签因此高矮一致，
// 扫过去是同一列东西；有计数才画徽标（没有计数的页签不画一个空徽标充数）。
function teamPageTab(tab, current) {
  const count = typeof tab.count === "number" ? `<span class="team-page-tab-count">${tab.count}</span>` : "";
  return `<button type="button" role="tab" class="team-page-tab${tab.key === current ? " is-active" : ""}" data-team-tab="${escapeHtml(tab.key)}" aria-selected="${tab.key === current ? "true" : "false"}"><span class="team-page-tab-label">${escapeHtml(tab.label)}</span>${count}</button>`;
}

// teamKV 渲染一列 k→v：空值写 "—"，**不写空字符串**（空单元格读起来像"这一项没加载"，
// 与"这一项确实没有"是两回事）。value 允许是已经安全的 HTML（链接行），所以走 raw 通道时
// 由调用方自己 escape —— 本件里只有 teamLink 走这条路。
function teamKV(entries) {
  const rows = entries.map(([key, value, raw]) => {
    const text = String(value ?? "").trim();
    const body = raw ? (text || "—") : escapeHtml(text || "—");
    return `<div class="team-kv-row"><span class="team-kv-key">${escapeHtml(key)}</span><span class="team-kv-value" title="${raw ? "" : escapeHtml(text)}">${body}</span></div>`;
  }).join("");
  return `<div class="team-kv">${rows}</div>`;
}

// teamLink 是详情页里的**下钻入口**（工作项 / 里程碑 / teammate 三种页互相点得到）。
// 与看板行的入口同形（is-openable + data-tip），因为对用户来说是同一件事：这一行可以点。
function teamLink(kind, id, text) {
  const value = String(id || "").trim();
  if (!value) return '<span class="muted">—</span>';
  return `<button type="button" class="team-link is-openable" data-team-page-open="${escapeHtml(teamPageRef(kind, value))}" data-tip="打开 ${escapeHtml(text || value)} 的详情页">${escapeHtml(text || value)}</button>`;
}

// teamStatusChip 是状态 chip 的统一写法（文本写**库里那个字**，颜色由判据给）。
function teamStatusChip(eff, text, title = "") {
  return `<span class="team-status is-${escapeHtml(eff)}" data-eff="${escapeHtml(eff)}"${title ? ` title="${escapeHtml(title)}"` : ""}>${escapeHtml(text)}</span>`;
}

// teamChipRow 是 chips 行（依赖 / 成员 / 文件名这类"一个个小块"的容器）。
function teamChipRow(label, chips, empty = "—") {
  return `<div class="team-chip-row"><span class="team-label">${escapeHtml(label)}</span>${chips || `<span class="muted">${escapeHtml(empty)}</span>`}</div>`;
}

// depChip 渲染一条依赖：**带上那一头现在的状态**。只写 id 等于把"这一条放行了没"留给读的人
// 自己去计划里翻——依赖页签存在的全部理由就是回答这一句。
function depChip(plan, id, { cross = false } = {}) {
  const value = String(id || "").trim();
  if (!value) return "";
  const item = workItemsOf(plan).find(entry => String(entry.id) === value);
  const milestone = milestonesOf(plan).find(entry => String(entry.id) === value);
  const owner = item || milestone;
  const eff = item ? effStatus(item) : milestone ? milestoneEff(milestone) : "failed";
  const state = owner ? `${item ? itemStatus(item) : milestoneStatus(milestone)}${cross ? " · 跨里程碑" : ""}` : "计划里没有这一项";
  const tip = owner ? `${value} · ${state}` : `${value}：计划里没有这一项（写错了 id）`;
  return `<span class="chip team-dep" data-eff="${escapeHtml(eff)}" title="${escapeHtml(tip)}">${escapeHtml(value)} · ${escapeHtml(state)}</span>`;
}

// workItemTable 是「工作项表」的统一写法（里程碑页 / teammate 页共用）：
// ID | 名称 | 负责人 | 状态（里程碑页）或 所属里程碑（teammate 页）。
// 行里的 ID 与名称都是**下钻入口**（口径 4：两处点进同一个 Work Item 详情页）。
function workItemTable(plan, items, { milestoneColumn = false, roleColumn = false } = {}) {
  if (!items.length) return '<p class="team-page-note">名下还没有工作项。</p>';
  const head = `<tr><th>ID</th><th>名称</th>${milestoneColumn ? "<th>所属里程碑</th>" : ""}${roleColumn ? "<th>负责人</th>" : ""}<th>依赖</th><th>状态</th></tr>`;
  const rows = items.map(item => {
    const id = String(item.id || "");
    const deps = itemDepsOf(item);
    const depsHTML = deps.length
      ? deps.map(dep => `<span class="chip team-dep">${escapeHtml(dep)}</span>`).join("")
      : '<span class="muted">—</span>';
    return `<tr data-item-id="${escapeHtml(id)}">
        <td>${teamLink("item", id)}</td>
        <td>${escapeHtml(String(item.name || ""))}</td>
        ${milestoneColumn ? `<td>${teamLink("milestone", item.milestone, String(item.milestone || ""))}</td>` : ""}
        ${roleColumn ? `<td>${teamLink("teammate", item.role, String(item.role || ""))}</td>` : ""}
        <td>${depsHTML}</td>
        <td>${teamStatusChip(effStatus(item), itemStatus(item))}</td>
      </tr>`;
  }).join("");
  return `<table class="team-table"><thead>${head}</thead><tbody>${rows}</tbody></table>`;
}

// milestoneWorkItemEntries 是里程碑「Work Item」页签的增量条目视图。
// 固定只读四项：前置依赖及状态、工作内容（name + description + goal）、
// 负责 teammate、真实工作状态（并用 gate/live/interrupted 解释）。
// 这不是敏捷看板：没有 sprint、story point、工时、燃尽或虚拟优先级。
function milestoneWorkItemEntries(plan, items) {
  if (!items.length) return '<p class="team-page-note">这块里程碑还没有工作项条目。</p>';
  const rows = items.map(item => {
    const id = String(item.id || "");
    const deps = itemDepsOf(item);
    const depHTML = deps.length ? deps.map(dep => depChip(plan, dep)).join("") : '<span class="muted">无前置依赖</span>';
    const status = itemStatus(item);
    const explanation = [
      item.gate ? `gate: ${String(item.gate)}${item.next ? ` → ${String(item.next)}` : ""}` : "",
      item.live === true ? "live: 现场在册" : "",
      item.interrupted === true ? "interrupted: 可重派（执行面不在本进程）" : "",
    ].filter(Boolean);
    return `<article class="team-wi-entry" data-item="${escapeHtml(id)}" data-eff="${escapeHtml(effStatus(item))}">
        <div class="team-wi-entry-head">
          ${teamLink("item", id, id)}
          <span class="team-wi-entry-name">${escapeHtml(String(item.name || "未命名工作项"))}</span>
          ${teamStatusChip(effStatus(item), status, "工作项真实状态")}
        </div>
        <div class="team-wi-entry-grid">
          <div><span class="team-label">前置依赖</span><div class="team-chip-row">${depHTML}</div></div>
          <div><span class="team-label">工作内容</span><div class="team-wi-entry-content">
            <span>${escapeHtml(String(item.description || "无描述"))}</span>
            <span class="team-wi-entry-goal">${escapeHtml(String(item.goal || "无达成目标"))}</span>
          </div></div>
          <div><span class="team-label">负责 teammate</span><div>${teamLink("teammate", item.role, item.role ? "@" + item.role : "")}</div></div>
          <div><span class="team-label">工作状态</span><div class="team-wi-entry-state">
            ${teamStatusChip(effStatus(item), status)}
            ${explanation.length ? explanation.map(text => `<span class="chip team-wi-entry-hint">${escapeHtml(text)}</span>`).join("") : '<span class="muted">无 gate / live / interrupted 附加标记</span>'}
          </div></div>
        </div>
      </article>`;
  }).join("");
  return `<div class="team-wi-entries">${rows}</div>`;
}

// auditRows 渲染审计流水（详情页的「动态」页签）：不复用侧边栏那一节——那边是有界的
// "最近几条"，这边要的是**这一页自己的**全部相关行（按里程碑 / 工作项 / teammate 过滤）。
function auditRows(events, match, empty = "还没有与这一页相关的审计行。") {
  const list = (Array.isArray(events) ? events : []).filter(event => event && event.kind).filter(match);
  if (!list.length) return `<p class="team-page-note">${escapeHtml(empty)}</p>`;
  const rows = list.slice().reverse().map(event => {
    const target = [event.milestone, event.work_item, event.role, event.handle].filter(Boolean).map(String).join(" · ");
    const detail = String(event.detail || "").replace(/\s+/g, " ").trim();
    return `<li class="team-event" data-kind="${escapeHtml(String(event.kind || ""))}">
        <span class="chip is-event">${escapeHtml(String(event.kind || ""))}</span>
        <span class="team-event-target">${escapeHtml(target || "—")}</span>
        <time class="team-event-at">${escapeHtml(formatEventTime(event.at))}</time>
        ${detail ? `<span class="team-event-detail" title="${escapeHtml(detail)}">${escapeHtml(detail)}</span>` : ""}
      </li>`;
  }).join("");
  return `<ul class="team-events">${rows}</ul>`;
}

// jobRows 渲染某个节点（工作项 id / 里程碑 id）的作业行。
//
// 句柄自带一个不响的警报（jobs I-4）：句柄活在内存，重启后计划里残留的句柄在作业表里查不到。
// 这里只陈述**投影里有的行**，不替后端判定"它死了"——那是 jobs_manage 的事。
function jobRows(jobs, node) {
  const key = String(node || "");
  const list = (Array.isArray(jobs) ? jobs : []).filter(job => String(job?.node || "") === key);
  if (!list.length) return `<p class="team-page-note">${escapeHtml(key)} 名下没有作业行（作业句柄活在内存，重启后过期的句柄不会出现在这里）。</p>`;
  const rows = list.map(job => {
    const state = jobState(job) || "unknown";
    const eff = jobFailed(job) ? "failed" : state === "running" ? "running" : state === "done" ? "done" : "pending";
    return `<tr>
        <td><code class="team-dag-id">${escapeHtml(String(job.handle || ""))}</code></td>
        <td>${teamStatusChip(eff, state)}</td>
        <td>${escapeHtml(String(job.bytes ?? 0))} B</td>
        <td>${escapeHtml(String(job.exit_code ?? 0))}</td>
        <td>${escapeHtml(String(job.role || job.scope?.subject || ""))}</td>
      </tr>`;
  }).join("");
  return `<table class="team-table"><thead><tr><th>句柄</th><th>状态</th><th>字节</th><th>退出码</th><th>归属</th></tr></thead><tbody>${rows}</tbody></table>`;
}

// renderMilestoneDetail 渲染**里程碑详情页**：基本信息 / Work Item(n) / 成员 / 依赖 / 动态。
export function renderMilestoneDetail(input = {}) {
  const plan = input.plan || null;
  const id = input.spec?.id || "";
  const events = Array.isArray(input.events) ? input.events : [];
  const jobs = Array.isArray(input.jobs) ? input.jobs : [];
  const frame = ganttModel(plan).frames.find(item => item.id === id);
  if (!frame) return `<div class="team-page is-empty">里程碑 ${escapeHtml(id)} 已不在计划里（可能已收口）。</div>`;
  const eff = milestoneEff(frame);
  const status = frame.status;
  const items = frame.rows.map(row => row.item);
  const reverse = milestonesOf(plan)
    .filter(milestone => milestoneDepsOf(milestone).includes(id))
    .map(milestone => String(milestone.id));
  const head = teamPageHead({
    kind: "里程碑",
    id: frame.id,
    name: frame.name,
    chips: [
      teamStatusChip(eff, status, "里程碑状态（sessionstore：pending / active / done）"),
      `<span class="chip team-count" title="名下工作项：${frame.done} 已完成 / 共 ${frame.total}">${frame.done}/${frame.total}</span>`,
      lockChip(frame),
    ],
  });
  const wis = frame.rows.map(row => {
    const item = row.item;
    const role = String(item.role || "").trim();
    const skin = role ? ` style="--team-dag-role-color:var(${roleColorVar(role)})"` : "";
    const tip = `${String(item.id || "")} ${String(item.name || "")} · ${itemStatus(item)} · 槽 ${row.slot}${role ? " · @" + role : ""}`;
    return `<span class="chip team-wi" data-eff="${escapeHtml(effStatus(item))}" data-item="${escapeHtml(String(item.id || ""))}"${skin} title="${escapeHtml(tip)}"><i class="team-dag-dot"></i>${escapeHtml(String(item.id || ""))}</span>`;
  }).join("");
  const barriers = frame.depends_on.length ? frame.depends_on.map(dep => depChip(plan, dep)).join("") : "";
  const after = frame.after.length ? frame.after.map(dep => depChip(plan, dep)).join("") : "";
  const reverseChips = reverse.length ? reverse.map(dep => depChip(plan, dep)).join("") : "";
  const members = [...new Set(items.map(item => String(item.role || "").trim()).filter(Boolean))];
  const memberChips = members.map(role => {
    const owned = memberWorkOf(plan, role).filter(item => String(item.milestone || "") === id);
    const done = owned.filter(item => itemStatus(item) === "done").length;
    return `<span class="chip team-member-chip" style="--team-dag-role-color:var(${roleColorVar(role)})"><i class="team-dag-dot"></i>${teamLink("teammate", role, role)}<span class="muted">${done}/${owned.length}</span></span>`;
  }).join("");
  // 里程碑内的依赖边：源 → 目标，一行一条。这就是"不画箭头，写下来"的那个写法。
  const pairByID = new Map(items.map(item => [String(item.id), item]));
  const edges = [];
  for (const item of items) {
    for (const dep of itemDepsOf(item)) {
      if (!pairByID.has(dep)) continue;
      edges.push(`${dep} → ${String(item.id)}`);
    }
  }
  const edgeRows = edges.length
    ? `<ul class="team-dep-list">${edges.map(edge => `<li><code class="team-dag-id">${escapeHtml(edge)}</code></li>`).join("")}</ul>`
    : '<p class="team-page-note">这块里程碑内的工作项之间没有依赖（同槽并行）。</p>';
  const tabs = [
    {
      key: "basic",
      label: "基本信息",
      html: teamKV([
        ["里程碑名称", `${frame.id}${frame.name ? " · " + frame.name : ""}`],
        ["状态", status],
        ["计划进度", `${frame.done}/${frame.total} 已完成`],
        ["依赖槽位", `槽 ${frame.sum.s}–${frame.sum.e}（1 格 = 1 层依赖；**不是工期**）`],
        ["屏障层号", `L${Number(frame.depth) || 0}`],
        ["屏障", frame.depends_on.length ? frame.depends_on.join(" + ") : ""],
        ["判据", frame.after.length ? frame.after.join(" + ") : ""],
        ["工作项编号", frame.rows.map(row => String(row.item.id || "")).join(" ")],
        ["内容", frame.content],
      ]) + `<div class="team-chip-row">${wis || '<span class="muted">尚未排活</span>'}</div>`,
    },
    {
      key: "items",
      label: "Work Item",
      count: items.length,
      html: workItemTable(plan, items, { roleColumn: true })
        + `<div class="team-page-sub">四字段条目视图</div>`
        + milestoneWorkItemEntries(plan, items),
    },
    { key: "members", label: "成员", count: members.length, html: teamChipRow("执行 teammate", memberChips, "这一块还没有排活") },
    {
      key: "deps",
      label: "依赖",
      html: `${teamChipRow("屏障（这些里程碑全 done 才放行）", barriers, "无屏障：这一块不挡在任何里程碑后面")}
        ${teamChipRow("判据 after", after, "没有声明判据")}
        ${teamChipRow("被依赖（谁在等它）", reverseChips, "没有别的里程碑在等它")}
        <div class="team-page-sub">里程碑内的工作项依赖（源 → 目标）</div>${edgeRows}
        <div class="team-page-sub">名下工作项的作业行</div>${jobRows(jobs, frame.id)}`,
    },
    {
      key: "events",
      label: "动态",
      html: auditRows(events, event => String(event.milestone || "") === frame.id || frame.rows.some(row => String(event.work_item || "") === row.id),
        "还没有与这块里程碑相关的审计行。"),
    },
  ];
  return teamPageShell({ ref: teamPageRef("milestone", frame.id), head, tabs, active: input.tab, parent: input.parent });
}

// renderWorkItemDetail 渲染**Work Item 详情页**。
//
// 这一页是**共用件**（口径 3）：里程碑页的「Work Item」页签与 teammate 页的「负责的 Work Item」
// 页签都点到这里来。所以它只认 plan + 这件事的 id，不认"从哪儿来"——从哪儿来只影响返回键上的
// 字（input.parent），不影响页里任何一条读数。
export function renderWorkItemDetail(input = {}) {
  const plan = input.plan || null;
  const id = input.spec?.id || "";
  const events = Array.isArray(input.events) ? input.events : [];
  const jobs = Array.isArray(input.jobs) ? input.jobs : [];
  const item = workItemsOf(plan).find(entry => String(entry.id) === id);
  if (!item) return `<div class="team-page is-empty">工作项 ${escapeHtml(id)} 已不在计划里（可能已收口）。</div>`;
  const status = itemStatus(item);
  const eff = effStatus(item);
  const role = String(item.role || "").trim();
  const milestoneID = String(item.milestone || "");
  const deps = itemDepsOf(item);
  const allByID = new Map(workItemsOf(plan).map(entry => [String(entry.id), entry]));
  const missing = deps.filter(dep => !allByID.has(dep));
  const cross = deps.filter(dep => allByID.has(dep) && String(allByID.get(dep).milestone || "") !== milestoneID);
  const blocked = deps.some(dep => itemStatus(allByID.get(dep)) !== "done");
  const reverse = workItemsOf(plan).filter(entry => itemDepsOf(entry).includes(id)).map(entry => String(entry.id || ""));
  const slot = slotOf(id, allByID);
  const session = String(item.session_id || "").trim();
  const head = teamPageHead({
    kind: "Work Item",
    id,
    name: item.name,
    chips: [
      teamStatusChip(eff, status, "工作项状态（空 = pending）"),
      item.interrupted === true ? '<span class="chip team-interrupted" title="状态说在跑、而本进程的作业表里查不到它的句柄（jobs I-4）。可以重派——会话与现场都还在">可重派</span>' : "",
      item.live === true ? '<span class="chip team-live" title="这件事现在真的有一份未释放的工作区绑定">现场在</span>' : "",
      blocked ? '<span class="chip team-blocked" title="前置工作项还没验收通过：现在派发会被闸门拒">被依赖卡住</span>' : "",
    ],
  });
  const depChips = deps.length ? deps.map(dep => depChip(plan, dep, { cross: cross.includes(dep) })).join("") : "";
  const reverseChips = reverse.length ? reverse.map(dep => depChip(plan, dep)).join("") : "";
  const messages = memberMessagesOf(plan, role)
    .filter(message => String(message.work_item || "") === id)
    .map(message => `<li class="team-item-message"><span class="team-event-at">${escapeHtml(formatEventTime(message.at || ""))}</span><span>${escapeHtml(String(message.text || ""))}</span></li>`)
    .join("");
  const sessionPanel = input.execution
    ? renderWorkItemExecution(
      input.execution,
      input.agentConversation ?? null,
      input.agentRef || null,
      input.agentLoading === true,
      input.agentError || "",
      input.agentSending === true,
      input.deferAgentConversation === true
    )
    : !session
      ? `<p class="team-page-note">这件事还没有自己的会话（未派发 / 已销项）。${escapeHtml(noOwnSessionNote(role || "这一位"))}</p>`
      : input.agentRef
        ? renderWorkItemExecution(
          { work_item: item, progress: {}, session: { session_id: session, recovery: "missing", records: [] } },
          input.agentConversation ?? null,
          input.agentRef,
          input.agentLoading === true,
          input.agentError || "",
          input.agentSending === true,
          input.deferAgentConversation === true
        )
        : '<p class="team-page-warn">缺少会话路由引用（main session / WorkItem / teammate），不能安全打开对话。</p>';
  const nodeJobs = (Array.isArray(jobs) ? jobs : []).filter(job => String(job?.node || "") === id).length;
  const tabs = [
    {
      key: "basic",
      label: "基本信息",
      html: teamKV([
        // 两格是**下钻入口**（raw=true：值本身是 teamLink 出来的安全 HTML），所以它们不走
        // escape 通道——本件里只有这一种值走 raw，且都由 teamLink / teamStatusChip 构造。
        ["所属里程碑", teamLink("milestone", milestoneID, milestoneID), true],
        ["负责人", teamLink("teammate", role, role ? "@" + role : ""), true],
        ["状态", status],
        ["依赖槽位", `槽 ${slot}（1 格 = 1 层依赖；**不是工期**）`],
        ["依赖", deps.length ? deps.join(" → ") : ""],
        ["句柄", String(item.handle || "")],
        ["工作区", String(item.workspace_mode || "") === "main" ? "主工作区（已批准）" : String(item.worktree || "")],
        ["会话", session],
        ["达成目标", String(item.goal || "")],
        ["描述", String(item.description || "")],
        ["结论", String(item.note || "")],
      ]),
    },
    {
      key: "deps",
      label: "依赖",
      count: deps.length,
      html: `${teamChipRow("depends_on（这些做完才轮到它）", depChips, "无依赖：可以立刻派")}
        ${teamChipRow("被依赖（谁在等它）", reverseChips, "没有别的工作项在等它")}
        ${missing.length ? `<p class="team-page-warn">依赖缺失：${escapeHtml(missing.join("、"))}（depends_on 指向**计划里**不存在的 id）</p>` : ""}
        ${cross.length ? `<p class="team-page-warn">跨里程碑依赖：${escapeHtml(cross.join("、"))}（编排口径只允许同里程碑内 —— 派活时这条边作废）</p>` : ""}
        ${blocked ? '<p class="team-page-note">前置还没验收通过：现在派发会被闸门拒（blocked）。</p>' : ""}`,
    },
    { key: "session", label: "执行会话", html: sessionPanel },
    {
      key: "jobs",
      label: "作业与回执",
      count: nodeJobs,
      html: `${jobRows(jobs, id)}
        ${messages ? `<div class="team-page-sub">尾插回执</div><ul class="team-item-messages">${messages}</ul>` : '<p class="team-page-note">还没有尾插回执。</p>'}`,
    },
    {
      key: "events",
      label: "动态",
      html: auditRows(events, event => String(event.work_item || "") === id || (!!role && String(event.role || "") === role && String(event.node || "") === id),
        "还没有与这件事相关的审计行。"),
    },
  ];
  return teamPageShell({ ref: teamPageRef("item", id), head, tabs, active: input.tab, parent: input.parent });
}

// renderTeammateDetail 渲染**teammate 详情页**：基本信息 / 负责的 Work Item(n) / 插件装配 / 动态。
//
// 「负责的 Work Item」页签里的每一行都点进**同一个 Work Item 详情页**（口径 3）——teammate
// 手足的多件事因此共用一套子页面，不各写一份。
export function renderTeammateDetail(input = {}) {
  const plan = input.plan || null;
  const role = String(input.spec?.id || "");
  const events = Array.isArray(input.events) ? input.events : [];
  const jobs = Array.isArray(input.jobs) ? input.jobs : [];
  const inspection = input.inspection && typeof input.inspection === "object" ? input.inspection : null;
  if (!role) return '<div class="team-page is-empty">角色名为空。</div>';
  const member = memberOf(plan, role);
  const status = memberStatusOf(plan, role);
  const owned = memberWorkOf(plan, role);
  const done = owned.filter(item => itemStatus(item) === "done").length;
  const current = memberCurrentSessionOf(plan, role);
  const currentItem = inspection?.current_work_item || workItemsOf(plan).find(item => String(item.id || "") === String(current.work_item || "")) || null;
  const currentExecution = inspection?.current_execution || input.execution || null;
  const entry = teammateSessionEntry(plan, role);
  const policy = String(member?.tools_policy || "").trim();
  const worktree = String(member?.worktree || "").trim();
  const live = entry.kind === "live"
    ? `<button type="button" class="chip team-roster-session is-openable" data-team-role-open="${escapeHtml(role)}" data-team-role-session="${escapeHtml(entry.session_id)}" data-team-item="${escapeHtml(entry.work_item || "")}" data-tip="打开 ${escapeHtml(role)} 此刻那件事的会话（工作项 ${escapeHtml(entry.work_item || "—")}）">当前会话</button>`
    : `<span class="team-page-note">${escapeHtml(String(entry.reason || "这一位此刻没有自己的会话"))}</span>`;
  const head = teamPageHead({
    kind: "teammate",
    id: role,
    // 名字与 id 同源（角色名就是标题），所以不重复写一遍 —— 标题只写一次，chips 行读状态。
    name: "",
    role,
    chips: [
      teamStatusChip(status, status, "这位此刻在不在干活（只有 running / free 两个值）"),
      policy ? `<span class="chip team-policy is-${escapeHtml(policy)}">${escapeHtml(policy)}</span>` : "",
      `<span class="chip team-count" title="负责 ${owned.length} 件事，已完成 ${done} 件">${done}/${owned.length}</span>`,
      member ? "" : '<span class="chip team-stale" title="这位不在当前计划的 members[] 里（可能是别的团队的角色）">不在编</span>',
    ],
  });
  const queue = memberQueueOf(plan, role);
  const queueChips = queue.length ? queue.map(name => `<span class="chip team-queue-item">${escapeHtml(name)}</span>`).join("") : "";
  const messages = memberMessagesOf(plan, role)
    .map(message => `<li class="team-item-message"><span class="team-event-at">${escapeHtml(formatEventTime(message.at || ""))}</span><span>${escapeHtml(String(message.text || ""))}</span></li>`)
    .join("");
  // 「装配」页签后半段列这位名下**每一件事**的作业行：装配是 teammate 级的，"它对哪些会话
  // 生效"就是这一串工作项——装配页与作业行放同一页，读的人不必自己把两页对起来。
  // null 表示"名下确实一件都没开过工"，与"有工作项但没有作业行"（jobRows 自己会说）分开。
  const jobBlocks = owned
    .map(item => ({ item, jobs: (Array.isArray(jobs) ? jobs : []).filter(job => String(job?.node || "") === String(item.id || "")) }))
    .filter(entry2 => entry2.jobs.length);
  const ownedWithJobs = jobBlocks.length
    ? jobBlocks.map(entry2 => `<div class="team-page-sub">${escapeHtml(String(entry2.item.id || ""))} · ${escapeHtml(String(entry2.item.name || ""))}</div>${jobRows(jobs, entry2.item.id)}`).join("")
    : '<p class="team-page-note">名下工作项还没有作业行（句柄活在内存，重启后过期的句柄不会出现在这里）。</p>';
  const tabs = [
    {
      key: "basic",
      label: "基本信息",
      html: teamKV([
        ["角色", role],
        ["状态", status],
        ["权责", policy],
        ["工作区", worktree],
        ["长期角色会话", String(member?.role_session_id || "")],
        ["当前 WorkItem", currentItem ? `${String(currentItem.id || "")}${currentItem.name ? " · " + String(currentItem.name) : ""}` : ""],
        ["所属里程碑", currentItem ? String(currentItem.milestone || "") : ""],
        ["当前 WorkItem 会话", String(currentItem?.session_id || current.session_id || "")],
        ["当前 WorkItem 状态", String(currentItem?.status || "")],
        ["负责", `${owned.length} 件事（已完成 ${done} 件）`],
      ]) + `<div class="team-chip-row"><span class="team-label">入口</span>${live}</div>`
        + promptPanel(inspection),
    },
    { key: "items", label: "负责的 Work Item", count: owned.length, html: workItemTable(plan, owned, { milestoneColumn: true }) },
    {
      key: "session",
      label: "会话",
      html: currentExecution
        ? renderWorkItemExecution(
          currentExecution,
          input.agentConversation ?? null,
          input.agentRef || null,
          input.agentLoading === true,
          input.agentError || "",
          input.agentSending === true,
          input.deferAgentConversation === true
        )
        : '<p class="team-page-note">这位当前没有可打开的 WorkItem 会话；teammate 不提供绕过 WorkItem 的角色私聊窗口。</p>',
    },
    {
      key: "assembly",
      label: "插件装配",
      html: (renderMemberAssembly(member) || '<p class="team-page-note">这一位既没有声明面，也没有生效读数（空集 = 不覆盖由 mode=inherit-host 回答；读数为空 = 桥这一侧给不出）。</p>')
        + renderPluginCapabilities(inspection)
        + `<p class="team-page-note">装配是 <b>teammate 级</b>：一位 teammate = 一条长期角色会话 + 每个工作项自己的会话，这份装配对它手上的每个工作项会话都生效。</p>`
        + `<div class="team-page-sub">名下工作项的作业行</div>`
        + ownedWithJobs,
    },
    {
      key: "limits",
      label: "Limit / 权限",
      html: renderTeammateLimits(inspection, member),
    },
    {
      key: "events",
      label: "动态",
      html: (queueChips ? `<div class="team-chip-row"><span class="team-label">未完成队列</span>${queueChips}</div>` : "")
        + auditRows(events, event => String(event.role || "") === role, "还没有与这一位相关的审计行。")
        + (messages ? `<div class="team-page-sub">尾插回执</div><ul class="team-item-messages">${messages}</ul>` : ""),
    },
  ];
  return teamPageShell({ ref: teamPageRef("teammate", role), head, tabs, active: input.tab, parent: input.parent });
}

function renderWorkItemExecution(execution, agentConversation = null, agentRef = null, loading = false, error = "", sending = false, deferAgentConversation = false) {
  if (!execution || typeof execution !== "object") return '<p class="team-page-note">没有可显示的执行记录。</p>';
  const item = execution.work_item || {};
  const progress = execution.progress || {};
  const session = execution.session || {};
  const status = String(progress.status || session.status || "");
  const recovery = String(session.recovery || "missing");
  const progressMeta = [
    status ? `状态 ${status}` : "",
    progress.in_flight === true ? "in-flight" : "",
    recovery,
    String(session.session_id || item.session_id || ""),
  ].filter(Boolean).map(text => `<span class="chip">${escapeHtml(text)}</span>`).join("");
  const stages = (Array.isArray(progress.stages) ? progress.stages : [])
    .map(stage => `<li><code class="team-dag-id">${escapeHtml(String(stage.stage || ""))}</code>${stage.preview ? ` · ${escapeHtml(String(stage.preview))}` : ""}</li>`)
    .join("");
  const conversation = renderAgentConversationPanel(deferAgentConversation ? null : agentConversation, {
    ref: agentRef,
    loading: deferAgentConversation ? true : loading,
    error,
    sending: deferAgentConversation ? false : sending
  });
  return `<div class="team-workitem-execution" data-execution-item="${escapeHtml(String(item.id || ""))}">
      <div class="role-session-head">
        <span class="chip team-item-ref">${escapeHtml(String(item.id || "WorkItem"))}</span>
        ${item.name ? `<span class="chip">${escapeHtml(String(item.name))}</span>` : ""}
        ${progressMeta}
      </div>
      ${progress.summary ? `<p class="team-page-note">${escapeHtml(String(progress.summary))}</p>` : ""}
      ${progress.error ? `<p class="team-page-warn">${escapeHtml(String(progress.error))}</p>` : ""}
      ${stages ? `<div class="team-page-sub">阶段</div><ul class="team-execution-stage-list">${stages}</ul>` : ""}
      <div class="team-page-sub">执行会话</div>
      ${conversation}
    </div>`;
}

function promptPanel(inspection) {
  const base = String(inspection?.base_system_prompt || "");
  const effective = String(inspection?.effective_system_prompt || "");
  if (!base && !effective) return "";
  const block = (label, text) => text ? `<details class="team-prompt"><summary>${escapeHtml(label)}</summary><pre>${escapeHtml(text)}</pre></details>` : "";
  return `<div class="team-page-sub">System Prompt</div><div class="team-prompts">${block("base system prompt", base)}${block("effective system prompt", effective)}</div>`;
}
function renderPluginCapabilities(inspection) {
  const plugins = Array.isArray(inspection?.plugins) ? inspection.plugins : [];
  if (!plugins.length) return "";
  const list = values => (Array.isArray(values) && values.length)
    ? values.map(value => `<span class="chip">${escapeHtml(String(value))}</span>`).join("")
    : '<span class="muted">—</span>';
  const blocks = plugins.map(plugin => {
    const skills = list((plugin.skills || []).map(skill => skill.name));
    const servers = list((plugin.mcp_servers || []).map(server => [server.name, server.transport].filter(Boolean).join(" · ")));
    return `<article class="team-plugin-capability">
        <div class="team-wi-entry-head"><strong>${escapeHtml(String(plugin.name || ""))}</strong>
          ${plugin.fault ? '<span class="chip team-assembly-faulted">失灵</span>' : ""}
          ${plugin.yellow === true ? '<span class="chip team-assembly-yellow">黄牌</span>' : ""}
        </div>
        ${plugin.description ? `<p class="team-page-note">${escapeHtml(String(plugin.description))}</p>` : ""}
        <div class="team-chip-row"><span class="team-label">include</span>${list(plugin.include)}</div>
        <div class="team-chip-row"><span class="team-label">exclude</span>${list(plugin.exclude)}</div>
        <div class="team-chip-row"><span class="team-label">工具</span>${list(plugin.tools)}</div>
        <div class="team-chip-row"><span class="team-label">技能</span>${skills}</div>
        <div class="team-chip-row"><span class="team-label">MCP</span>${servers}</div>
        ${plugin.source ? `<div class="team-page-note">来源：${escapeHtml(String(plugin.source))}</div>` : ""}
      </article>`;
  }).join("");
  return `<div class="team-page-sub">插件能力（安全投影）</div><div class="team-plugin-capabilities">${blocks}</div>`;
}
function renderTeammateLimits(inspection, member) {
  const limits = inspection?.limits || {};
  const permissions = inspection?.permissions || {};
  const policy = String(permissions.tools_policy || member?.tools_policy || "");
  const groups = permissions.groups && typeof permissions.groups === "object" ? Object.entries(permissions.groups) : [];
  const grants = Array.isArray(permissions.grants) && permissions.grants.length
    ? permissions.grants
    : groups.map(([group, bits]) => ({ group, bits, abilities: [], explicit: true }));
  const grantHTML = grants.length
    ? `<table class="team-table"><thead><tr><th>group</th><th>bits</th><th>abilities</th><th>来源</th></tr></thead><tbody>${grants.map(grant => `<tr>
        <td>${escapeHtml(String(grant.group || ""))}</td><td>${escapeHtml(String(grant.bits ?? 0))}</td>
        <td>${escapeHtml((grant.abilities || []).join(" / "))}</td>
        <td>${grant.explicit === true ? "显式格子" : "按档位继承"}</td></tr>`).join("")}</tbody></table>`
    : '<p class="team-page-note">没有逐组权限格子：按 tools_policy 继承。</p>';
  const tools = Array.isArray(permissions.effective_tools) ? permissions.effective_tools : [];
  return teamKV([
    ["tools_policy", policy],
    ["configured max_turns", String(limits.max_turns_configured ?? "")],
    ["effective max_turns", String(limits.max_turns_effective ?? "")],
    ["max_jobs", String(limits.max_jobs ?? "")],
    ["插件上限", String(limits.max_plugins_per_member ?? "")],
  ]) + `<div class="team-page-sub">权限向量（原始 bits + 解码）</div>${grantHTML}`
    + `<div class="team-page-sub">最终可用工具交集</div><div class="team-chip-row"><span class="team-label">plugin ∩ permission</span>${tools.length ? tools.map(tool => `<span class="chip">${escapeHtml(String(tool))}</span>`).join("") : '<span class="muted">—</span>'}</div>`
    + '<p class="team-page-note">插件只负责收窄工具面；最终可用能力是插件面与权限面的交集。插件读数不包含 MCP command/env/URL、绝对路径或 Prompt 正文。</p>';
}

// ── 渲染 ────────────────────────────────────────────────────────

// renderTeamBoard 渲染整块看板：看板头 + 里程碑格栅 + teammate 条目 + 审计。
//
// 没有里程碑也没有工作项 → ""（不留空壳，口径同目标看板）。判据只看里程碑与工作项：
// 阶段口径已删除，不存在"计划的形状里有阶段"这回事。
export function renderTeamBoard(input = {}) {
  const { plan = null, jobs = [], events = [], maxMembers = 0, maxJobs = 0, stale = false, recovered = false } = input;
  const milestones = milestonesOf(plan);
  const items = workItemsOf(plan);
  if (milestones.length === 0 && items.length === 0) return "";
  const summary = summarizeTeam(plan, jobs);
  return `<div class="team-board" data-team-board data-team-id="${escapeHtml(String(plan?.team_id || ""))}">
      ${renderTeamHead(plan, summary, maxMembers, maxJobs, stale, recovered)}
      ${renderTeamGantt(plan)}
      ${renderTeamAudit(events)}
      ${renderTeamQueue(plan)}
    </div>`;
}

// renderTeamHead 是看板头：team_id + 版本 + 一行计数。计数只报事实（不写「进度良好」这类话）。
//
// 两个标记都是**痕迹**，不是装饰：
//   - recovered：这份看板来自存档快照（活体投影给不出时兜底），不是活体算出来的；
//   - stale：里面的作业行句柄来自上一个进程（jobs I-4），真值以 Observe 为准。
// 恢复出来的看板两者同时为真，所以同屏出现（不是二选一）。
export function renderTeamHead(plan, summary, maxMembers = 0, maxJobs = 0, stale = false, recovered = false) {
  const version = Number(plan?.version) || 0;
  const teamID = String(plan?.team_id || "未命名团队");
  const roster = maxMembers > 0 ? `在编 ${summary.members}/${maxMembers}` : `在编 ${summary.members}`;
  const jobsCeiling = maxJobs > 0 ? `${summary.jobs_running}/${maxJobs} 运行作业` : `${summary.jobs_running} 运行作业`;
  const counts = [
    `工作项 ${summary.items_done}/${summary.items_total} 完成`,
    summary.items_running ? `${summary.items_running} 在跑` : "",
    summary.items_review ? `${summary.items_review} 待验收` : "",
    summary.items_failed ? `${summary.items_failed} 未通过` : "",
    roster,
    `${jobsCeiling} · ${summary.jobs_done} 完 / ${summary.jobs_failed} 败`,
    `里程碑 ${summary.milestones_done}/${summary.milestones_total}`,
  ].filter(Boolean).join(" · ");
  const recoveredChip = recovered
    ? '<span class="chip team-recovered" title="这块看板来自会话存档快照（活体投影给不出时才兜底），活体一恢复就会覆盖回活体结果">自快照恢复</span>'
    : "";
  const staleChip = stale
    ? '<span class="chip team-stale" title="jobs I-4：句柄只在内存，进程重启后的投影一律过期，真值以 Observe 为准">句柄投影可能过期</span>'
    : "";
  return `<div class="team-board-head">
      <span class="team-badge">${materialIcon("account_tree", 13)}<span>TEAM</span></span>
      <span class="team-board-id" title="${escapeHtml(teamID)}">${escapeHtml(truncate(teamID, TEXT_LIMIT))}</span>
      ${version > 0 ? `<span class="team-version">v${escapeHtml(String(version))}</span>` : ""}
      ${recoveredChip}
      ${staleChip}
      <span class="team-counts">${escapeHtml(counts)}</span>
    </div>`;
}

// renderMemberAssembly 渲染一位 teammate 的**插件装配**（声明面 + 生效读数）。
//
// 数据两格（2026-10-05 · leader 冻结的契约，后端 commit 39a8b63）：
//   - member.plugins  = **声明面**（计划 members[].plugins 规整后那一份；空 = 不覆盖）；
//   - member.assembly = **生效读数**（mode / 技能目录字节 / 插件面工具数 / 黄牌 / 失灵）。
// 两格合成一件事的两个侧面：只有声明面说不清"空集 = 继承宿主"还是"装了个不存在的名字"
// （前者 inherit-host，后者 plugin_face_faulted）；只有读数说不清"这位被**要求**装什么"。
//
// **装配是 teammate 级的**：一位 teammate = 一条长期角色会话 + 每个工作项**自己的**会话，
// 声明落在这一位身上，对它手上的**每个工作项会话**都生效——所以这一行的文案要说这句，
// 而不是让读的人以为这是"某个工作项"的装配。
//
// 口径（照写，不自由发挥）：mode 的每个取值都**显式写出来**，不靠字段缺失暗示——
//   replace      → 每个插件一枚 chip + 一行读数（技能 n / 目录 xB · ≈y tok / 工具面 a/b）
//                  + 黄牌（title = yellow_reason）；黄牌**只报不拒**，不遮其它读数；
//   inherit-host → 显式写「继承宿主」（空集 = 不覆盖：工具面继承宿主 + 技能目录不注入）；
//   **assembly 为 nil → 不显示装配格**（2026-10-05 审查 P0 修正，回到契约原文）：
//                  `dto/teamwork_board.go` 的 Assembly 注释写的是"nil 表示**桥这一侧给不出
//                  读数**（未装配插件域 / 成员行不在读数里）：前端据此不显示装配格，而不是
//                  把缺失读成'0 个工具、0 份技能'"。所以这里既不许写「按不覆盖处理」（读数
//                  缺失 ≠ 空集），也不许写「继承宿主」——前者把缺失当读数，后者替后端断言了
//                  前端无从知道的语义（"空集 = 不覆盖"只能由 mode=inherit-host 回答）。
//                   有声明面时只列声明 chips（计划的事实），一个 mode 结论都不写。
// plugin_face_faulted / plugin_face_missing 是**失灵读数**：声明过的插件在本进程已无定义
// （root 撤销过 / 名字漂了）。它们与"没装配"**语义相反**，所以**绝不**渲染成继承宿主那
// 一支——Mode 仍是 replace、声明仍是那一份，本件只在此之上加「失灵 / 已撤」标记 + Note。
export function renderMemberAssembly(member) {
  const declared = (Array.isArray(member?.plugins) ? member.plugins : [])
    .map(name => String(name ?? "").trim())
    .filter(Boolean);
  const assembly = member?.assembly && typeof member.assembly === "object" ? member.assembly : null;
  const mode = String(assembly?.mode || "").trim();
  // 声明面 chips：复用本文件既有 chip 类。长插件名不许撑破行——三层一起兜（chips 容器
  // 换行 + 单枚 max-width + 文本截断），title 里留全名。
  const chips = declared.map(name =>
    `<span class="chip team-assembly-plugin" title="${escapeHtml(name)}">${escapeHtml(truncate(name, 48))}</span>`
  ).join("");
  const scope = `<span class="team-assembly-scope" title="装配声明在 teammate 级：一位 teammate = 一条长期角色会话 + 每个工作项自己的会话；这份装配对它手上的每个工作项会话都生效">teammate 级 · 对这位每个工作项会话都生效</span>`;
  // **读数给不出 / 没写明 mode ⟹ 不下 mode 结论**（契约：Assembly 为 nil = 桥这一侧给不出
  // 读数 → 前端不显示装配格）。声明面是**计划**的事实、与读数无关：有声明时就只列声明 chips
  // ——它既不否认也不证实任何 mode，所以一个字都不说「继承宿主」（"被要求装了两个插件"与
  // "继承宿主"互斥，同屏就是自相矛盾）；没有声明面就整格退场，不留空壳。
  if (!assembly || (mode !== "replace" && mode !== "inherit-host")) {
    if (declared.length === 0) return "";
    return `<div class="team-member-assembly">
        <span class="team-label">装配</span>
        ${chips}
        ${scope}
      </div>`;
  }
  // 黄牌：目录段超阈值（6k token 估算 / 上下文窗口 2%）。**只报不拒**——它是一句提示，
  // 不改变这一位能不能干活，所以和读数同屏、不替换读数。
  const yellow = assembly?.yellow === true
    ? `<span class="chip team-assembly-yellow" title="${escapeHtml(String(assembly?.yellow_reason || "技能目录超阈值（只报不拒）"))}">黄牌</span>`
    : "";
  const missing = (Array.isArray(assembly?.plugin_face_missing) ? assembly.plugin_face_missing : [])
    .map(name => String(name ?? "").trim())
    .filter(Boolean);
  const faulted = assembly?.plugin_face_faulted === true
    ? `<span class="chip team-assembly-faulted" title="${escapeHtml(String(assembly?.plugin_face_note || "声明过的插件在本进程已无定义（工具面为空）"))}">失灵</span>`
    : "";
  const withdrawn = missing.length
    ? `<span class="chip team-assembly-missing" title="${escapeHtml("已被撤销 / 名字漂移（本进程已无定义）：" + missing.join("、"))}">已撤 ${escapeHtml(String(missing.length))}</span>`
    : "";
  const note = String(assembly?.plugin_face_note || "").trim();
  let readout;
  if (mode === "replace") {
    const count = value => Number(value) || 0;
    // 窄栏里这一行会被省略号吃掉（审查 Hypothesis）：title 里放**同一句话的全文** +
    // 上界口径说明，悬停就能读到被截掉的部分，而不是让读者猜。
    const readoutText = `技能 ${count(assembly?.skill_count)} / 目录 ${count(assembly?.skill_catalog_runes)}B · ≈${count(assembly?.skill_catalog_tokens_est)} tok / 工具面 ${count(assembly?.plugin_face_tools)}/${count(assembly?.total_tools)}`;
    const readoutTip = `${readoutText}（生效读数：插件面工具数是上界——全量工具里过得了插件收窄的那些，实际可见面还要与权限面相交，只会更小）`;
    readout = `<span class="team-assembly-readout" title="${escapeHtml(readoutTip)}">${escapeHtml(readoutText)}</span>`;
  } else {
    readout = `<span class="team-assembly-inherit" title="空集 = 不覆盖：工具面继承宿主当前装配，技能目录不注入（运行事实，不是读数没算）">继承宿主</span>`;
  }
  return `<div class="team-member-assembly" data-assembly-mode="${escapeHtml(mode)}">
        <span class="team-label">装配</span>
        ${chips}
        ${readout}
        ${yellow}${faulted}${withdrawn}
        ${note ? `<span class="team-assembly-note" title="${escapeHtml(note)}">${escapeHtml(truncate(note, CONTENT_LIMIT))}</span>` : ""}
        ${scope}
      </div>`;
}

// renderTeamQueue 是**teammate 成员排**（2026-11-07 注意力分层口径，静态稿唯一事实）：
// 一位一个可点头像——identicon 头像 + 状态点 + 队列数小徽标，**零文字**。被撤下的小字
// （角色名 / 状态词 / 负担 / 工作区 / 权责 / 类型）全部进头像的 title；队列明细、装配、
// 回执、此刻那件事的会话都在**详情页**里（点头像进去）。
//
// 两个入口各有各的钩子，别混：
//   - 头像 → `data-team-member-open`：打开这一位的**详情页**；
//   - 会话小钮（只在真有"这件事自己的会话"时才出现，图标 + aria-label，不加文字）→
//     `data-team-role-open` / `data-team-role-session`：直接开那一轮的**实时执行面**（与
//     Agent Team 面板成员行同一个 openRoleSessionDetail，不另造"员工会话"概念）。没有自己的
//     会话时**不挂这个钮**，而不是回退到角色会话——一个内容错的入口比没有入口更坏。
export function renderTeamQueue(plan) {
  const members = Array.isArray(plan?.members) ? plan.members.filter(Boolean) : [];
  if (members.length === 0) return "";
  const rows = members.map(member => {
    const role = String(member.role || "");
    const status = memberStatusOf(plan, role);
    const kind = memberKindOf(role);
    const owned = memberWorkOf(plan, role);
    const done = owned.filter(item => itemStatus(item) === "done").length;
    const running = owned.filter(item => itemStatus(item) === "running").length;
    const queue = memberQueueOf(plan, role);
    const entry = teammateSessionEntry(plan, role);
    const roster = memberOf(plan, role);
    const worktree = String(roster?.worktree || "").trim();
    const policy = String(roster?.tools_policy || "").trim();
    // 这条 title 就是被"撤下来"的全部小字：归属 / 状态 / 负担 / 队列 / 工作区 / 权责 / 类型 / 入口。
    const tip = [
      `@${role}`,
      stateText(status),
      `负责 ${owned.length} 件事：已完成 ${done} 件${running ? ` · ${running} 件在跑` : ""}`,
      `队列 ${queue.length} 件`,
      `工作区 ${worktree || "主工作区"}`,
      policy ? `工具权责 ${policyText(policy)}` : "",
      kind === "human" ? "人类成员（role=user）" : "Agent teammate",
      "点击打开详情页",
    ].filter(Boolean).join(" · ");
    const sessionChip = entry.kind === "live"
      ? `<button type="button" class="team-roster-session is-openable" data-team-role-open="${escapeHtml(role)}" data-team-role-session="${escapeHtml(entry.session_id)}" data-team-item="${escapeHtml(entry.work_item || "")}" data-tip="打开 ${escapeHtml(role)} 此刻那件事的会话（工作项 ${escapeHtml(entry.work_item || "—")}）" aria-label="打开 ${escapeHtml(role)} 此刻那件事的会话">${materialIcon("open_in_new", 12)}</button>`
      : "";
    return `<li class="team-roster-row is-${escapeHtml(status)}" data-role="${escapeHtml(role)}" data-status="${escapeHtml(status)}" data-kind="${kind}" style="--team-dag-role-color:var(${roleColorVar(role)})">
        <button type="button" class="team-roster-member is-openable" data-team-member-open="${escapeHtml(role)}" data-tip="打开 ${escapeHtml(role)} 的详情页（基本信息 / 负责的 Work Item / 插件装配 / 动态）" title="${escapeHtml(tip)}" aria-label="${escapeHtml(tip)}">
          <span class="team-roster-avatar">${memberAvatar(role, 24)}</span>
          <i class="team-roster-dot" data-s="${escapeHtml(status)}" role="img" aria-label="${escapeHtml(stateText(status))}"></i>
          ${queue.length ? `<span class="team-roster-queue" title="队列 ${queue.length} 件">${queue.length}</span>` : ""}
        </button>
        ${sessionChip}
      </li>`;
  });
  const humans = members.filter(member => memberKindOf(String(member.role || "")) === "human").length;
  const agents = members.length - humans;
  // 3×2 网格翻页（2026-11-07 真机口径）：竖排一位一行在侧边栏里太占高。一页 6 位
  // （3 列 × 2 行），多于 6 位出页脚 ‹ n/m ›（data-team-queue-goto 由 app.js 的看板
  // 委托接管，页面切换走原生 scroll-snap，渲染件不持状态）；一页以内不付翻页税。
  const pages = [];
  for (let index = 0; index < rows.length; index += TEAM_ROSTER_PAGE_SIZE) {
    pages.push(rows.slice(index, index + TEAM_ROSTER_PAGE_SIZE));
  }
  const pageList = pages.map((page, index) =>
    `<div class="team-roster-page${index === 0 ? " is-current" : ""}" data-page="${index}"><ul class="team-roster">${page.join("")}</ul></div>`
  ).join("");
  const pager = pages.length > 1
    ? `<div class="team-roster-pager">
        <button type="button" class="team-roster-pager-btn is-openable" data-team-queue-goto="-1" aria-label="上一页成员">${icon("chevron_left", 14)}</button>
        <span class="team-roster-pager-count" data-team-queue-count>1/${pages.length}</span>
        <button type="button" class="team-roster-pager-btn is-openable" data-team-queue-goto="1" aria-label="下一页成员">${icon("chevron_right", 14)}</button>
      </div>`
    : "";
  return `<section class="team-section" data-team-queue data-page="0">
      <div class="team-section-title"><span class="team-section-icon">${materialIcon("group", 14)}</span><span>团队成员</span><span class="team-section-count" title="在编 ${members.length} 位：Agent ${agents} 位${humans ? ` · Human ${humans} 位` : ""}">${members.length}</span><span class="team-section-hint">Agent ${agents}${humans ? ` · Human ${humans}` : ""} · 点头像看详情</span></div>
      <div class="team-roster-viewport"><div class="team-roster-pages">${pageList}</div></div>
      ${pager}
    </section>`;
}

// TEAM_ROSTER_PAGE_SIZE 是成员排一页的人数（3 列 × 2 行）。maxMembers 默认 6 = 恰好一页，
// 多于它才出页脚；这也是 preview 页 probe 与 app.js 共同默认的形状。
export const TEAM_ROSTER_PAGE_SIZE = 6;

// TEAMMATE_LIVE_PAGE_SIZE 是 WorkItemExecution 的进度页大小；正文由统一的
// ConversationView 读取，不再从这里维护第二套实时消息/翻页渲染。
export const TEAMMATE_LIVE_PAGE_SIZE = 40;

// renderTeamAudit 是审计流水的**尾巴**（只追加、不重写；倒序 = 最新的在最上面）。
// 全量不在侧边栏：详情页的「动态」页签按里程碑 / 工作项 / teammate 各自过滤后再读。
// EVENT_KIND 是审计事件的**唯一**读法表：动作词 + 图标 + 是否强调。
//
// 键集合 = store/teamwork/model.go 的 12 个权威 Event* 常量（plan / dispatch / join /
// milestone / retire / close / item / accept / fail / settle / recover / message）。图标名
// 只能取 components.js 已注册的键（未注册会静默回退成 account_tree，那是"看起来有图标其实
// 语义错"）。不认识的 kind 原样显示、图标退到 dot——**不猜**第三种词。
const EVENT_KIND = Object.freeze({
  plan: { verb: "制定计划", icon: "layer", emphasis: false },
  dispatch: { verb: "派活", icon: "arrow_forward", emphasis: false },
  join: { verb: "入编", icon: "plus", emphasis: false },
  milestone: { verb: "里程碑", icon: "account_tree", emphasis: false },
  retire: { verb: "退场", icon: "stop", emphasis: true },
  close: { verb: "收口", icon: "check", emphasis: false },
  item: { verb: "工作项", icon: "circle", emphasis: false },
  accept: { verb: "验收通过", icon: "task_alt", emphasis: false },
  fail: { verb: "判失败", icon: "error", emphasis: true },
  settle: { verb: "回执", icon: "recall", emphasis: false },
  recover: { verb: "恢复", icon: "refresh", emphasis: false },
  message: { verb: "留言", icon: "message", emphasis: false },
});

// auditTarget 把事件的归属折成一个**可点对象**：工作项优先，其次里程碑。
// 两者都没有时返回纯文本（句柄 / 角色），不造链接——点进去空白的入口比没有入口更坏。
function auditTarget(event) {
  const workItem = String(event.work_item || "").trim();
  const milestone = String(event.milestone || "").trim();
  const handle = String(event.handle || "").trim();
  if (workItem) {
    return `<button type="button" class="team-activity-target is-openable" data-team-page-open="${escapeHtml(teamPageRef("item", workItem))}" data-tip="打开工作项 ${escapeHtml(workItem)} 的详情页">${escapeHtml(workItem)}</button>`;
  }
  if (milestone) {
    return `<button type="button" class="team-activity-target is-openable" data-team-page-open="${escapeHtml(teamPageRef("milestone", milestone))}" data-tip="打开里程碑 ${escapeHtml(milestone)} 的详情页">${escapeHtml(milestone)}</button>`;
  }
  if (handle) return `<span class="team-activity-target is-plain">${escapeHtml(handle)}</span>`;
  return "";
}

// renderTeamAudit 是右栏的**活动时间线**（Activity Log）：谁 · 做了什么 · 对象 · 什么时候，
// 四件事各占固定位置，一行一条，没有卡片、没有逐条彩色 Badge。
//
// 读法（列宽固定，扫读才成立）：
//   左侧一条竖轨 + 每行一枚 14px 事件图标（图标即事件类型，不再额外套 chip）；
//   正文第一行 = 角色（等宽）+ 动作词 + 可点对象；第二行 = 时间 + detail（次级层级）。
//
// 事实边界：事件只有 `detail` 一个字符串字段（无结构化 before/after），所以不生成
// "- progress: 52% / + progress: 68%" 这种对比——那需要后端提供 diff，前端编不出来。
// detail 原样显示（等宽、可悬停读全文），异常类事件（fail / retire）才用强调色。
export function renderTeamAudit(events) {
  const list = (Array.isArray(events) ? events : []).filter(item => item && item.kind);
  if (list.length === 0) return "";
  const recent = list.slice(-AUDIT_LIMIT).reverse();
  const rows = recent.map(event => {
    const kind = String(event.kind || "");
    const known = EVENT_KIND[kind] || { verb: kind || "事件", icon: "dot", emphasis: false };
    const role = String(event.role || "").trim();
    const detail = String(event.detail || "").replace(/\s+/g, " ").trim();
    const at = String(event.at || "").trim();
    const stamp = formatEventTime(at);
    const target = auditTarget(event);
    return `<li class="team-activity-item${known.emphasis ? " is-emphasis" : ""}" data-kind="${escapeHtml(kind)}">
        <span class="team-activity-icon">${materialIcon(known.icon, 14)}</span>
        <span class="team-activity-body">
          <span class="team-activity-head">
            ${role ? `<span class="team-activity-actor" title="操作者">${escapeHtml(role)}</span>` : ""}
            <span class="team-activity-verb">${escapeHtml(known.verb)}</span>
            ${target}
          </span>
          <span class="team-activity-foot">
            <time class="team-event-at"${at ? ` datetime="${escapeHtml(at)}"` : ""}>${escapeHtml(stamp)}</time>
            ${detail ? `<span class="team-activity-detail" title="${escapeHtml(detail)}">${escapeHtml(truncate(detail, TEXT_LIMIT))}</span>` : ""}
          </span>
        </span>
      </li>`;
  }).join("");
  return `<section class="team-section" data-team-audit>
      <div class="team-section-title"><span class="team-section-icon">${materialIcon("history", 14)}</span><span>动态</span><span class="team-section-count" title="共 ${list.length} 条，这里显示最近 ${recent.length} 条；全量看各详情页的「动态」页签">${list.length}</span></div>
      <ol class="team-activity">${rows}</ol>
    </section>`;
}

// formatEventTime 只取时间部分（HH:MM）：跨时区的完整时间戳在窄栏里没有信息量，
// 而且切片是确定性的，用例不会随机器时区变色。
export function formatEventTime(at) {
  const text = String(at || "").trim();
  const match = /^\d{4}-\d{2}-\d{2}T(\d{2}:\d{2})/.exec(text);
  return match ? match[1] : (text ? truncate(text, 11) : "—");
}

function truncate(text, limit) {
  const value = String(text ?? "");
  return value.length > limit ? `${value.slice(0, limit - 1)}…` : value;
}

// TEAM_BOARD_CSS 是这块看板**与它的详情页**自己的样式（只吃 styles.css 的语义 token，不写
// 第二套色值）。接线进右栏时把它注入一个 <style>（见 app.js 的 ensureTeamBoardStyles），
// 静态预览页直接注入这一段——两份消费面，一份定义。
//
// 上一版（真甘特 · 边与箭头）的几何整条退场：`.team-dag-edge*` / `.team-dag-grid` /
// `.team-dag-row` / `.team-dag-frame*` / `.team-dag-gate*` 全部删除。留下来就是"没人调的
// 第二套几何"，而它按行高实测（layoutTeamGanttEdges）——留着会让人以为 y 还需要量。
// 现在**没有 y 轴**：行高由内容撑，格子的位置只有 x（槽位算式与一条 CSS 底纹）。
export const TEAM_BOARD_CSS = `
/* 作用域：看板的令牌定义在 .team-board 上，**详情页**的令牌定义在 .team-page 上——两处共用
   同一个选择器列表里的同一份色板（详情页活在弹窗里，不在 .team-board 的子树下）。
   Narabe-uta（ならべうた）排版原则：
   - そろえる（对齐）：标签列、槽位列、成员卡、属性键列严格对齐同一基准轴；
   - 大きく（强弱）：看板标识与二级页标题提亮升格，计数与长 ID 退居次级等宽层；
   - あける（留白 Ma）：板块间 14px 宏观留白，行内 4–6px 微观收紧；
   - わける（分区）：统一皮肤表面色（--surface / --panel / --panel-solid），消除异色补丁。 */
.team-board, .team-page {
  --team-gantt-label-w: 176px;
  --team-gantt-slot-min: 92px;
}
.team-board { display: flex; flex-direction: column; gap: 12px; min-width: 0; padding: 14px 16px; border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface); font-size: var(--text-sm); color: var(--text-strong); container-type: inline-size; }
.team-board-head { display: none; }
.team-badge { display: none; }
.team-board-id { min-width: 0; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); font-size: var(--text-md); font-weight: 650; color: var(--text-bright); }
.team-version { flex: none; padding: 0 5px; border-radius: var(--r-sm); background: var(--surface-2); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-dim); font-variant-numeric: tabular-nums; }
.team-counts { flex: 1 1 100%; min-width: 0; padding-top: 2px; border-top: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; line-height: 1.45; color: var(--faint); font-variant-numeric: tabular-nums; }
.team-recovered { border-color: var(--border-strong); color: var(--text-mid); }
.team-stale { border-color: var(--border-running); color: var(--status-running); }
.team-status { flex: none; display: inline-flex; align-items: center; padding: 2px 8px; border: 1px solid var(--border); border-radius: var(--r-pill); font-size: var(--text-xs); font-weight: 600; letter-spacing: .05em; text-transform: uppercase; line-height: 1.3; }
.team-status.is-running { color: var(--status-running); border-color: var(--border-running); background: var(--tint-running); }
.team-status.is-active { color: var(--status-running); border-color: var(--border-running); background: var(--tint-running); }
.team-status.is-done { color: var(--status-done); border-color: var(--border-done); background: var(--tint-done); }
.team-status.is-failed { color: var(--status-failed); border-color: var(--border-failed); background: var(--tint-failed); }
.team-status.is-review { color: var(--status-info); border-color: var(--border-info); background: var(--tint-info); }
.team-status.is-pending { color: var(--status-idle); background: var(--surface-2); }
.team-status.is-free { color: var(--status-idle); background: var(--surface-2); }
.team-label { color: var(--text-dim); font-size: var(--text-xs); font-weight: 600; letter-spacing: .04em; }
.team-role { color: var(--text-mid); border: 1px solid var(--border-hairline); }
.team-dep { color: var(--text-mid); border: 1px dashed var(--border-strong); background: var(--surface); }
.team-count { padding: 2px 7px; border: 1px solid var(--border); border-radius: var(--r-pill); background: var(--surface-2); font-family: var(--font-mono); font-size: var(--text-xs); font-variant-numeric: tabular-nums; color: var(--text-mid); }
.team-caption { color: var(--faint); font-size: var(--text-xs); }
.team-dag-id { font-family: var(--font-mono); font-size: var(--text-xs); font-weight: 650; color: var(--text-strong); }
.team-dag-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: var(--team-dag-role-color, transparent); flex: none; }
.team-section-icon { display: inline-flex; align-items: center; color: var(--text-dim); }
.material-icon { flex: none; }
/* ── 依赖槽位甘特图（M6 无边框 + 圆角实色 + 白色状态文案；平铺在团队卡内，不做卡片嵌套）── */
.team-gantt-scroll { max-height: 380px; overflow: auto; overscroll-behavior: contain; border: 0; border-radius: 0; background: transparent; padding: 0; scrollbar-width: thin; scrollbar-color: var(--border-strong) transparent; }
.team-gantt-scroll::-webkit-scrollbar { width: 8px; height: 8px; }
.team-gantt-scroll::-webkit-scrollbar-track { background: transparent; }
.team-gantt-scroll::-webkit-scrollbar-thumb { background: var(--border-strong); border-radius: var(--r-sm); border: 2px solid transparent; background-clip: padding-box; }
.team-gantt-content { min-width: calc(var(--team-gantt-label-w, 176px) + var(--team-gantt-columns, 1) * var(--team-gantt-slot-min, 92px)); }
.team-gantt-ruler, .team-gantt-group-row, .team-gantt-item-row { display: grid; grid-template-columns: var(--team-gantt-label-w, 176px) minmax(calc(var(--team-gantt-columns, 1) * var(--team-gantt-slot-min, 92px)), 1fr); }
.team-gantt-ruler { position: sticky; top: 0; z-index: var(--layer-local-2, 2); height: 24px; border: 0; background: var(--surface); box-shadow: inset 0 -1px 0 var(--border-hairline); }
/* 刻度尺零文字（2026-11-07）：只剩数字刻度 + 一枚 info 图标，basis 文案进 title / aria-label。 */
.team-gantt-ruler-label { position: sticky; left: 0; z-index: var(--layer-local-4, 4); display: flex; align-items: center; min-width: 0; padding: 0 8px 0 0; border: 0; background: var(--surface); }
.team-gantt-ruler-info { display: inline-flex; color: var(--faint); cursor: help; }
.team-gantt-ruler-plot { position: relative; overflow: hidden; }
.team-gantt-tick { position: absolute; inset-block: 0; left: calc(var(--tick) * 100%); width: 1px; background: var(--border-hairline); }
.team-gantt-tick b { position: absolute; left: 6px; bottom: 3px; font-family: var(--font-mono); font-size: var(--text-xs); font-weight: 600; color: var(--faint); font-variant-numeric: tabular-nums; }
.team-gantt-tick[data-tick="1"] b { right: 6px; left: auto; }
.team-gantt-rows { display: flex; flex-direction: column; gap: 6px; padding-top: 4px; }
.team-gantt-group { border: 0; }
.team-gantt-group:first-child { border-top: 0; }
.team-gantt-group-row { min-height: 32px; }
.team-gantt-group-label { position: sticky; left: 0; z-index: var(--layer-local-3, 3); display: flex; align-items: center; min-width: 0; padding: 4px 8px 4px 0; border: 0; background: var(--surface); }
.team-gantt-group[data-locked="true"] .team-gantt-group-label { outline: 1px dashed var(--border-strong); outline-offset: -2px; }
/* 抬头行（2026-11-07）：状态图标 + 名字（加粗，唯一可读文字）+ 依赖徽标 + 进度环 + n/m。 */
.team-dag-ms-open { flex: 1 1 auto; min-width: 0; display: flex; align-items: center; gap: 6px; padding: 0; border: 0; background: none; text-align: left; cursor: pointer; }
.team-gantt-group-name { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--text-sm); font-weight: 650; color: var(--text-bright); }
.team-dag-ms-dep-badge { flex: none; display: inline-flex; align-items: center; gap: 2px; padding: 0 5px; border: 1px solid var(--border); border-radius: var(--r-pill); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-dim); font-variant-numeric: tabular-nums; }
.team-dag-ms-dep-badge .icon { width: 10px; height: 10px; }
.team-gantt-ring { flex: none; width: 14px; height: 14px; }
.team-dag-ms-count { flex: none; font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-mid); font-variant-numeric: tabular-nums; }
.team-gantt-group-plot, .team-gantt-item-plot { display: grid; grid-template-columns: repeat(var(--team-gantt-columns, 1), 1fr); align-items: center; position: relative; min-width: 0; padding: 4px 6px; background-image: linear-gradient(to right, var(--border-hairline) 1px, transparent 1px); background-size: calc(100% / var(--team-gantt-columns, 1)) 100%; }
.team-gantt-group-plot { min-height: 32px; }
.team-gantt-summary-bar { position: relative; grid-row: 1; grid-column: var(--slot) / span var(--slot-span, 1); display: flex; align-items: center; justify-content: center; padding: 0 10px; min-height: 24px; height: 100%; box-sizing: border-box; overflow: hidden; opacity: 1; border: 0; border-radius: var(--r-sm); background: var(--wi-fill-pending); color: var(--wi-ink); }
.team-gantt-summary-bar[data-eff="done"] { background: var(--wi-fill-done); }
.team-gantt-summary-bar[data-eff="running"] { background: var(--wi-fill-running); }
.team-gantt-summary-bar[data-eff="review"] { background: var(--wi-fill-review); }
.team-gantt-summary-bar[data-eff="failed"] { background: var(--wi-fill-failed); }
.team-gantt-summary-progress { position: absolute; inset: 0 auto 0 0; width: calc(var(--progress, 0) * 100%); background: var(--bar-progress, var(--surface-3)); }
.team-gantt-empty-plot { position: absolute; left: 10px; top: 50%; transform: translateY(-50%); color: var(--faint); font-size: var(--text-xs); }
.team-gantt-item-row { min-height: 32px; border: 0; }
.team-gantt-item-row:hover { background: color-mix(in srgb, var(--text-strong) 3%, transparent); }
.team-gantt-item-label { position: sticky; left: 0; z-index: var(--layer-local-3, 3); display: flex; align-items: center; gap: 6px; min-width: 0; padding: 4px 8px 4px 0; border: 0; background: var(--surface); }
.team-gantt-item-avatar { flex: none; display: inline-flex; align-items: center; justify-content: center; width: 18px; height: 18px; border-radius: var(--r-sm); overflow: hidden; }
.team-gantt-item-avatar .identicon { display: block; }
.team-dag-wi-open { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 0; border: 0; background: none; text-align: left; font-size: var(--text-xs); color: var(--text-strong); cursor: pointer; }
.team-dag-wi-open:hover { color: var(--text-bright); }
.team-gantt-item-state { flex: none; display: inline-flex; }
.team-gantt-item-state[data-eff="done"] { color: var(--status-done); }
.team-gantt-item-state[data-eff="running"] { color: var(--status-running); }
.team-gantt-item-state[data-eff="review"] { color: var(--status-info); }
.team-gantt-item-state[data-eff="failed"] { color: var(--status-failed); }
.team-gantt-item-state[data-eff="pending"] { color: var(--status-idle); }
.team-gantt-item-plot { min-height: 32px; cursor: pointer; }
.team-gantt-item-plot:hover { background-color: color-mix(in srgb, var(--text-strong) 4%, transparent); }
/* M6 甘特条：圆角 + 不透明实色 + 白色状态文案；无边框、无 opacity 降透明。 */
.team-gantt-bar { grid-row: 1; grid-column: var(--slot) / span var(--slot-span, 1); display: flex; align-items: center; justify-content: center; padding: 0 10px; box-sizing: border-box; min-height: 24px; height: 100%; opacity: 1; border: 0; border-radius: var(--r-sm); background: var(--wi-fill-pending); color: var(--wi-ink); transition: box-shadow var(--duration-fast) var(--ease-out); }
.team-gantt-bar[data-eff="done"] { background: var(--wi-fill-done); }
.team-gantt-bar[data-eff="running"] { background: var(--wi-fill-running); }
.team-gantt-bar[data-eff="review"] { background: var(--wi-fill-review); }
.team-gantt-bar[data-eff="failed"] { background: var(--wi-fill-failed); }
.team-gantt-bar[data-eff="pending"] { background: var(--wi-fill-pending); }
.team-gantt-bar-label { position: relative; z-index: var(--layer-local-1, 1); font-size: var(--text-xs); font-weight: 600; letter-spacing: .02em; color: var(--wi-ink); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; font-variant-numeric: tabular-nums; }
.team-gantt-item-plot:hover .team-gantt-bar { box-shadow: 0 0 0 1.5px color-mix(in srgb, var(--wi-ink) 36%, transparent); }
.team-gantt-group[data-locked="true"] .team-gantt-bar, .team-gantt-group[data-locked="true"] .team-gantt-summary-bar { background: var(--wi-fill-locked); outline: 1px dashed var(--border-strong); outline-offset: -2px; }
.team-gantt-item-plot:focus-visible, .team-dag-ms-open:focus-visible, .team-dag-wi-open:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
.team-wi { display: inline-flex; align-items: center; gap: 4px; padding: 2px 6px; border: 1px solid var(--row-line, var(--border-hairline)); border-radius: var(--r-sm); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-mid); background: var(--surface); }
.team-wi-entries { display: flex; flex-direction: column; gap: 10px; margin-top: 8px; }
.team-wi-entry { display: flex; flex-direction: column; gap: 10px; min-width: 0; padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--panel); }
.team-wi-entry-head { display: flex; align-items: center; gap: 8px; min-width: 0; flex-wrap: wrap; padding-bottom: 8px; border-bottom: 1px solid var(--border-hairline); }
.team-wi-entry-name { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 650; color: var(--text-bright); }
.team-wi-entry-grid { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr); gap: 10px 14px; }
.team-wi-entry-content, .team-wi-entry-state { display: flex; flex-direction: column; gap: 4px; min-width: 0; color: var(--text-mid); }
.team-wi-entry-goal { color: var(--text-dim); font-family: var(--font-mono); font-size: var(--text-xs); }
.team-wi-entry-hint { color: var(--text-dim); white-space: normal; }
.team-workitem-execution, .team-plugin-capability { display: flex; flex-direction: column; gap: 8px; min-width: 0; padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--panel); }
.team-prompts, .team-plugin-capabilities { display: flex; flex-direction: column; gap: 8px; margin-top: 8px; }
.team-prompt { display: flex; flex-direction: column; min-width: 0; padding: 0; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--panel); overflow: hidden; }
.team-prompt summary { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 10px 14px; cursor: pointer; color: var(--text-strong); font-family: var(--font-mono); font-size: var(--text-xs); font-weight: 600; list-style: none; transition: background-color var(--duration-fast) var(--ease-out); }
.team-prompt summary::-webkit-details-marker { display: none; }
.team-prompt summary::after { content: "▸"; color: var(--faint); font-size: var(--text-xs); transition: transform var(--duration-fast) var(--ease-out); }
.team-prompt[open] summary::after { transform: rotate(90deg); color: var(--text-mid); }
.team-prompt summary:hover { background: color-mix(in srgb, var(--text-strong) 4%, transparent); }
.team-prompt pre { max-height: 260px; overflow: auto; margin: 0; padding: 12px 14px; border-top: 1px solid var(--border-hairline); background: var(--code-bg); white-space: pre-wrap; overflow-wrap: anywhere; font-family: var(--font-mono); font-size: var(--text-xs); line-height: 1.6; color: var(--text-mid); }
.team-execution-stage-list { display: flex; flex-direction: column; gap: 4px; margin: 0; padding: 0; list-style: none; }
.team-dag-lock { flex: none; display: inline-flex; align-items: center; gap: 2px; font-size: var(--text-xs); color: var(--text-dim); }
/* 屏障状态是文字 + 图标，不是胶囊：已解锁不染绿、待解锁只留 fail 色提示还卡着。 */
.team-dag-lock.is-open { color: var(--text-mid); }
.team-dag-warn { color: var(--status-failed); }
/* 状态色只有一处判据（渲染件的 effStatus / milestoneEff），这里只做映射，不重算。
   作用域收在 .team-board 里：data-eff 是看板自己的属性，别把它变成全局选择器。 */
.team-board [data-eff="running"] { --row-line: var(--status-running); }
.team-board [data-eff="done"] { --row-line: var(--status-done); }
.team-board [data-eff="review"] { --row-line: var(--status-info); }
.team-board [data-eff="failed"] { --row-line: var(--status-failed); }
.team-board [data-eff="pending"] { --row-line: var(--status-idle); }
/* 任务条的派生色只由 --row-line 推一次：五个状态共用这一条算式，不各写一套。 */
.team-board [data-eff] {
  --bar-surface: color-mix(in srgb, var(--row-line, var(--border-strong)) 30%, var(--surface));
  --bar-progress: color-mix(in srgb, var(--row-line, var(--border-strong)) 64%, var(--surface));
  --bar-edge: color-mix(in srgb, var(--row-line, var(--border-strong)) 90%, var(--text-strong));
}
[data-theme="dark"] .team-board [data-eff] {
  --bar-progress: color-mix(in srgb, var(--row-line, var(--border-strong)) 56%, var(--surface));
}
.team-wi[data-eff="pending"] { border-style: dashed; }
/* ── 板块节头（そろえる + わける）─────────────────────────────────────────────── */
.team-section { display: flex; flex-direction: column; gap: 8px; min-width: 0; padding-top: 0; }
.team-section + .team-section { padding-top: 10px; border-top: 1px solid var(--border-hairline); }
.team-section[data-team-audit] { padding-top: 8px; gap: 4px; }
.team-section[data-team-audit] .team-activity { border-top: 0; }
.team-section[data-team-audit] .team-activity-icon { background: var(--surface); }
.team-section-title { display: flex; align-items: center; gap: 6px; font-size: var(--text-xs); font-weight: 600; letter-spacing: .03em; color: var(--text-mid); }
.team-section-hint { margin-left: auto; color: var(--faint); font-size: var(--text-xs); font-weight: 400; }
.team-section-count { padding: 1px 6px; border: 1px solid var(--border); border-radius: var(--r-pill); background: var(--surface-2); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-mid); font-variant-numeric: tabular-nums; }
/* ── 成员排（Narabe-uta そろえる：左对齐 Bento 单元，消除孤立漂浮）─────────────── */
.team-roster-viewport { min-width: 0; }
.team-roster-pages { display: flex; overflow-x: auto; scroll-snap-type: x mandatory; scroll-behavior: smooth; scrollbar-width: none; }
.team-roster-pages::-webkit-scrollbar { display: none; }
.team-roster-page { flex: 0 0 100%; min-width: 0; scroll-snap-align: start; scroll-snap-stop: always; }
.team-roster-page .team-roster { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; }
.team-roster { display: flex; flex-direction: column; margin: 0; padding: 0; list-style: none; min-width: 0; }
.team-roster-row { display: flex; align-items: center; justify-content: flex-start; gap: 8px; min-width: 0; padding: 6px 8px; border: 0; border-radius: var(--r-md); background: transparent; transition: background-color var(--duration-fast) var(--ease-out); }
.team-roster-row:hover { background: color-mix(in srgb, var(--text-strong) 5%, transparent); }
.team-roster-pager { display: flex; align-items: center; justify-content: flex-end; gap: 6px; padding-top: 4px; font-size: var(--text-xs); color: var(--text-dim); }
.team-roster-pager-btn { display: inline-flex; align-items: center; justify-content: center; width: 22px; height: 22px; padding: 0; border: 1px solid var(--border); border-radius: var(--r-sm); background: var(--surface); color: var(--text-mid); cursor: pointer; }
.team-roster-pager-btn:hover { border-color: var(--border-strong); color: var(--text-strong); }
.team-roster-pager-count { font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-mid); font-variant-numeric: tabular-nums; min-width: 24px; text-align: center; }
.team-roster-member { position: relative; flex: none; display: inline-flex; align-items: center; padding: 0; border: 0; background: none; cursor: pointer; }
.team-roster-avatar { display: inline-flex; flex: none; width: 26px; height: 26px; border-radius: var(--r-sm); overflow: hidden; }
.team-roster-avatar .identicon { display: block; width: 100%; height: 100%; }
.team-roster-dot { position: absolute; right: -3px; bottom: -3px; width: 9px; height: 9px; border-radius: 50%; border: 2px solid var(--surface); background: var(--status-idle); }
.team-roster-row.is-running .team-roster-dot { background: var(--status-running); }
.team-roster-queue { position: absolute; left: -6px; top: -6px; display: inline-flex; align-items: center; justify-content: center; min-width: 15px; height: 15px; padding: 0 4px; border-radius: var(--r-pill); border: 1.5px solid var(--surface); background: var(--accent); color: var(--on-accent); font-family: var(--font-mono); font-size: var(--text-xs); font-weight: 700; line-height: 1; font-variant-numeric: tabular-nums; }
/* 侧边栏成员行的图标钮固定 24×24；详情页里的「当前会话」文本按钮自适应宽度不换行 */
.team-roster-row .team-roster-session { display: inline-flex; align-items: center; justify-content: center; width: 24px; height: 24px; padding: 0; border: 1px solid var(--border); border-radius: var(--r-sm); background: var(--surface-2); font-size: var(--text-xs); color: var(--text-mid); cursor: pointer; transition: background-color var(--duration-fast) var(--ease-out), color var(--duration-fast) var(--ease-out); }
.team-roster-session { display: inline-flex; align-items: center; justify-content: center; gap: 5px; width: auto; min-height: 26px; padding: 3px 12px; border: 1px solid var(--border); border-radius: var(--r-pill); background: var(--surface-2); font-size: var(--text-xs); font-weight: 500; white-space: nowrap; color: var(--text-strong); cursor: pointer; transition: background-color var(--duration-fast) var(--ease-out), color var(--duration-fast) var(--ease-out); }
.team-roster-session:hover { border-color: var(--border-strong); background: var(--surface-3); color: var(--text-bright); }
/* ── 动态（活动时间线 · 去框通透 + 严密竖轨对齐）──────────────────────────────── */
.team-item-messages { display: flex; flex-direction: column; gap: 4px; margin: 0; padding: 0; list-style: none; min-width: 0; }
.team-activity { display: flex; flex-direction: column; margin: 0; padding: 0; border: 0; border-top: 1px solid var(--border-hairline); border-radius: 0; background: transparent; list-style: none; min-width: 0; }
.team-activity-item { position: relative; display: grid; grid-template-columns: 16px minmax(0, 1fr); gap: 10px; min-width: 0; padding: 8px 2px; }
.team-activity-item + .team-activity-item { border-top: 1px solid var(--border-hairline); }
.team-activity-item::before { content: ""; position: absolute; left: 9px; top: 0; bottom: 0; width: 1px; background: var(--border-hairline); }
.team-activity-item:first-child::before { top: 15px; }
.team-activity-item:last-child::before { bottom: auto; height: 15px; }
.team-activity-icon { position: relative; z-index: var(--layer-local-1, 1); display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; margin-top: 1px; border-radius: var(--r-sm); background: var(--panel); color: var(--text-dim); }
.team-activity-item.is-emphasis .team-activity-icon { color: var(--status-failed); }
.team-activity-body { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.team-activity-head { display: flex; align-items: baseline; gap: 6px; min-width: 0; font-size: var(--text-xs); line-height: 1.45; }
.team-activity-actor { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); font-weight: 650; color: var(--text-bright); }
.team-activity-verb { flex: none; color: var(--text-dim); }
.team-activity-target { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 0; border: 0; background: none; font-family: var(--font-mono); font-size: var(--text-xs); color: var(--accent-strong); text-decoration: underline; text-decoration-color: color-mix(in srgb, var(--accent) 45%, transparent); text-underline-offset: 2px; cursor: pointer; }
.team-activity-target:hover { color: var(--text-bright); text-decoration-color: currentColor; }
.team-activity-target.is-plain { text-decoration: none; cursor: default; color: var(--text-dim); }
.team-activity-foot { display: flex; align-items: baseline; gap: 8px; min-width: 0; color: var(--faint); font-size: var(--text-xs); line-height: 1.45; }
.team-activity-detail { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); color: var(--text-dim); }
.team-activity-item.is-emphasis .team-activity-detail { color: var(--status-failed); }
.team-item-message { display: flex; gap: 8px; min-width: 0; padding: 6px 10px; border: 1px solid var(--border-hairline); border-radius: var(--r-sm); background: var(--panel); font-size: var(--text-xs); color: var(--text-mid); }
/* ── 详情页（里程碑 / Work Item / teammate 共用 Narabe-uta 二级页壳）─────────────── */
.team-page-card { display: flex; flex-direction: column; width: min(1120px, calc(100vw - 48px)); height: min(86dvh, 900px); max-height: min(86dvh, 900px); padding: 0; overflow: hidden; }
.team-page-card > .modal-header { flex: none; padding: 12px 24px; margin-bottom: 0; border-bottom: 1px solid var(--border-hairline); background: var(--surface); }
.team-page-view { flex: 1 1 auto; min-width: 0; min-height: 0; overflow: hidden; }
.team-page { display: flex; flex-direction: column; min-width: 0; min-height: 0; height: 100%; font-size: var(--text-sm); color: var(--text-strong); background: var(--surface); }
.team-page.is-empty { padding: 24px; color: var(--text-dim); }
/* 上栏 = 抬头 + 切换行：大きく（标题放大为视觉焦点，状态胶囊退居次级小字，去掉 TEAMMATE 冗余标与死面包屑） */
.team-page-top { position: sticky; top: 0; z-index: var(--layer-sticky, 10); display: flex; flex-direction: column; gap: 10px; padding: 20px 24px 0; border-bottom: 1px solid var(--border); background: var(--panel); }
.team-page-head { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.team-page-head-line { display: flex; align-items: center; gap: 10px; min-width: 0; }
.team-page-head-chips { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; min-width: 0; }
.team-page-head-chips .team-status,
.team-page-head-chips .chip { padding: 1px 6px; border-color: var(--border-hairline); color: var(--faint); font-size: var(--text-xs); font-weight: 500; }
.team-page-kind { display: none; }
.team-page-name { margin: 0; min-width: 0; display: flex; align-items: center; gap: 10px; font-size: var(--text-2xl); font-weight: 700; letter-spacing: -.02em; line-height: 1.2; color: var(--text-bright); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.team-page-name .team-dag-id { min-width: 0; overflow: hidden; text-overflow: ellipsis; font-size: var(--text-2xl); font-weight: 700; color: var(--text-bright); }
/* 切换行：无父级时不显示死面包屑 .team-page-root，只保留真实可点的返回键与下划线页签 */
.team-page-bar { display: flex; align-items: stretch; gap: 12px; min-width: 0; padding: 0; border-bottom: 0; }
.team-page-root { display: none; }
.team-page-back { flex: 0 1 auto; align-self: center; max-width: 34%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 4px 10px; border: 1px solid var(--border); border-radius: var(--r-sm); background: var(--surface); color: var(--text-mid); font-size: var(--text-xs); cursor: pointer; transition: color var(--duration-fast) var(--ease-out), background-color var(--duration-fast) var(--ease-out); }
.team-page-back:hover { color: var(--text-bright); border-color: var(--border-strong); background: var(--surface-2); }
.team-page-tabs { flex: 1 1 auto; min-width: 0; display: flex; align-items: stretch; gap: 2px; overflow-x: auto; overscroll-behavior-x: contain; scrollbar-width: none; }
.team-page-tabs::-webkit-scrollbar { display: none; }
.team-page-tab { flex: none; display: inline-flex; align-items: center; gap: 6px; padding: 9px 12px; border: 0; border-bottom: 2px solid transparent; border-radius: 0; background: none; color: var(--text-dim); font-size: var(--text-sm); font-weight: 500; cursor: pointer; transition: color var(--duration-fast) var(--ease-out), background-color var(--duration-fast) var(--ease-out); }
.team-page-tab:hover { color: var(--text-bright); background: color-mix(in srgb, var(--text-strong) 4%, transparent); }
.team-page-tab.is-active { color: var(--hl-ink); border-bottom-color: var(--accent); background: transparent; font-weight: 650; }
.team-page-tab-count { padding: 0 6px; border: 1px solid var(--border-hairline); border-radius: var(--r-pill); background: var(--surface-2); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-mid); font-variant-numeric: tabular-nums; }
.team-page-tab.is-active .team-page-tab-count { border-color: color-mix(in srgb, var(--accent) 40%, transparent); background: var(--hl-fill); color: var(--hl-ink); }
.team-page-panels { flex: 1 1 auto; min-width: 0; min-height: 0; padding: 20px 24px 28px; overflow: auto; background: var(--surface); }
.team-page-panel { display: none; }
.team-page-panel.is-active { display: block; }
.team-page-sub { margin: 20px 0 8px; padding-bottom: 6px; border-bottom: 1px solid var(--border-hairline); font-size: var(--text-xs); font-weight: 700; letter-spacing: .08em; text-transform: uppercase; color: var(--text-dim); }
.team-page-note { margin: 8px 0; color: var(--text-dim); font-size: var(--text-xs); line-height: 1.65; }
.team-page-warn { margin: 8px 0; padding: 8px 12px; border: 1px solid var(--border-failed); border-radius: var(--r-sm); background: var(--tint-failed); color: var(--status-failed); font-size: var(--text-xs); }
/* 规格属性表（そろえる + わける）：去外框平铺，160px 固定键轴 + 左对齐值列 + 发丝线分隔 */
.team-kv { display: grid; gap: 0; border: 0; border-top: 1px solid var(--border-hairline); border-radius: 0; background: transparent; overflow: visible; }
.team-kv-row { display: grid; grid-template-columns: 160px minmax(0, 1fr); gap: 16px; align-items: baseline; min-width: 0; padding: 10px 4px; border-bottom: 1px solid var(--border-hairline); }
.team-kv-row:hover { background: color-mix(in srgb, var(--text-strong) 2.5%, transparent); }
.team-kv-key { color: var(--text-dim); font-size: var(--text-xs); font-weight: 500; }
.team-kv-value { min-width: 0; overflow-wrap: anywhere; color: var(--text-strong); font-size: var(--text-sm); line-height: 1.5; text-align: left; }
/* 二级页动态日志表（そろえる + あける）：去圆点、固定列轨道、日志间充足留白 */
.team-events { display: flex; flex-direction: column; gap: 0; margin: 12px 0 0; padding: 0; border-top: 1px solid var(--border-hairline); list-style: none; }
.team-event { display: grid; grid-template-columns: 82px 54px minmax(140px, 220px) minmax(0, 1fr); align-items: baseline; gap: 8px 14px; min-width: 0; padding: 11px 4px; border-bottom: 1px solid var(--border-hairline); font-size: var(--text-xs); line-height: 1.6; }
.team-event:hover { background: color-mix(in srgb, var(--text-strong) 2.5%, transparent); }
.team-event .chip.is-event { grid-row: 1; grid-column: 1; justify-self: start; display: inline-flex; align-items: center; justify-content: center; min-width: 72px; text-align: center; font-family: var(--font-mono); }
.team-event-at { grid-row: 1; grid-column: 2; color: var(--faint); font-family: var(--font-mono); font-variant-numeric: tabular-nums; white-space: nowrap; }
.team-event-target { grid-row: 1; grid-column: 3; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); color: var(--text-mid); }
.team-event-detail { grid-row: 1; grid-column: 4; min-width: 0; overflow-wrap: anywhere; color: var(--text-strong); }
.team-chip-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; margin: 12px 0 0; min-width: 0; }
.team-link { padding: 0; border: 0; background: none; color: var(--accent-strong); font: inherit; font-family: var(--font-mono); font-size: 0.95em; cursor: pointer; text-decoration: underline dotted color-mix(in srgb, var(--accent) 50%, transparent); text-underline-offset: 3px; }
.team-link:hover { color: var(--text-bright); }
table.team-table, .team-table { display: table; width: 100%; table-layout: auto; border-collapse: separate; border-spacing: 0; border: 1px solid var(--border); border-radius: var(--r-md); overflow: hidden; background: var(--panel); font-size: var(--text-xs); }
table.team-table thead th, .team-table thead th { padding: 9px 14px; border-bottom: 1px solid var(--border); background: var(--surface-2); text-align: left; font-size: var(--text-xs); font-weight: 700; letter-spacing: .05em; text-transform: uppercase; color: var(--text-dim); white-space: nowrap; }
table.team-table td, .team-table td { padding: 10px 14px; border-top: 1px solid var(--border-hairline); color: var(--text-strong); vertical-align: middle; line-height: 1.5; }
table.team-table tbody tr:first-child td, .team-table tbody tr:first-child td { border-top: 0; }
table.team-table tbody tr:hover, .team-table tbody tr:hover { background: color-mix(in srgb, var(--text-strong) 3%, transparent); }
.team-dep-list { display: grid; gap: 4px; margin: 0; padding: 0; list-style: none; font-size: var(--text-xs); }
/* ── 插件装配（2026-10-05）：声明面 chips + 生效读数 + 黄牌 / 失灵（teammate 级） ── */
.team-member-assembly { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; min-width: 0; padding: 10px 12px; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--panel); font-size: var(--text-xs); }
.team-assembly-plugin { max-width: 160px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 1px 6px; border: 1px solid var(--border); border-radius: var(--r-sm); background: var(--surface); font-size: var(--text-xs); color: var(--text-strong); }
.team-assembly-readout { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); color: var(--text-dim); }
.team-assembly-inherit { padding: 1px 6px; border: 1px dashed var(--border-strong); border-radius: var(--r-sm); color: var(--text-dim); }
.team-assembly-scope { color: var(--faint); font-size: var(--text-xs); }
.team-assembly-note { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-mid); }
.team-assembly-yellow { color: var(--status-running); border-color: var(--border-running); background: var(--tint-running); }
.team-assembly-faulted { color: var(--status-failed); border-color: var(--border-failed); background: var(--tint-failed); }
.team-assembly-missing { color: var(--status-info); border-color: var(--border-info); }
.team-interrupted { color: var(--status-failed); border-color: var(--border-failed); background: var(--tint-failed); }
.team-blocked { color: var(--status-idle); background: var(--surface-2); }
.team-live { color: var(--status-done); border-color: var(--border-done); background: var(--tint-done); }
/* 窄栏自适应：产品右栏 ~320-380px 下自动收敛标签列与槽位最小宽，消除 1-2 槽位时的横向裁切 */
@container (max-width: 520px) {
  .team-gantt-content { --team-gantt-label-w: 188px; --team-gantt-slot-min: 88px; }
  .team-section-hint { display: none; }
  .team-roster-row { gap: 4px; padding: 6px 8px; }
  .team-board-head { gap: 5px 6px; padding: 8px 10px; }
}
@container (max-width: 400px) {
  .team-gantt-content { --team-gantt-label-w: 152px; --team-gantt-slot-min: 84px; }
}
`;
