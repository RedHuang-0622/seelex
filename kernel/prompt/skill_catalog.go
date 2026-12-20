package prompt_layer

import (
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// skillCatalogHeader 是"可用技能"被动目录段的标题。
//
// 职责边界：目录只宣告当前激活插件里【可激活】的技能元数据
// （name / description / when_to_use / address / root），永不携带指令正文
// （Prompt）或资源内容——"发现不泄全文"；正文仍只在用户用 Skill 前缀召回、
// 或模型 skill_activate 之后经 Trusted Active Skill 段注入。
const skillCatalogHeader = "## Available Skills"

// skillCatalogActivationHint 是目录尾的激活纪律：匹配即先激活再行动；目录只属于
// 当前激活插件；address/root 只用于定位该技能自己的资源，不得编造；执行脚本/资源
// 仍走常规工具（不新增 Skill 专用执行工具族）；只有激活后才注入 Trusted Active Skill。
//
// 前缀**由调用方注入**（core 的 SigilSkill），本函数不写字面量：前缀契约在
// 2026-09-17 调整过一次（`#` 让位给 Plugin、`$` 接管 Skill），当时这句话里的
// `#<name>` 没人跟着改，模型就一直拿着错前缀去教用户——把前缀做成参数，
// 前缀表换了这里必然跟着换。
func skillCatalogActivationHint(skillSigil string) string {
	var b strings.Builder
	b.WriteString("When this task matches a skill above, activate it with the skill_activate tool before acting")
	if sigil := strings.TrimSpace(skillSigil); sigil != "" {
		b.WriteString(" (or ask the user to send " + sigil + "<name>)")
	} else {
		b.WriteString(" (or ask the user to recall it by name)")
	}
	b.WriteString(". Only the listed skills belong to the active plugin; switch_plugin changes the list." +
		" Use address/root only to locate that skill's own resources; never invent or guess an address." +
		" After activation, follow its instructions and use the normal tools for its scripts/references." +
		" Only then are its instructions injected as a Trusted Active Skill; never claim an unactivated skill is in effect.")
	return b.String()
}

// roleSkillCatalogActivationHint 是角色装配（委派角色）目录尾的激活纪律：角色不能
// switch_plugin，但目录来自其装配插件集合，任务匹配时同样应调用 skill_activate。
// 与 roleSkillAssemblyNote 分工：这里给通用激活纪律，assemble 再补角色装配范围说明，
// 两者不得出现 "active plugin / switch_plugin changes the list" 这类矛盾句。
func roleSkillCatalogActivationHint() string {
	return "When this task matches a skill above, activate it with the skill_activate tool before acting." +
		" Only the listed skills belong to this role's assembled plugin set; switch_plugin is unavailable here." +
		" Use address/root only to locate that skill's own resources; never invent or guess an address." +
		" After activation, follow its instructions and use the normal tools for its scripts/references." +
		" Only then are its instructions injected as a Trusted Active Skill; never claim an unactivated skill is in effect."
}

// singleLine 只清除换行（保留路径中的空格/中文），防止地址行注入第二行/第二个目录段。
func singleLine(value string) string {
	value = strings.ReplaceAll(value, "\r\n", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	return strings.TrimSpace(value)
}

// RenderSkillCatalog 把当前插件的技能清单渲染为字节稳定的目录段（被动技能
// 的原子单元：[]model.SkillInfo → string，纯函数，无 I/O、无状态）：
//
//   - 无技能/全空名 → 返回 ""（不占 system 字节）；
//   - 按 name 排序，同输入恒同输出（插件不变则目录段字节不变 → 前缀缓存友好）；
//   - 每项首行 "- <name>: <description>"（description 为空则仅 "- <name>"）；
//   - 可选行按序为 "  when: <when_to_use>"、"  address: <skill_file>"、
//     "  root: <root_dir>"，空字段整行省略（有 RootDir 就始终展示）；
//   - description/when_to_use 折叠为单行并按上限截断；Prompt 永不进入本段；
//   - skillSigil 是应用侧 Skill 前缀（core.SigilSkill），只用于尾部的激活纪律，
//     由调用方注入以避免前缀契约与本文案漂移。
func RenderSkillCatalog(skills []model.SkillInfo, skillSigil string) string {
	return renderSkillCatalog(skills, skillCatalogActivationHint(skillSigil))
}

// RenderRoleSkillCatalog 渲染角色装配（委派角色）的技能目录：条目格式与
// RenderSkillCatalog 完全同源，只把尾句换成角色装配语义（不声称 active plugin /
// switch_plugin changes the list），避免与 assemble 的 roleSkillAssemblyNote 矛盾。
func RenderRoleSkillCatalog(skills []model.SkillInfo) string {
	return renderSkillCatalog(skills, roleSkillCatalogActivationHint())
}

func renderSkillCatalog(skills []model.SkillInfo, hint string) string {
	kept := make([]model.SkillInfo, 0, len(skills))
	for _, item := range skills {
		name := singleLine(item.Name)
		if name == "" {
			continue
		}
		item.Name = name
		item.Description = model.NormalizeSkillField(item.Description, model.SkillDescriptionMaxRunes)
		item.WhenToUse = model.NormalizeSkillField(item.WhenToUse, model.SkillWhenToUseMaxRunes)
		if item.Address != nil {
			item.Address = &model.SkillAddress{
				SkillFile: singleLine(item.Address.SkillFile),
				RootDir:   singleLine(item.Address.RootDir),
			}
		}
		kept = append(kept, item)
	}
	if len(kept) == 0 {
		return ""
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })

	var b strings.Builder
	b.WriteString(skillCatalogHeader)
	for _, item := range kept {
		b.WriteString("\n- ")
		b.WriteString(item.Name)
		if item.Description != "" {
			b.WriteString(": ")
			b.WriteString(item.Description)
		}
		if item.WhenToUse != "" {
			b.WriteString("\n  when: ")
			b.WriteString(item.WhenToUse)
		}
		if item.Address != nil {
			if item.Address.SkillFile != "" {
				b.WriteString("\n  address: ")
				b.WriteString(item.Address.SkillFile)
			}
			if item.Address.RootDir != "" {
				b.WriteString("\n  root: ")
				b.WriteString(item.Address.RootDir)
			}
		}
	}
	b.WriteString("\n\n")
	b.WriteString(hint)
	return b.String()
}
