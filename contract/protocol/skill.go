package model

import "strings"

// skill.go —— Skill 目录/激活共享的只增值对象。
//
// 从 state.go 拆出的原因：state.go 已到行数预算，SkillInfo 随本批新增
// when_to_use/address 字段按「先拆再长」独立成文件；字段只增不删，旧 JSON
// 读者忽略未知字段。

// Skill 元数据字段长度上限（rune 口径）：目录与激活回执都受此约束，避免
// 多行/超长 frontmatter 无限撑大 system prompt 或注入第二个目录段。
const (
	SkillDescriptionMaxRunes = 1024
	SkillWhenToUseMaxRunes   = 512
)

// FoldSkillField 把任意空白（含换行）折叠为单个空格并 trim：目录字段单行化
// 的唯一判据（loader 解析与目录渲染共用）。
func FoldSkillField(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// NormalizeSkillField 折叠空白并按 rune 上限截断；超限保留前缀并以 "…" 结尾。
func NormalizeSkillField(value string, maxRunes int) string {
	folded := FoldSkillField(value)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(folded)
	if len(runes) <= maxRunes {
		return folded
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// SkillAddress 是 loader 规范化后的技能文件与资源根地址（只读信息字段，
// 不作为 skill_activate 入参：防止任意路径绕过 activePlugin 注册表）。
type SkillAddress struct {
	SkillFile string `json:"skill_file,omitempty"`
	RootDir   string `json:"root_dir,omitempty"`
}

// SkillInfo 是 Skill 的跨层只读投影。Prompt 正文永不进 JSON（`json:"-"`），
// 只在激活后经工具结果/内部事件进入上下文。
type SkillInfo struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	WhenToUse   string        `json:"when_to_use,omitempty"`
	Address     *SkillAddress `json:"address,omitempty"`
	Prompt      string        `json:"-"`
}
