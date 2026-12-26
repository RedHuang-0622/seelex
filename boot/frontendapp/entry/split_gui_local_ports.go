//go:build !tui && !im

package entry

import (
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// attachSplitGUILocalPorts 在 GUI 组合根注入仅靠本地文件/配置生效的轻量端口
// （子代理 Role 目录 + Memory v2 运行期限制覆盖层），保持 split_gui_attach.go
// 与 ./gui 生产闭包不直接依赖 backend/kernel 实现。
func attachSplitGUILocalPorts(deps *gui.Dependencies, storePath string) {
	if deps == nil {
		return
	}
	userAgentsDir := ""
	if trimmed := strings.TrimSpace(storePath); trimmed != "" {
		userAgentsDir = filepath.Join(filepath.Dir(trimmed), "agents")
	}
	if reg, regErr := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userAgentsDir, ""); regErr == nil {
		deps.AgentProfiles = reg
	}
	deps.MemoryConsolidation = localMemoryConsolidationPort{}
}

type localMemoryConsolidationPort struct{}

func (localMemoryConsolidationPort) MemoryConsolidationSettings(dataRoot string) (dto.MemoryConsolidationConfig, error) {
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	if trimmed := strings.TrimSpace(dataRoot); trimmed != "" {
		ov := overlay.Read(overlay.Path(trimmed))
		if ov.MemoryConsolidationEnabled != nil {
			cfg.Enabled = *ov.MemoryConsolidationEnabled
			limit.SetMemoryConsolidationEnabled(cfg.Enabled)
		}
	}
	return cfg, nil
}

func (localMemoryConsolidationPort) SetMemoryConsolidationEnabled(dataRoot string, enabled bool) (dto.MemoryConsolidationConfig, error) {
	if trimmed := strings.TrimSpace(dataRoot); trimmed != "" {
		if err := overlay.WriteMemoryConsolidationEnabled(overlay.Path(trimmed), enabled); err != nil {
			return dto.MemoryConsolidationConfig{}, err
		}
	}
	limit.SetMemoryConsolidationEnabled(enabled)
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	cfg.Enabled = enabled
	return cfg, nil
}
