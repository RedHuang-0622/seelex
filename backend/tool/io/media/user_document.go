package media

// 输入框文档附件（md / 代码 / xlsx / docx / pptx / pdf / csv / txt / 任意文件）：
// 落盘、解析与读回。
//
// 为什么与图片同处媒体域、共用 Host：文档和图片一样属于**会话**，落盘位置、归属
// 解析与错误语义都只能有一份；差别只在「收哪些文件、各自多大」——那条判据已冻结
// 在 contract/dto.DocumentFormatOf，这里只消费、不复写。文档不挂「下一次请求随附」
// 队列：它进的是解析任务，不是随图通道，因此本文件不碰 imageattach。
//
// 口径（2026-12-11）：**不按格式拒绝**。md / 代码文件 / 任何不在老朋友名单里的
// 文件都照收；只有"空文件"与"超过硬线（100 MiB）"两种拒绝，软线（32 MiB）
// 只写进 SizeNotice 提示。
//
// 与图片面刻意不并的地方：图片按 MIME 白名单归一扩展名（imageName），文档的扩展名
// 来自 dto 判出的身份（documentName）——两份扩展名来源不同、会各自漂移，合并只会
// 在中间再造一张表。

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeartifact "github.com/RedHuang-0622/seelex/store/artifact"
)

// AttachUserDocument 把用户从输入框附上来的文档落进该会话的媒体分区。
//
// 会话由请求显式给出（与 AttachUserImage 同一口径：同一时刻可能有多个会话在跑，
// 这份文档属于用户正在编辑的那个）。两条大小线只由 dto.DocumentFormatOf 判定；
// 落盘仍走 storeMedia 这**唯一**一条写入路径，归属解析与图片面完全相同。
//
// 拒绝面只有两条，且都不是格式：空内容、超过硬线。软线只落成 SizeNotice。
func (m *SessionMedia) AttachUserDocument(ctx context.Context, request dto.ComposerDocumentRequest) (dto.ComposerDocument, error) {
	sessionID := strings.TrimSpace(request.SessionID)
	if sessionID == "" {
		return dto.ComposerDocument{}, errors.New("composer: 缺少会话 ID，文档无法落盘")
	}
	if request.Kind != dto.ComposerDocumentKind {
		return dto.ComposerDocument{}, fmt.Errorf(
			"composer: 文档种类 %q 不受支持（必须为 %q）", request.Kind, dto.ComposerDocumentKind,
		)
	}
	// 身份只用于展示与扩展名/MIME 归一，**不构成拒绝**：任何扩展名都收。
	spec := dto.DocumentFormatOf(request.Name, request.MimeType)
	if len(request.Data) == 0 {
		return dto.ComposerDocument{}, errors.New("composer: 文档内容为空")
	}
	if spec.TooLarge(len(request.Data)) {
		return dto.ComposerDocument{}, fmt.Errorf(
			"composer: 文档 %d bytes 超过单份上限 %d bytes（文件太大）",
			len(request.Data), spec.MaxBytes,
		)
	}
	// 落盘资产必须带 MIME（存储侧要求 name/mime/bytes 三者齐全）。上报 MIME 缺失时
	// 按身份兜底，而不是拒绝——缺 MIME 只是"没告诉我们类型"，不是"不能读"。
	format := spec.Format
	if format == dto.DocumentFormatOther && strings.TrimSpace(request.MimeType) == "" && utf8.Valid(request.Data) {
		// 既没有已知扩展名、又没报 MIME 的纯文本（Makefile / LICENSE / .gitignore
		// 这类无扩展名文件）：按**内容**判成文本，而不是给它扣一个 `.bin`。
		// 官网也是同一条口径（格式由文件实际内容判断）。
		format = dto.DocumentFormatTXT
	}
	mimeType := strings.ToLower(strings.TrimSpace(request.MimeType))
	if mimeType == "" {
		mimeType = dto.DocumentMIMETypeOf(format)
	}
	name := documentName(request.Name, format)
	stored, err := m.storeMedia(ctx, sessionID, dto.MediaAsset{
		Name:     name,
		MimeType: mimeType,
		Kind:     dto.ComposerDocumentKind,
		Data:     request.Data,
	})
	if err != nil {
		return dto.ComposerDocument{}, err
	}
	if stored.Name != "" {
		name = stored.Name
	}
	return dto.ComposerDocument{
		Ref:        stored.Ref,
		Name:       name,
		MimeType:   mimeType,
		Bytes:      stored.Bytes,
		Kind:       dto.ComposerDocumentKind,
		SizeNotice: spec.SizeNotice(stored.Bytes),
	}, nil
}

// ResolveUserDocuments 把一批「输入框附件 ref」解析成这条用户消息随行的文档展示
// 元数据（写进用户消息行，见 protocol.TranscriptEvent 的文档字段）。
//
// 判据与 ResolveUserImages 同一口径：ref 必须在这个会话自己的媒体分区里，有一个
// 不存在就整条失败（消息里少一份文档比"标了文档但打不开"更容易被发现）；顺序按
// 调用方给的顺序保留、按 ref 去重、空串跳过。只读 meta 文件，不把整份文档读进内存。
func (m *SessionMedia) ResolveUserDocuments(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerDocument, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, errors.New("composer: 缺少会话 ID，无法解析文档附件")
	}
	if m == nil || m.host == nil {
		return nil, errors.New("media: 会话存储未装配")
	}
	if len(refs) == 0 {
		// 契约：无文档附件时返回 nil 切片（见 TestResolveUserDocumentsBuildsMessageMetadata）。
		var noDocuments []dto.ComposerDocument
		return noDocuments, nil
	}
	documents := make([]dto.ComposerDocument, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		// 与其它读面同一口径：绑定可能在文档落盘之后才建立，先在当前绑定分区找，
		// 找不到再回默认项目分区找一次。
		item, err := readAcrossProjects(m, ctx, sessionID, func(projectID string) (storeartifact.MediaRef, error) {
			return m.host.MediaMetaWorkspace(ctx, projectID, sessionID, ref)
		})
		if err != nil {
			return nil, fmt.Errorf("composer: 文档 %q 不在本会话媒体分区里：%w", ref, err)
		}
		documents = append(documents, dto.ComposerDocument{
			Ref:      item.Ref,
			Name:     item.Name,
			MimeType: item.MimeType,
			Bytes:    item.Bytes,
			Kind:     item.Kind,
			// 软线提示按落盘字节重算：消息行回读时不该因为当初没落盘提示就丢掉
			// "这份文件偏大"的事实（提示也不参与任何拒绝）。
			SizeNotice: dto.DocumentFormatOf(item.Name, item.MimeType).SizeNotice(item.Bytes),
		})
	}
	if len(documents) == 0 {
		var noDocuments []dto.ComposerDocument
		return noDocuments, nil
	}
	return documents, nil
}

// ReadUserDocument 读回一份已落盘会话文档的字节（预览/解析任务用）。
//
// 它是**只读**通道，与 AttachUserDocument 的写入面分开：路径不回渲染层，字节只能
// 经宿主按 (会话, ref) 读回。读的仍是同一份会话归属解析，因此跨会话/跨项目的 ref
// 在这里读不到。
func (m *SessionMedia) ReadUserDocument(ctx context.Context, sessionID, ref string) (dto.ComposerDocumentData, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return dto.ComposerDocumentData{}, errors.New("composer: 缺少会话 ID，无法读取文档")
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return dto.ComposerDocumentData{}, errors.New("composer: 缺少文档引用，无法读取文档")
	}
	if m == nil || m.host == nil {
		return dto.ComposerDocumentData{}, errors.New("media: 会话存储未装配")
	}
	got, err := readAcrossProjects(m, ctx, sessionID, func(projectID string) (mediaBytes, error) {
		item, data, err := m.host.ReadMediaWorkspace(ctx, projectID, sessionID, ref)
		return mediaBytes{item: item, data: data}, err
	})
	if err != nil {
		return dto.ComposerDocumentData{}, err
	}
	return dto.ComposerDocumentData{
		Ref:      got.item.Ref,
		MimeType: got.item.MimeType,
		Data:     got.data,
	}, nil
}

// documentName 给出落盘名：保留用户给的文件名主干；扩展名按身份归一，
// 归一不出（Code / Other 一族）时**保留原扩展名**。
//
// 与 imageName 形状相似但刻意不合并：图片的扩展名来自 MIME 白名单，文档的扩展名
// 来自 dto.DocumentFormatOf 的身份——两件事的来源与漂移方向都不同。
//
// 为什么 Code/Other 不改写扩展名：把 `main.go` 落成 `main.code`（更糟的是把
// `.zip` 落成 `.other`）会让"用系统默认程序打开"失去唯一线索，也会让用户看不出
// 自己传的是哪种文件。只有能给出**更好的**规范名时才改写。
func documentName(raw string, format dto.DocumentFormat) string {
	base := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	extension := filepath.Ext(base)
	stem := strings.TrimSpace(strings.TrimSuffix(base, extension))
	if stem == "" || stem == "." {
		stem = "document"
	}
	if canonical := dto.DocumentExtensionOf(format); canonical != "" {
		return stem + "." + canonical
	}
	extension = strings.ToLower(strings.TrimSpace(extension))
	if extension == "" || extension == "." {
		// 没有扩展名：按身份的规范 MIME 后缀兜底，至少让系统知道往哪个程序送。
		return stem + containerExtensionOf(format)
	}
	return stem + extension
}

// containerExtensionOf 给"没有扩展名"的文件补一个容器后缀（Code/Other 一族用）。
func containerExtensionOf(format dto.DocumentFormat) string {
	switch dto.DocumentMIMETypeOf(format) {
	case "text/plain":
		return ".txt"
	case "text/markdown":
		return ".md"
	default:
		return ".bin"
	}
}
