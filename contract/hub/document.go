package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// document.go —— 输入框文档上传/读取的协议形状（v31 候选，见
// docs/2026-12-03-document-io/contract-freeze.md）。
//
// 与 workspace_write.go 的 media.attach/resolve/read 的关系：分片机制逐格相同
// （upload_id / offset / finish，单帧 512 KiB），但结构与上限独立——文档
// 上限按格式分层（文档 100 MiB、表格/纯文本 32 MiB），且既有图片契约的
// MediaAttachParams 形状一格未动（AGENTS.md §8：不为新能力改写旧 wire）。
//
// 本文件只定义形状与 Validate；落盘、拼接、解析任务由 S1/S5 在宿主侧实现。

// MediaAttachDocumentParams 是一次文档分片上传的一帧。
//
// 同一 upload_id 的后续帧必须重复同一份 Name/MimeType/Kind（解析侧按首帧
// 建任务、按元数据不变校验追加），这与图片分片的既有纪律一致。
type MediaAttachDocumentParams struct {
	SessionID string `json:"session_id"`
	UploadID  string `json:"upload_id"`
	Offset    int    `json:"offset"`
	Finish    bool   `json:"finish,omitempty"`
	Name      string `json:"name"`
	MimeType  string `json:"mime_type"`
	// Kind 固定为 dto.ComposerDocumentKind；其它值显式拒绝，避免文档与
	// 图片在同一个 transfer 名下混写。
	Kind string `json:"kind"`
	Data []byte `json:"data"`
}

// Validate 校验文档分片：必填、非负 offset、固定 Kind、单帧上限与按格式
// 分层的总上限。格式不认得时返回 dto.ErrDocumentFormatUnsupported。
func (p MediaAttachDocumentParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: media.attach_document requires session_id")
	}
	if strings.TrimSpace(p.UploadID) == "" {
		return fmt.Errorf("hub: media.attach_document requires upload_id")
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("hub: media.attach_document requires name")
	}
	if strings.TrimSpace(p.MimeType) == "" {
		return fmt.Errorf("hub: media.attach_document requires mime_type")
	}
	if len(p.Data) == 0 {
		return fmt.Errorf("hub: media.attach_document requires data")
	}
	if p.Offset < 0 {
		return fmt.Errorf("hub: media.attach_document requires non-negative offset")
	}
	if p.Kind != dto.ComposerDocumentKind {
		return fmt.Errorf("hub: media.attach_document requires kind=%q", dto.ComposerDocumentKind)
	}
	spec, err := dto.DocumentFormatOf(p.Name, p.MimeType)
	if err != nil {
		return fmt.Errorf("hub: media.attach_document: %w", err)
	}
	if len(p.Data) > dto.ComposerDocumentChunkBytes {
		return fmt.Errorf("hub: media.attach_document chunk %d exceeds %d bytes",
			len(p.Data), dto.ComposerDocumentChunkBytes)
	}
	if p.Offset+len(p.Data) > spec.MaxBytes {
		return fmt.Errorf("hub: media.attach_document exceeds %s limit %d bytes",
			spec.Format, spec.MaxBytes)
	}
	return nil
}

// MediaAttachDocumentResult 是一帧文档上传的回执。
//
// 非 Finish 帧只带 UploadID（Document 为 nil，omitempty 不落键）；Finish 帧
// 才带已落盘的 ComposerDocument。调用方不得把中间帧当完成。
type MediaAttachDocumentResult struct {
	UploadID string                `json:"upload_id"`
	Document *dto.ComposerDocument `json:"document,omitempty"`
}

// MediaResolveDocumentParams 按 ref 批量取回已落盘文档的元数据。
type MediaResolveDocumentParams struct {
	SessionID string   `json:"session_id"`
	Refs      []string `json:"refs"`
}

// Validate 校验批量读面：会话必填、refs 非空。
func (p MediaResolveDocumentParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || len(p.Refs) == 0 {
		return fmt.Errorf("hub: media.resolve_document requires session_id and refs")
	}
	return nil
}

// MediaReadDocumentParams 按 (session, ref) 读回一份文档的字节。
type MediaReadDocumentParams struct {
	SessionID string `json:"session_id"`
	Ref       string `json:"ref"`
}

// Validate 校验单份读面：会话与 ref 必填。
func (p MediaReadDocumentParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Ref) == "" {
		return fmt.Errorf("hub: media.read_document requires session_id and ref")
	}
	return nil
}
