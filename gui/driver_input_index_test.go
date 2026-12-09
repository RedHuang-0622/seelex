package gui

import (
	"context"
	"errors"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type fakeCatalogWithInputIndex struct{}

func (fakeCatalogWithInputIndex) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return nil, nil
}

func (fakeCatalogWithInputIndex) SessionInputIndex(_ context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	return protocol.SessionInputIndex{SessionID: sessionID, Total: 738, InputCount: 27}, nil
}

type fakeCatalogWithoutInputIndex struct{}

func (fakeCatalogWithoutInputIndex) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return nil, nil
}

// TestDriverSessionInputIndexUsesCatalogReader 钉住 split 接线：catalog 满足可选
// 读面时直接转发，不再 Unwired。
func TestDriverSessionInputIndexUsesCatalogReader(t *testing.T) {
	catalog := &driverSessionCatalog{catalog: fakeCatalogWithInputIndex{}}
	index, err := catalog.SessionInputIndex(context.Background(), "s-1")
	if err != nil {
		t.Fatalf("SessionInputIndex: %v", err)
	}
	if index.SessionID != "s-1" || index.Total != 738 || index.InputCount != 27 {
		t.Fatalf("index = %+v", index)
	}
}

// TestDriverSessionInputIndexWithoutReaderIsExplicit 钉住旧宿主/测试替身：没有
// 可选读面时显式 UnwiredError，不回空索引。
func TestDriverSessionInputIndexWithoutReaderIsExplicit(t *testing.T) {
	catalog := &driverSessionCatalog{catalog: fakeCatalogWithoutInputIndex{}}
	_, err := catalog.SessionInputIndex(context.Background(), "s-1")
	var unwired *UnwiredError
	if !errors.As(err, &unwired) {
		t.Fatalf("err = %v，期望 *UnwiredError", err)
	}
}
