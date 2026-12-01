package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// Dots 是 Dot 注册表的驱动读面（owner：板子的 `<数据根>/dot` 注册表，v26）。
//
// 两个消费方：
//   - im 驱动：按渠道反查 Dot（路由查找索引；唯一键仍是 DotID）；
//   - GUI Dot 管理面板：列表 + 预算读数（写面 dot.edit 走 DotActions，本端口
//     刻意只有读——"管理界面的写"是显式的、要过另一格）。
//
// 端口纪律（port.go 头注）：一个端口一个用例组，不合成宽接口；读面不携带
// 任何业务判据（串线/上限判据都在板侧端口实现里）。
type Dots interface {
	// ListDots 返回全部 Dot 投影与本板的 bound 上限读数（空表不是错误）。
	ListDots(ctx context.Context) ([]dto.DotView, int, error)
}

// DotCatalog 是 Dots 的可选完整目录读口（透传 dot.list 的 InstalledPlugins 等附加目录读数）。
type DotCatalog interface {
	ListDotCatalog(ctx context.Context) (contracthub.DotListResult, error)
}

// DotPointers 是 Dot 任务会话指针与管辖权的驱动面（v29；dot.session.* / dot.share / dot.revoke）。
type DotPointers interface {
	ListDotPointers(ctx context.Context, dotID string) ([]dto.DotPointerView, error)
	DotSessionContinue(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error)
	DotSessionEnd(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error)
	DotSessionDelete(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error)
	DotShare(ctx context.Context, dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error)
	DotRevoke(ctx context.Context, dotID, sessionID, guestDotID string) (dto.DotPointerView, error)
}
