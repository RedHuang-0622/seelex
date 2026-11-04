package sessiondapp

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type mediaAttachOwner interface {
	AttachUserImage(context.Context, dto.ComposerImageRequest) (dto.ComposerImage, error)
}

type stagedMediaUpload struct {
	params  contracthub.MediaAttachParams
	data    []byte
	updated time.Time
}

type mediaUploadBuffer struct {
	mu      sync.Mutex
	owner   mediaAttachOwner
	now     func() time.Time
	uploads map[string]stagedMediaUpload
}

func newMediaUploadBuffer(owner mediaAttachOwner) *mediaUploadBuffer {
	return &mediaUploadBuffer{owner: owner, now: time.Now, uploads: make(map[string]stagedMediaUpload)}
}

func (b *mediaUploadBuffer) Stage(ctx context.Context, params contracthub.MediaAttachParams) (contracthub.MediaAttachResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.MediaAttachResult{}, err
	}
	key := params.SessionID + "\x00" + params.UploadID
	now := b.now().UTC()
	b.mu.Lock()
	defer b.mu.Unlock()
	for staleKey, upload := range b.uploads {
		if now.Sub(upload.updated) > 10*time.Minute {
			delete(b.uploads, staleKey)
		}
	}
	upload, exists := b.uploads[key]
	if !exists {
		if params.Offset != 0 {
			return contracthub.MediaAttachResult{}, fmt.Errorf("media.attach: new upload must start at offset 0")
		}
		upload = stagedMediaUpload{params: params}
	} else if params.Offset != len(upload.data) {
		return contracthub.MediaAttachResult{}, fmt.Errorf(
			"media.attach: offset %d does not follow received %d", params.Offset, len(upload.data),
		)
	}
	if upload.params.Name != params.Name || upload.params.MimeType != params.MimeType ||
		upload.params.Width != params.Width || upload.params.Height != params.Height {
		delete(b.uploads, key)
		return contracthub.MediaAttachResult{}, fmt.Errorf("media.attach: upload metadata changed between chunks")
	}
	if len(upload.data)+len(params.Data) > dto.ComposerImageMaxBytes {
		delete(b.uploads, key)
		return contracthub.MediaAttachResult{}, fmt.Errorf("media.attach: image exceeds %d bytes", dto.ComposerImageMaxBytes)
	}
	upload.data = append(upload.data, params.Data...)
	upload.updated = now
	if !params.Finish {
		b.uploads[key] = upload
		return contracthub.MediaAttachResult{UploadID: params.UploadID, Received: len(upload.data)}, nil
	}
	delete(b.uploads, key)
	info, err := b.owner.AttachUserImage(ctx, dto.ComposerImageRequest{
		SessionID: params.SessionID, Name: params.Name, MimeType: params.MimeType,
		Width: params.Width, Height: params.Height, Data: upload.data,
	})
	if err != nil {
		return contracthub.MediaAttachResult{}, err
	}
	return contracthub.MediaAttachResult{
		UploadID: params.UploadID, Received: len(upload.data), Complete: true, Image: &info,
	}, nil
}
