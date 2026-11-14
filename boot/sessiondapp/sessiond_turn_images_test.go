package sessiondapp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestTurnContextResolvesAttachmentsIntoImages(t *testing.T) {
	var gotSession string
	var gotRefs []string
	host := &SessiondHost{
		upid: contracthub.UPID{SessionID: "sess-images"},
		opts: HostOptions{
			ResolveImages: func(_ context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
				gotSession = sessionID
				gotRefs = append([]string(nil), refs...)
				return []dto.ComposerImage{{
					Ref: refs[0], Name: "shot.png", MimeType: "image/png", Bytes: 42,
				}}, nil
			},
		},
	}

	ctx, err := host.turnContext(context.Background(), contracthub.HostDeliverParams{
		ClientMsgID: "submit-images",
		Input: contracthub.HostInput{
			Text: "看看这张图", Attachments: []string{"media:shot"},
		},
	})
	if err != nil {
		t.Fatalf("turnContext: %v", err)
	}
	if gotSession != "sess-images" || !reflect.DeepEqual(gotRefs, []string{"media:shot"}) {
		t.Fatalf("resolver got session=%q refs=%v", gotSession, gotRefs)
	}
	if ids := TurnClientMsgIDsFromContext(ctx); !reflect.DeepEqual(ids, []string{"submit-images"}) {
		t.Fatalf("client ids = %v", ids)
	}
	images := turnImagesFromContext(ctx)
	if len(images) != 1 || images[0].Ref != "media:shot" {
		t.Fatalf("images = %+v", images)
	}
}

func TestTurnContextRefusesUnresolvedAttachments(t *testing.T) {
	host := &SessiondHost{
		upid: contracthub.UPID{SessionID: "sess-images"},
		opts: HostOptions{
			ResolveImages: func(context.Context, string, []string) ([]dto.ComposerImage, error) {
				return nil, errors.New("ref not found")
			},
		},
	}

	if _, err := host.turnContext(context.Background(), contracthub.HostDeliverParams{
		Input: contracthub.HostInput{Text: "看图", Attachments: []string{"media:missing"}},
	}); err == nil {
		t.Fatal("无法解析的附件不能让回合降级成纯文本")
	}
}

func TestTurnContextRequiresMediaResolverForAttachments(t *testing.T) {
	host := &SessiondHost{upid: contracthub.UPID{SessionID: "sess-images"}}
	if _, err := host.turnContext(context.Background(), contracthub.HostDeliverParams{
		Input: contracthub.HostInput{Text: "看图", Attachments: []string{"media:shot"}},
	}); err == nil {
		t.Fatal("宿主没有媒体解析面时必须失败")
	}
}
