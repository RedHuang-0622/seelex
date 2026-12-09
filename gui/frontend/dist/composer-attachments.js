// composer-attachments.js — 输入框附件（图片 + 文档）的纯逻辑。
//
// 只做五件事，DOM 与 Bridge 全留在 app.js：
//   1) **收不收**：图片 / 文档各自的白名单、单份字节上限、图片能挂几张（判据只有
//      这一份）。图片与文档是**两条链路**（图片传字节让模型直接看，文档传字节交给
//      文档解析工具），但"收不收"的判据形状刻意保持一致；
//   2) **认不认**：MIME 为空/非图片时按扩展名 + 文件头魔数兜底（微信 / 资源管理器
//      拖出来的文件常常没有 MIME），认不出就返回空种类，由调用方明确提示；
//   3) **叫什么**：把 File 的名字 + MIME 规整成落盘名（扩展名必须与 MIME 一致——
//      扩展名是"用系统默认查看器打开"时系统挑程序的唯一线索）；
//   4) **怎么排**：去重（同一张图粘贴两次不该让模型看两遍；同一份文档重复拖入也不该
//      重复上传）、追加、移除；
//   5) **怎么画**：图片缩略图 chip（不打开的预览：图留在输入框里，点开才交给系统默认
//      查看器）、文档 chip（类型徽标 + 名称 + 大小，没有可打开的预览），以及上传
//      完成前占位的骨架 chip（与真 chip 同一外框，只是内容换成 shimmer 骨架）。
//
// 与 file-drop.js / file-reference.js 的分工：那两条链传的是**工作区相对路径文本**，
// 由 agent 自己去读文件；这里传的是**图片字节**，由模型直接看（后端把字节落进
// 会话媒体分区并挂进下一次请求随图）。两个入口都长在 composer 上，绝不互相替代：
// 图片退化成一条路径 = 把"识别"换成"猜"。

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

// DOCUMENT_MIME_TYPES 是接受的文档类型（M1 只开这四种）。
//
// 与图片白名单同一套纪律：列白名单，不用 `application/*` 全放。浏览器对某些类型
// （尤其从资源管理器拖进来的）会给空 MIME，因此**扩展名兜底**由 documentMime 统一做，
// 调用方不再各自判断。
export const DOCUMENT_MIME_TYPES = [
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  "application/pdf"
];

// DOCUMENT_MAX_BYTES 是单份文档的上传上限（32 MiB）。
//
// 这只是 M1 的**前端闸门**：后端最终上限是文档 100 MiB / 表格 32 MiB，大文件走
// 路径上传是后续批次。前端先按 32 MiB 挡住并在提示里说清楚，避免一次注定被拒的
// base64 往返把整段内存抬起来。
export const DOCUMENT_MAX_BYTES = 32 << 20;

// DOCUMENT_MIME_EXTENSIONS / DOCUMENT_EXTENSION_MIMES 是同一份映射的两个方向。
// 落盘名用前者（扩展名按 MIME 归一），空 MIME 兜底用后者（按扩展名认类型）。
const DOCUMENT_MIME_EXTENSIONS = {
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
  "application/pdf": ".pdf"
};
const DOCUMENT_EXTENSION_MIMES = {
  ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  ".pdf": "application/pdf"
};

// DOCUMENT_MIME_LABELS 只服务 chip 上的类型徽标（短、可读，不是 MIME 全文）。
const DOCUMENT_MIME_LABELS = {
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "XLSX",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "DOCX",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": "PPTX",
  "application/pdf": "PDF"
};

// DOCUMENT_ACCEPT 直接给文件选择器用（扩展名列表，WebView2 与浏览器都认）。
export const DOCUMENT_ACCEPT = Object.keys(DOCUMENT_EXTENSION_MIMES).join(",");

// SUPPORTED_ATTACHMENT_SUMMARY 是"不支持"提示的统一文案：必须同时列出图片与文档，
// 否则用户只看得到一半白名单（拖进一个 .txt 时最容易误以为是前端坏了）。
export const SUPPORTED_ATTACHMENT_SUMMARY = "只支持图片（png / jpeg / webp / gif / bmp）与文档（xlsx / docx / pptx / pdf）";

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

// attachmentKindOf 判定一条载荷走哪条链："image" / "document" / ""（不支持）。
// 判据顺序固定：图片（MIME → 扩展名 → 魔数）优先，其次文档；两条链的白名单各自
// 独立，这里只做"谁认领"，不复制各自的类型表。
export function attachmentKindOf(file, bytes = null) {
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

// documentMime 归一一份文档的类型：先信 MIME 白名单，MIME 缺失或不是白名单里的
// 文档类型时**按扩展名兜底**（浏览器从资源管理器拖拽常给空 MIME 或
// application/octet-stream）。无法识别时返回空串——调用方据此判"不是文档"。
export function documentMime(file) {
  const mime = attachmentMime(file?.type);
  if (DOCUMENT_MIME_TYPES.includes(mime)) return mime;
  const extension = fileExtension(file?.name);
  return DOCUMENT_EXTENSION_MIMES[extension] || "";
}

// documentIsDocument 判定一份文件是否走文档链路（扩展名兜底也在这里，调用方
// 不再自己拼 MIME 表）。
export function documentIsDocument(file) {
  return documentMime(file) !== "";
}

// documentReject 判定"这份文档收不收"，返回拒绝原因（收下时返回空串）。
// 判据顺序与图片一致：先类型、再大小。空文件在这里就挡掉——后端解析空文档必然
// 失败，前端先给一句能看懂的话，不留一次注定失败的往返。
export function documentReject(file) {
  if (!documentIsDocument(file)) return "只支持 xlsx / docx / pptx / pdf 文档";
  const size = Number(file?.size);
  if (!Number.isFinite(size)) return "";
  if (size <= 0) return "空文件无法上传";
  if (size > DOCUMENT_MAX_BYTES) {
    return `文档超过 ${Math.round(DOCUMENT_MAX_BYTES / (1 << 20))} MB 上限`;
  }
  return "";
}

// documentName 给出提交给后端的落盘名（扩展名按 MIME 归一，空 MIME 时按扩展名
// 兜底出的 MIME 归一）。没有名字时用 `document-<时间戳>`。
export function documentName(file, now = Date.now()) {
  const mime = documentMime(file);
  const extension = DOCUMENT_MIME_EXTENSIONS[mime] || "";
  return attachmentComposedName(file, extension, "document", now);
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

// documentFileKey 是"上传前"的去重键：ref 只有上传回来才有，重复拖同一份文件时
// 不能等两趟上传都完成再靠 ref 去重（那已经重复上传了）。名字 + 字节数 +
// lastModified 足以认出"同一个文件"；拿不到 lastModified（剪贴板）时按 0 处理。
export function documentFileKey(file) {
  const name = String(file?.name ?? "").trim();
  const size = Number(file?.size) || 0;
  const modified = Number(file?.lastModified) || 0;
  return `${name}|${size}|${modified}`;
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

// documentKindLabel 给出 chip 上的类型徽标（XLSX / DOCX / PPTX / PDF）。
export function documentKindLabel(mime) {
  return DOCUMENT_MIME_LABELS[attachmentMime(mime)] || "DOC";
}

// documentSizeLabel 把字节数写成人类可读的大小（chip 上只显示这一档精度）。
export function documentSizeLabel(bytes) {
  const size = Number(bytes);
  if (!Number.isFinite(size) || size <= 0) return "0 B";
  if (size < 1024) return `${Math.round(size)} B`;
  if (size < (1 << 20)) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1 << 20)).toFixed(1)} MB`;
}

// documentChipHTML 画一枚文档 chip：类型徽标 + 名称 + 大小 + 移除按钮。
//
// 与图片 chip 共用 `.composer-attachment` 外框（视觉同族），但文档没有可打开的
// 本地预览，因此没有 `data-attachment-open`——点 chip 不弹任何东西，只有移除。
export function documentChipHTML(item) {
  const ref = String(item?.ref ?? "");
  if (ref === "") return "";
  const name = String(item?.name ?? "") || "文档";
  const label = documentKindLabel(item?.mime_type);
  const size = documentSizeLabel(item?.bytes);
  return `<figure class="composer-attachment is-document" data-document="${escapeAttr(ref)}">`
    + `<span class="composer-attachment-doc-icon" aria-hidden="true">${escapeAttr(label)}</span>`
    + `<span class="composer-attachment-doc-meta">`
    + `<span class="composer-attachment-doc-name" title="${escapeAttr(name)}">${escapeAttr(name)}</span>`
    + `<span class="composer-attachment-doc-size">${escapeAttr(size)}</span>`
    + `</span>`
    + `<button class="composer-attachment-remove" type="button" data-document-remove="${escapeAttr(ref)}"`
    + ` title="移除" aria-label="移除文档 ${escapeAttr(name)}">×</button>`
    + `</figure>`;
}

// documentStripHTML 把整份文档列表画成 chip；空列表返回空串（宿主 `:empty` 收起）。
export function documentStripHTML(list) {
  return listOf(list).map(documentChipHTML).join("");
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
