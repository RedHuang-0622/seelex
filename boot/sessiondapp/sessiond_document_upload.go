package sessiondapp

// sessiond_document_upload.go —— 文档附件的分片缓冲（v31）。
//
// 分片簿记不在这里：offset 连续性、同一 transfer 的元数据不变、10 分钟过期、
// 总量上限都由 uploadChunkAccumulator（sessiond_media_upload.go）唯一实现。
// 本文件只声明文档的四处差异：
//   - 错误文案前缀 `media.attach_document`；
//   - 上限是 dto.DocumentFormatOf 给出的**两条大小线**（软线 32 MiB 只提示、
//     硬线 100 MiB 才拦），与扩展名无关：md / 代码文件与 docx 走同一条线；
//   - "元数据不变"按 Name/MimeType/Kind 判（图片还带宽高）；
//   - finish 后调 AttachUserDocument，回执包成 MediaAttachDocumentResult。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type documentAttachOwner interface {
	AttachUserDocument(context.Context, dto.ComposerDocumentRequest) (dto.ComposerDocument, error)
}

// documentUploadBuffer 是文档附件的分片缓冲：累积器与图片共用，落盘回调不同。
type documentUploadBuffer struct {
	owner  documentAttachOwner
	chunks *uploadChunkAccumulator
}

func newDocumentUploadBuffer(owner documentAttachOwner) *documentUploadBuffer {
	return &documentUploadBuffer{owner: owner, chunks: newUploadChunkAccumulator()}
}

func (b *documentUploadBuffer) Stage(ctx context.Context, params contracthub.MediaAttachDocumentParams) (contracthub.MediaAttachDocumentResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.MediaAttachDocumentResult{}, err
	}
	// Validate 已判过大小线；这里再取一次 spec 只为拿硬线——换算点仍然只有
	// dto.documentFormatSpec 一处，不在这里复制"大小 → 上限"表。
	spec := dto.DocumentFormatOf(params.Name, params.MimeType)
	outcome, err := b.chunks.Append(uploadChunkKey(params.SessionID, params.UploadID), uploadChunkFrame{
		label:       "media.attach_document",
		subject:     string(spec.Format),
		fingerprint: documentUploadFingerprint(params),
		offset:      params.Offset,
		data:        params.Data,
		maxBytes:    spec.MaxBytes,
		finish:      params.Finish,
	})
	if err != nil {
		return contracthub.MediaAttachDocumentResult{}, err
	}
	if !params.Finish {
		return contracthub.MediaAttachDocumentResult{UploadID: params.UploadID}, nil
	}
	document, err := b.owner.AttachUserDocument(ctx, dto.ComposerDocumentRequest{
		SessionID: params.SessionID, Name: params.Name, MimeType: params.MimeType,
		Kind: dto.ComposerDocumentKind, Data: outcome.data,
	})
	if err != nil {
		return contracthub.MediaAttachDocumentResult{}, err
	}
	return contracthub.MediaAttachDocumentResult{UploadID: params.UploadID, Document: &document}, nil
}

// documentUploadFingerprint 是文档分片"元数据不变"的判据：Name/MimeType/Kind。
func documentUploadFingerprint(params contracthub.MediaAttachDocumentParams) string {
	return params.Name + "\x00" + params.MimeType + "\x00" + params.Kind
}
