// mode-keymap.js —— 双形态快捷键的**唯一分发器**（v30 M4/D13，S20）。
//
// 设计事实源：docs/arch/dots-v2-session-centric-im.md §2.5.2 快捷键路由切分表。
// 判据只有一份：按 workspaceMode（"dots" IM 形态 / "agent" 工程形态）路由同一批
// 物理按键到不同的动作；表内没有的按键返回 null（放行给默认行为）。
// app.js 的全局 keydown 只消费这里产出的动作，不再自己 if-mode——跨态串扰
// （dots 页弹终端、工程页弹 @点名）由本文件的表钉死。

export const MODE_DOTS = "dots";
export const MODE_AGENT = "agent";

// 快捷键动作词表（封闭）。
export const KEYMAP_ACTIONS = {
  terminal: "terminal",                 // 工程页：展开/收起右栏终端
  commandPalette: "command-palette",    // 工程页：工程命令面板
  chatJump: "chat-jump",                // Dots 页：IM 快速跳转框（搜窗口/群/Dot）
  optimizerCard: "optimizer-card",      // 双形态：可编辑对比预览优化卡
  modeToggle: "mode-toggle",            // 双形态：Dots ↔ Agent 显式切换
  quoteReply: "quote-reply",            // Dots 页：引用最近/高亮消息挂引用条
  blocked: "blocked"                    // Dots 页：物理拦截（绝不下发任何动作）
};

// escDismissChain 是 Esc 的关闭优先级链（按形态分化；调用方按序试到第一个命中的）。
export function escDismissChain(mode) {
  if (mode === MODE_DOTS) {
    return ["mention-popover", "prompt-optimizer-card", "quote-bar"];
  }
  return ["file-ref-popover", "command-palette", "prompt-optimizer-card", "file-unsaved-hint"];
}

// mentionTriggerFor 是 `@` 触发器的形态判据（composer 输入逻辑消费）：
// dots 页只弹群成员/Dot 点名（MentionRef），工程页只弹工作区文件路径补全
// （FileReference）——严禁跨态串扰（S20 的 @ 判据）。
export function mentionTriggerFor(mode) {
  return mode === MODE_DOTS ? "mentions" : "files";
}

// isModeKey 提取一次 keydown 的归一化指纹（mod = Ctrl；shift/alt 独立布尔）。
function isModeKey(event) {
  return {
    key: typeof event?.key === "string" ? event.key.toLowerCase() : "",
    mod: Boolean(event?.ctrlKey || event?.metaKey),
    shift: Boolean(event?.shiftKey),
    alt: Boolean(event?.altKey)
  };
}

// routeShortcut 是切分表的唯一实现：输入一次 keydown + 当前形态，输出动作或 null。
//   Ctrl+`            dots=blocked（绝不弹终端）      agent=terminal
//   Ctrl+K            dots=chat-jump                 agent=command-palette
//   Ctrl+Shift+P      双形态=optimizer-card
//   Ctrl+Shift+M      双形态=mode-toggle
//   Ctrl+Shift+R      dots=quote-reply               agent=null（工程页无引用条）
export function routeShortcut(event, mode) {
  const key = isModeKey(event);
  if (!key.mod) return null;
  switch (key.key) {
    case "`":
      return mode === MODE_DOTS ? { action: KEYMAP_ACTIONS.blocked } : { action: KEYMAP_ACTIONS.terminal };
    case "k":
      return mode === MODE_DOTS ? { action: KEYMAP_ACTIONS.chatJump } : { action: KEYMAP_ACTIONS.commandPalette };
    case "p":
      return key.shift ? { action: KEYMAP_ACTIONS.optimizerCard } : null;
    case "m":
      return key.shift ? { action: KEYMAP_ACTIONS.modeToggle } : null;
    case "r":
      if (!key.shift) return null;
      return mode === MODE_DOTS ? { action: KEYMAP_ACTIONS.quoteReply } : null;
    default:
      return null;
  }
}
