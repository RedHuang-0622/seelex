package model

import (
	"fmt"
	"regexp"
	"strings"
)

// 图标客制化的契约面（表现层偏好，不是会话事实）。
//
// 分工：**语义名不进后端**。后端只保存"哪个槽位被覆盖成什么规格"，从不解释槽位含义；
// 词表（有哪些语义名）住在前端注册表。跨端共享的只有三件事：图标集 id、覆盖语法的
// 词法、以及读面 DTO 的形状。

// 图标集 id（闭合词表）。
const (
	// IconSetBuiltIn 是内置默认档：每个语义名用它今天就在用的那枚形状。
	IconSetBuiltIn = "builtin"
	// IconSetMaterialSymbols 是 Google Material Symbols 档（离线路径子集，不引 CDN）。
	IconSetMaterialSymbols = "material-symbols"
)

// 覆盖来源（闭合词表）。
const (
	IconOverrideSourceBuiltIn         = "builtin"
	IconOverrideSourceMaterialSymbols = "material-symbols"
	IconOverrideSourceCustom          = "custom"
)

// 覆盖项状态：ok 可用；missing 自定义文件不存在；invalid 自定义文件不是安全 SVG。
const (
	IconOverrideStatusOK      = "ok"
	IconOverrideStatusMissing = "missing"
	IconOverrideStatusInvalid = "invalid"
)

// iconSlugPattern 是覆盖名的安全标识：小写字母开头，只含小写字母、数字、下划线与连字符。
// 刻意**不含**点号与路径分隔符——`..`、`a/b`、`C:\\` 这类逃逸在词法层就被拒绝，
// 不必等到文件系统层再补救。
var iconSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// IconSetIDs 返回可选图标集（顺序即设置面的展示顺序）。
func IconSetIDs() []string {
	return []string{IconSetBuiltIn, IconSetMaterialSymbols}
}

// NormalizeIconSet 归一图标集 id：去空白、忽略大小写；未知词**显式失败**。
//
// 读路径的宽容（未知词回落内置默认）由调用方决定；写路径必须用这个函数的错误
// 拒绝落盘——旧驱动或笔误发的词不许被静默降级吞掉。
func NormalizeIconSet(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case IconSetBuiltIn, IconSetMaterialSymbols:
		return value, nil
	}
	return "", fmt.Errorf("未知图标集 %q（可选：%s）", raw, strings.Join(IconSetIDs(), " / "))
}

// ParseIconOverrideSpec 解析覆盖规格 `<source>:<name>`。
//
// 语法错、未知来源、不安全的名字一律返回错误（写路径据此拒绝落盘）。
func ParseIconOverrideSpec(raw string) (source string, name string, err error) {
	value := strings.TrimSpace(raw)
	index := strings.Index(value, ":")
	if index <= 0 || index == len(value)-1 {
		return "", "", fmt.Errorf("图标覆盖规格 %q 必须是 <source>:<name>", raw)
	}
	source = strings.ToLower(strings.TrimSpace(value[:index]))
	name = strings.TrimSpace(value[index+1:])
	switch source {
	case IconOverrideSourceBuiltIn, IconOverrideSourceMaterialSymbols, IconOverrideSourceCustom:
	default:
		return "", "", fmt.Errorf("未知图标覆盖来源 %q（可选：%s / %s / %s）",
			source, IconOverrideSourceBuiltIn, IconOverrideSourceMaterialSymbols, IconOverrideSourceCustom)
	}
	if !iconSlugPattern.MatchString(name) {
		return "", "", fmt.Errorf("图标覆盖名 %q 不是安全标识（只允许小写字母、数字、下划线与连字符）", name)
	}
	return source, name, nil
}

// IconOverride 是一个槽位的覆盖读面。
type IconOverride struct {
	// Spec 是原始覆盖规格（`custom:logo` / `material-symbols:rocket_launch` / `builtin:star`）。
	Spec string `json:"spec"`
	// Status 说明这一档此刻能不能用（ok / missing / invalid）。
	Status string `json:"status"`
	// Note 是降级原因（人可读），仅在非 ok 时有值。
	Note string `json:"note,omitempty"`
	// SVG 只在 custom 且 ok 时有值：已通过安全校验的内联 SVG 正文。
	SVG string `json:"svg,omitempty"`
}

// IconPreferences 是图标偏好的权威读面。
type IconPreferences struct {
	// Set 是当前图标集（IconSetBuiltIn / IconSetMaterialSymbols）。
	Set string `json:"set"`
	// Overrides 是逐项覆盖，键是**不透明**的语义槽位名（后端不解释）。
	Overrides map[string]IconOverride `json:"overrides,omitempty"`
}

// Clone 深拷贝读面：调用方独占返回的 map，不与内部状态共享。
func (p IconPreferences) Clone() IconPreferences {
	clone := IconPreferences{Set: p.Set}
	if len(p.Overrides) == 0 {
		return clone
	}
	clone.Overrides = make(map[string]IconOverride, len(p.Overrides))
	for slot, override := range p.Overrides {
		clone.Overrides[slot] = override
	}
	return clone
}
