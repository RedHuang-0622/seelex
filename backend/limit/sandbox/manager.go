package sandbox

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// manager.go —— provider 选择、能力裁决与 fail closed 的唯一落点。
//
// 判定纪律（plan.md 聚合不变式 2/3）：
//   - strict 请求下，能力探测失败或所需能力缺失时，任何进程都不得启动；
//   - 档位、网络、路径、资源与 provider 能力是**一个整体**，只有这里做整体裁决，
//     provider 只实施、不另算一份。
//
// cwd_gate/off 档不做能力裁决：native provider 的能力上限就是"cwd 门禁 + 清洗 +
// 进程树"，它照跑并把 Degraded 如实上报（诚实迁移）。strict 档在 Windows 上目前
// 必然 fail closed（restricted provider 不实施文件/网络边界）——这是显式的、可见的
// 缺口，等待 v2 AppContainer/WFP，而不是伪装成隔离。

// Config 是 Manager 的装配参数（组合根从 kernel/limit.Limits.Sandbox 解析）。
type Config struct {
	// Mode 是沙箱强制档位（空 = cwd_gate，迁移期默认）。
	Mode string
	// Provider 是 provider 选择（空 = auto）。
	Provider string
}

// Manager 是 SandboxRunner 的实现侧：按档位与平台选 provider，统一 probe +
// fail-closed + start。
type Manager struct {
	mode        dto.SandboxMode
	preference  dto.SandboxProviderName
	providers   []Provider
	preferOrder []dto.SandboxProviderName
}

// NewManager 构造 Manager：按平台登记可用 provider，解析档位与选择偏好。
//
// provider 登记顺序（auto 时的**严格可用性优先**序）：
//
//	native（cwd_gate，恒可用）→ 平台 provider（restricted/bwrap/seatbelt）。
//	auto 在 strict 档按"能力满足者优先"裁决（见 resolve），cwd_gate 档恒用 native
//	（行为不变的兼容档）。
func NewManager(cfg Config, platformProviders ...Provider) (*Manager, error) {
	mode, err := dto.SandboxModeFor(cfg.Mode)
	if err != nil {
		return nil, err
	}
	preference, err := dto.SandboxProviderFor(cfg.Provider)
	if err != nil {
		return nil, err
	}
	providers := []Provider{NewNative()}
	providers = append(providers, platformProviders...)
	return &Manager{
		mode:       mode,
		preference: preference,
		providers:  providers,
	}, nil
}

// Mode 返回解析后的强制档位（装配诊断面）。
func (m *Manager) Mode() dto.SandboxMode { return m.mode }

// Probe 探测"本次执行会被谁实施、能实施到什么程度"。探测结果随审批卡与审计
// 可见——UI 说的隔离与执行层的隔离从此是同一份读数。
func (m *Manager) Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	provider, err := m.resolve(ctx, spec)
	if err != nil {
		return dto.SandboxCapabilities{}, err
	}
	return provider.Probe(ctx, spec)
}

// Start 探测 → （strict）能力裁决 → 启动。返回执行体与**实际能力**摘要
// （调用方把它写进回执与审计，不允许自己另算一份）。
func (m *Manager) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, dto.SandboxCapabilities, error) {
	if command.Dir == "" && spec.Workdir != "" {
		command.Dir = spec.Workdir
	}
	if spec.Workdir != "" && command.Dir != spec.Workdir {
		return nil, dto.SandboxCapabilities{}, fmt.Errorf(
			"sandbox: 命令目录 %q 与声明的工作目录 %q 不一致（拒绝执行）", command.Dir, spec.Workdir)
	}
	provider, err := m.resolve(ctx, spec)
	if err != nil {
		return nil, dto.SandboxCapabilities{}, err
	}
	caps, probeErr := provider.Probe(ctx, spec)
	if probeErr != nil {
		return nil, dto.SandboxCapabilities{}, fmt.Errorf("sandbox: provider %s 不可用: %w", provider.Name(), probeErr)
	}
	if spec.Mode == dto.SandboxStrict {
		if missing := missingCapabilities(spec, caps); len(missing) > 0 {
			return nil, caps, &dto.CapabilityError{
				Provider: string(provider.Name()),
				Required: string(dto.SandboxStrict),
				Missing:  missing,
			}
		}
	}
	instance, err := provider.Start(ctx, spec, command)
	if err != nil {
		return nil, caps, err
	}
	return instance, caps, nil
}

// resolve 选 provider：
//   - 显式偏好（非 auto）→ 精确匹配，没有就是装配错误（不悄悄换成别的）；
//   - cwd_gate/off 档 → native（行为不变的兼容档）；
//   - strict + auto → 按 Probe 能力裁决：**能实施 Spec 要求的** provider 优先
//     （平台 provider 先于 native；全都不满足时返回能力错误——strict 下选不出
//     "差一点的" provider 就是 fail closed 本身）。
func (m *Manager) resolve(ctx context.Context, spec dto.SandboxSpec) (Provider, error) {
	if m.preference != dto.SandboxProviderAuto {
		for _, provider := range m.providers {
			if provider.Name() == m.preference {
				return provider, nil
			}
		}
		return nil, fmt.Errorf("sandbox: 偏好 provider %q 未登记", m.preference)
	}
	if spec.Mode != dto.SandboxStrict {
		return m.mustNative(), nil
	}
	// strict + auto：平台 provider 按登记顺序（native 在末位）逐个探测，
	// 第一个能实施全部要求的就是它。
	var lastCaps dto.SandboxCapabilities
	var lastMissing []string
	for _, provider := range m.providers {
		caps, err := provider.Probe(ctx, spec)
		if err != nil {
			continue // provider 不可用（环境缺失）——不是候选。
		}
		missing := missingCapabilities(spec, caps)
		if len(missing) == 0 {
			return provider, nil
		}
		lastCaps, lastMissing = caps, missing
	}
	return nil, &dto.CapabilityError{
		Provider: lastCaps.Provider,
		Required: string(dto.SandboxStrict),
		Missing:  lastMissing,
	}
}

func (m *Manager) mustNative() Provider {
	for _, provider := range m.providers {
		if provider.Name() == dto.SandboxProviderNative {
			return provider
		}
	}
	// native 恒在登记表首位（NewManager 保证）；走到这里说明装配被改坏，显式失败。
	panic("sandbox: native provider 未登记（装配被改坏）")
}

// missingCapabilities 对比 Spec 要求与 provider 实际能力，返回缺失能力清单
// （人类可读短语，进 CapabilityError 与审计）。这是**唯一**的能力裁决判据。
func missingCapabilities(spec dto.SandboxSpec, caps dto.SandboxCapabilities) []string {
	missing := []string{}
	if !caps.Filesystem {
		missing = append(missing, "文件边界（越界文件访问未被 OS 级阻止）")
	}
	switch spec.Network {
	case dto.NetworkAll:
		// 不要求网络边界。
	case dto.NetworkNone:
		if !caps.Network {
			missing = append(missing, "网络边界（全断网未被实施）")
		}
	case dto.NetworkAllowlist:
		if !caps.NetworkAllowlist {
			missing = append(missing, "网络边界（按名单放行的细粒度过滤未被实施）")
		}
	}
	if !caps.EnvScrubbed {
		missing = append(missing, "凭据环境清洗")
	}
	if spec.Resources.MemoryBytes > 0 || spec.Resources.MaxPIDs > 0 {
		if !caps.ResourceLimits {
			missing = append(missing, "资源上限")
		}
	}
	return missing
}
