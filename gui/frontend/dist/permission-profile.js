// permission-profile.js — 权限 v2 四模式的**纯计算 / 展示口径**。
//
// 从 app.js 抽出来的原因与旧 permission-tier.js 相同：四模式的可选列表、当前选中态、
// 「允许操作电脑」开关是否作用于当前模式，都是纯函数（输入 runtime 投影，输出渲染模型）。
// 抽成模块才能用 `node --test` 直接钉住；app.js 只保留 DOM 写入。
//
// 口径（与 contract/dto.PermissionProfile*、contract/protocol RuntimeState 对齐）：
//   1. 四模式 id 是**唯一产品词表**：confirm → auto_high → plan → full；
//      显示顺序**不是自动度升序**——plan 排在 auto_high 之后，因为 plan 的读更宽
//      （只读全开）、写更严（任何改动都拒绝），它不是"更宽的自动度"；
//   2. 标签 / 说明的唯一来源是快照目录 runtime.permission_profiles（后端下发），
//      本模块不写死任何中文模式名；目录缺失（裸宿主 / 旧后端）时只显示 id；
//   3. 当前模式以 runtime.permission_profile 为准；缺失/未识别时按后端归一口径
//      回退 confirm（最保守），不猜 full。

// PROFILE_ORDER 是四模式 id 的展示顺序（同一份词表同时用于校验）。
const PROFILE_ORDER = Object.freeze(["confirm", "auto_high", "plan", "full"]);

// profileOrder 返回四模式 id 序列（展示顺序；调用方可排序/裁剪，不改本体）。
export function profileOrder() {
  return [...PROFILE_ORDER];
}

// isValidProfile 报告 profile 是否是四模式之一（非字符串一律否）。
export function isValidProfile(profile) {
  return typeof profile === "string" && PROFILE_ORDER.includes(profile);
}

// profileCatalog 取后端下发的四模式目录（顺序 = 后端顺序）。非数组/缺 id 的条目
// 一律丢弃：id 是唯一事实键，缺 id 的条目渲染出来也点不动。**不导出**——目录只服务
// profileOptions / profileHint 两个对外口径，避免消费方绕过它们各读一份。
function profileCatalog(runtime) {
  const profiles = Array.isArray(runtime?.permission_profiles) ? runtime.permission_profiles : [];
  return profiles.filter(profile => profile && profile.id);
}

// currentProfile 解析本会话生效模式：permission_profile 合法即用它，否则回退
// confirm（与后端 NormalizePermissionProfile 的空值口径一致）。
export function currentProfile(runtime) {
  const id = runtime?.permission_profile;
  return isValidProfile(id) ? id : "confirm";
}

// profileOptions 给出四模式单选模型：固定展示顺序 + 目录里的 label/short +
// 本会话选中态。目录缺失时退化为"id 当标签"，而不是编造中文模式名。
export function profileOptions(runtime) {
  const catalog = profileCatalog(runtime);
  const current = currentProfile(runtime);
  return PROFILE_ORDER.map(id => {
    const entry = catalog.find(item => item.id === id) || {};
    return {
      id,
      label: entry.label || id,
      short: entry.short || entry.label || id,
      active: id === current
    };
  });
}

// desktopToggleAppliesTo 报告「允许操作电脑」开关对当前模式是否真的起作用。
// 只有 full 的沙箱允许表含 Desktop，其余模式本来就不会产生桌面效果；但开关
// **始终可编辑**（用户需要知道"完全访问是否包含操作电脑"），这里只回答"是否生效"。
export function desktopToggleAppliesTo(profile) {
  return profile === "full";
}

// profileHint 返回某模式的说明（来自快照目录 description；目录缺失/无该模式时
// 返回空串）。前端不补一句自造文案，避免与后端目录各写一套说明而漂移。
export function profileHint(profile, runtime) {
  const entry = profileCatalog(runtime).find(item => item.id === profile);
  return entry?.description || "";
}

// ── 「允许联网」开关（与「允许操作电脑」并列的会话级能力开关）──────────────────────
//
// 语义表（docs/2026-12-18-allow-net-switch/plan.md §1.3）：
//
//   confirm / auto_high → 沙箱是 workspace_write，**由开关决定**能不能出网；
//   plan                → 沙箱是 read_only，**永不可联网**（开关无效，不是"待生效"）；
//   full                → 沙箱是 full_access，**恒可联网**，开关在此档无实际作用。
//
// 前端只回答"这一格里开关是否真的决定结果"，**不自己判沙箱表**——那张表只有上游
// defaultpolicy 一份（backend/tool/registry 的 knobsFor 把开关值送进 Env.AllowNet）。

// NET_APPLICABLE_PROFILES 是「开关真的决定结果」的档位集合（= workspace_write 档）。
const NET_APPLICABLE_PROFILES = Object.freeze(["confirm", "auto_high"]);

// netToggleAppliesTo 报告「允许联网」开关对当前模式是否真的起作用。
//
// 只有 workspace_write 档（confirm / auto_high）由开关决定；plan 档永不可联网、
// full 档恒可联网——两者都不是"开关生效"，不能装成生效。开关**始终可编辑**
// （用户需要知道"这一档能不能联网"），这里只回答"是否生效"。
export function netToggleAppliesTo(profile) {
  return NET_APPLICABLE_PROFILES.includes(profile);
}

// netToggleHint 返回该档位下「允许联网」开关的如实说明（三态各有各的事实，
// 不写一句"已开启"就完事——那会让用户以为 plan 档也能联网）。
export function netToggleHint(profile) {
  if (netToggleAppliesTo(profile)) {
    return "此模式下能否联网由「允许联网」开关决定";
  }
  if (profile === "plan") {
    return "计划模式（只读）永不可联网，开关无效";
  }
  if (profile === "full") {
    return "完全访问模式恒可联网，开关在此档无效";
  }
  return "联网开关只影响可写档位（确认 / 自主）";
}
