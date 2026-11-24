// 背景媒体与性能护栏模块：
// - 仅接受本地校验过的二进制 Blob（IndexedDB + 受控 objectURL）或同源 `assets/wallpapers/`；
// - 严禁 http(s):// 外链、javascript:、data:、SVG/script 注入与路径逃逸；
// - 切换/清除/销毁时必须 revokeObjectURL 防止内存泄漏；
// - 复用 motion.js 的唯一 prefersReducedMotion()，减弱动态效果时动图冻结首帧、视频暂停；
// - 监听 visibilitychange，窗口隐藏/最小化时暂停播放与动画层，杜绝后台吃 GPU。

import { prefersReducedMotion } from "./motion.js";

export const WALLPAPER_CONFIG_STORAGE_KEY = "seelex.wallpaper.config";
export const WALLPAPER_IDB_NAME = "seelex.wallpaper.db";
export const WALLPAPER_IDB_STORE = "wallpapers";
export const WALLPAPER_IDB_KEY = "active";

export const MAX_IMAGE_BYTES = 20 * 1024 * 1024;
export const MAX_VIDEO_BYTES = 25 * 1024 * 1024;

export const ALLOWED_IMAGE_MIMES = new Set([
  "image/png",
  "image/apng",
  "image/jpeg",
  "image/webp",
  "image/gif"
]);

export const ALLOWED_VIDEO_MIMES = new Set([
  "video/webm",
  "video/mp4"
]);

const BUILTIN_EXT_RE = /\.(png|apng|jpe?g|webp|gif|webm|mp4)$/i;
const SOURCE_TYPES = new Set(["none", "blob", "builtin"]);
export const SKIN_AMBIENT_PRESETS = new Set(["matcha-tiramisu"]);

// renderMatchaTiramisuFrame 在 2D Canvas 上绘制「抹茶提拉米苏」内置动态背景：
// 1) 左 → 右三阶基底：浅若竹奶绿 → 温润宇治抹茶绿 → 醇厚深抹茶绿（随流体场轻柔摆动）；
// 2) 马斯卡彭鲜奶油丝带：多频域扭曲流场模拟绵密奶油在抹茶液面缓缓舒展流淌；
// 3) 阳光水面波纹与动态光晕：交叉水波折射焦散亮纹 + 荡漾水波圈 + 暖阳呼吸散景光斑。
export function renderMatchaTiramisuFrame(ctx, width, height, timeSec = 0, mode = "light", scratch = null) {
  if (!ctx || !(width > 0) || !(height > 0)) return;
  const dark = mode === "dark";
  const t = Number.isFinite(timeSec) ? timeSec : 0;

  // 若运行环境支持像素缓冲（浏览器/WebView2 Canvas），用低分辨率流体焦散场平滑放大；
  // 离线测试替身无 createImageData 时走纯矢量渐变回退。
  const bufW = scratch?.width || 260;
  const bufH = scratch?.height || 150;
  if (typeof ctx.putImageData === "function" && (scratch?.imageData || typeof ctx.createImageData === "function")) {
    const imgData = scratch?.imageData || ctx.createImageData(bufW, bufH);
    const data = imgData.data;

    // 左 → 中 → 右 三阶基准色（浅绿 → 绿 → 深绿）
    const cLeft = dark ? [46, 84, 58] : [229, 245, 226];
    const cMid = dark ? [24, 54, 35] : [142, 198, 146];
    const cRight = dark ? [10, 24, 15] : [45, 105, 60];
    const cCream = dark ? [92, 146, 106] : [253, 250, 240];
    const cSun = dark ? [196, 246, 208] : [255, 253, 236];

    // 两枚缓慢游走的水波中心（模拟微风与阳光落点）
    const cx1 = 0.28 + 0.09 * Math.sin(t * 0.23);
    const cy1 = 0.38 + 0.10 * Math.cos(t * 0.19);
    const cx2 = 0.68 + 0.08 * Math.cos(t * 0.17);
    const cy2 = 0.62 + 0.09 * Math.sin(t * 0.21);

    let p = 0;
    for (let y = 0; y < bufH; y += 1) {
      const ny = y / (bufH - 1);
      const sy1 = Math.sin(ny * 4.1 + t * 0.38);
      const cyWave = Math.cos(ny * 3.5 - t * 0.29);
      for (let x = 0; x < bufW; x += 1) {
        const nx = x / (bufW - 1);

        // 1. 丝绸奶油流体域扭曲（Domain Warping）
        const wx = nx + 0.11 * sy1 + 0.06 * Math.cos((nx + ny) * 5.2 - t * 0.31);
        const wy = ny + 0.12 * Math.cos(nx * 3.7 - t * 0.34) + 0.06 * Math.sin((nx - ny) * 5.8 + t * 0.26);

        // 2. 左 → 右（浅绿 → 绿 → 深绿）平滑插值
        const gx = Math.min(1, Math.max(0, nx * 0.76 + wx * 0.24));
        let r, g, b;
        if (gx < 0.5) {
          const u = gx * 2;
          const su = u * u * (3 - 2 * u);
          r = cLeft[0] + (cMid[0] - cLeft[0]) * su;
          g = cLeft[1] + (cMid[1] - cLeft[1]) * su;
          b = cLeft[2] + (cMid[2] - cLeft[2]) * su;
        } else {
          const u = (gx - 0.5) * 2;
          const su = u * u * (3 - 2 * u);
          r = cMid[0] + (cRight[0] - cMid[0]) * su;
          g = cMid[1] + (cRight[1] - cMid[1]) * su;
          b = cMid[2] + (cRight[2] - cMid[2]) * su;
        }

        // 3. 马斯卡彭奶油丝带流淌（绵密柔滑的奶霜层）
        const flowPhase = wy * 5.2 + Math.sin(wx * 3.8 + t * 0.33) * 1.55 - t * 0.24 + cyWave * 0.4;
        const ribbonRaw = 0.5 + 0.5 * Math.sin(flowPhase);
        const creamStrength = Math.pow(ribbonRaw, 3.0) * (dark ? 0.24 : (0.46 - 0.20 * gx));
        r += (cCream[0] - r) * creamStrength;
        g += (cCream[1] - g) * creamStrength;
        b += (cCream[2] - b) * creamStrength;

        // 4. 阳光照到水面的交叉波纹焦散（Water Caustics & Expanding Ripples）
        const w1 = 0.5 + 0.5 * Math.sin(wx * 16.5 + wy * 7.2 - t * 1.18);
        const w2 = 0.5 + 0.5 * Math.sin(wx * 11.8 - wy * 14.2 + t * 0.94);
        const dx1 = (nx - cx1) * 1.65;
        const dy1 = ny - cy1;
        const d1 = Math.sqrt(dx1 * dx1 + dy1 * dy1);
        const ripple1 = Math.max(0, Math.sin(d1 * 28.0 - t * 1.75)) * Math.exp(-d1 * 2.8);

        const dx2 = (nx - cx2) * 1.65;
        const dy2 = ny - cy2;
        const d2 = Math.sqrt(dx2 * dx2 + dy2 * dy2);
        const ripple2 = Math.max(0, Math.sin(d2 * 24.0 - t * 1.45 + 1.2)) * Math.exp(-d2 * 3.0);

        const causticMesh = Math.pow(w1 * w2, 3.8);
        const rippleGlow = Math.pow(ripple1, 2.2) * 0.38 + Math.pow(ripple2, 2.2) * 0.30;
        const sunLight = Math.min(0.62, causticMesh * (dark ? 0.24 : 0.36) + rippleGlow * (dark ? 0.26 : 0.40));

        r += (cSun[0] - r) * sunLight;
        g += (cSun[1] - g) * sunLight;
        b += (cSun[2] - b) * sunLight;

        data[p] = r;
        data[p + 1] = g;
        data[p + 2] = b;
        data[p + 3] = 255;
        p += 4;
      }
    }

    if (scratch?.offscreen && scratch?.offscreenCtx) {
      scratch.offscreenCtx.putImageData(imgData, 0, 0);
      ctx.imageSmoothingEnabled = true;
      ctx.drawImage(scratch.offscreen, 0, 0, width, height);
    } else {
      ctx.putImageData(imgData, 0, 0);
    }
  } else if (typeof ctx.createLinearGradient === "function" && typeof ctx.fillRect === "function") {
    const grad = ctx.createLinearGradient(0, 0, width, 0);
    if (dark) {
      grad.addColorStop(0, "#2c5038");
      grad.addColorStop(0.5, "#183322");
      grad.addColorStop(1, "#0a170f");
    } else {
      grad.addColorStop(0, "#e4f4e2");
      grad.addColorStop(0.5, "#90c694");
      grad.addColorStop(1, "#306c3f");
    }
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, width, height);
  }

  // 5. 叠加柔和呼吸的阳光水面散景大光晕（Dappled Sunlight Bokeh Halos）
  if (typeof ctx.createRadialGradient === "function" && typeof ctx.fillRect === "function") {
    ctx.save?.();
    if ("globalCompositeOperation" in ctx) {
      ctx.globalCompositeOperation = "screen";
    }
    const halos = [
      {
        x: width * (0.26 + 0.08 * Math.sin(t * 0.27)),
        y: height * (0.34 + 0.09 * Math.cos(t * 0.22)),
        r: Math.max(width, height) * (0.30 + 0.03 * Math.sin(t * 0.65)),
        alpha: dark ? 0.16 : 0.30
      },
      {
        x: width * (0.58 + 0.09 * Math.cos(t * 0.20)),
        y: height * (0.56 + 0.08 * Math.sin(t * 0.25)),
        r: Math.max(width, height) * (0.26 + 0.03 * Math.cos(t * 0.58)),
        alpha: dark ? 0.13 : 0.24
      },
      {
        x: width * (0.82 + 0.05 * Math.sin(t * 0.31 + 1.4)),
        y: height * (0.28 + 0.07 * Math.cos(t * 0.24 + 0.8)),
        r: Math.max(width, height) * 0.22,
        alpha: dark ? 0.11 : 0.18
      }
    ];
    for (const h of halos) {
      const rg = ctx.createRadialGradient(h.x, h.y, 0, h.x, h.y, h.r);
      rg.addColorStop(0, dark ? `rgba(182, 240, 196, ${h.alpha})` : `rgba(255, 253, 235, ${h.alpha})`);
      rg.addColorStop(0.45, dark ? `rgba(110, 186, 132, ${h.alpha * 0.42})` : `rgba(232, 248, 218, ${h.alpha * 0.45})`);
      rg.addColorStop(1, "rgba(255, 255, 255, 0)");
      ctx.fillStyle = rg;
      ctx.fillRect(0, 0, width, height);
    }
    ctx.restore?.();
  }
}

export const DEFAULT_WALLPAPER_CONFIG = Object.freeze({
  enabled: false,
  blurPx: 0,
  scrimAlpha: 0.28,
  panelAlpha: 0.86,
  fit: "cover",
  sourceType: "none",
  assetPath: "",
  mimeType: "",
  animated: false,
  name: "",
  size: 0
});

function clampNumber(value, min, max, fallback) {
  const num = Number(value);
  if (!Number.isFinite(num)) return fallback;
  return Math.min(max, Math.max(min, num));
}

function roundTo(num, decimals = 3) {
  const factor = Math.pow(10, decimals);
  return Math.round(num * factor) / factor;
}

// sanitizeBuiltinWallpaperPath 只允许同源相对路径 `assets/wallpapers/<file>`，
// 拒绝外链、协议前缀、路径逃逸、query/hash 与 SVG。
export function sanitizeBuiltinWallpaperPath(raw) {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) return "";
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed)) return "";
  if (trimmed.includes("\\") || trimmed.includes("..") || /[?#]/.test(trimmed)) return "";
  const normalized = trimmed.startsWith("./") ? trimmed.slice(2) : trimmed;
  if (!normalized.startsWith("assets/wallpapers/")) return "";
  const rest = normalized.slice("assets/wallpapers/".length);
  if (!rest || rest.startsWith("/") || /[\u0000-\u001f]/.test(rest)) return "";
  if (!BUILTIN_EXT_RE.test(rest)) return "";
  return normalized;
}

// clampWallpaperConfig 归一化并钳位所有壁纸外观参数，保证对比度与安全边界。
export function clampWallpaperConfig(raw = {}) {
  const sourceType = SOURCE_TYPES.has(raw?.sourceType) ? raw.sourceType : "none";
  const assetPath = sourceType === "builtin" ? sanitizeBuiltinWallpaperPath(raw?.assetPath) : "";
  const effectiveSourceType = sourceType === "builtin" && !assetPath ? "none" : sourceType;

  return {
    enabled: Boolean(raw?.enabled) && effectiveSourceType !== "none",
    blurPx: roundTo(clampNumber(raw?.blurPx, 0, 24, DEFAULT_WALLPAPER_CONFIG.blurPx), 2),
    scrimAlpha: roundTo(clampNumber(raw?.scrimAlpha, 0, 0.85, DEFAULT_WALLPAPER_CONFIG.scrimAlpha), 3),
    panelAlpha: roundTo(clampNumber(raw?.panelAlpha, 0.45, 0.96, DEFAULT_WALLPAPER_CONFIG.panelAlpha), 3),
    fit: raw?.fit === "contain" ? "contain" : "cover",
    sourceType: effectiveSourceType,
    assetPath,
    mimeType: typeof raw?.mimeType === "string" ? raw.mimeType : "",
    animated: Boolean(raw?.animated),
    name: typeof raw?.name === "string" ? raw.name : "",
    size: Number.isFinite(Number(raw?.size)) && Number(raw.size) >= 0 ? Number(raw.size) : 0
  };
}

function hasAsciiAt(bytes, offset, text) {
  if (bytes.length < offset + text.length) return false;
  for (let i = 0; i < text.length; i += 1) {
    if (bytes[offset + i] !== text.charCodeAt(i)) return false;
  }
  return true;
}

function containsAscii(bytes, text) {
  const target = [];
  for (let i = 0; i < text.length; i += 1) target.push(text.charCodeAt(i));
  outer: for (let i = 0; i <= bytes.length - target.length; i += 1) {
    for (let j = 0; j < target.length; j += 1) {
      if (bytes[i + j] !== target[j]) continue outer;
    }
    return true;
  }
  return false;
}

function matchMagicBytes(bytes, mime) {
  if (mime === "image/png" || mime === "image/apng") {
    const sig = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
    return bytes.length >= sig.length && sig.every((b, idx) => bytes[idx] === b);
  }
  if (mime === "image/jpeg") {
    return bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff;
  }
  if (mime === "image/gif") {
    return hasAsciiAt(bytes, 0, "GIF87a") || hasAsciiAt(bytes, 0, "GIF89a");
  }
  if (mime === "image/webp") {
    return hasAsciiAt(bytes, 0, "RIFF") && hasAsciiAt(bytes, 8, "WEBP");
  }
  if (mime === "video/webm") {
    return bytes.length >= 4 && bytes[0] === 0x1a && bytes[1] === 0x45 && bytes[2] === 0xdf && bytes[3] === 0xa3;
  }
  if (mime === "video/mp4") {
    return hasAsciiAt(bytes, 4, "ftyp");
  }
  return false;
}

function detectAnimated(bytes, mime) {
  if (mime === "image/gif" || mime === "image/apng" || mime === "video/webm" || mime === "video/mp4") {
    return true;
  }
  if (mime === "image/png") return containsAscii(bytes, "acTL");
  if (mime === "image/webp") return containsAscii(bytes, "ANIM");
  return false;
}

// validateWallpaperBlob 校验本地媒体文件的 MIME、体积上限与魔数签名，只读取头部切片。
export async function validateWallpaperBlob(blob) {
  if (!blob || typeof blob.slice !== "function") {
    return { ok: false, error: "无效的文件对象，请选择本地图片或视频文件" };
  }
  const mime = String(blob.type || "").trim().toLowerCase();
  const isImage = ALLOWED_IMAGE_MIMES.has(mime);
  const isVideo = ALLOWED_VIDEO_MIMES.has(mime);
  if (!isImage && !isVideo) {
    return { ok: false, error: "不支持的媒体格式，仅支持 PNG/APNG、JPG、WebP、GIF 图片或 WebM/MP4 静音视频" };
  }
  const size = Number(blob.size);
  if (!Number.isFinite(size) || size <= 0) {
    return { ok: false, error: "文件内容为空，无法作为背景使用" };
  }
  if (isImage && size > MAX_IMAGE_BYTES) {
    return { ok: false, error: "图片体积超过 20 MB 上限，请选择更小的文件" };
  }
  if (isVideo && size > MAX_VIDEO_BYTES) {
    return { ok: false, error: "视频体积超过 25 MB 上限，请选择更小的文件" };
  }

  let bytes;
  try {
    const headerBuffer = await blob.slice(0, 4096).arrayBuffer();
    bytes = new Uint8Array(headerBuffer);
  } catch {
    return { ok: false, error: "读取文件头失败，无法校验文件完整性" };
  }

  if (!matchMagicBytes(bytes, mime)) {
    return { ok: false, error: "文件内容与声明格式不匹配，可能已损坏或存在安全风险" };
  }

  return {
    ok: true,
    kind: isVideo ? "video" : "image",
    mimeType: mime,
    animated: detectAnimated(bytes, mime),
    size
  };
}

// createIndexedDbBlobStore 封装浏览器 IndexedDB 持久化，无 IndexedDB 环境优雅退化。
export function createIndexedDbBlobStore(indexedDbApi = typeof indexedDB !== "undefined" ? indexedDB : null) {
  if (!indexedDbApi?.open) {
    return {
      async get() { return null; },
      async set() {},
      async clear() {}
    };
  }

  function openDb() {
    return new Promise((resolve, reject) => {
      const request = indexedDbApi.open(WALLPAPER_IDB_NAME, 1);
      request.onupgradeneeded = () => {
        const db = request.result;
        if (!db.objectStoreNames.contains(WALLPAPER_IDB_STORE)) {
          db.createObjectStore(WALLPAPER_IDB_STORE);
        }
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error || new Error("IndexedDB 打开失败"));
    });
  }

  async function withStore(mode, run) {
    const db = await openDb();
    try {
      return await new Promise((resolve, reject) => {
        const tx = db.transaction(WALLPAPER_IDB_STORE, mode);
        const store = tx.objectStore(WALLPAPER_IDB_STORE);
        const req = run(store);
        req.onsuccess = () => resolve(req.result ?? null);
        req.onerror = () => reject(req.error || new Error("IndexedDB 操作失败"));
      });
    } finally {
      db.close?.();
    }
  }

  return {
    get() { return withStore("readonly", store => store.get(WALLPAPER_IDB_KEY)).catch(() => null); },
    set(record) { return withStore("readwrite", store => store.put(record, WALLPAPER_IDB_KEY)); },
    clear() { return withStore("readwrite", store => store.delete(WALLPAPER_IDB_KEY)).catch(() => {}); }
  };
}

async function defaultFreezeAnimatedSource(src, doc) {
  if (!src || !doc?.createElement) return "";
  const ImageCtor = typeof Image === "function" ? Image : null;
  if (!ImageCtor) return "";

  return new Promise(resolve => {
    const img = new ImageCtor();
    img.onload = () => {
      try {
        const canvas = doc.createElement("canvas");
        const width = Math.max(1, img.naturalWidth || img.width || 1);
        const height = Math.max(1, img.naturalHeight || img.height || 1);
        canvas.width = width;
        canvas.height = height;
        const ctx = canvas.getContext?.("2d");
        if (!ctx) {
          resolve("");
          return;
        }
        ctx.drawImage(img, 0, 0, width, height);
        resolve(typeof canvas.toDataURL === "function" ? canvas.toDataURL("image/png") : "");
      } catch {
        resolve("");
      }
    };
    img.onerror = () => resolve("");
    img.src = src;
  });
}

// createWallpaperController 创建背景媒体状态机（支持注入 document/storage/blobStore/urlApi 离线单测）。
export function createWallpaperController({
  document: doc = typeof document !== "undefined" ? document : null,
  storage = typeof localStorage !== "undefined" ? localStorage : null,
  blobStore = createIndexedDbBlobStore(),
  urlApi = typeof URL !== "undefined" ? URL : null,
  freezeAnimatedSource = null,
  onChange = null
} = {}) {
  let config = clampWallpaperConfig(readConfig());
  let objectUrl = "";
  let activeUrl = "";
  let frozenUrl = "";
  let mediaElement = null;
  let ambientCanvas = null;
  let ambientSkin = "";
  let ambientMode = "light";
  let ambientRafId = 0;
  let ambientScratch = null;
  let ambientLastDrawMs = 0;
  let lastError = "";
  let destroyed = false;

  const raf = typeof requestAnimationFrame === "function" ? requestAnimationFrame : null;
  const caf = typeof cancelAnimationFrame === "function" ? cancelAnimationFrame : null;
  const nowMs = () => (typeof performance !== "undefined" && typeof performance.now === "function" ? performance.now() : Date.now());

  function readConfig() {
    try {
      const raw = storage?.getItem?.(WALLPAPER_CONFIG_STORAGE_KEY);
      return raw ? JSON.parse(raw) : DEFAULT_WALLPAPER_CONFIG;
    } catch {
      return DEFAULT_WALLPAPER_CONFIG;
    }
  }

  function writeConfig(next) {
    try {
      storage?.setItem?.(WALLPAPER_CONFIG_STORAGE_KEY, JSON.stringify(next));
    } catch {
      /* 隐私模式或配额异常：状态仍生效，不阻断当前会话 */
    }
  }

  function revokeCurrentObjectUrl() {
    if (objectUrl && typeof urlApi?.revokeObjectURL === "function") {
      try {
        urlApi.revokeObjectURL(objectUrl);
      } catch {
        /* 忽略释放异常 */
      }
    }
    objectUrl = "";
  }

  function isVideo() {
    return config.mimeType.startsWith("video/") || /\.(webm|mp4)$/i.test(config.assetPath);
  }

  function isDocumentHidden() {
    return Boolean(doc?.hidden || doc?.visibilityState === "hidden");
  }

  function hasActiveWallpaper() {
    return Boolean(config.enabled && config.sourceType !== "none" && activeUrl);
  }

  function hasAmbientPreset() {
    return !hasActiveWallpaper() && SKIN_AMBIENT_PRESETS.has(ambientSkin);
  }

  function stopAmbientLoop() {
    if (ambientRafId && caf) {
      caf(ambientRafId);
    }
    ambientRafId = 0;
  }

  function ensureAmbientScratch() {
    if (ambientScratch) return ambientScratch;
    const width = 260;
    const height = 150;
    const offscreen = doc?.createElement ? doc.createElement("canvas") : null;
    if (offscreen) {
      offscreen.width = width;
      offscreen.height = height;
    }
    const offscreenCtx = offscreen?.getContext?.("2d") || null;
    const imageData = typeof offscreenCtx?.createImageData === "function"
      ? offscreenCtx.createImageData(width, height)
      : null;
    ambientScratch = { width, height, offscreen, offscreenCtx, imageData };
    return ambientScratch;
  }

  function drawAmbientOnce(timestampMs) {
    if (!ambientCanvas || !hasAmbientPreset()) return;
    const ctx = ambientCanvas.getContext?.("2d");
    if (!ctx) return;
    const targetW = 520;
    const targetH = 300;
    if (ambientCanvas.width !== targetW) ambientCanvas.width = targetW;
    if (ambientCanvas.height !== targetH) ambientCanvas.height = targetH;
    renderMatchaTiramisuFrame(ctx, targetW, targetH, timestampMs / 1000, ambientMode, ensureAmbientScratch());
  }

  function syncAmbientLoop() {
    stopAmbientLoop();
    if (!ambientCanvas || !hasAmbientPreset()) return;
    const reduced = prefersReducedMotion();
    const hidden = isDocumentHidden();
    if (ambientCanvas.dataset) {
      ambientCanvas.dataset.wallpaperPaused = hidden || reduced ? "true" : "false";
    }
    if (hidden) return;
    drawAmbientOnce(reduced ? 0 : nowMs());
    if (reduced || !raf) return;

    const tick = ts => {
      if (destroyed || !hasAmbientPreset() || isDocumentHidden() || prefersReducedMotion()) {
        ambientRafId = 0;
        return;
      }
      if (ts - ambientLastDrawMs >= 32) {
        ambientLastDrawMs = ts;
        drawAmbientOnce(ts);
      }
      ambientRafId = raf(tick);
    };
    ambientRafId = raf(tick);
  }

  function syncMediaElement() {
    if (!mediaElement) return;
    const active = hasActiveWallpaper();
    const reduced = prefersReducedMotion();
    const hidden = isDocumentHidden();
    const paused = !active || hidden || (isVideo() && reduced);

    if (active && mediaElement.getAttribute?.("src") !== activeUrl && mediaElement.src !== activeUrl) {
      mediaElement.setAttribute?.("src", activeUrl);
      mediaElement.src = activeUrl;
    } else if (!active) {
      mediaElement.removeAttribute?.("src");
      mediaElement.src = "";
    }

    if (isVideo()) {
      mediaElement.muted = true;
      mediaElement.loop = true;
      mediaElement.playsInline = true;
      if (paused) {
        mediaElement.pause?.();
      } else {
        mediaElement.play?.()?.catch?.(() => {});
      }
    }
    if (mediaElement.dataset) {
      mediaElement.dataset.wallpaperPaused = paused ? "true" : "false";
    }
  }

  function syncDom() {
    const root = doc?.documentElement;
    if (root) {
      const userActive = hasActiveWallpaper();
      const ambientActive = hasAmbientPreset();
      const stageActive = userActive || ambientActive;
      const hidden = isDocumentHidden();
      root.dataset.hasWallpaper = stageActive ? "true" : "false";
      root.dataset.wallpaperPreset = ambientActive ? ambientSkin : "";
      root.dataset.wallpaperPaused = !stageActive || hidden ? "true" : "false";
      if (ambientActive) {
        // 皮肤自带流光水波背景：保持清透波纹清晰度与奶油半透前景融合
        root.style?.setProperty?.("--wallpaper-blur", "0px");
        root.style?.setProperty?.("--wallpaper-scrim-alpha", ambientMode === "dark" ? "0.10" : "0.06");
        root.style?.setProperty?.("--wallpaper-panel-alpha", ambientMode === "dark" ? "0.62" : "0.56");
        root.style?.setProperty?.("--wallpaper-fit", "cover");
      } else {
        root.style?.setProperty?.("--wallpaper-blur", `${config.blurPx}px`);
        root.style?.setProperty?.("--wallpaper-scrim-alpha", String(config.scrimAlpha));
        root.style?.setProperty?.("--wallpaper-panel-alpha", String(config.panelAlpha));
        root.style?.setProperty?.("--wallpaper-fit", config.fit);
      }
    }
    syncMediaElement();
    syncAmbientLoop();
  }

  function emit() {
    if (typeof onChange === "function") {
      try {
        onChange(getState());
      } catch {
        /* 订阅方异常不影响状态机 */
      }
    }
  }

  async function resolveDisplayUrl(rawUrl, animated, video) {
    frozenUrl = "";
    if (!rawUrl || video || !animated || !prefersReducedMotion()) {
      return rawUrl;
    }
    const freezer = typeof freezeAnimatedSource === "function"
      ? freezeAnimatedSource
      : src => defaultFreezeAnimatedSource(src, doc);
    const still = await freezer(rawUrl, doc);
    if (still) {
      frozenUrl = still;
      return still;
    }
    return rawUrl;
  }

  function onVisibilityChange() {
    if (destroyed) return;
    syncDom();
    emit();
  }

  doc?.addEventListener?.("visibilitychange", onVisibilityChange);
  if (config.sourceType === "builtin" && config.assetPath) {
    activeUrl = config.assetPath;
  }
  syncDom();

  function getState() {
    const active = hasActiveWallpaper();
    const ambient = hasAmbientPreset();
    const reduced = prefersReducedMotion();
    return {
      config: { ...config },
      activeUrl: active ? activeUrl : "",
      hasWallpaper: active,
      hasStage: active || ambient,
      ambientPreset: ambient ? ambientSkin : "",
      paused: (!active && !ambient) || isDocumentHidden() || (active && isVideo() && reduced) || (ambient && reduced),
      reducedMotion: reduced,
      reducedMotionFrozen: Boolean(frozenUrl) || (ambient && reduced),
      error: lastError
    };
  }

  async function setBlobWallpaper(blob, meta = {}) {
    lastError = "";
    const validation = await validateWallpaperBlob(blob);
    if (!validation.ok) {
      lastError = validation.error;
      emit();
      return { ok: false, error: validation.error };
    }
    if (typeof urlApi?.createObjectURL !== "function") {
      const error = "当前运行环境不支持本地对象 URL";
      lastError = error;
      emit();
      return { ok: false, error };
    }

    const name = typeof meta.name === "string" ? meta.name : (typeof blob.name === "string" ? blob.name : "");
    await blobStore?.set?.({
      blob,
      mimeType: validation.mimeType,
      animated: validation.animated,
      name,
      size: validation.size,
      updatedAt: Date.now()
    });

    revokeCurrentObjectUrl();
    objectUrl = urlApi.createObjectURL(blob);
    config = clampWallpaperConfig({
      ...config,
      enabled: true,
      sourceType: "blob",
      assetPath: "",
      mimeType: validation.mimeType,
      animated: validation.animated,
      name,
      size: validation.size
    });
    activeUrl = await resolveDisplayUrl(objectUrl, validation.animated, validation.kind === "video");
    writeConfig(config);
    syncDom();
    emit();
    return { ok: true, state: getState() };
  }

  async function setBuiltinWallpaper(rawPath, meta = {}) {
    lastError = "";
    const safePath = sanitizeBuiltinWallpaperPath(rawPath);
    if (!safePath) {
      const error = "仅支持内置 assets/wallpapers/ 同源资源，禁止外部链接或非法路径";
      lastError = error;
      emit();
      return { ok: false, error };
    }

    revokeCurrentObjectUrl();
    await blobStore?.clear?.();

    const lower = safePath.toLowerCase();
    const animated = Boolean(meta.animated) || /\.(gif|apng|webm|mp4)$/i.test(lower);
    const video = /\.(webm|mp4)$/i.test(lower);
    const mimeType = typeof meta.mimeType === "string" ? meta.mimeType : "";

    config = clampWallpaperConfig({
      ...config,
      enabled: true,
      sourceType: "builtin",
      assetPath: safePath,
      mimeType,
      animated,
      name: typeof meta.name === "string" ? meta.name : safePath.split("/").pop() || "",
      size: 0
    });
    activeUrl = await resolveDisplayUrl(safePath, animated, video);
    writeConfig(config);
    syncDom();
    emit();
    return { ok: true, state: getState() };
  }

  async function restore() {
    lastError = "";
    if (config.sourceType === "builtin" && config.assetPath) {
      const video = /\.(webm|mp4)$/i.test(config.assetPath);
      activeUrl = await resolveDisplayUrl(config.assetPath, config.animated, video);
      syncDom();
      emit();
      return getState();
    }
    if (config.sourceType === "blob") {
      const record = await blobStore?.get?.();
      if (!record?.blob) {
        config = clampWallpaperConfig({ ...config, enabled: false, sourceType: "none", mimeType: "", animated: false, name: "", size: 0 });
        activeUrl = "";
        writeConfig(config);
        syncDom();
        emit();
        return getState();
      }
      const validation = await validateWallpaperBlob(record.blob);
      if (!validation.ok) {
        revokeCurrentObjectUrl();
        await blobStore?.clear?.();
        config = clampWallpaperConfig({ ...config, enabled: false, sourceType: "none", mimeType: "", animated: false, name: "", size: 0 });
        activeUrl = "";
        lastError = validation.error;
        writeConfig(config);
        syncDom();
        emit();
        return getState();
      }
      if (typeof urlApi?.createObjectURL === "function") {
        revokeCurrentObjectUrl();
        objectUrl = urlApi.createObjectURL(record.blob);
        activeUrl = await resolveDisplayUrl(objectUrl, validation.animated, validation.kind === "video");
      }
    }
    syncDom();
    emit();
    return getState();
  }

  function setEnabled(enabled) {
    config = clampWallpaperConfig({ ...config, enabled: Boolean(enabled) });
    writeConfig(config);
    syncDom();
    emit();
    return getState();
  }

  function updateConfig(patch = {}) {
    config = clampWallpaperConfig({
      ...config,
      enabled: patch.enabled !== undefined ? patch.enabled : config.enabled,
      blurPx: patch.blurPx !== undefined ? patch.blurPx : config.blurPx,
      scrimAlpha: patch.scrimAlpha !== undefined ? patch.scrimAlpha : config.scrimAlpha,
      panelAlpha: patch.panelAlpha !== undefined ? patch.panelAlpha : config.panelAlpha,
      fit: patch.fit !== undefined ? patch.fit : config.fit
    });
    writeConfig(config);
    syncDom();
    emit();
    return getState();
  }

  async function clearWallpaper() {
    lastError = "";
    revokeCurrentObjectUrl();
    activeUrl = "";
    frozenUrl = "";
    await blobStore?.clear?.();
    config = clampWallpaperConfig({
      ...config,
      enabled: false,
      sourceType: "none",
      assetPath: "",
      mimeType: "",
      animated: false,
      name: "",
      size: 0
    });
    writeConfig(config);
    syncDom();
    emit();
    return getState();
  }

  function attachMediaElement(element) {
    mediaElement = element || null;
    syncMediaElement();
  }

  function attachAmbientCanvas(canvas) {
    ambientCanvas = canvas || null;
    syncAmbientLoop();
  }

  function setAmbientSkin(skinId, mode = "light") {
    const nextSkin = String(skinId || "").trim().toLowerCase();
    const nextMode = mode === "dark" ? "dark" : "light";
    if (ambientSkin === nextSkin && ambientMode === nextMode) return getState();
    ambientSkin = nextSkin;
    ambientMode = nextMode;
    syncDom();
    emit();
    return getState();
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    stopAmbientLoop();
    doc?.removeEventListener?.("visibilitychange", onVisibilityChange);
    revokeCurrentObjectUrl();
    mediaElement = null;
    ambientCanvas = null;
    ambientScratch = null;
  }

  return {
    restore,
    setBlobWallpaper,
    setBuiltinWallpaper,
    setEnabled,
    updateConfig,
    clearWallpaper,
    attachMediaElement,
    attachAmbientCanvas,
    setAmbientSkin,
    getState,
    destroy
  };
}
