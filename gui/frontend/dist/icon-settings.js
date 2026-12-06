// icon-settings.js — 设置面「图标」控制器：整体切换图标集 + 工具/按钮逐项覆盖 + 降级状态行。
//
// 职责边界：
//   - 不持有任何 SVG 路径数据（所有预览都经 icon-registry 渲染）；
//   - 写操作全部经 Bridge.SetIconPreferences 落盘用户数据根，校验失败原样出声且不改当前档；
//   - 成功后写回 icon-registry 并触发重注水，改动即时生效（无需重启）。
import {
  ICON_SET_BUILTIN,
  ICON_SET_MATERIAL_SYMBOLS,
  createIconRegistry,
  iconRegistry
} from "./icon-registry.js";
import { escapeHtml } from "./components.js";

const PREVIEW_REGISTRIES = new Map();
function previewRegistryFor(setId) {
  if (!PREVIEW_REGISTRIES.has(setId)) {
    const reg = createIconRegistry();
    reg.setPreferences({ set: setId, overrides: {} });
    PREVIEW_REGISTRIES.set(setId, reg);
  }
  return PREVIEW_REGISTRIES.get(setId);
}

export const ICON_SET_OPTIONS = Object.freeze([
  {
    id: ICON_SET_BUILTIN,
    name: "内置默认",
    description: "Seelex 默认描边与看板图标，全部离线内嵌。",
    preview: ["send", "terminal", "search", "settings", "star"]
  },
  {
    id: ICON_SET_MATERIAL_SYMBOLS,
    name: "Google Material Symbols",
    description: "Google Material Symbols Rounded 离线路径子集，零外链。",
    preview: ["send", "terminal", "search", "settings", "star"]
  }
]);

// 可逐项覆盖的常用语义槽位：分为「工具图标」与「按钮图标」两组。
// 槽位名全部来自 icon-registry 唯一词表，工具组与 tool-permission-icon.js 语义名对齐。
export const ICON_OVERRIDE_GROUPS = Object.freeze([
  {
    id: "tool",
    title: "工具图标",
    description: "对应不同权限组工具在对话与工具面板里的展示图标。",
    items: [
      { slot: "search", label: "只读 / 检索" },
      { slot: "pen-line", label: "写入文件" },
      { slot: "mouse-pointer-click", label: "桌面外设" },
      { slot: "terminal", label: "终端 / 未分封工具" },
      { slot: "hourglass", label: "编排控制流" },
      { slot: "calendar", label: "定时调度" },
      { slot: "puzzle", label: "插件与能力管理" }
    ]
  },
  {
    id: "button",
    title: "按钮图标",
    description: "主界面顶栏、输入框与消息卡片上的常用操作按钮图标。",
    items: [
      { slot: "send", label: "发送" },
      { slot: "stop", label: "停止" },
      { slot: "command", label: "命令面板" },
      { slot: "settings", label: "设置" },
      { slot: "plus", label: "新建" },
      { slot: "refresh", label: "刷新" },
      { slot: "copy", label: "复制" },
      { slot: "edit", label: "编辑" },
      { slot: "trash", label: "删除" },
      { slot: "star", label: "收藏" },
      { slot: "share", label: "分享" }
    ]
  }
]);

function setLabel(setId) {
  const hit = ICON_SET_OPTIONS.find(item => item.id === setId);
  return hit ? hit.name : String(setId || ICON_SET_BUILTIN);
}

// buildOverridePayload 从读面 overrides 构造提交给 SetIconPreferences 的纯字符串 map。
export function buildOverridePayload(currentOverrides, slot, spec) {
  const next = {};
  if (currentOverrides && typeof currentOverrides === "object") {
    for (const [key, value] of Object.entries(currentOverrides)) {
      const raw = typeof value === "string" ? value : value?.spec;
      if (raw && String(raw).trim()) {
        next[key] = String(raw).trim();
      }
    }
  }
  const targetSlot = String(slot ?? "").trim();
  const targetSpec = String(spec ?? "").trim();
  if (targetSlot) {
    if (targetSpec) {
      next[targetSlot] = targetSpec;
    } else {
      delete next[targetSlot];
    }
  }
  return next;
}

// formatIconStatus 生成状态行文案：错误 > 降级告警 > 正常摘要。
export function formatIconStatus(prefs, notes = [], errorText = "") {
  const err = String(errorText ?? "").trim();
  if (err) {
    return `未生效：${err}`;
  }
  const list = [];
  for (const item of Array.isArray(notes) ? notes : []) {
    const text = String(item ?? "").trim();
    if (text && !list.includes(text)) list.push(text);
  }
  if (prefs?.overrides && typeof prefs.overrides === "object") {
    for (const value of Object.values(prefs.overrides)) {
      const note = typeof value === "object" ? String(value?.note ?? "").trim() : "";
      if (note && !list.includes(note)) list.push(note);
    }
  }
  const overrideCount = prefs?.overrides ? Object.keys(prefs.overrides).length : 0;
  const base = `当前：${setLabel(prefs?.set)} · ${overrideCount} 项逐项覆盖（离线可用，改动即时生效）`;
  if (list.length > 0) {
    return `${base} · 已降级：${list.join("；")}`;
  }
  return base;
}

export function createIconSettingsController({
  setPicker = null,
  overrideWorkbench = null,
  statusElement = null,
  registry = iconRegistry,
  invoke = null,
  onHydrate = null
} = {}) {
  let lastError = "";
  let busy = false;
  let bound = false;

  function hydrate() {
    if (typeof onHydrate === "function") {
      onHydrate();
    }
  }

  function currentStatusText() {
    return formatIconStatus(registry.preferences(), registry.notes(), lastError);
  }

  function renderStatus() {
    if (!statusElement) return;
    statusElement.textContent = currentStatusText();
    statusElement.classList.toggle("is-error", Boolean(lastError));
  }

  function renderSetPicker() {
    if (!setPicker) return;
    const currentSet = registry.preferences().set || ICON_SET_BUILTIN;
    setPicker.innerHTML = ICON_SET_OPTIONS.map(option => {
      const active = option.id === currentSet;
      const previewRegistry = option.id === currentSet ? registry : null;
      const previewHtml = option.preview.map(slot => {
        if (previewRegistry) {
          return `<span class="icon-set-preview-item">${registry.render(slot, 15)}</span>`;
        }
        // 预览另一套图标集时直接按槽位在对应档位下渲染，不改全局状态。
        const spec = option.id === ICON_SET_MATERIAL_SYMBOLS
          ? `${ICON_SET_MATERIAL_SYMBOLS}:${slot}`
          : `${ICON_SET_BUILTIN}:${slot}`;
        return `<span class="icon-set-preview-item" data-preview-spec="${escapeHtml(spec)}">${renderPreviewInSet(registry, option.id, slot)}</span>`;
      }).join("");
      return `<button type="button" class="theme-card icon-set-card${active ? " is-active" : ""}" data-icon-set="${escapeHtml(option.id)}" role="radio" aria-checked="${active ? "true" : "false"}"${busy ? " disabled" : ""}>
        <span class="theme-name"><span>${escapeHtml(option.name)}</span>${active ? '<span class="theme-current">当前</span>' : ""}</span>
        <span class="icon-set-preview-row" aria-hidden="true">${previewHtml}</span>
        <span class="theme-desc">${escapeHtml(option.description)}</span>
      </button>`;
    }).join("");
  }

  function renderPreviewInSet(_reg, setId, slot) {
    return previewRegistryFor(setId).render(slot, 15);
  }

  function renderOverrideWorkbench() {
    if (!overrideWorkbench) return;
    const prefs = registry.preferences();
    const overrides = prefs.overrides || {};
    overrideWorkbench.innerHTML = ICON_OVERRIDE_GROUPS.map(group => {
      const rows = group.items.map(item => {
        const current = overrides[item.slot];
        const spec = typeof current === "string" ? current : String(current?.spec ?? "");
        const status = typeof current === "object" ? String(current?.status ?? "") : "";
        const note = typeof current === "object" ? String(current?.note ?? "") : "";
        const presetBuiltin = `${ICON_SET_BUILTIN}:${item.slot}`;
        const presetMaterial = `${ICON_SET_MATERIAL_SYMBOLS}:${item.slot}`;
        const hasCustomOption = Boolean(spec) && spec !== presetBuiltin && spec !== presetMaterial;
        const badgeHtml = status && status !== "ok"
          ? `<span class="icon-slot-badge is-degraded" title="${escapeHtml(note || status)}">已降级</span>`
          : (spec ? '<span class="icon-slot-badge is-overridden">已覆盖</span>' : "");
        return `<div class="icon-override-row" data-icon-override-row="${escapeHtml(item.slot)}">
          <span class="icon-slot-preview" aria-hidden="true">${registry.render(item.slot, 16)}</span>
          <div class="icon-slot-meta">
            <span class="icon-slot-label">${escapeHtml(item.label)}</span>
            <code class="icon-slot-code">${escapeHtml(item.slot)}</code>
            ${badgeHtml}
          </div>
          <div class="icon-slot-controls">
            <select class="icon-slot-select" data-icon-slot-select="${escapeHtml(item.slot)}" aria-label="覆盖 ${escapeHtml(item.label)} 图标"${busy ? " disabled" : ""}>
              <option value=""${!spec ? " selected" : ""}>跟随图标集</option>
              <option value="${escapeHtml(presetBuiltin)}"${spec === presetBuiltin ? " selected" : ""}>固定：内置默认</option>
              <option value="${escapeHtml(presetMaterial)}"${spec === presetMaterial ? " selected" : ""}>固定：Material Symbols</option>
              ${hasCustomOption ? `<option value="${escapeHtml(spec)}" selected>自定义：${escapeHtml(spec)}</option>` : ""}
            </select>
            <input class="icon-slot-input" type="text" data-icon-slot-input="${escapeHtml(item.slot)}" value="${escapeHtml(spec)}" placeholder="custom:文件名 或 material-symbols:名" spellcheck="false" autocomplete="off" aria-label="${escapeHtml(item.label)} 图标覆盖规格"${busy ? " disabled" : ""}>
            ${spec ? `<button type="button" class="secondary icon-slot-reset" data-icon-slot-reset="${escapeHtml(item.slot)}" aria-label="恢复 ${escapeHtml(item.label)} 默认图标"${busy ? " disabled" : ""}>恢复</button>` : ""}
          </div>
        </div>`;
      }).join("");
      return `<div class="icon-override-group" data-icon-group="${escapeHtml(group.id)}">
        <div class="icon-override-group-head">
          <div class="icon-override-group-title">${escapeHtml(group.title)}</div>
          <div class="settings-row-desc">${escapeHtml(group.description)}</div>
        </div>
        <div class="icon-override-list">${rows}</div>
      </div>`;
    }).join("");
  }

  function render() {
    renderSetPicker();
    renderOverrideWorkbench();
    renderStatus();
  }

  async function applyRemote(nextSet, nextOverrides) {
    busy = true;
    lastError = "";
    render();
    try {
      let saved;
      if (typeof invoke === "function") {
        saved = await invoke("SetIconPreferences", nextSet, nextOverrides);
      } else {
        saved = { set: nextSet, overrides: nextOverrides };
      }
      registry.setPreferences(saved);
      hydrate();
      return { ok: true, preferences: registry.preferences() };
    } catch (error) {
      lastError = String(error?.message || error || "保存图标偏好失败");
      return { ok: false, error: lastError };
    } finally {
      busy = false;
      render();
    }
  }

  async function load() {
    lastError = "";
    try {
      if (typeof invoke === "function") {
        const remote = await invoke("IconPreferences");
        if (remote && typeof remote === "object") {
          registry.setPreferences(remote);
        }
      }
    } catch (error) {
      // 旧宿主没有 IconPreferences 桥方法时回落内置默认并出声，不静默。
      lastError = `读不到宿主图标偏好（已保持内置默认）：${error?.message || error}`;
    }
    hydrate();
    render();
    return registry.preferences();
  }

  async function selectSet(setId) {
    const current = registry.preferences();
    const overrides = buildOverridePayload(current.overrides, "", "");
    return applyRemote(setId, overrides);
  }

  async function setOverride(slot, spec) {
    const current = registry.preferences();
    const overrides = buildOverridePayload(current.overrides, slot, spec);
    return applyRemote(current.set || ICON_SET_BUILTIN, overrides);
  }

  function bindEvents() {
    if (bound) return;
    bound = true;
    if (setPicker) {
      setPicker.addEventListener("click", event => {
        const button = event.target?.closest?.("[data-icon-set]");
        if (!button || busy) return;
        const setId = button.dataset.iconSet;
        if (!setId || setId === registry.preferences().set) return;
        void selectSet(setId);
      });
    }
    if (overrideWorkbench) {
      overrideWorkbench.addEventListener("change", event => {
        const select = event.target?.closest?.("[data-icon-slot-select]");
        if (select && !busy) {
          void setOverride(select.dataset.iconSlotSelect, select.value);
          return;
        }
        const input = event.target?.closest?.("[data-icon-slot-input]");
        if (input && !busy) {
          void setOverride(input.dataset.iconSlotInput, input.value);
        }
      });
      overrideWorkbench.addEventListener("click", event => {
        const reset = event.target?.closest?.("[data-icon-slot-reset]");
        if (reset && !busy) {
          void setOverride(reset.dataset.iconSlotReset, "");
        }
      });
    }
  }

  bindEvents();

  return {
    load,
    render,
    selectSet,
    setOverride,
    statusText: currentStatusText
  };
}
