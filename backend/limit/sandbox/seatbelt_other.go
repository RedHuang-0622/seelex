//go:build !darwin

package sandbox

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// seatbelt_other.go —— Seatbelt provider 的非 darwin 桩：登记了名字、永远不可用
// （与 restricted_other.go 同款纪律：显式偏好是装配错误，不悄悄替换）。

// NewSeatbelt 构造 Seatbelt provider 桩（非 darwin：恒不可用）。
func NewSeatbelt() Provider { return &seatbeltUnavailable{} }

type seatbeltUnavailable struct{}

func (p *seatbeltUnavailable) Name() dto.SandboxProviderName { return dto.SandboxProviderSeatbelt }

func (p *seatbeltUnavailable) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{}, fmt.Errorf("sandbox seatbelt: 仅 macOS 平台可用")
}

func (p *seatbeltUnavailable) Start(_ context.Context, _ dto.SandboxSpec, _ dto.SandboxCommand) (Instance, error) {
	return nil, fmt.Errorf("sandbox seatbelt: 仅 macOS 平台可用")
}
