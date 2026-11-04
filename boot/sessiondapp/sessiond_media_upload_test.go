package sessiondapp

import (
	"bytes"
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type mediaAttachFake struct {
	request dto.ComposerImageRequest
}

func (f *mediaAttachFake) AttachUserImage(_ context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error) {
	f.request = request
	return dto.ComposerImage{Ref: "media-ref", Name: request.Name, Bytes: len(request.Data)}, nil
}

func TestMediaUploadBufferStagesChunksAndCallsOwnerOnce(t *testing.T) {
	owner := &mediaAttachFake{}
	buffer := newMediaUploadBuffer(owner)
	first, err := buffer.Stage(context.Background(), contracthub.MediaAttachParams{
		SessionID: "s-1", UploadID: "u-1", Name: "a.png", MimeType: "image/png", Data: []byte("abc"),
	})
	if err != nil || first.Complete || first.Received != 3 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if owner.request.Data != nil {
		t.Fatal("owner called before finish")
	}
	final, err := buffer.Stage(context.Background(), contracthub.MediaAttachParams{
		SessionID: "s-1", UploadID: "u-1", Offset: 3, Finish: true,
		Name: "a.png", MimeType: "image/png", Data: []byte("def"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !final.Complete || final.Image == nil || final.Image.Ref != "media-ref" {
		t.Fatalf("final = %+v", final)
	}
	if !bytes.Equal(owner.request.Data, []byte("abcdef")) {
		t.Fatalf("owner data = %q", owner.request.Data)
	}
}

func TestMediaUploadBufferRejectsOutOfOrderChunks(t *testing.T) {
	buffer := newMediaUploadBuffer(&mediaAttachFake{})
	_, err := buffer.Stage(context.Background(), contracthub.MediaAttachParams{
		SessionID: "s-1", UploadID: "u-1", Offset: 4,
		Name: "a.png", MimeType: "image/png", Data: []byte("x"),
	})
	if err == nil {
		t.Fatal("out-of-order first chunk was accepted")
	}
}
