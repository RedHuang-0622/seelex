import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { closeImageViewer, imageViewerOpen, openImageViewer } from "./image-viewer.js";

// 极简假 DOM：查看器只用到 createElement / append / addEventListener / remove / focus。
// 它刻意**不**实现 querySelector —— 若实现依赖选择器（说明它开始读应用状态），
// 这里会立刻炸，提醒把判据留在纯函数里。
function makeNode(tag = "div") {
  const listeners = new Map();
  const node = {
    tagName: tag.toUpperCase(),
    children: [],
    style: {},
    dataset: {},
    attributes: new Map(),
    textContent: "",
    className: "",
    type: "",
    src: "",
    alt: "",
    draggable: true,
    parent: null,
    append(...kids) {
      for (const kid of kids) {
        kid.parent = this;
        this.children.push(kid);
      }
    },
    appendChild(kid) {
      kid.parent = this;
      this.children.push(kid);
      return kid;
    },
    remove() {
      if (!this.parent) return;
      const index = this.parent.children.indexOf(this);
      if (index >= 0) this.parent.children.splice(index, 1);
      this.parent = null;
    },
    setAttribute(name, value) { this.attributes.set(name, String(value)); },
    addEventListener(type, fn) { listeners.set(type, fn); },
    dispatch(type, event) { listeners.get(type)?.(event); },
    focus() { globalThis.document.activeElement = this; },
    listeners
  };
  return node;
}

function installFakeDocument() {
  const body = makeNode("body");
  const doc = {
    body,
    activeElement: null,
    _keydown: new Map(),
    createElement: tag => makeNode(tag),
    addEventListener(type, fn) { this._keydown.set(type, fn); },
    removeEventListener(type) { this._keydown.delete(type); }
  };
  globalThis.document = doc;
  return doc;
}

test("应用内查看器只用内存里的可显示地址，不需要任何文件路径", () => {
  const doc = installFakeDocument();
  try {
    const blobUrl = "blob:http://localhost/1a2b3c";
    openImageViewer({ src: blobUrl, name: "截图.png" });
    assert.equal(imageViewerOpen(), true);
    assert.equal(doc.body.children.length, 1, "查看器要挂到 body 上");
    const overlay = doc.body.children[0];
    const card = overlay.children[0];
    const image = card.children.find(child => child.tagName === "IMG");
    assert.equal(image.src, blobUrl, "显示的地址就是传进来的 blob URL（没有路径参与）");
    assert.equal(overlay.attributes.get("role"), "dialog");
    assert.match(overlay.attributes.get("aria-label"), /截图\.png/);
    closeImageViewer();
    assert.equal(imageViewerOpen(), false);
    assert.equal(doc.body.children.length, 0);
  } finally {
    delete globalThis.document;
  }
});

test("Esc 与点遮罩都能关闭，且焦点回给原来的元素", () => {
  const doc = installFakeDocument();
  try {
    const origin = makeNode("button");
    doc.activeElement = origin;
    openImageViewer({ src: "blob:x", name: "a.png" });
    // 打开后焦点在关闭键上（可键盘关闭）
    assert.notEqual(doc.activeElement, origin);
    doc._keydown.get("keydown")?.({ key: "Escape" });
    assert.equal(imageViewerOpen(), false);
    assert.equal(doc.activeElement, origin, "关闭后焦点要回到原处");

    openImageViewer({ src: "blob:y", name: "b.png" });
    const overlay = doc.body.children[0];
    overlay.dispatch("click", { target: overlay });
    assert.equal(imageViewerOpen(), false);
    assert.equal(doc.body.children.length, 0);
  } finally {
    delete globalThis.document;
  }
});

test("空地址不打开任何东西（不画一个空壳弹窗）", () => {
  const doc = installFakeDocument();
  try {
    openImageViewer({ src: "" , name: "x.png" });
    assert.equal(imageViewerOpen(), false);
    assert.equal(doc.body.children.length, 0);
  } finally {
    delete globalThis.document;
  }
});

test("系统查看器只作为次要动作，失败原样交给调用方（不假装成功）", async () => {
  const doc = installFakeDocument();
  try {
    const errors = [];
    openImageViewer({
      src: "blob:z",
      name: "c.png",
      onOpenExternal: () => Promise.reject(new Error("split 形态下这一格没有来源")),
      onExternalError: error => errors.push(String(error?.message || error))
    });
    const card = doc.body.children[0].children[0];
    const footer = card.children[card.children.length - 1];
    const external = footer.children[0];
    assert.equal(external.attributes.has("data-image-viewer-external"), true);
    await external.listeners.get("click")();
    assert.deepEqual(errors, ["split 形态下这一格没有来源"]);
    assert.equal(imageViewerOpen(), true, "外部打开失败不得顺手把查看器关掉");
  } finally {
    delete globalThis.document;
  }
});

test("app.js 的两处图片点击都先走应用内查看（可查看性不依赖主机路径）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /import \{ openImageViewer \} from "\.\/image-viewer\.js"/);
  // 对话区消息图：拿到 data URL 就直接开查看器
  const messageHandler = app.slice(app.indexOf('const open = event.target?.closest?.("[data-message-image-open]")'));
  assert.match(messageHandler.slice(0, 1200), /if \(src !== ""\) \{\s*openImageViewer\(\{/);
  // 输入框附件：拿到 blob URL 就直接开查看器
  const chipHandler = app.slice(app.indexOf('const open = event.target?.closest?.("[data-attachment-open]")'));
  assert.match(chipHandler.slice(0, 1200), /if \(item\?\.thumbUrl\) \{\s*openImageViewer\(\{/);
  // OpenComposerImage 仍然保留（宿主支持时的次要动作），但不再是无条件的第一路径
  assert.match(chipHandler.slice(0, 1600), /onOpenExternal: \(\) => invoke\("OpenComposerImage"/);
});
