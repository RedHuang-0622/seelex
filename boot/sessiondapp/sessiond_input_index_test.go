package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type fakeInputIndexProvider struct {
	sessionID string
	index     protocol.SessionInputIndex
	err       error
}

func (p *fakeInputIndexProvider) SessionInputIndex(sessionID string) (protocol.SessionInputIndex, error) {
	p.sessionID = sessionID
	return p.index, p.err
}

// TestSessionInputIndexHandlerForwardsToApplication 钉住执行体只做解参与转发：
// application 的窗口/摘要/loaded 原样回给板子，不在这里重算。
func TestSessionInputIndexHandlerForwardsToApplication(t *testing.T) {
	provider := &fakeInputIndexProvider{index: protocol.SessionInputIndex{
		Total: 738, InputCount: 1,
		Items: []protocol.SessionInputIndexRow{{Round: 1, MessageID: "m-1", Seq: 3, Summary: "q"}},
	}}
	handler := sessionInputIndexHandler(provider)
	out, err := handler(context.Background(), json.RawMessage(`{"session_id":" s-1 "}`))
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if provider.sessionID != "s-1" {
		t.Fatalf("sessionID = %q，期望 trim 后 s-1", provider.sessionID)
	}
	index, ok := out.(protocol.SessionInputIndex)
	if !ok {
		t.Fatalf("回执类型 = %T，期望 protocol.SessionInputIndex", out)
	}
	if index.Total != 738 || index.InputCount != 1 || len(index.Items) != 1 {
		t.Fatalf("回执 = %+v", index)
	}
}

// TestSessionInputIndexHandlerRejectsMissingID 钉住坏参数：空 session_id 显式报错，
// 不把空串交给 application 去"查出空索引"。
func TestSessionInputIndexHandlerRejectsMissingID(t *testing.T) {
	provider := &fakeInputIndexProvider{}
	handler := sessionInputIndexHandler(provider)
	if _, err := handler(context.Background(), json.RawMessage(`{"session_id":" "}`)); err == nil {
		t.Fatal("空 session_id 应当报错")
	}
	if provider.sessionID != "" {
		t.Fatalf("空 id 不应调到 application，实际 %q", provider.sessionID)
	}
}

// TestSessionInputIndexHandlerSurfacesProviderError 钉住错误不吞：application 的
// 失败原样交回板子，由 readFailure 映射。
func TestSessionInputIndexHandlerSurfacesProviderError(t *testing.T) {
	sentinel := errors.New("application failed")
	handler := sessionInputIndexHandler(&fakeInputIndexProvider{err: sentinel})
	_, err := handler(context.Background(), json.RawMessage(`{"session_id":"s-1"}`))
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v，期望原样上抛 %v", err, sentinel)
	}
}
