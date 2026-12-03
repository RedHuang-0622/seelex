import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  CODE_EXTENSIONS,
  PREVIEW_CHIP_VISIBLE_LIMIT,
  PREVIEW_LIMITS,
  base64ToBytes,
  baselineDriftNotice,
  canEditPreview,
  closePreviewTab,
  codeLanguageForPath,
  decodeEditableText,
  decodeFileText,
  editDirty,
  formatPreviewSize,
  OFFICE_EXTENSIONS,
  OFFICE_PREVIEW_NOTE,
  needsWholeFile,
  normalizePreviewTab,
  openPreviewTab,
  previewKindForPath,
  previewTabLabel,
  renderPreviewTabsHTML,
  serializeEditableText
} from "./file-preview.js";

test("previewKindForPath dispatches by extension", () => {
  const cases = {
    "README.md": "markdown",
    "docs/guide.markdown": "markdown",
    "src/main.go": "code",
    "src/app.tsx": "code",
    "notes.txt": "text",
    "app.log": "text",
    "manual.pdf": "pdf",
    // office 不内嵌预览：统一分派到"外部打开"动作面（2026-12-03 裁决）。
    "report.docx": "office",
    "old.doc": "office",
    "预算.xlsx": "office",
    "deck.pptx": "office",
    "photo.png": "image",
    "pic.SVG": "image",
    "data.bin": "unsupported",
    "Makefile": "code",
    "Dockerfile": "code",
    "noext": "unsupported",
    // F-7：.html/.htm 从 code 移出，只读态按页面渲染（编辑态仍是源码）。
    "site/index.html": "html",
    "old/legacy.htm": "html",
    "PAGE.HTML": "html"
  };
  for (const [path, kind] of Object.entries(cases)) {
    assert.equal(previewKindForPath(path), kind, path);
  }
});

test("codeLanguageForPath maps extensions to hljs languages", () => {
  assert.equal(codeLanguageForPath("main.go"), "go");
  assert.equal(codeLanguageForPath("a/b.ts"), "typescript");
  assert.equal(codeLanguageForPath("x.json"), "json");
  assert.equal(codeLanguageForPath("Dockerfile"), "dockerfile");
  assert.equal(codeLanguageForPath("Makefile"), "makefile");
  assert.equal(codeLanguageForPath("plain.txt"), "");
  assert.equal(codeLanguageForPath("README.md"), "markdown");
});

test("CODE_EXTENSIONS covers common source types", () => {
  for (const ext of [".go", ".js", ".ts", ".py", ".java", ".rs", ".c", ".cpp", ".sh", ".sql", ".css"]) {
    assert.ok(CODE_EXTENSIONS.has(ext), ext);
  }
});

// F-7：.html/.htm 不再当代码——它们在只读态走沙箱页面预览（见 file-preview-render.test.mjs）。
test("CODE_EXTENSIONS 不收 .html/.htm（F-7 移出 code）", () => {
  for (const ext of [".html", ".htm"]) {
    assert.ok(!CODE_EXTENSIONS.has(ext), `${ext} 不应在 CODE_EXTENSIONS 里`);
  }
});

test("office 扩展名统一走外部打开，而不是内嵌渲染类型", () => {
  for (const ext of [".docx", ".doc", ".xlsx", ".xls", ".pptx", ".ppt"]) {
    assert.ok(OFFICE_EXTENSIONS.has(ext), ext);
  }
  // 面板不读正文，所以不需要"整份文件才能渲染"的标记。
  assert.equal(needsWholeFile("office"), false);
  assert.match(OFFICE_PREVIEW_NOTE, /不内嵌 office 预览/);
});

test("needsWholeFile marks paginated renderers", () => {
  assert.equal(needsWholeFile("pdf"), true);
  assert.equal(needsWholeFile("image"), true);
  assert.equal(needsWholeFile("code"), false);
  assert.equal(needsWholeFile("markdown"), false);
  // html 截断仍可预览（不是分页类），按既有口径加截断横幅即可。
  assert.equal(needsWholeFile("html"), false);
});

test("decodeFileText handles utf8 and utf16 BOM", () => {
  assert.equal(decodeFileText(new TextEncoder().encode("hello 世界")), "hello 世界");
  const utf16 = new Uint8Array([0xFF, 0xFE, 0x2D, 0x00, 0x4E, 0x00, 0x16, 0x00]);
  assert.equal(decodeFileText(utf16), "-N\u0016");
  // GBK "编码"（E7 BC 96 E7 A0 81 → GBK: B1 E0 C2 EB）
  const gbk = new Uint8Array([0xB1, 0xE0, 0xC2, 0xEB]);
  assert.equal(decodeFileText(gbk), "编码");
  // windows-1252 fallback for stray bytes（永不抛错）
  const latin = new Uint8Array([0xE9, 0x20, 0x74, 0x65, 0x78, 0x74]);
  assert.equal(decodeFileText(latin), "é text");
});

test("formatPreviewSize renders readable units", () => {
  assert.equal(formatPreviewSize(0), "");
  assert.equal(formatPreviewSize(-1), "");
  assert.equal(formatPreviewSize(512), "512 B");
  assert.equal(formatPreviewSize(2048), "2.0 KB");
  assert.equal(formatPreviewSize(5 * 1024 * 1024), "5.0 MB");
  assert.equal(formatPreviewSize(Number.NaN), "");
});

test("base64ToBytes round trips", () => {
  const bytes = new Uint8Array([0, 1, 2, 250, 251, 252, 253, 254, 255]);
  const encoded = Buffer.from(bytes).toString("base64");
  assert.deepEqual(Array.from(base64ToBytes(encoded)), Array.from(bytes));
});

test("preview limits are bounded for text renderers", () => {
  assert.ok(PREVIEW_LIMITS.markdown <= 8 << 20);
  assert.ok(PREVIEW_LIMITS.code <= 8 << 20);
  assert.ok(PREVIEW_LIMITS.html <= 8 << 20);
  assert.ok(PREVIEW_LIMITS.pdf <= 64 << 20);
});

// ── 多文件详情标签（上标 chip）────────────────────────────

test("previewTabLabel takes the basename for posix and windows paths", () => {
  assert.equal(previewTabLabel("src/main.go"), "main.go");
  assert.equal(previewTabLabel("a\\b\\c.txt"), "c.txt");
  assert.equal(previewTabLabel("README.md"), "README.md");
  assert.equal(previewTabLabel(""), "");
});

test("normalizePreviewTab drops entries without a path and fills the label", () => {
  assert.equal(normalizePreviewTab(null), null);
  assert.equal(normalizePreviewTab("src/main.go"), null);
  assert.equal(normalizePreviewTab({ name: "x" }), null);
  assert.deepEqual(normalizePreviewTab({ path: "src/main.go" }), { path: "src/main.go", name: "main.go" });
  assert.deepEqual(
    normalizePreviewTab({ path: "src/main.go", name: "main" }),
    { path: "src/main.go", name: "main" }
  );
});

test("openPreviewTab appends new files and dedups by path", () => {
  const first = openPreviewTab([], { path: "a.go", name: "a.go" });
  assert.equal(first.added, true);
  assert.deepEqual(first.path, "a.go");
  assert.deepEqual(first.tabs, [{ path: "a.go", name: "a.go" }]);

  const second = openPreviewTab(first.tabs, { path: "b/c.txt" });
  assert.equal(second.added, true);
  assert.deepEqual(second.tabs.map(item => item.path), ["a.go", "b/c.txt"]);

  // 再次打开同一个文件：不重复追加（只是激活），列表与顺序不变。
  const again = openPreviewTab(second.tabs, { path: "a.go", name: "a.go" });
  assert.equal(again.added, false);
  assert.deepEqual(again.tabs.map(item => item.path), ["a.go", "b/c.txt"]);

  // 非法条目原样返回。
  const invalid = openPreviewTab(second.tabs, {});
  assert.equal(invalid.path, "");
  assert.equal(invalid.added, false);
  assert.equal(invalid.tabs.length, 2);
});

test("closePreviewTab activates the right neighbour, then the left, then empties", () => {
  const tabs = [{ path: "a" }, { path: "b" }, { path: "c" }];
  // 关闭中间：激活右邻居 c。
  assert.deepEqual(closePreviewTab(tabs, "b"), { tabs: [{ path: "a" }, { path: "c" }], active: "c" });
  // 关闭末位：回落到左邻居 a。
  assert.deepEqual(closePreviewTab([{ path: "a" }, { path: "b" }], "b"), { tabs: [{ path: "a" }], active: "a" });
  // 关闭最后一个：列表清空，active 为空串（容器生命周期结束）。
  assert.deepEqual(closePreviewTab([{ path: "a" }], "a"), { tabs: [], active: "" });
  // 关闭不存在的路径：原样返回。
  assert.deepEqual(closePreviewTab(tabs, "zzz"), { tabs, active: "" });
});

test("closePreviewTab keeps the current detail when closing a different one", () => {
  const tabs = [{ path: "a" }, { path: "b" }, { path: "c" }];
  // 当前看 a，关掉 c：a 保持激活（关旁边的文件不打断正在看的）。
  assert.deepEqual(closePreviewTab(tabs, "c", "a"), { tabs: [{ path: "a" }, { path: "b" }], active: "a" });
  // 当前看 b，关掉 b：切到右邻居 c。
  assert.deepEqual(closePreviewTab(tabs, "b", "b"), { tabs: [{ path: "a" }, { path: "c" }], active: "c" });
});

test("renderPreviewTabsHTML marks the active chip, escapes text and carries a close button", () => {
  const html = renderPreviewTabsHTML([
    { path: "src/a.go", name: "<b>a</b>" },
    { path: "src/b.ts", name: "b.ts" }
  ], "src/b.ts");
  assert.ok(html.includes('data-preview-tab="src/a.go"'));
  assert.ok(html.includes('data-preview-tab="src/b.ts"'));
  assert.ok(html.includes('data-preview-tab-close="src/a.go"'));
  assert.ok(html.includes("file-preview-chip is-active"));
  // 文本 escape，不注入原始标签。
  assert.ok(!html.includes("<b>a</b>"));
  assert.ok(html.includes("&lt;b&gt;a&lt;/b&gt;"));
  // 空列表渲染为空串。
  assert.equal(renderPreviewTabsHTML([], ""), "");
});

// ── 编辑（Ctrl+S 保存 / 脏判定 / 编码基线）────────────────────

test("canEditPreview allows text-like editable kinds only", () => {
  const textPayload = { text_like: true, truncated: false };
  for (const kind of ["code", "text", "markdown", "html"]) {
    assert.equal(canEditPreview(kind, textPayload), true, kind);
  }
  // 非文本类一律不给编辑入口（图片/PDF/office 的"正文"不是文本）。
  for (const kind of ["pdf", "office", "image", "unsupported"]) {
    assert.equal(canEditPreview(kind, textPayload), false, kind);
  }
  // 二进制探测为假 → 只读。
  assert.equal(canEditPreview("code", { text_like: false }), false);
  // **截断的读取不能编辑**：缓冲区里只有前半段，保存会把"看了一半"写成全文。
  assert.equal(canEditPreview("text", { text_like: true, truncated: true }), false);
  assert.equal(canEditPreview("text", null), false);
  // 旧载荷缺 text_like：按"可文本"处理（与预览的兜底同口径）。
  assert.equal(canEditPreview("text", { truncated: false }), true);
});

test("decodeEditableText records EOL and BOM, and refuses non-UTF-8", () => {
  const plain = decodeEditableText(new TextEncoder().encode("a\nb\n"));
  assert.deepEqual(plain, { text: "a\nb\n", eol: "\n", bom: false });
  const crlf = decodeEditableText(new TextEncoder().encode("a\r\nb\r\n"));
  assert.deepEqual(crlf, { text: "a\nb\n", eol: "\r\n", bom: false });
  const bom = decodeEditableText(new TextEncoder().encode("\ufeffa\nb\n"));
  assert.deepEqual(bom, { text: "a\nb\n", eol: "\n", bom: true });
  // 非 UTF-8（GBK "编码" / UTF-16 BOM）→ null：宁可不给编辑入口，也不静默改编码。
  assert.equal(decodeEditableText(new Uint8Array([0xB1, 0xE0, 0xC2, 0xEB])), null);
  assert.equal(decodeEditableText(new Uint8Array([0xFF, 0xFE, 0x2D, 0x00])), null);
});

test("serializeEditableText round-trips the file's encoding facts", () => {
  const baseline = { eol: "\r\n", bom: true };
  const encoded = serializeEditableText("x\ny\n", baseline);
  assert.equal(encoded, "\ufeffx\r\ny\r\n");
  const back = decodeEditableText(new TextEncoder().encode(encoded));
  assert.deepEqual(back, { text: "x\ny\n", eol: "\r\n", bom: true });
  // 编辑器回传 CRLF 也不重复还原（先归一），LF 文件保持 LF。
  assert.equal(serializeEditableText("x\r\ny", { eol: "\n", bom: false }), "x\ny");
  assert.equal(serializeEditableText(null, {}), "");
});

test("editDirty compares normalized text and baselineDriftNotice names the drift", () => {
  assert.equal(editDirty("a\nb", "a\nb"), false);
  assert.equal(editDirty("a\nb", "a\r\nb"), false, "换行风格差异不算脏（编辑器归一后比较）");
  assert.equal(editDirty("a\nb", "a\nc"), true);
  assert.equal(editDirty("", null), false);
  assert.equal(baselineDriftNotice("a\nb", "a\nb"), "");
  assert.match(baselineDriftNotice("a\nb", "a\nc"), /已按磁盘内容刷新基线/);
});

test("renderPreviewTabsHTML marks dirty chips", () => {
  const tabs = [{ path: "a.go", name: "a.go" }, { path: "b.go", name: "b.go" }];
  const html = renderPreviewTabsHTML(tabs, "a.go", ["b.go"]);
  assert.ok(html.includes("file-preview-chip is-dirty"), "脏 chip 必须有可见标记");
  assert.ok(html.includes("file-preview-chip-dirty"));
  assert.ok(html.includes("（未保存）"), "脏 chip 的提示文案要说明未保存");
  const clean = renderPreviewTabsHTML(tabs, "", []);
  assert.ok(!clean.includes("is-dirty"));
});

// ── chip 条溢出（J-2 D2：agent 一次批处理最多 10 份，chip 条宽度是有限资源）──

test("renderPreviewTabsHTML 超过可见上限时折叠成「还有 N 个」（可见 5 + 计数）", () => {
  const tabs = Array.from({ length: 8 }, (_, i) => ({ path: `f${i}.go`, name: `f${i}.go` }));
  const folded = renderPreviewTabsHTML(tabs, "f0.go");
  // 只有前 PREVIEW_CHIP_VISIBLE_LIMIT 枚可见，其余折进溢出入口。
  assert.equal(PREVIEW_CHIP_VISIBLE_LIMIT, 5);
  const visibleChips = folded.match(/data-preview-tab="/g) || [];
  assert.equal(visibleChips.length, PREVIEW_CHIP_VISIBLE_LIMIT);
  assert.ok(folded.includes('data-preview-overflow="expand"'));
  assert.ok(folded.includes("还有 3 个"), "溢出计数 = 总数 - 可见数");
  // 展开态：全部可见（8 枚 chip + 收起入口），不再有「还有 N 个」。
  const expanded = renderPreviewTabsHTML(tabs, "f0.go", [], { expanded: true });
  assert.equal((expanded.match(/data-preview-tab="/g) || []).length, 8);
  assert.ok(expanded.includes('data-preview-overflow="collapse"'));
  assert.match(expanded, />收起</);
  assert.ok(!expanded.includes("还有 3 个"));
  // 不超过上限：不出现溢出入口。
  const small = renderPreviewTabsHTML(tabs.slice(0, 5), "f0.go");
  assert.ok(!small.includes("data-preview-overflow"));
});

test("折叠时当前显示的详情必须占一席（激活项落在折叠区就换进可见区）", () => {
  const tabs = Array.from({ length: 7 }, (_, i) => ({ path: `f${i}.go`, name: `f${i}.go` }));
  const folded = renderPreviewTabsHTML(tabs, "f6.go");
  assert.ok(folded.includes('data-preview-tab="f6.go"'), "正在看的文件在条上必须有位置");
  assert.ok(folded.includes("file-preview-chip is-active"));
  // 可见区仍是 5 枚（用激活项换掉最后一枚，而不是多长出一枚）。
  assert.equal((folded.match(/data-preview-tab="/g) || []).length, PREVIEW_CHIP_VISIBLE_LIMIT);
  assert.ok(folded.includes("还有 2 个"));
});

test("chip 悬停提示带上 review 请求的 note（为什么请人看它）", () => {
  const html = renderPreviewTabsHTML([{ path: "src/a.go", name: "a.go", note: "看这段 diff" }], "src/a.go");
  assert.ok(html.includes("src/a.go — 看这段 diff"));
});

// ── 代码高亮 token 配色（F-5 D1）────────────────────────────
// 全仓此前只有一条 hljs 规则（`code.hljs` 的 display/padding/background），没有任何
// `.hljs-*` token 配色 ⇒ 高亮 span 生成了但颜色全继承父色，观感就是"没有高亮"。
// 这里钉住本轮交付的写法：一份 `--code-*` 映射，就地声明在 `.file-preview-content`
// 段（不动 :root），下游选择器共用；颜色只经中性基座 token 与皮肤主信号派生。
test("styles.css: hljs token 配色存在，一份口径两处共用且跟随皮肤", async () => {
  const raw = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const css = raw.replace(/\/\*[\s\S]*?\*\//g, "");

  // ① 至少一条 .hljs-keyword（等价 token）配色规则——新增断言要求。
  assert.match(
    css,
    /\.file-preview-content code\.hljs \.hljs-keyword[^{]*\{[^}]*color:\s*var\(--code-keyword\)/,
    "缺 .hljs-keyword 配色：token span 会全继承父色，等于没高亮"
  );

  // ② --code-* 就地声明在文件预览与对话正文共用的代码容器上（不动 :root）。
  const block = /\.file-preview-content,(?:\s*)\.message-body \{([\s\S]*?)\}/.exec(css);
  assert.ok(block, "应有文件预览 / 对话正文共用的代码 token 声明块");
  const tokens = ["--code-keyword", "--code-string", "--code-number", "--code-comment",
    "--code-function", "--code-type", "--code-variable", "--code-meta", "--code-symbol", "--code-deletion"];
  for (const token of tokens) {
    assert.match(block[1], new RegExp(`${token}:`), `缺 ${token}`);
  }
  // 皮肤跟随：关键字取 --accent-strong（:root 桥接到 themes/<skin>.css 的 --skin-accent-*），
  // 所以四套皮肤（glass/matcha-tiramisu/vscode/github-copilot）× 深浅两轴自动成立。
  assert.match(block[1], /--code-keyword:\s*var\(--accent-strong\)/, "关键字色必须由皮肤主信号派生");

  // ③ 共用一份：同一条规则同时覆盖文件预览与对话正文，不允许第二套 token 色表。
  const colored = [...css.matchAll(/([^{}]*code\.hljs[^{}]*)\{([^{}]*)\}/g)]
    .filter(match => /color:\s*var\(--code-/.test(match[2]));
  assert.ok(colored.length >= 6, `token 配色规则太少：${colored.length} 条`);
  for (const [, selector, body] of colored) {
    assert.match(selector, /\.file-preview-content code\.hljs/, `配色规则必须挂在共用选择器上：${selector.trim()}`);
    assert.doesNotMatch(body, /#[0-9a-fA-F]{3,8}\b/, "token 配色不许硬编码颜色（会绕开皮肤与深浅轴）");
  }
});
