//go:build !windows

package sandbox

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// restricted_other.go —— Windows 受限令牌 provider 的非 Windows 桩：登记了名字、
// 永远不可用。Manager 的 auto 裁决按 Probe 错误跳过它；显式偏好它在非 Windows
// 上是装配错误（fail fast，不悄悄换成别的 provider）。

// NewRestricted 构造受限令牌 provider 桩（非 Windows：恒不可用）。
func NewRestricted() Provider { return &restrictedUnavailable{} }

type restrictedUnavailable struct{}

func (p *restrictedUnavailable) Name() dto.SandboxProviderName {
	return dto.SandboxProviderWindowsRestricted
}

func (p *restrictedUnavailable) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{}, fmt.Errorf("sandbox restricted: 仅 Windows 平台可用（当前不可用）")
}

func (p *restrictedUnavailable) Start(_ context.Context, _ dto.SandboxSpec, _ dto.SandboxCommand) (Instance, error) {
	return nil, fmt.Errorf("sandbox restricted: 仅 Windows 平台可用")
}
