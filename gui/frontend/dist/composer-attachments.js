// composer-attachments.js — 输入框附件（图片 + 任意文件）的纯逻辑。
//
// 只做五件事，DOM 与 Bridge 全留在 app.js：
//   1) **收不收**：图片仍有自己的白名单与数量上限（图片是"模型直接看"的随图通道）；
//      **其余任何文件都归文档链**，判据只有两条大小线——软线 32 MiB 只提示、
//      硬线 100 MiB 才拒。扩展名不是判据（2026-12-11：md 与代码文件曾被"支持
//      xlsx/docx/pptx/pdf/csv/txt"这句白名单挡在门外，那正是本轮修的缺陷）；
//   2) **认不认**：图片按 MIME → 扩展名 → 文件头魔数认（微信 / 资源管理器拖出来的
//      文件常常没有 MIME）；文档按 MIME → 扩展名给一个**类型标签**，认不出也不是
//      拒绝，只是没有徽标可画；
//   3) **叫什么**：把 File 的名字 + MIME 规整成落盘名（只有规范扩展名唯一的类型才
//      改写扩展名，`main.go` 不会变成 `main.txt`）；
//   4) **怎么排**：去重（同一张图粘贴两次不该让模型看两遍；同一份文档重复拖入也不该
//      重复上传）、追加、移除；
//   5) **怎么画**：图片缩略图 chip（不打开的预览：图留在输入框里，点开才交给系统默认
//      查看器）、文档 chip（类型徽标 + 名称 + 大小，没有可打开的预览），以及上传
//      完成前占位的骨架 chip（与真 chip 同一外框，只是内容换成 shimmer 骨架）。
//
// 与 file-drop.js / file-reference.js 的分工：那两条链传的是**工作区相对路径文本**，
// 由 agent 自己去读文件；这里传的是**字节**，由模型直接看（图片）或交给文档解析
// （其它文件）。两个入口都长在 composer 上，绝不互相替代：图片退化成一条路径 =
// 把"识别"换成"猜"。

// ATTACHMENT_MIME_TYPES 是接受的图片类型（白名单，不是 `image/*` 全放）。
//
// 与后端 backend/tool/io/media 的白名单同一份口径：png/jpeg/webp/gif/bmp 是
// OpenAI 兼容端点确实认的那几种（见 backend/tool/io/attachment/README.md 的真机表）。
// 这里先挡一次只是为了让用户在选文件那一刻就得到答复，不代替后端判据。
export const ATTACHMENT_MIME_TYPES = ["image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp"];

// ATTACHMENT_MAX_BYTES 是单张图片上限（5 MiB）。
//
// 数值与后端同一份口径：契约层 `contract/dto/composer_image.go` 的
// `ComposerImageMaxBytes = 5 << 20` 是这条链的单一事实源（`backend/tool/io/media`
// 的 user_image.go 直接拿它判摄入；`gui/composer_media.go` 的 32 MiB 只是桥面解码
// 前的防线，不是产品上限）。前端先挡住，省掉一次注定被拒的上传往返。
export const ATTACHMENT_MAX_BYTES = 5 << 20;

// ATTACHMENT_LIMIT 是一次能挂在输入框上的图片数量上限。
//
// 为什么要有上限：每张图都随下一次请求发给模型（吃 token），一屏截图堆到十几张
// 时用户自己也没打算全发出去。宁可让他分两轮，也不要一次把上下文塞满。
export const ATTACHMENT_LIMIT = 8;

// ATTACHMENT_MIME_EXTENSIONS 是 MIME → 扩展名（落盘名与展示名共用）。
const ATTACHMENT_MIME_EXTENSIONS = {
  "image/png": ".png",
  "image/jpeg": ".jpg",
  "image/webp": ".webp",
  "image/gif": ".gif",
  "image/bmp": ".bmp"
};

// IMAGE_EXTENSION_MIMES 是图片的"扩展名 → MIME"兜底表（上面那张表的反查，外加
// `.jpeg` 这个等价写法）。
//
// 为什么需要它：微信 / 资源管理器拖出来的文件常常没有 MIME（空串或
// application/octet-stream），只按 MIME 判会把一张 png 判成"不支持"。
const IMAGE_EXTENSION_MIMES = {
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".gif": "image/gif",
  ".bmp": "image/bmp"
};

// DOCUMENT_MIME_TYPES 是**已知文档 MIME**（只做归一与徽标，不再是白名单）。
//
// 2026-12-11 口径：附件链**不按格式拒绝**任何文件。md、代码文件、以及任何没被
// 列过的扩展名都走文档链；这里的两张表只回答"这份文件的类型标签是什么、落盘名
// 要不要归一扩展名"，不回答"收不收"。收不收由大小线决定（软线 32 MiB 提示 /
// 硬线 100 MiB 拒绝），与 `contract/dto/composer_document.go` 同源。
export const DOCUMENT_MIME_TYPES = [
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  "application/pdf",
  "text/csv",
  "text/plain",
  "text/markdown"
];

// DOCUMENT_SOFT_LIMIT_BYTES 是**软线**（32 MiB）：超过它只提示，照常上传。
//
// 与 DeepSeek 官网的纯文本/表格/电子书单文件上限同值（md 与代码文件正落在这一档），
// 与 Go 侧 `dto.ComposerDocumentSoftLimitBytes` 同值。
export const DOCUMENT_SOFT_LIMIT_BYTES = 32 << 20;

// DOCUMENT_MAX_BYTES 是**硬线**（100 MiB）：唯一的按大小拒绝，两条入口共用
// （文件选择器的 base64 字节通道与原生拖拽的 Go 侧 composerDocumentHardLimit，
// 后者现在就是 `dto.ComposerDocumentMaxBytes`）。与官网文档单文件上限同值。
export const DOCUMENT_MAX_BYTES = 100 << 20;

// DOCUMENT_MIME_EXTENSIONS 是"归一扩展名"的那一族 MIME → 扩展名。
//
// 只放**规范扩展名唯一**的类型：xlsx/docx/pptx/pdf/csv。text/plain 与
// text/markdown 刻意不在表里——同一个 MIME 覆盖 txt / md / 代码 / 无扩展名文件，
// 拿它去改写扩展名会把 `main.go` 改成 `main.txt`（落盘名就骗人了）。
const DOCUMENT_MIME_EXTENSIONS = {
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
  "application/pdf": ".pdf",
  "text/csv": ".csv"
};

// DOCUMENT_EXTENSION_MIMES 是"扩展名 → MIME"兜底表（浏览器从资源管理器拖拽常给
// 空 MIME 或 application/octet-stream）。md 与常见代码扩展名都在这里。
const DOCUMENT_EXTENSION_MIMES = {
  ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  ".pdf": "application/pdf",
  ".csv": "text/csv",
  ".txt": "text/plain",
  ".md": "text/markdown",
  ".markdown": "text/markdown",
  ".mdx": "text/markdown"
};

// DOCUMENT_CODE_EXTENSIONS 是"按纯文本处理"的代码/配置扩展名集合。
//
// 官网把 txt / md / csv / json / 代码文件都归在纯文本档（32 MiB、文本内容 8 MiB），
// 因此这里不区分语言，只用来给一个 `text/plain` 的类型标签（徽标与 MIME 提示）。
const DOCUMENT_CODE_EXTENSIONS = new Set([
  ".go", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".py", ".rb", ".php", ".java",
  ".kt", ".kts", ".scala", ".groovy", ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".hh",
  ".cs", ".rs", ".swift", ".dart", ".lua", ".pl", ".r", ".jl", ".ex", ".exs", ".erl",
  ".hs", ".clj", ".vue", ".svelte", ".sql", ".sh", ".bash", ".zsh", ".ps1", ".bat",
  ".cmd", ".json", ".jsonc", ".jsonl", ".ndjson", ".yaml", ".yml", ".toml", ".ini",
  ".cfg", ".conf", ".env", ".xml", ".html", ".htm", ".css", ".scss", ".less",
  ".graphql", ".proto", ".tex", ".diff", ".patch"
]);

// DOCUMENT_MIME_LABELS 只服务 chip 上的类型徽标（短、可读，不是 MIME 全文）。
const DOCUMENT_MIME_LABELS = {
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "XLSX",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "DOCX",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": "PPTX",
  "application/pdf": "PDF",
  "text/csv": "CSV",
  "text/markdown": "MD"
};

// DOCUMENT_ACCEPT / ATTACHMENT_ACCEPT 都是 `*`：上传入口**接受所有文件**。
//
// 旧实现给的是"图片扩展名 + 六种文档扩展名"的列表，结果 md 与代码文件在文件
// 选择框里根本选不到（更别说上传）。接受面与判据同口径：入口放行一切，收不收
// 只看大小线。
export const DOCUMENT_ACCEPT = "*";

// ATTACHMENT_ACCEPT 是文件选择框的完整接受面：所有文件，与拖拽一致。
export const ATTACHMENT_ACCEPT = "*";

// DOCUMENT_SUMMARY 是文档链的**唯一**文案（提示、软线说明共用）。
export const DOCUMENT_SUMMARY = `任意文件（md / 代码 / office / pdf / 文本…；软线 ${Math.round(DOCUMENT_SOFT_LIMIT_BYTES / (1 << 20))} MiB、单个文件上限 ${Math.round(DOCUMENT_MAX_BYTES / (1 << 20))} MiB）`;

// SUPPORTED_ATTACHMENT_SUMMARY 是"附件面能收什么"的统一文案：图片走图片通道，
// 其余一律按文档附件收下。它不再是一句"只支持……"的白名单宣告——那正是本轮要
// 拆掉的误导（用户拖一份 md 进来却读到"只支持 xlsx/docx/pptx/pdf/csv/txt"）。
export const SUPPORTED_ATTACHMENT_SUMMARY = `图片（png / jpeg / webp / gif / bmp，单张 5 MiB）与其它所有文件（按文档附件收下，${DOCUMENT_SUMMARY}）`;

// attachmentMime 归一 MIME：小写、去参数（`image/png;charset=x`）、`image/jpg`
// 归到 `image/jpeg`（浏览器与剪贴板两种写法都存在过）。
export function attachmentMime(type) {
  const raw = String(type ?? "").trim().toLowerCase();
  const base = raw.split(";")[0].trim();
  if (base === "image/jpg") return "image/jpeg";
  return base;
}

// attachmentIsImage 判定一个 MIME 是否属于图片白名单（只看 MIME，不看文件名）。
// 完整判据是 attachmentImageMime（MIME → 扩展名兜底），它才是"这份文件是不是图"。
export function attachmentIsImage(type) {
  return ATTACHMENT_MIME_TYPES.includes(attachmentMime(type));
}

// attachmentImageMime 归一一份图片的类型：先信 MIME，MIME 不在白名单时按扩展名
// 兜底。认不出返回空串——调用方据此判"不是图片"。
//
// 这是**同步**版本（不需要字节），用于 drop 之前就能判的场合（提示、去重）。
// 需要字节才能判的那一档（扩展名与 MIME 都没有、只有文件头）由
// attachmentImageMimeOf / attachmentResolve 接上。
export function attachmentImageMime(file) {
  const mime = attachmentMime(file?.type);
  if (ATTACHMENT_MIME_TYPES.includes(mime)) return mime;
  return IMAGE_EXTENSION_MIMES[fileExtension(file?.name)] || "";
}

// sniffImageMime 按文件头（魔数）认图片类型；认不出返回空串。
//
// 兜底顺序刻意是"MIME → 扩展名 → 魔数"：前两者零成本，魔数要等字节到齐。
// 魔数只认白名单里的四种容器（PNG / JPEG / GIF / WebP）；bmp 的 "BM" 只有两个
// 字节、误判面太大，交给扩展名兜底，不在这里猜。
export function sniffImageMime(bytes) {
  const view = byteView(bytes);
  if (!view || view.length < 12) return "";
  // PNG：89 50 4E 47 0D 0A 1A 0A
  if (view[0] === 0x89 && view[1] === 0x50 && view[2] === 0x4e && view[3] === 0x47
    && view[4] === 0x0d && view[5] === 0x0a && view[6] === 0x1a && view[7] === 0x0a) {
    return "image/png";
  }
  // JPEG：FF D8 FF（JFIF / EXIF / 裸 SOI 都以此开头）
  if (view[0] === 0xff && view[1] === 0xd8 && view[2] === 0xff) return "image/jpeg";
  // GIF："GIF87a" / "GIF89a"
  if (asciiAt(view, 0, "GIF8") && (view[4] === 0x37 || view[4] === 0x39) && view[5] === 0x61) {
    return "image/gif";
  }
  // WebP："RIFF" <4 字节长度> "WEBP"
  if (asciiAt(view, 0, "RIFF") && asciiAt(view, 8, "WEBP")) return "image/webp";
  return "";
}

// attachmentImageMimeOf 是"带字节"的图片类型判据：MIME / 扩展名都认不出时才看魔数。
export function attachmentImageMimeOf(file, bytes = null) {
  return attachmentImageMime(file) || sniffImageMime(bytes);
}

// attachmentKindOf 判定一条载荷走哪条链："image" / "document"。
// 判据顺序固定：图片（MIME → 扩展名 → 魔数）优先，其余一律 document——
// 文档链没有扩展名判据（2026-12-11），因此这里不会再返回空种类。
export function attachmentKindOf(file, bytes = null) {
  // 没有载荷（null / undefined）不认领：空对象不该被当成一份"文档"上传。
  if (!file) return "";
  if (attachmentImageMimeOf(file, bytes)) return "image";
  if (documentIsDocument(file)) return "document";
  return "";
}

// attachmentResolve 是调用方唯一需要的"认不认"结果：种类 + 归一后的 MIME。
// 空种类表示不支持（调用方必须给明确提示，不许静默吞）。
export function attachmentResolve(file, bytes = null) {
  const kind = attachmentKindOf(file, bytes);
  if (kind === "") return { kind: "", mime: "" };
  return { kind, mime: kind === "image" ? attachmentImageMimeOf(file, bytes) : documentMime(file) };
}

// attachmentReject 判定"这条附件收不收"，返回拒绝原因（收下时返回空串）。
// 判据顺序刻意固定：先类型、后大小、最后数量——用户看到的提示应当指向最先出错的
// 那一件事（"这不是图片"比"太多了"更该说）。
export function attachmentReject(file, existing = []) {
  if (attachmentImageMime(file) === "") return "只支持 png / jpeg / webp / gif / bmp 图片";
  const size = Number(file?.size);
  if (Number.isFinite(size) && size > ATTACHMENT_MAX_BYTES) {
    return `图片超过 ${Math.round(ATTACHMENT_MAX_BYTES / (1 << 20))} MB 上限`;
  }
  if ((Array.isArray(existing) ? existing.length : 0) >= ATTACHMENT_LIMIT) {
    return `一次最多附 ${ATTACHMENT_LIMIT} 张图片`;
  }
  return "";
}

// attachmentName 给出提交给后端的落盘名：保留原名主干，扩展名按 MIME 归一。
//
// 为什么必须归一扩展名：截图粘贴常常没有文件名（浏览器给 `image.png`，剪贴板有时
// 干脆给空串），而"用系统默认图片查看器打开"靠扩展名挑程序——落成 `.bin` 就只剩
// 一句"没有关联的应用"。时间戳只在没有名字时兜底，避免覆盖同名文件的心智负担
// （真正的去重是内容寻址，与名字无关）。
export function attachmentName(file, now = Date.now()) {
  const mime = attachmentImageMime(file);
  const extension = ATTACHMENT_MIME_EXTENSIONS[mime] || "";
  return attachmentComposedName(file, extension, "screenshot", now);
}

// attachmentComposedName 是图片与文档**共用的**命名实现：只保留文件名主干、按 MIME
// 归一的扩展名收尾，没有名字时用 `<prefix>-<时间戳>` 兜底。两条链路的差别只有
// "扩展名表"和"兜底前缀"两处参数，不在各自的函数里再抄一遍清洗规则。
function attachmentComposedName(file, extension, fallbackPrefix, now) {
  const raw = String(file?.name ?? "").replace(/\\/g, "/").split("/").pop().trim();
  const dot = raw.lastIndexOf(".");
  const stem = (dot > 0 ? raw.slice(0, dot) : raw).replace(/[\\/:*?"<>|\u0000-\u001f]/g, "_").trim();
  if (stem === "") return `${fallbackPrefix}-${stamp(now)}${extension}`;
  return `${stem}${extension}`;
}

// attachmentFiles 从一次 drop / paste 的载荷里挑出**图片文件**（保持原顺序）。
//
// 用途：拖进来的是文件夹压缩包还是 png，判据走 attachmentKindOf（MIME → 扩展名；
// 有字节时再兜魔数）。非图片留给文档链或工作区文件引用那条链（file-drop.js 的
// dropPaths）。两条链各自认领自己的载荷，互不吞对方的。
export function attachmentFiles(source) {
  return fileList(source).filter(file => attachmentKindOf(file) === "image");
}

// documentMime 归一一份文件的类型标签：先认已知 MIME，再按扩展名兜底
// （浏览器从资源管理器拖拽常给空 MIME 或 application/octet-stream）。
//
// **返回空串不代表"不是文档"**：2026-12-11 起任何文件都走文档链，空串只表示
// "没有可用的类型标签"（落盘名保留原扩展名，MIME 交给 Go 侧兜底）。
export function documentMime(file) {
  const mime = attachmentMime(file?.type);
  // application/csv 是 text/csv 的别名：归一到规范 MIME，避免同一份 csv 有
  // 两个身份（chip 徽标、落盘扩展名与去重键都会跟着漂）。
  if (mime === "application/csv") return "text/csv";
  if (mime === "text/x-markdown") return "text/markdown";
  if (DOCUMENT_MIME_TYPES.includes(mime)) return mime;
  const extension = fileExtension(file?.name);
  if (DOCUMENT_EXTENSION_MIMES[extension]) return DOCUMENT_EXTENSION_MIMES[extension];
  // 代码 / 配置扩展名按官网纯文本档处理（只有类型标签用途，不参与收不收）。
  if (DOCUMENT_CODE_EXTENSIONS.has(extension)) return "text/plain";
  return "";
}

// documentIsDocument 恒为 true：**任何文件都能走文档链**。
//
// 保留这个函数是为了让调用点读到"这份载荷归文档链"的语义（而不是让每个调用方
// 自己写 `kind !== "image"`）。扩展名不再是判据——md / 代码 / .exe 都照收。
export function documentIsDocument() {
  return true;
}

// documentReject 判定"这份文件收不收"，返回拒绝原因（收下时返回空串）。
//
// 判据只剩**大小与空文件**：
//   - 空文件：后端解析空文档必然失败，前端先给一句能看懂的话；
//   - 硬线（100 MiB）：与 Go 侧同一个数，超过才拒。
// 扩展名不参与判定，软线（32 MiB）也不参与——那是 documentSizeNotice 的事。
export function documentReject(file) {
  const size = Number(file?.size);
  if (!Number.isFinite(size)) return "";
  if (size <= 0) return "空文件无法上传";
  if (size > DOCUMENT_MAX_BYTES) {
    return `文件超过 ${Math.round(DOCUMENT_MAX_BYTES / (1 << 20))} MB 上限`;
  }
  return "";
}

// documentSizeNotice 给出**软线提示**（未超过软线时返回空串）。
//
// 它和 documentReject 的分工是本轮的核心口径：软线只提示、照常上传；硬线才拒。
// 文案里的数字与 Go 侧 `dto.DocumentFormatSpec.SizeNotice` 同源（32 MiB 软线、
// 官网纯文本档 32 MiB / 文本内容 8 MiB）。
export function documentSizeNotice(file) {
  const size = Number(file?.size);
  if (!Number.isFinite(size) || size <= DOCUMENT_SOFT_LIMIT_BYTES) return "";
  const megabytes = (size / (1 << 20)).toFixed(1);
  return `「${String(file?.name ?? "").trim() || "文件"}」${megabytes} MB 超过软线 ${Math.round(DOCUMENT_SOFT_LIMIT_BYTES / (1 << 20))} MB，已照常附上；模型侧可能截断或拒收`;
}

// documentName 给出提交给后端的落盘名。
//
// 只有**规范扩展名唯一**的类型才改写扩展名（xlsx/docx/pptx/pdf/csv），其余保留
// 原扩展名：把 `main.go` 写成 `main.txt`、把 `.exe` 写成 `.bin` 会让"用默认程序
// 打开"失去唯一线索。完全没有扩展名时按类型补一个（text/plain → .txt）。
export function documentName(file, now = Date.now()) {
  const mime = documentMime(file);
  const normalized = DOCUMENT_MIME_EXTENSIONS[mime] || "";
  const original = fileExtension(file?.name);
  const extension = normalized || original || documentMimeSuffix(mime);
  return attachmentComposedName(file, extension, "document", now);
}

// documentMimeSuffix 给"没有扩展名"的文件补一个类型后缀（拿不准时留空）。
function documentMimeSuffix(mime) {
  switch (mime) {
    case "text/markdown":
      return ".md";
    case "text/plain":
      return ".txt";
    default:
      return "";
  }
}

// documentFiles 从一次 drop / paste 的载荷里挑出**文档文件**（保持原顺序）。
// 与 attachmentFiles 各认领各的：一个载荷里同时有图片与文档时两边都拿自己那份。
export function documentFiles(source) {
  return fileList(source).filter(file => attachmentKindOf(file) === "document");
}

// unsupportedAttachmentFiles 挑出"既不是图片也不是文档"的文件，供调用方给
// 「不支持」提示。判据复用 attachmentKindOf，不另写一套。
export function unsupportedAttachmentFiles(source) {
  return fileList(source).filter(file => attachmentKindOf(file) === "");
}

// composerFileKey 是"同一份文件"的凭据：名字 + 字节数 + 最后修改时间。
//
// 它同时服务两处：上传前挡重复文档（documentIsDuplicate）与 Wails 原生 / HTML5
// 双通道去重（createComposerDropLedger）。判据只在这里写一次——两处各自实现一套
// 键格式，迟早会在"包含路径分隔符 / 缺 lastModified"上漂移。
export function composerFileKey(file) {
  const name = String(file?.name ?? "").trim();
  const size = Number(file?.size) || 0;
  const modified = Number(file?.lastModified) || 0;
  return `${name}|${size}|${modified}`;
}

// documentFileKey 是文档上传前的去重键；与双通道去重共用 composerFileKey。
export function documentFileKey(file) {
  return composerFileKey(file);
}

// ── Wails 原生投放 / 降级链 ────────────────────────────────────────────────
//
// 微信等应用拖出来的可能是"虚拟文件"：既没有 CF_HDROP 路径，也可能没有 File
// 字节。Wails 原生 OnFileDrop 与 HTML5 drop 也可能同时看到同一份真实文件。
// 这一节只放纯判据（键、去重账本、诊断字段、人话提示），DOM 与 invoke 在 app.js。

// COMPOSER_DROP_DEDUPE_WINDOW_MS 是双通道去重窗：同一 (名字, 字节数, mtime) 在
// 200ms 内只允许一条通道认领。窗口过后用户重新拖同一份文件是重试，必须放行。
export const COMPOSER_DROP_DEDUPE_WINDOW_MS = 200;

// DROP_URI_LIST_SUMMARY 是"拖进来的是网页链接而不是文件"的提示文案。
// 浏览器的图片 / 链接拖拽只带 text/uri-list、没有字节：那条路必须明确拒绝，
// 不能当工作区路径处理（否则用户会得到一条指向 url 的 read_file 指令）。
export const DROP_URI_LIST_SUMMARY = "不支持拖入网页链接或图片地址：请先把文件保存到本地再拖入";

// COMPOSER_VIRTUAL_FILE_SUMMARY 是降级链的最后一条：没有原生路径、没有 File、
// 也没有可识别的 uri-list（微信虚拟文件常见形态）时，必须告诉用户"先另存为"，
// 不许把一次投放静默吞掉。
export const COMPOSER_VIRTUAL_FILE_SUMMARY = "看起来是微信等应用给出的虚拟文件（没有可读取的本地字节），请先另存为本地文件再拖入";

// composerDropKey 是双通道去重键：与 documentFileKey 同一份实现（名字+字节数+mtime）。
export function composerDropKey(file) {
  return composerFileKey(file);
}

// createComposerDropLedger 建一个 200ms 的"先到先得"账本。
//
// 用法：两条通道（HTML5 drop / Wails 原生回调）在**上传之前**都调用 claim；
// 返回 true 的那一条才继续。这样同一份文件即使被两个事件各看到一次，也只会上传
// 一次——而不是等两趟上传完成后再靠 ref 去重（那时已经传了两遍）。
export function createComposerDropLedger({ windowMs = COMPOSER_DROP_DEDUPE_WINDOW_MS, now = Date.now } = {}) {
  const claims = new Map();
  const timestampOf = () => {
    const value = Number(now());
    return Number.isFinite(value) ? value : 0;
  };
  return {
    claim(file) {
      const key = composerDropKey(file);
      const timestamp = timestampOf();
      const previous = claims.get(key);
      if (previous !== undefined && timestamp - previous < windowMs) return false;
      claims.set(key, timestamp);
      return true;
    },
    has(file) {
      return claims.has(composerDropKey(file));
    },
    clear() {
      claims.clear();
    }
  };
}

// composerDropDiagnostic 记录一次投放的原始形状：types / files.length / items.length。
//
// 为什么必须记：微信虚拟文件的失败现场没有字节、没有 File，只有一个奇怪的 types
// 列表；不把这三个读数打出来，现场只能得到"拖了没反应"，无法判断是链路没接上
// 还是宿主根本不给文件。
export function composerDropDiagnostic(transfer, files = null) {
  const types = Array.from(transfer?.types || []).map(value => String(value));
  const list = files === null || files === undefined
    ? Array.from(transfer?.files || [])
    : Array.from(files);
  return {
    types,
    fileCount: list.length,
    itemCount: Array.from(transfer?.items || []).length,
    uriList: types.includes("text/uri-list")
  };
}

// composerDropFallback 给降级链的**最后一条**提示（返回空串 = 由其它链处理）。
//
// 顺序与产品口径一致：有真实文件 → 附件链自己处理；有可识别的工作区路径载荷 →
// 交给 dropPlan；只有 uri-list → 链接提示；其余（微信虚拟文件 / 空载荷）→ 明确
// 告诉用户先另存为。
export function composerDropFallback({ diagnostic, hasWorkspacePlan = false } = {}) {
  if (!diagnostic || hasWorkspacePlan) return "";
  if (diagnostic.fileCount > 0) return "";
  if (diagnostic.uriList) return DROP_URI_LIST_SUMMARY;
  return COMPOSER_VIRTUAL_FILE_SUMMARY;
}

// composerPathFailureMessage 是原生路径读取失败（不存在 / 被占用 / 虚拟文件）的
// 统一提示：必须带文件名与原因，不能只留一句"上传失败"。
export function composerPathFailureMessage(name, error) {
  const label = String(name ?? "").trim() || "文件";
  const reason = String(error?.message || error || "未知错误");
  return `无法读取「${label}」：${reason}（文件可能不存在、被其它程序占用，或微信给的是虚拟文件——请先另存为本地文件再拖入）`;
}

// documentIsDuplicate 判断一组已挂载文档里是否已有同一份文件（上传前闸门）。
export function documentIsDuplicate(file, existing = []) {
  const key = documentFileKey(file);
  return listOf(existing).some(item => item?.fileKey === key);
}

// fileList 把 FileList / 数组 / 类数组统一成数组（attachmentFiles 与 documentFiles
// 共用；避免两条链路各写一份 `Array.isArray ? ... : Array.from`）。
function fileList(source) {
  if (!source) return [];
  return Array.isArray(source) ? source : Array.from(source);
}

// listOf 把可选列表参数收成数组（不修改入参）。
function listOf(list) {
  return Array.isArray(list) ? list : [];
}

// fileExtension 取小写扩展名（含点）；没有扩展名返回空串。
function fileExtension(name) {
  const raw = String(name ?? "");
  const dot = raw.lastIndexOf(".");
  return dot >= 0 ? raw.slice(dot).toLowerCase() : "";
}

// byteView 把 ArrayBuffer / TypedArray / 普通字节数组统一成 Uint8Array；拿不到时
// 返回 null（魔数判据据此"认不出"，不抛错——一次拖拽不该因为形状不对而炸）。
function byteView(bytes) {
  if (!bytes) return null;
  if (bytes instanceof Uint8Array) return bytes;
  if (ArrayBuffer.isView?.(bytes)) return new Uint8Array(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  if (typeof ArrayBuffer !== "undefined" && bytes instanceof ArrayBuffer) return new Uint8Array(bytes);
  if (Array.isArray(bytes)) return Uint8Array.from(bytes);
  return null;
}

// asciiAt 判一段字节是否等于给定 ASCII 文本（大小写敏感，文件头本身就是精确值）。
function asciiAt(view, offset, text) {
  if (view.length < offset + text.length) return false;
  for (let index = 0; index < text.length; index += 1) {
    if (view[offset + index] !== text.charCodeAt(index)) return false;
  }
  return true;
}

// attachmentAdd 把一条已落盘的图片追加进列表（返回**新**列表，不原地改）。
//
// ref 去重是关键：同一张图粘贴两次时后端按内容寻址给出同一个 ref，队列里却会多出
// 第二条——模型会看到两遍同一张图、白吃一次配额。判据放在这一处，调用方不再各自判。
export function attachmentAdd(list, item) {
  const current = Array.isArray(list) ? list : [];
  const ref = String(item?.ref ?? "");
  if (ref === "") return current.slice();
  if (current.some(existing => existing?.ref === ref)) return current.slice();
  if (current.length >= ATTACHMENT_LIMIT) return current.slice();
  return [...current, item];
}

// attachmentRemove 按 ref 移除一条（返回新列表）；不存在时原样返回副本。
export function attachmentRemove(list, ref) {
  const current = Array.isArray(list) ? list : [];
  const target = String(ref ?? "");
  if (target === "") return current.slice();
  return current.filter(item => item?.ref !== target);
}

// attachmentChipHTML 画一枚附件 chip：缩略图 + 移除按钮。
//
// 「不打开的预览」就是这一枚：图以 `blob:` 缩略图留在输入框里，不抢前台、不弹窗；
// 想细看再点它（`data-attachment-open` → app.js 调 Bridge.OpenComposerImage，交给
// 系统默认图片查看器）。
export function attachmentChipHTML(item) {
  const ref = String(item?.ref ?? "");
  if (ref === "") return "";
  const name = String(item?.name ?? "") || "图片";
  const thumb = String(item?.thumbUrl ?? "");
  const media = thumb === ""
    ? `<span class="composer-attachment-thumb is-blank" aria-hidden="true"></span>`
    : `<img class="composer-attachment-thumb" src="${escapeAttr(thumb)}" alt="" draggable="false" />`;
  return `<figure class="composer-attachment" data-attachment="${escapeAttr(ref)}">`
    + `<button class="composer-attachment-open" type="button" data-attachment-open="${escapeAttr(ref)}"`
    + ` title="点击用系统默认查看器打开 ${escapeAttr(name)}" aria-label="打开图片 ${escapeAttr(name)}">`
    + media
    + `</button>`
    + `<button class="composer-attachment-remove" type="button" data-attachment-remove="${escapeAttr(ref)}"`
    + ` title="移除" aria-label="移除图片 ${escapeAttr(name)}">×</button>`
    + `</figure>`;
}

// attachmentStripHTML 把整份附件列表画成一条 chip 条；空列表返回空串（调用方据此
// 整块收起——空条不该吃高度，更不该吃指针）。
export function attachmentStripHTML(list) {
  return (Array.isArray(list) ? list : []).map(attachmentChipHTML).join("");
}

// documentAdd 追加一份已上传的文档（返回**新**列表，不原地改）。
//
// 去重键与图片同口径：后端给的 ref。上传前的重复（同一份文件被拖两次）由
// documentIsDuplicate + fileKey 先挡，ref 去重是第二道闸门。
export function documentAdd(list, item) {
  const current = listOf(list).slice();
  const ref = String(item?.ref ?? "");
  if (ref === "") return current;
  if (current.some(existing => existing?.ref === ref)) return current;
  return [...current, item];
}

// documentRemove 按 ref 移除一条（返回新列表）；不存在时原样返回副本。
export function documentRemove(list, ref) {
  const current = listOf(list);
  const target = String(ref ?? "");
  if (target === "") return current.slice();
  return current.filter(item => item?.ref !== target);
}

// documentKindLabel 给出 chip 上的类型徽标（XLSX / DOCX / PPTX / PDF / CSV / MD）。
//
// 认不出的类型退到**原扩展名大写**（`.go` → GO、`.exe` → EXE），再退到 "FILE"：
// 徽标是"这份文件大概是什么"的提示，不该因为不在老名单里就一律显示 DOC
// （那会让 md / 代码文件看起来像"未知文档"）。
export function documentKindLabel(mime, name = "") {
  const label = DOCUMENT_MIME_LABELS[attachmentMime(mime)];
  if (label) return label;
  const extension = fileExtension(name).replace(/^\./, "");
  if (extension) return extension.toUpperCase().slice(0, 4);
  const normalized = attachmentMime(mime);
  if (normalized === "text/plain") return "TXT";
  return "FILE";
}

// documentSizeLabel 把字节数写成人类可读的大小（chip 上只显示这一档精度）。
export function documentSizeLabel(bytes) {
  const size = Number(bytes);
  if (!Number.isFinite(size) || size <= 0) return "0 B";
  if (size < 1024) return `${Math.round(size)} B`;
  if (size < (1 << 20)) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1 << 20)).toFixed(1)} MB`;
}

// documentChipHTML 画一枚文档 chip：类型徽标 + 名称 + 大小（可选移除按钮）。
//
// 与图片 chip 共用 `.composer-attachment` 外框（视觉同族），但文档没有可打开的
// 本地预览，因此没有 `data-attachment-open`——点 chip 不弹任何东西。
// options.removable 默认 true（输入框里可移除）；对话消息区传 `{ removable: false }`
// 复用同一套芯片与类型徽标，去掉移除按钮并加 `is-readonly`。
export function documentChipHTML(item, options = {}) {
  const ref = String(item?.ref ?? "");
  if (ref === "") return "";
  const removable = options?.removable !== false;
  const name = String(item?.name ?? "") || "文档";
  const label = documentKindLabel(item?.mime_type, name);
  const size = documentSizeLabel(item?.bytes);
  const removeButton = removable
    ? `<button class="composer-attachment-remove" type="button" data-document-remove="${escapeAttr(ref)}"`
      + ` title="移除" aria-label="移除文档 ${escapeAttr(name)}">×</button>`
    : "";
  return `<figure class="composer-attachment is-document${removable ? "" : " is-readonly"}" data-document="${escapeAttr(ref)}">`
    + `<span class="composer-attachment-doc-icon" aria-hidden="true">${escapeAttr(label)}</span>`
    + `<span class="composer-attachment-doc-meta">`
    + `<span class="composer-attachment-doc-name" title="${escapeAttr(name)}">${escapeAttr(name)}</span>`
    + `<span class="composer-attachment-doc-size">${escapeAttr(size)}</span>`
    + `</span>`
    + removeButton
    + `</figure>`;
}

// documentStripHTML 把整份文档列表画成 chip；空列表返回空串（宿主 `:empty` 收起）。
export function documentStripHTML(list, options = {}) {
  return listOf(list).map(item => documentChipHTML(item, options)).join("");
}

// composerPendingChipHTML 画一枚"解析中"的骨架 chip。
//
// 为什么它必须存在：drop / 粘贴之后到后端落盘之间有一段真实等待（读字节 → 编码 →
// 上传）。这段时间里框上如果什么都不出现，用户会以为拖拽没生效，于是再拖一次
// （同一份文件被传两遍）。骨架 chip 先占住位置，上传完成由宿主**原地**替换成
// 对应的真 chip（图片缩略图 / 文档类型徽标），失败则整枚撤掉并提示。
//
// 结构与真 chip 同族：图片沿用 `.composer-attachment` 的 56×56 外框，文档沿用
// `.is-document` 的徽标 + 两行文字；差别只在 `is-pending` 与骨架占位元素——因此
// 替换时布局不跳。动效复用 styles.css 既有的 `conversation-skeleton-sheen`
// 与 `--duration-shimmer`，不新造第二套加载语汇（前端宪法）。
export function composerPendingChipHTML(item) {
  const key = String(item?.key ?? "");
  if (key === "") return "";
  const kind = item?.kind === "document" ? "document" : "image";
  const name = String(item?.name ?? "") || (kind === "document" ? "文档" : "图片");
  const label = `正在解析 ${name}`;
  if (kind === "document") {
    return `<figure class="composer-attachment is-document is-pending" data-pending="${escapeAttr(key)}"`
      + ` data-pending-kind="document" aria-busy="true" title="${escapeAttr(label)}">`
      + `<span class="composer-attachment-doc-icon is-skeleton" aria-hidden="true"></span>`
      + `<span class="composer-attachment-doc-meta">`
      + `<span class="composer-attachment-doc-name is-skeleton" aria-hidden="true"></span>`
      + `<span class="composer-attachment-doc-size is-skeleton" aria-hidden="true"></span>`
      + `</span>`
      + `<span class="sr-only">${escapeAttr(label)}</span>`
      + `</figure>`;
  }
  return `<figure class="composer-attachment is-pending" data-pending="${escapeAttr(key)}"`
    + ` data-pending-kind="image" aria-busy="true" title="${escapeAttr(label)}">`
    + `<span class="composer-attachment-thumb is-skeleton" aria-hidden="true"></span>`
    + `<span class="sr-only">${escapeAttr(label)}</span>`
    + `</figure>`;
}

// composerPendingStripHTML 把整份解析中列表画成骨架条；空列表返回空串。
export function composerPendingStripHTML(list) {
  return listOf(list).map(composerPendingChipHTML).join("");
}

// attachmentThumbUrl 给一条已落盘附件配上缩略图 URL。
//
// 缩略图用**本地字节**的 objectURL，不是再从后端读一遍：图刚从这个进程里出去，
// 渲染层手上就有原件；也正因为它只是个本地 URL，点开时才必须走后端（渲染层拿不到
// 媒体分区里的真实路径）。create 可注入，便于脱离 DOM 单测。
export function attachmentThumbUrl(file, create = defaultObjectURL) {
  if (!file || typeof create !== "function") return "";
  try {
    return String(create(file) || "");
  } catch {
    return "";
  }
}

// defaultObjectURL 是浏览器里的本地 URL 工厂；没有该 API 时返回空串（chip 退化成
// 一个占位方块——预览缺图，但"点开原图"这条路还在）。
function defaultObjectURL(file) {
  if (typeof URL === "undefined" || typeof URL.createObjectURL !== "function") return "";
  return URL.createObjectURL(file);
}

// stamp 给"没有名字的粘贴图"生成一个可读时间戳（人类看得懂，且不含路径字符）。
function stamp(now) {
  const date = new Date(Number(now) || Date.now());
  const pad = value => String(value).padStart(2, "0");
  return `${date.getFullYear()}${pad(date.getMonth() + 1)}${pad(date.getDate())}`
    + `-${pad(date.getHours())}${pad(date.getMinutes())}${pad(date.getSeconds())}`;
}

function escapeAttr(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}
