// live-diag.js ── 会话内容新鲜度诊断角标
//
// 定位“同一视图会话内容不及时”：事件到达、增量应用、整份刷新、缺口补取、
// delta 缓冲都可能是瓶颈。本模块只展示计数与最近水位，点击展开明细；
// 不参与任何业务状态（纯诊断，无后端依赖）。

export const LIVE_DIAG_PROBE_STORAGE_KEY = "seelex.live-diag.visible";

export function isLiveDiagProbeBuild(version) {
  return String(version ?? "").startsWith("probe-");
}

export function liveDiagProbeVisible(version, storedPreference) {
  return isLiveDiagProbeBuild(version) && storedPreference !== "off";
}

export function createLiveDiag() {
  const badge = document.createElement("span");
  badge.className = "live-diag-badge";
  badge.setAttribute("role", "status");
  badge.title = "会话新鲜度诊断：ev=事件 inc=增量 刷=整份刷新 gap=缺口 rp=补取 buf=缓冲 Δ=delta 收到次数/字符累计 kind@seq=最近事件与投递水位 seq=已应用水位 drop=视图外拒收 prov=临时用户行被权威清理 pend=乐观提交最老存活（点击看明细）";
  badge.textContent = "…";
  let latest = null;

  function label(stats) {
    return `ev ${stats.events} · inc ${stats.incrementals} · 刷 ${stats.refreshes}` +
      (stats.gaps ? ` · gap ${stats.gaps}` : "") +
      (stats.replays ? ` · rp ${stats.replays}` : "") +
      (stats.buffered ? ` · buf ${stats.buffered}` : "") +
      (stats.dropped ? ` · drop ${stats.dropped}` : "") +
      (stats.provisionalRemoved ? ` · prov ${stats.provisionalRemoved}` : "") +
      (stats.pendingAliveMs ? ` · pend ${stats.pendingAliveMs}ms` : "") +
      ` · Δ ${stats.deltaEvents ?? 0}/${stats.deltaChars ?? 0}` +
      ` · ${stats.lastKind ?? "-"}@${stats.lastDeliverySeq ?? 0}` +
      ` · seq ${stats.lastSeq}`;
  }

  badge.addEventListener("click", () => {
    if (!latest) return;
    console.debug("[live-diag]", latest);
  });

  return {
    badge,
    // latest() 返回最近一次 update 收到的完整诊断对象（含 delta 探针字段），
    // 供控制台与探针取值；更新前为 null。
    get latest() { return latest; },
    update(stats) {
      latest = { ...stats, at: Date.now() };
      badge.textContent = label(latest);
    }
  };
}
