package sessiondapp

// sessiond_media_upload.go —— 分片上传的**唯一**簿记 + 图片附件的那一格。
//
// 图片与文档共用同一套分片纪律（upload_id / offset / finish、同一 transfer 的
// 元数据不许变、10 分钟过期回收、按种类上限），所以累积器只写一份
// （uploadChunkAccumulator）。两个调用方只在四处不同：错误文案前缀（label）、
// 上限（maxBytes）、"元数据不变"的判据（fingerprint）和 finish 后的落盘回调。
//
// 为什么不把整个 Stage 合并成"带结果包装的通用上传"：图片回执是
// MediaAttachResult（含 Received/Complete），文档回执是 MediaAttachDocumentResult
// （含 Document）——回执形状是两套契约，合并就得在中间再造一个"某种附件"的
// 联合体，正是 AGENTS.md §8 禁止的第二份判据。累积器共享、回执各自成形。

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type mediaAttachOwner interface {
	AttachUserImage(context.Context, dto.ComposerImageRequest) (dto.ComposerImage, error)
}

// uploadChunkFrame 是分片累积器的一帧输入。
type uploadChunkFrame struct {
	// label 是错误文案前缀（`media.attach` / `media.attach_document`）。
	label string
	// subject 是超限文案里的主语（`image` / 格式名），让错误说清是哪种附件。
	subject string
	// fingerprint 是"同一 upload_id 的元数据必须逐帧不变"的判据。
	fingerprint string
	offset      int
	data        []byte
	maxBytes    int
	finish      bool
}

// uploadChunkOutcome 是一帧累积的回执（Data 只在 finish 帧非 nil）。
type uploadChunkOutcome struct {
	received int
	data     []byte
}

type stagedUploadChunk struct {
	fingerprint string
	data        []byte
	updated     time.Time
}

// uploadChunkAccumulator 是分片累积的唯一实现。
type uploadChunkAccumulator struct {
	mu      sync.Mutex
	now     func() time.Time
	uploads map[string]stagedUploadChunk
}

func newUploadChunkAccumulator() *uploadChunkAccumulator {
	return &uploadChunkAccumulator{now: time.Now, uploads: make(map[string]stagedUploadChunk)}
}

// uploadChunkKey 是同一会话内一次 transfer 的身份：跨会话同名的 upload_id
// 不得拼在一起。
func uploadChunkKey(sessionID, uploadID string) string {
	return sessionID + "\x00" + uploadID
}

// Append 累积一帧：
//   - 非 finish 帧返回已收字节数；
//   - finish 帧返回**完整**字节，并在交付前把这一笔从表里摘掉（重试不会命中
//     上一笔半成品；落盘失败时调用方已经拿不到那半份数据）。
func (a *uploadChunkAccumulator) Append(key string, frame uploadChunkFrame) (uploadChunkOutcome, error) {
	now := a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	for staleKey, upload := range a.uploads {
		if now.Sub(upload.updated) > 10*time.Minute {
			delete(a.uploads, staleKey)
		}
	}
	upload, exists := a.uploads[key]
	if !exists {
		if frame.offset != 0 {
			return uploadChunkOutcome{}, fmt.Errorf("%s: new upload must start at offset 0", frame.label)
		}
		upload = stagedUploadChunk{fingerprint: frame.fingerprint}
	} else if frame.offset != len(upload.data) {
		return uploadChunkOutcome{}, fmt.Errorf(
			"%s: offset %d does not follow received %d", frame.label, frame.offset, len(upload.data),
		)
	}
	if upload.fingerprint != frame.fingerprint {
		delete(a.uploads, key)
		return uploadChunkOutcome{}, fmt.Errorf("%s: upload metadata changed between chunks", frame.label)
	}
	if len(upload.data)+len(frame.data) > frame.maxBytes {
		delete(a.uploads, key)
		return uploadChunkOutcome{}, fmt.Errorf(
			"%s: %s exceeds %d bytes", frame.label, frame.subject, frame.maxBytes)
	}
	upload.data = append(upload.data, frame.data...)
	upload.updated = now
	if !frame.finish {
		a.uploads[key] = upload
		return uploadChunkOutcome{received: len(upload.data)}, nil
	}
	delete(a.uploads, key)
	return uploadChunkOutcome{received: len(upload.data), data: upload.data}, nil
}

// mediaUploadBuffer 是图片附件的分片缓冲（累积器 + 落盘回调）。
type mediaUploadBuffer struct {
	owner  mediaAttachOwner
	chunks *uploadChunkAccumulator
}

func newMediaUploadBuffer(owner mediaAttachOwner) *mediaUploadBuffer {
	return &mediaUploadBuffer{owner: owner, chunks: newUploadChunkAccumulator()}
}

func (b *mediaUploadBuffer) Stage(ctx context.Context, params contracthub.MediaAttachParams) (contracthub.MediaAttachResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.MediaAttachResult{}, err
	}
	outcome, err := b.chunks.Append(uploadChunkKey(params.SessionID, params.UploadID), uploadChunkFrame{
		label:       "media.attach",
		subject:     "image",
		fingerprint: imageUploadFingerprint(params),
		offset:      params.Offset,
		data:        params.Data,
		maxBytes:    dto.ComposerImageMaxBytes,
		finish:      params.Finish,
	})
	if err != nil {
		return contracthub.MediaAttachResult{}, err
	}
	if !params.Finish {
		return contracthub.MediaAttachResult{UploadID: params.UploadID, Received: outcome.received}, nil
	}
	info, err := b.owner.AttachUserImage(ctx, dto.ComposerImageRequest{
		SessionID: params.SessionID, Name: params.Name, MimeType: params.MimeType,
		Width: params.Width, Height: params.Height, Data: outcome.data,
	})
	if err != nil {
		return contracthub.MediaAttachResult{}, err
	}
	return contracthub.MediaAttachResult{
		UploadID: params.UploadID, Received: outcome.received, Complete: true, Image: &info,
	}, nil
}

// imageUploadFingerprint 是图片分片"元数据不变"的判据（与旧实现逐字段
// 比较等价：Name/MimeType/Width/Height，分隔符取不会出现在文件名里的 \x00）。
func imageUploadFingerprint(params contracthub.MediaAttachParams) string {
	return params.Name + "\x00" + params.MimeType + "\x00" +
		strconv.Itoa(params.Width) + "\x00" + strconv.Itoa(params.Height)
}
