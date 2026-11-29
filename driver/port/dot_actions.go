package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// DotActions 是 Dot 注册表的**显式写面**（v26；owner：板子的 dot.edit，业务判据
// ——渠道防串线 / master 唯一 / N4 上限 / 会话活性——都在板侧，本端口只翻译）。
//
// 与只读的 `Dots`（dots.go）分开成两个端口：读是"谁都可能的浏览"，写是"管理
// 动作"（每条都是显式命令，op 词表见 contract/hub/dot.go）。
type DotActions interface {
	DotCreate(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error)
	DotDelete(ctx context.Context, id string) (dto.DotView, error)
	DotBindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error)
	DotUnbindChannel(ctx context.Context, id string) (dto.DotView, error)
	// DotUpdate 是 dot.edit update（v30 M1 契约 / M4 面板消费）：干净编辑身份包、
	// 自定义提示词与多项目路由说明，不动渠道与 master 绑定。
	DotUpdate(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error)
	DotStart(ctx context.Context, id string) (dto.DotView, error)
	DotStop(ctx context.Context, id string) (dto.DotView, error)
}
