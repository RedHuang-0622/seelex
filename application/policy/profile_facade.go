package policy

import "github.com/RedHuang-0622/seelex/kernel/limit/profile"

// ProfileDeps / ProfileGate 是 kernel/limit/profile 的 **identity alias**（不是包装）：
// 门面只做类型转发，判据与落地动作的唯一实现在 profile 包。
type ProfileDeps = profile.Deps
type ProfileGate = profile.Gate
