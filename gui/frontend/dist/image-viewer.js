// image-viewer.js —— 在应用内查看一张图片（**不依赖主机文件路径**）。
//
// 存在理由（2026-12-04 现场）：
//   用户粘贴截图后点缩略图，得到的是
//     「打开图片失败：split 形态下这一格没有来源：媒体原图路径（MediaFilePath）
//       ｜port.ComposerMedia 未接线 —— 主机绝对路径不下发；请用 media.read 读回字节」
//   也就是说：**唯一**的看图路径要求渲染层拿到主机绝对路径，而 split 形态刻意
//   不下发这个路径。剪贴板截图更是压根没有磁盘路径。
//
// 判据（本模块唯一实现）：
//   · 图片的**可查看性**只依赖"渲染层手里有没有可显示的字节引用"；
//   · 输入框里的附件持有一个 Blob objectURL（粘贴那一刻就在本进程内存里）；
//   · 对话区里的随行图片持有 media.read 读回的 data URL（message-images.js 注水）；
//   · 两者都能直接交给 <img>，因此查看原图**不需要**任何路径，也不需要写盘。
//
// 它刻意不接管"用系统默认查看器打开"：那一条仍然走宿主的 OpenComposerImage，
// 宿主支持时作为次要动作保留；不支持（split 形态不下发路径）时**如实说明**，
// 不把"打不开"说成"已打开"。
//
// 无外部依赖：DOM 结构用 index.html 已有的 .modal / .modal-card 外观（不新增
// 一套弹窗皮肤），尺寸走内联样式，避免再往 styles.css 里加一套会漂移的规则。

const VIEWER_ATTR = "data-image-viewer";

let active = null;

// openImageViewer 打开一张图；返回关闭函数（重复调用会先关掉上一张）。
//
// options:
//   src       必填，已经在内存里的可显示地址（blob: 或 data:）
//   name      展示名（标题与 aria-label）
//   alt       图片替代文本（默认用 name）
//   onOpenExternal  可选，宿主支持"系统默认查看器"时的次要动作；返回 Promise，
//                   失败原样把错误交给调用方展示（不吞）
export function openImageViewer({ src, name = "图片", alt = "", onOpenExternal, onExternalError } = {}) {
  const doc = globalThis.document;
  if (!doc || typeof doc.createElement !== "function") return () => {};
  const url = String(src || "");
  if (url === "") return () => {};
  closeImageViewer();
  const previousFocus = doc.activeElement;
  const overlay = doc.createElement("div");
  overlay.className = "modal";
  overlay.setAttribute("role", "dialog");
  overlay.setAttribute("aria-modal", "true");
  overlay.setAttribute("aria-label", `查看图片 ${name}`);
  overlay.setAttribute(VIEWER_ATTR, "open");

  const card = doc.createElement("div");
  card.className = "modal-card";

  const header = doc.createElement("header");
  header.className = "modal-header";
  const title = doc.createElement("h2");
  title.textContent = String(name);
  const close = doc.createElement("button");
  close.className = "icon-button";
  close.type = "button";
  close.textContent = "×";
  close.setAttribute("aria-label", "关闭");
  close.setAttribute("data-image-viewer-close", "");
  header.append(title, close);

  const image = doc.createElement("img");
  image.src = url;
  image.alt = String(alt || name);
  image.draggable = false;
  // 尺寸走内联样式（令牌仍是 CSS 变量）：不新增弹窗皮肤规则，也就不会与
  // style-baseline / shape-spacing 那几条闸漂移。
  image.style.display = "block";
  image.style.margin = "0 auto";
  image.style.maxWidth = "100%";
  image.style.maxHeight = "70vh";
  image.style.objectFit = "contain";
  image.style.borderRadius = "var(--r-md)";
  image.style.background = "var(--surface-2)";

  const footer = doc.createElement("footer");
  footer.style.display = "flex";
  footer.style.gap = "8px";
  footer.style.justifyContent = "flex-end";
  footer.style.marginTop = "14px";

  if (typeof onOpenExternal === "function") {
    const external = doc.createElement("button");
    external.className = "message-action";
    external.type = "button";
    external.textContent = "用系统查看器打开";
    external.setAttribute("data-image-viewer-external", "");
    external.addEventListener("click", async () => {
      try {
        await onOpenExternal();
      } catch (error) {
        // 宿主不支持（例如 split 形态不下发主机路径）时把原话交回调用方展示：
        // 不在弹窗里假装成功，也不静默。
        onExternalError?.(error);
      }
    });
    footer.append(external);
  }
  const done = doc.createElement("button");
  done.className = "message-action";
  done.type = "button";
  done.textContent = "关闭";
  done.setAttribute("data-image-viewer-close", "");
  footer.append(done);
  card.append(header, image, footer);
  overlay.append(card);

  // 点遮罩关闭，点卡片内部不关（与既有弹窗手势一致）。
  overlay.addEventListener("click", event => {
    if (event.target === overlay) closeImageViewer();
    else if (event.target?.closest?.("[data-image-viewer-close]")) closeImageViewer();
  });
  const onKey = event => {
    if (event.key === "Escape") closeImageViewer();
  };
  doc.addEventListener?.("keydown", onKey);

  doc.body?.appendChild(overlay);
  try { close.focus?.(); } catch { /* 焦点失败不影响查看 */ }
  active = {
    overlay,
    close() {
      doc.removeEventListener?.("keydown", onKey);
      overlay.remove?.();
      try { previousFocus?.focus?.(); } catch { /* 原焦点已不在文档里 */ }
    }
  };
  return () => closeImageViewer();
}

// closeImageViewer 幂等关闭（没有打开时什么都不做）。
export function closeImageViewer() {
  const current = active;
  active = null;
  if (current) current.close();
}

// imageViewerOpen 供诊断/测试判定当前是否有查看器在场。
export function imageViewerOpen() {
  return active !== null;
}
