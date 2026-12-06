package assemble

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/backend/tool/io/imageattach"
	toolmedia "github.com/RedHuang-0622/seelex/backend/tool/io/media"
)

type stubCompleter struct{}

func (stubCompleter) Complete(context.Context, []types.Message, []types.Tool) (types.Message, error) {
	return types.Message{}, nil
}

// TestWrapImageAttachmentsWiresMediaLoader 验证装配位置与接线：装配链把
// `media.SessionMedia.Wrap` 的结果装回 `completer`，且随图包装上带着真实媒体分区
// 的 Loader（附件只带 `media:<hash>` 时也能把字节读回来）。媒体域自己的链式行为
// 由 `backend/tool/io/media` 的用例钉住，这里只钉"装配器接上了它"。
func TestWrapImageAttachmentsWiresMediaLoader(t *testing.T) {
	runtime := &Runtime{completer: stubCompleter{}, media: toolmedia.New(nil)}
	runtime.wrapImageAttachments()
	wrapper, ok := runtime.completer.(*imageattach.Wrapper)
	if !ok {
		t.Fatalf("completer 未被随图包装: %T", runtime.completer)
	}
	if wrapper.Loader == nil {
		t.Fatal("随图包装缺少媒体 Loader")
	}
}
