import assert from "node:assert/strict";
import test from "node:test";

import {
  DEFAULT_WALLPAPER_CONFIG,
  MAX_IMAGE_BYTES,
  MAX_VIDEO_BYTES,
  WALLPAPER_CONFIG_STORAGE_KEY,
  clampWallpaperConfig,
  createWallpaperController,
  sanitizeBuiltinWallpaperPath,
  validateWallpaperBlob
} from "./wallpaper.js";

function makeBytes(prefix, totalLength = 32) {
  const buf = new Uint8Array(Math.max(totalLength, prefix.length));
  buf.set(prefix, 0);
  return buf;
}

function makeFakeBlob(bytes, type, sizeOverride) {
  const data = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  return {
    type,
    size: sizeOverride ?? data.byteLength,
    slice(start = 0, end = data.byteLength) {
      const sliced = data.slice(start, end);
      return {
        async arrayBuffer() {
          return sliced.buffer.slice(sliced.byteOffset, sliced.byteOffset + sliced.byteLength);
        }
      };
    }
  };
}

function makeMemoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: key => (map.has(key) ? map.get(key) : null),
    setItem: (key, value) => map.set(key, String(value)),
    removeItem: key => map.delete(key)
  };
}

function makeMemoryBlobStore() {
  let saved = null;
  return {
    async get() { return saved; },
    async set(record) { saved = record; },
    async clear() { saved = null; }
  };
}

function makeFakeDom({ hidden = false } = {}) {
  const cssVars = new Map();
  const listeners = new Map();
  const dataset = {};
  const createdElements = [];

  const documentElement = {
    dataset,
    style: {
      setProperty(name, value) { cssVars.set(name, value); },
      getPropertyValue(name) { return cssVars.get(name) || ""; },
      removeProperty(name) { cssVars.delete(name); }
    }
  };

  function makeElement(tagName) {
    const el = {
      tagName: tagName.toUpperCase(),
      dataset: {},
      style: {
        _props: new Map(),
        setProperty(k, v) { this._props.set(k, v); },
        getPropertyValue(k) { return this._props.get(k) || ""; }
      },
      attributes: new Map(),
      setAttribute(k, v) { this.attributes.set(k, String(v)); },
      getAttribute(k) { return this.attributes.get(k) ?? null; },
      children: [],
      appendChild(child) { this.children.push(child); return child; },
      remove() {},
      pauseCalls: 0,
      playCalls: 0,
      paused: false,
      pause() { this.pauseCalls += 1; this.paused = true; },
      play() { this.playCalls += 1; this.paused = false; return Promise.resolve(); },
      drawImageCalls: 0,
      getContext(kind) {
        if (kind !== "2d") return null;
        return {
          drawImage: () => { el.drawImageCalls += 1; }
        };
      },
      toDataURL: () => "data:image/png;base64,FAKEFRAME"
    };
    createdElements.push(el);
    return el;
  }

  const doc = {
    hidden,
    visibilityState: hidden ? "hidden" : "visible",
    documentElement,
    createElement: makeElement,
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchVisibility(nextHidden) {
      doc.hidden = nextHidden;
      doc.visibilityState = nextHidden ? "hidden" : "visible";
      for (const fn of listeners.get("visibilitychange") || []) {
        fn({ type: "visibilitychange" });
      }
    }
  };

  return { doc, cssVars, dataset, createdElements };
}

function withMatchMedia(matches, fn) {
  const prevWindow = globalThis.window;
  globalThis.window = {
    matchMedia: query => ({
      matches: query === "(prefers-reduced-motion: reduce)" ? matches : false
    })
  };
  return Promise.resolve()
    .then(fn)
    .finally(() => {
      if (prevWindow === undefined) delete globalThis.window;
      else globalThis.window = prevWindow;
    });
}

// ── 1. 安全边界：外链、SVG/Script、非法 MIME、魔数不匹配、超限体积 ──

test("安全边界：拒绝 https:// 外链、javascript:、SVG 与路径逃逸", () => {
  assert.equal(sanitizeBuiltinWallpaperPath("https://evil.example/bg.png"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("http://evil.example/bg.png"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("javascript:alert(1)"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("data:image/svg+xml,<svg onload=alert(1)>"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("assets/wallpapers/evil.svg"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("assets/wallpapers/../secret.png"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("assets/wallpapers/bg.png?token=1"), "");
  assert.equal(sanitizeBuiltinWallpaperPath("assets/wallpapers/bg.png#hash"), "");

  assert.equal(sanitizeBuiltinWallpaperPath("assets/wallpapers/desk-grain.webp"), "assets/wallpapers/desk-grain.webp");
  assert.equal(sanitizeBuiltinWallpaperPath("./assets/wallpapers/paper.png"), "assets/wallpapers/paper.png");
});

test("安全边界：拒绝非法 MIME、魔数不匹配与超限体积", async () => {
  const svgBlob = makeFakeBlob(new TextEncoder().encode("<svg></svg>"), "image/svg+xml");
  const svgRes = await validateWallpaperBlob(svgBlob);
  assert.equal(svgRes.ok, false);
  assert.match(svgRes.error, /不支持|格式/);

  // 伪装成 PNG 的文本/脚本
  const fakePng = makeFakeBlob(new TextEncoder().encode("<script>alert(1)</script>"), "image/png");
  const fakeRes = await validateWallpaperBlob(fakePng);
  assert.equal(fakeRes.ok, false);
  assert.match(fakeRes.error, /校验|损坏|不匹配/);

  // 超过 20MB 的图片
  const pngHeader = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
  const hugeImg = makeFakeBlob(makeBytes(pngHeader), "image/png", MAX_IMAGE_BYTES + 1);
  const hugeImgRes = await validateWallpaperBlob(hugeImg);
  assert.equal(hugeImgRes.ok, false);
  assert.match(hugeImgRes.error, /20\s*MB|体积|上限/);

  // 超过 25MB 的视频
  const webmHeader = [0x1a, 0x45, 0xdf, 0xa3];
  const hugeVid = makeFakeBlob(makeBytes(webmHeader), "video/webm", MAX_VIDEO_BYTES + 1);
  const hugeVidRes = await validateWallpaperBlob(hugeVid);
  assert.equal(hugeVidRes.ok, false);
  assert.match(hugeVidRes.error, /25\s*MB|体积|上限/);

  // 合法 GIF89a
  const gifBytes = makeBytes([0x47, 0x49, 0x46, 0x38, 0x39, 0x61]);
  const validGif = makeFakeBlob(gifBytes, "image/gif");
  const gifRes = await validateWallpaperBlob(validGif);
  assert.equal(gifRes.ok, true);
  assert.equal(gifRes.kind, "image");
  assert.equal(gifRes.animated, true);
});

// ── 2. 内存泄漏防护：切换与清除壁纸时必须 revokeObjectURL ──

test("生命周期：切换壁纸与清除壁纸时旧 objectURL 必须被 revoke", async () => {
  const { doc } = makeFakeDom();
  const storage = makeMemoryStorage();
  const blobStore = makeMemoryBlobStore();
  let seq = 0;
  const created = [];
  const revoked = [];
  const urlApi = {
    createObjectURL: () => {
      const u = `blob:seelex/${++seq}`;
      created.push(u);
      return u;
    },
    revokeObjectURL: u => revoked.push(u)
  };

  const controller = createWallpaperController({
    document: doc,
    storage,
    blobStore,
    urlApi
  });

  const pngBlob1 = makeFakeBlob(makeBytes([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), "image/png");
  const pngBlob2 = makeFakeBlob(makeBytes([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), "image/png");

  await withMatchMedia(false, async () => {
    const r1 = await controller.setBlobWallpaper(pngBlob1, { name: "bg1.png" });
    assert.equal(r1.ok, true);
    assert.deepEqual(created, ["blob:seelex/1"]);
    assert.deepEqual(revoked, []);

    const r2 = await controller.setBlobWallpaper(pngBlob2, { name: "bg2.png" });
    assert.equal(r2.ok, true);
    assert.deepEqual(created, ["blob:seelex/1", "blob:seelex/2"]);
    assert.deepEqual(revoked, ["blob:seelex/1"]);

    await controller.clearWallpaper();
    assert.deepEqual(revoked, ["blob:seelex/1", "blob:seelex/2"]);
  });
  controller.destroy();
});

// ── 3. 无障碍与后台零空转：prefersReducedMotion + visibilitychange ──

test("无障碍：prefersReducedMotion 为真时动图走离屏 canvas 静帧分支，视频调用 pause()", async () => {
  const { doc } = makeFakeDom();
  const storage = makeMemoryStorage();
  const blobStore = makeMemoryBlobStore();
  let seq = 0;
  const urlApi = {
    createObjectURL: () => `blob:seelex/${++seq}`,
    revokeObjectURL: () => {}
  };

  let freezeCalls = 0;
  const controller = createWallpaperController({
    document: doc,
    storage,
    blobStore,
    urlApi,
    freezeAnimatedSource: async src => {
      freezeCalls += 1;
      return `data:image/png;base64,FROZEN:${src}`;
    }
  });

  const gifBlob = makeFakeBlob(makeBytes([0x47, 0x49, 0x46, 0x38, 0x39, 0x61]), "image/gif");
  const mp4Bytes = makeBytes([0x00, 0x00, 0x00, 0x18, 0x66, 0x74, 0x79, 0x70, 0x6d, 0x70, 0x34, 0x32]);
  const mp4Blob = makeFakeBlob(mp4Bytes, "video/mp4");

  await withMatchMedia(true, async () => {
    const resGif = await controller.setBlobWallpaper(gifBlob, { name: "anim.gif" });
    assert.equal(resGif.ok, true);
    assert.equal(freezeCalls, 1);
    assert.equal(controller.getState().reducedMotionFrozen, true);
    assert.match(controller.getState().activeUrl, /^data:image\/png;base64,FROZEN:/);

    const videoEl = doc.createElement("video");
    controller.attachMediaElement(videoEl);
    const resVid = await controller.setBlobWallpaper(mp4Blob, { name: "loop.mp4" });
    assert.equal(resVid.ok, true);
    assert.ok(videoEl.pauseCalls >= 1);
    assert.equal(videoEl.playCalls, 0);
  });
  controller.destroy();
});

test("后台零空转：visibilitychange 隐藏时暂停视频与动画层，恢复可见时唤醒", async () => {
  const { doc, dataset } = makeFakeDom({ hidden: false });
  const storage = makeMemoryStorage();
  const blobStore = makeMemoryBlobStore();
  let seq = 0;
  const urlApi = {
    createObjectURL: () => `blob:seelex/${++seq}`,
    revokeObjectURL: () => {}
  };

  const controller = createWallpaperController({
    document: doc,
    storage,
    blobStore,
    urlApi
  });

  const mp4Bytes = makeBytes([0x00, 0x00, 0x00, 0x18, 0x66, 0x74, 0x79, 0x70, 0x6d, 0x70, 0x34, 0x32]);
  const mp4Blob = makeFakeBlob(mp4Bytes, "video/mp4");
  const videoEl = doc.createElement("video");
  controller.attachMediaElement(videoEl);

  await withMatchMedia(false, async () => {
    await controller.setBlobWallpaper(mp4Blob, { name: "loop.mp4" });
    assert.equal(dataset.wallpaperPaused, "false");
    assert.equal(videoEl.playCalls, 1);

    doc.dispatchVisibility(true);
    assert.equal(dataset.wallpaperPaused, "true");
    assert.equal(videoEl.pauseCalls, 1);

    doc.dispatchVisibility(false);
    assert.equal(dataset.wallpaperPaused, "false");
    assert.equal(videoEl.playCalls, 2);
  });
  controller.destroy();
});

// ── 4. 状态机与 CSS 变量注入 ──

test("外观调节状态机：正确写入 data-has-wallpaper 与 --wallpaper-* CSS 变量并钳位范围", async () => {
  const { doc, cssVars, dataset } = makeFakeDom();
  const storage = makeMemoryStorage();
  const blobStore = makeMemoryBlobStore();
  const controller = createWallpaperController({
    document: doc,
    storage,
    blobStore
  });

  assert.equal(dataset.hasWallpaper, "false");
  assert.equal(cssVars.get("--wallpaper-scrim-alpha"), String(DEFAULT_WALLPAPER_CONFIG.scrimAlpha));

  await withMatchMedia(false, async () => {
    const res = await controller.setBuiltinWallpaper("assets/wallpapers/desk.webp");
    assert.equal(res.ok, true);
    assert.equal(dataset.hasWallpaper, "true");

    controller.updateConfig({
      blurPx: 99,
      scrimAlpha: 0.99,
      panelAlpha: 0.1,
      fit: "contain"
    });

    assert.equal(cssVars.get("--wallpaper-blur"), "24px");
    assert.equal(cssVars.get("--wallpaper-scrim-alpha"), "0.85");
    assert.equal(cssVars.get("--wallpaper-panel-alpha"), "0.45");
    assert.equal(cssVars.get("--wallpaper-fit"), "contain");

    controller.setEnabled(false);
    assert.equal(dataset.hasWallpaper, "false");

    const persisted = JSON.parse(storage.getItem(WALLPAPER_CONFIG_STORAGE_KEY));
    assert.equal(persisted.enabled, false);
    assert.equal(persisted.blurPx, 24);
    assert.equal(persisted.scrimAlpha, 0.85);
    assert.equal(persisted.panelAlpha, 0.45);
    assert.equal(persisted.fit, "contain");
  });

  const clamped = clampWallpaperConfig({ blurPx: -5, scrimAlpha: -1, panelAlpha: 2, fit: "tile" });
  assert.equal(clamped.blurPx, 0);
  assert.equal(clamped.scrimAlpha, 0);
  assert.equal(clamped.panelAlpha, 0.96);
  assert.equal(clamped.fit, "cover");

  controller.destroy();
});

test("皮肤内置动态壁纸：matcha-tiramisu 自动激活流光水波舞台，自定义壁纸优先覆盖，切回 glass 自动退出", async () => {
  const { doc, dataset } = makeFakeDom();
  const storage = makeMemoryStorage();
  const blobStore = makeMemoryBlobStore();
  const controller = createWallpaperController({
    document: doc,
    storage,
    blobStore
  });
  const canvas = doc.createElement("canvas");
  controller.attachAmbientCanvas(canvas);

  await withMatchMedia(false, async () => {
    const matchaState = controller.setAmbientSkin("matcha-tiramisu", "light");
    assert.equal(matchaState.hasWallpaper, false, "未上传用户自定义壁纸时 hasWallpaper 保持 false");
    assert.equal(matchaState.hasStage, true, "matcha-tiramisu 应自动开启 #wallpaper-stage");
    assert.equal(matchaState.ambientPreset, "matcha-tiramisu");
    assert.equal(dataset.hasWallpaper, "true");
    assert.equal(dataset.wallpaperPreset, "matcha-tiramisu");

    // 用户显式启用壁纸后，用户壁纸优先接管舞台
    await controller.setBuiltinWallpaper("assets/wallpapers/custom.webp");
    assert.equal(controller.getState().hasWallpaper, true);
    assert.equal(controller.getState().ambientPreset, "");
    assert.equal(dataset.wallpaperPreset, "");

    // 用户清除自定义壁纸后，重新回到抹茶提拉米苏自带动态背景
    await controller.clearWallpaper();
    assert.equal(controller.getState().hasWallpaper, false);
    assert.equal(controller.getState().ambientPreset, "matcha-tiramisu");
    assert.equal(dataset.hasWallpaper, "true");

    // 切回 glass 皮肤，舞台自动收起，交还给 Wails 桌面亚克力
    const glassState = controller.setAmbientSkin("glass", "light");
    assert.equal(glassState.hasStage, false);
    assert.equal(glassState.ambientPreset, "");
    assert.equal(dataset.hasWallpaper, "false");
  });

  controller.destroy();
});
