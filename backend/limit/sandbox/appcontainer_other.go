//go:build !windows

package sandbox

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// appcontainer_other.go —— Windows AppContainer provider 的非 Windows 桩：
// 登记了名字、永远不可用（与 restricted_other.go 同款纪律：显式偏好是装配错误，
// 不悄悄替换）。

// NewAppContainer 构造 AppContainer provider 桩（非 Windows：恒不可用）。
func NewAppContainer() Provider { return &appContainerUnavailable{} }

type appContainerUnavailable struct{}

func (p *appContainerUnavailable) Name() dto.SandboxProviderName {
	return dto.SandboxProviderWindowsAppContainer
}

func (p *appContainerUnavailable) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{}, fmt.Errorf("sandbox appcontainer: 仅 Windows 平台可用")
}

func (p *appContainerUnavailable) Start(_ context.Context, _ dto.SandboxSpec, _ dto.SandboxCommand) (Instance, error) {
	return nil, fmt.Errorf("sandbox appcontainer: 仅 Windows 平台可用")
}
