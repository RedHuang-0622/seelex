//go:build !linux

package sandbox

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bwrap_other.go —— bubblewrap provider 的非 Linux 桩：登记了名字、永远不可用
// （与 restricted_other.go 同款纪律：显式偏好是装配错误，不悄悄替换）。

// NewBwrap 构造 bubblewrap provider 桩（非 Linux：恒不可用）。
func NewBwrap() Provider { return &bwrapUnavailable{} }

type bwrapUnavailable struct{}

func (p *bwrapUnavailable) Name() dto.SandboxProviderName { return dto.SandboxProviderBwrap }

func (p *bwrapUnavailable) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{}, fmt.Errorf("sandbox bwrap: 仅 Linux 平台可用")
}

func (p *bwrapUnavailable) Start(_ context.Context, _ dto.SandboxSpec, _ dto.SandboxCommand) (Instance, error) {
	return nil, fmt.Errorf("sandbox bwrap: 仅 Linux 平台可用")
}
