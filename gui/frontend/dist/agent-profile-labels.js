// agent-profile-labels.js — 子代理 role（Agent Profile id）→ 展示名 的唯一翻译处。
//
// 单一事实源：前端不再硬编码出厂或自定义 Profile 名单；展示名映射由后端通过
// `runtime.agent_profiles`（经 app.js `onSnapshot` 调 `setAgentProfiles`）统一下发。
// 认不出的串（未就绪 / 历史旧显示名 / 未知 ID）原样返回，绝不返回空白或 undefined。

let profileNameMap = new Map();

// setAgentProfiles 用后端下发的 AgentProfile[] 刷新 id → name 翻译表（进程级、幂等）。
export function setAgentProfiles(profiles = []) {
  if (!Array.isArray(profiles)) return;
  const next = new Map();
  for (const item of profiles) {
    if (!item || typeof item !== "object") continue;
    const id = String(item.id ?? "").trim();
    const name = String(item.name ?? "").trim();
    if (id && name) next.set(id, name);
  }
  profileNameMap = next;
}

// clearAgentProfiles 清空当前翻译表（仅供单测隔离使用）。
export function clearAgentProfiles() {
  profileNameMap = new Map();
}

// agentProfileLabel 把 role 串翻成展示名：认得出这个 id 就给后端下发的名字，认不出原样返回。
// 空串返回空串（「没有角色」的调用点自己决定写不写占位符，这里不编词）。
export function agentProfileLabel(role) {
  const raw = String(role ?? "").trim();
  if (!raw) return "";
  return profileNameMap.get(raw) || raw;
}
