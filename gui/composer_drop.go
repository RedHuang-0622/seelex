package gui

// composer_drop.go —— Wails 原生拖放路径的桥面（OnFileDrop 的 Go 侧）。
//
// 为什么需要这条桥面：HTML5 drop 的 File 在 WebView2 里可能读不到真实字节
// （微信 / 资源管理器给的临时文件、虚拟文件），而 Wails 的 EnableFileDrop 能拿到
// 系统 drop 的**绝对路径**。这条桥面只做四件事：
//
//  1. 校验路径（绝对路径、普通文件；目录 / 符号链接 / 设备一律拒绝）——
//     **不看扩展名**：md、代码文件与任意扩展名都照收（2026-12-11 口径）；
//  2. 当场读字节（不等渲染层，路径随时可能失效）；
//  3. 把字节交给**与 HTML5 完全相同**的媒体面（attachments 的落盘链只有那一份：
//     图片 AttachUserImage、文档 AttachUserDocument）；
//  4. 回一份 (kind, ref, name, mime_type, bytes, size_notice) 给渲染层画 chip。
//
// 它刻意不新开落盘通道、不把 docx/xlsx/pptx 字节内联进消息：消息里仍然只有 ref，
// provider 只拿元数据 / 引用。InspectComposerPath 只读元数据（名字、字节数、mtime、
// 分类），给前端做 (name,size,mtime) + 200ms 的双通道去重——不在读字节之后才发现
// 已经上传过一份。
//
// 大小口径与领域同一份实现（dto.DocumentFormatSpec）：软线 32 MiB 只提示，
// 硬线 100 MiB 才拒。桥面不再有自己的 32 MiB 产品上限。
//
// 越界判据：这里接受的是用户自己拖进来的本地文件，因此不按项目根围栏（截图来自
// 桌面 / 下载目录是正常用法）；"越界"指不是绝对路径、或通过符号链接指向别处。
// 这两类都在打开前拒绝，绝不把路径当成"名字"拼进媒体分区。

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ComposerPathKindImage / ComposerPathKindDocument 是原生路径附件分类的唯二取值。
const (
	ComposerPathKindImage    = "image"
	ComposerPathKindDocument = "document"
)

// composerPathSniffBytes 是文件头嗅探长度（http.DetectContentType 的推荐上限）。
const composerPathSniffBytes = 512

// composerPathImageExtensions 是桥面接受的图片扩展名（防御性白名单）。
//
// 与渲染层 composer-attachments.js 的图片白名单同口径；桥面不能信任渲染层，
// 因此这里再挡一次。真正的格式归属仍由媒体域的 AttachUserImage 判。
var composerPathImageExtensions = map[string]struct{}{
	".png":  {},
	".jpg":  {},
	".jpeg": {},
	".webp": {},
	".gif":  {},
	".bmp":  {},
}

// composerPathImageMIMEs 是嗅探结果的白名单（image/jpg 已在归一时并到 image/jpeg）。
var composerPathImageMIMEs = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
	"image/gif":  {},
	"image/bmp":  {},
}

// ComposerPathInfo 是原生 drop 路径的只读元数据（去重 / 分类用，不含字节）。
//
// 刻意不带 Path：渲染层只需要 (name,size,mtime) 做去重与分类，绝对路径没有下发的
// 必要（与媒体分区路径同一条纪律：路径只在宿主进程内使用）。
type ComposerPathInfo struct {
	Name       string `json:"name"`
	Bytes      int64  `json:"bytes"`
	ModifiedMs int64  `json:"modified_ms"`
	Kind       string `json:"kind"`
	MimeType   string `json:"mime_type"`
	// SizeNotice 是软线提示（空 = 未超过软线）。超过软线**仍然照收**：
	// 它不是拒绝理由，只是"模型侧可能截断"的提醒。
	SizeNotice string `json:"size_notice,omitempty"`
}

// ComposerPathAttachment 是一条已落盘的原生路径附件凭据。
type ComposerPathAttachment struct {
	Kind       string `json:"kind"`
	Ref        string `json:"ref"`
	Name       string `json:"name"`
	MimeType   string `json:"mime_type"`
	Bytes      int    `json:"bytes"`
	SizeNotice string `json:"size_notice,omitempty"`
}

// composerPathFile 是校验 / 分类后的内部形状（不导出：字节与大小线只在这条链上用）。
type composerPathFile struct {
	path       string
	name       string
	size       int64
	modifiedMs int64
	kind       string
	mimeType   string
	maxBytes   int64
	sizeNotice string
}

// InspectComposerPath 读一次路径元数据：名字、字节数、修改时间（毫秒）与分类。
//
// 它是双通道去重的前置步骤：(name,size,mtime) 与 HTML5 File 的
// (name,size,lastModified) 对齐；目录 / 符号链接在这里就报错，原生回调据此给明确
// toast，而不是等 Attach 时才失败。**扩展名不参与拒绝**。
func (bridge *Bridge) InspectComposerPath(path string) (ComposerPathInfo, error) {
	file, err := inspectComposerPath(path)
	if err != nil {
		return ComposerPathInfo{}, err
	}
	return ComposerPathInfo{
		Name:       file.name,
		Bytes:      file.size,
		ModifiedMs: file.modifiedMs,
		Kind:       file.kind,
		MimeType:   file.mimeType,
		SizeNotice: file.sizeNotice,
	}, nil
}

// AttachComposerPath 收下 Wails 原生 drop 给的一个绝对路径。
//
// 字节在这一层读取，随后交给媒体域的**既有**落盘实现；返回的 ref 是前端后续去重、
// 随消息引用与读回缩略图的凭据。路径不回渲染层。
func (bridge *Bridge) AttachComposerPath(sessionID, path string) (ComposerPathAttachment, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ComposerPathAttachment{}, fmt.Errorf("缺少会话 ID，附件无法附上")
	}
	file, err := inspectComposerPath(path)
	if err != nil {
		return ComposerPathAttachment{}, err
	}
	data, err := readComposerPathBytes(file)
	if err != nil {
		return ComposerPathAttachment{}, err
	}
	media := bridge.composerMedia()
	if media == nil {
		return ComposerPathAttachment{}, fmt.Errorf("附件未装配（当前宿主不支持）")
	}
	ctx := bridge.requestContext()
	switch file.kind {
	case ComposerPathKindImage:
		image, err := media.AttachUserImage(ctx, dto.ComposerImageRequest{
			SessionID: sessionID,
			Name:      file.name,
			MimeType:  file.mimeType,
			Data:      data,
		})
		if err != nil {
			return ComposerPathAttachment{}, fmt.Errorf("附加文件「%s」失败：%w", file.name, err)
		}
		return ComposerPathAttachment{
			Kind:     ComposerPathKindImage,
			Ref:      image.Ref,
			Name:     image.Name,
			MimeType: image.MimeType,
			Bytes:    image.Bytes,
		}, nil
	case ComposerPathKindDocument:
		document, err := media.AttachUserDocument(ctx, dto.ComposerDocumentRequest{
			SessionID: sessionID,
			Name:      file.name,
			MimeType:  file.mimeType,
			Kind:      dto.ComposerDocumentKind,
			Data:      data,
		})
		if err != nil {
			return ComposerPathAttachment{}, fmt.Errorf("附加文件「%s」失败：%w", file.name, err)
		}
		return ComposerPathAttachment{
			Kind:       ComposerPathKindDocument,
			Ref:        document.Ref,
			Name:       document.Name,
			MimeType:   document.MimeType,
			Bytes:      document.Bytes,
			SizeNotice: document.SizeNotice,
		}, nil
	default:
		return ComposerPathAttachment{}, fmt.Errorf("文件「%s」不是受支持的附件类型", file.name)
	}
}

// inspectComposerPath 是路径校验与分类的唯一实现（Inspect 与 Attach 共用）。
func inspectComposerPath(path string) (composerPathFile, error) {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return composerPathFile{}, fmt.Errorf("文件路径为空")
	}
	if !filepath.IsAbs(raw) {
		return composerPathFile{}, fmt.Errorf("只接受绝对路径：%q", raw)
	}
	cleaned := filepath.Clean(raw)
	info, err := os.Lstat(cleaned)
	if err != nil {
		return composerPathFile{}, fmt.Errorf("文件不存在或无法访问：%w", err)
	}
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		return composerPathFile{}, fmt.Errorf("不支持符号链接：%s", cleaned)
	case info.IsDir():
		return composerPathFile{}, fmt.Errorf("不支持拖入文件夹：%s", cleaned)
	case !mode.IsRegular():
		return composerPathFile{}, fmt.Errorf("不是普通文件：%s", cleaned)
	case info.Size() <= 0:
		return composerPathFile{}, fmt.Errorf("空文件无法附件：%s", cleaned)
	}

	name := filepath.Base(cleaned)
	extension := strings.ToLower(filepath.Ext(name))
	sniffed, err := sniffComposerPathMIME(cleaned)
	if err != nil {
		return composerPathFile{}, err
	}
	file := composerPathFile{
		path:       cleaned,
		name:       name,
		size:       info.Size(),
		modifiedMs: info.ModTime().UnixMilli(),
	}

	if isComposerPathImage(extension, sniffed) {
		// 以文件头为准而不是扩展名：.png 里装 JPEG 时按真实类型落盘，避免
		// "系统默认查看器按扩展名挑错程序"。
		file.kind = ComposerPathKindImage
		file.mimeType = sniffed
		file.maxBytes = int64(dto.ComposerImageMaxBytes)
	} else {
		// **其余一切都是文档**（2026-12-11 口径）：不再有"白名单之外 = 拒绝"这条
		// 分支。md、代码文件、以及任何没被列过的扩展名都走这里——拖进一份
		// `某某.md` 却被"支持 xlsx/docx/pptx/pdf/csv/txt"挡回来，是本轮要修的那个错。
		//
		// 身份（dto.DocumentFormatOf）只影响展示与落盘扩展名；大小线来自同一份
		// spec（软线 32 MiB 提示 / 硬线 100 MiB 拒绝），桥面不再自设 32 MiB 上限。
		spec := dto.DocumentFormatOf(name, "")
		mimeType := dto.DocumentMIMETypeOf(spec.Format)
		if mimeType == "" || mimeType == "application/octet-stream" {
			// Unknown 一族留一个真实 MIME：文件头嗅探值比恒定的 octet-stream 有用，
			// 且它不参与"收不收"（所以 csv 被嗅成 text/plain 也不会误伤）。
			if sniffed != "" {
				mimeType = sniffed
			}
		}
		file.kind = ComposerPathKindDocument
		file.mimeType = mimeType
		file.maxBytes = int64(spec.MaxBytes)
		file.sizeNotice = spec.SizeNotice(int(info.Size()))
	}
	if file.size > file.maxBytes {
		return composerPathFile{}, fmt.Errorf("「%s」超过 %d 字节上限（文件太大）", name, file.maxBytes)
	}
	return file, nil
}

// isComposerPathImage 判"图片白名单 + 文件头嗅探"：扩展名必须是已知图片扩展名
// （或没有扩展名——微信临时文件名常见），且文件头必须认出受支持的图片。
// 不命中的一律交给 dto.DocumentFormatOf，不在桥面另写文档词表。
func isComposerPathImage(extension, sniffed string) bool {
	if _, supported := composerPathImageMIMEs[sniffed]; !supported {
		return false
	}
	if extension == "" {
		return true
	}
	_, ok := composerPathImageExtensions[extension]
	return ok
}

// sniffComposerPathMIME 读文件头 512 字节交给标准库嗅探（不读整份文件）。
func sniffComposerPathMIME(path string) (string, error) {
	handle, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("文件不存在或无法访问：%w", err)
	}
	defer handle.Close()
	header := make([]byte, composerPathSniffBytes)
	n, err := handle.Read(header)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("读取文件头失败：%w", err)
	}
	return normalizeComposerPathMIME(http.DetectContentType(header[:n])), nil
}

// normalizeComposerPathMIME 去掉 MIME 参数并归并 image/jpg。
func normalizeComposerPathMIME(mimeType string) string {
	value := strings.ToLower(strings.TrimSpace(mimeType))
	if semicolon := strings.IndexByte(value, ';'); semicolon >= 0 {
		value = strings.TrimSpace(value[:semicolon])
	}
	if value == "image/jpg" {
		return "image/jpeg"
	}
	return value
}

// readComposerPathBytes 按分类上限读取整份文件（多读 1 字节用于判超限）。
func readComposerPathBytes(file composerPathFile) ([]byte, error) {
	handle, err := os.Open(file.path)
	if err != nil {
		return nil, fmt.Errorf("文件不存在或无法访问：%w", err)
	}
	defer handle.Close()
	data, err := io.ReadAll(io.LimitReader(handle, file.maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取文件「%s」失败：%w", file.name, err)
	}
	if int64(len(data)) > file.maxBytes {
		return nil, fmt.Errorf("「%s」超过 %d 字节上限", file.name, file.maxBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("「%s」是空文件", file.name)
	}
	return data, nil
}
