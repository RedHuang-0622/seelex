package media

// 输入框文档附件（xlsx / docx / pptx / pdf / csv / txt）：落盘、解析与读回。
//
// 为什么与图片同处媒体域、共用 Host：文档和图片一样属于**会话**，落盘位置、归属
// 解析与错误语义都只能有一份；差别只在「收哪些格式、各自多大」——那条判据已冻结
// 在 contract/dto.DocumentFormatOf，这里只消费、不复写。文档不挂「下一次请求随附」
// 队列：它进的是解析任务，不是随图通道，因此本文件不碰 imageattach。
//
// 与图片面刻意不并的地方：图片按 MIME 白名单归一扩展名（imageName），文档的扩展名
// 来自 dto 判出的格式（documentName）——两份扩展名来源不同、会各自漂移，合并只会
// 在中间再造一张表。

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	bridgecomputer "github.com/RedHuang-0622/seelex/backend/tool/computer"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storeartifact "github.com/RedHuang-0622/seelex/store/artifact"
)

// AttachUserDocument 把用户从输入框附上来的文档落进该会话的媒体分区。
//
// 会话由请求显式给出（与 AttachUserImage 同一口径：同一时刻可能有多个会话在跑，
// 这份文档属于用户正在编辑的那个）。格式与上限只由 dto.DocumentFormatOf 判定；
// 落盘仍走 storeMedia 这**唯一**一条写入路径，归属解析与图片面完全相同。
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
	spec, err := dto.DocumentFormatOf(request.Name, request.MimeType)
	if err != nil {
		return dto.ComposerDocument{}, fmt.Errorf("composer: 不支持的文档格式：%w", err)
	}
	// 落盘资产必须带 MIME（存储侧要求 name/mime/bytes 三者齐全）。判据允许只用
	// 扩展名认出格式，但宿主链路本来就要求上报 MIME；缺失时不猜一个——猜错会让
	// 后续解析按错误类型处理。
	mimeType := strings.ToLower(strings.TrimSpace(request.MimeType))
	if mimeType == "" {
		return dto.ComposerDocument{}, errors.New("composer: 缺少文档 MIME 类型，文档无法落盘")
	}
	if len(request.Data) == 0 {
		return dto.ComposerDocument{}, errors.New("composer: 文档内容为空")
	}
	if len(request.Data) > spec.MaxBytes {
		return dto.ComposerDocument{}, fmt.Errorf(
			"composer: 文档 %d bytes 超过 %s 格式上限 %d bytes",
			len(request.Data), spec.Format, spec.MaxBytes,
		)
	}
	name := documentName(request.Name, spec.Format)
	stored, err := m.storeMedia(ctx, sessionID, bridgecomputer.MediaAsset{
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
		Ref:      stored.Ref,
		Name:     name,
		MimeType: mimeType,
		Bytes:    stored.Bytes,
		Kind:     dto.ComposerDocumentKind,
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
		return nil, nil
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
		})
	}
	if len(documents) == 0 {
		return nil, nil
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

// documentName 给出落盘名：保留用户给的文件名主干，扩展名按判出的格式归一。
//
// 与 imageName 形状相似但刻意不合并：图片的扩展名来自 MIME 白名单，文档的扩展名
// 来自 dto.DocumentFormatOf 的格式身份——两件事的来源与漂移方向都不同。
func documentName(raw string, format dto.DocumentFormat) string {
	base := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stem = strings.TrimSpace(stem)
	if stem == "" || stem == "." {
		stem = "document"
	}
	return stem + "." + string(format)
}
