package assemble

// runtime_plugin_face.go —— 「按插件集合收窄工具面」的判据（B10b 从被删除的
// backend/multiagent/team 包下沉回装配层）。
//
// 旧 agent-team 执行面下线后，这条判据仍被**保留能力**消费：定时任务的
// `WithPluginAssembly` 会把"这一轮装配哪些插件"写进 ctx，工具可见性由
// PolicyDeps.PluginFace 每轮现算。判据只有一份——运行面（PolicyDeps.PluginFace）
// 与读数（PluginFaceJudgementFor）共用它，回执与运行事实因此不可能相反。

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	prompt_layer "github.com/RedHuang-0622/seelex/kernel/prompt"
)

// PluginFaceJudgement 是"这一轮插件装配集合"的裁决结果。
type PluginFaceJudgement struct {
	Defs    []visibility.Def
	Missing []string
	Faulted bool
}

// Visible 是"这个工具名在本装配面下可见吗"——**读数**用的那一半。
func (j PluginFaceJudgement) Visible(name string) bool {
	if j.Faulted {
		return false
	}
	return visibility.VisibleName(j.Defs, name)
}

// Face 是"这份工具面收窄之后是什么"——**运行面**用的那一半。
func (j PluginFaceJudgement) Face(tools []types.Tool) []types.Tool {
	if j.Faulted {
		return nil
	}
	return visibility.Face(j.Defs, tools)
}

// FaultNote 把失灵写成一句可回执的话。
func (j PluginFaceJudgement) FaultNote(declared []string) string {
	if !j.Faulted {
		return ""
	}
	return fmt.Sprintf("声明 %s，现已失灵（本进程未定义：%s），工具面为空（不静默放宽为宿主面）",
		strings.Join(declared, ", "), strings.Join(j.Missing, ", "))
}

// pluginFaceJudgement 解析"这一轮的装配集合"该按哪份定义收窄。
func (r *Runtime) pluginFaceJudgement(names []string) PluginFaceJudgement {
	if r == nil || r.plugins == nil {
		return PluginFaceJudgement{}
	}
	return PluginFaceJudgementFor(r.plugins, names)
}

// PluginFaceJudgementFor 是"装配集合 → 装配面裁决"的**唯一实现**。
func PluginFaceJudgementFor(manager *visibility.Manager, names []string) PluginFaceJudgement {
	if manager == nil {
		return PluginFaceJudgement{}
	}
	if len(names) == 0 {
		active := strings.TrimSpace(manager.Active())
		if active == "" {
			return PluginFaceJudgement{}
		}
		defs, missing := manager.DefsFor([]string{active})
		if len(missing) > 0 || len(defs) == 0 {
			return PluginFaceJudgement{}
		}
		return PluginFaceJudgement{Defs: defs}
	}
	defs, missing := manager.DefsFor(names)
	if len(missing) > 0 || len(defs) == 0 {
		return PluginFaceJudgement{Missing: missing, Faulted: true}
	}
	return PluginFaceJudgement{Defs: defs}
}

// —— 子会话提示词的技能目录段（B10b 从被删除的 role-plugins 文件保留）——
//
// 新子会话进程（boot/sessiondapp 的 TeammateTurnRunner）仍用同一段目录字节：
// 装配集合的技能 name+description 追加到基座提示词末尾，空集合时逐字不变。

const roleSkillAssemblyNote = "These skills come from this role's plugin assembly; " +
	"this role cannot switch plugins, but when a task matches a listed skill, call skill_activate " +
	"to activate it and follow its instructions. Use address/root only to locate that skill's own resources."

// TeammateSkillCatalog 是"装配集合 → 技能目录段"的唯一实现。
func TeammateSkillCatalog(registry *skill.Registry, plugins []string) string {
	if registry == nil || len(plugins) == 0 {
		return ""
	}
	catalog := prompt_layer.RenderRoleSkillCatalog(skillInfosOf(registry.PluginSkillsFor(plugins)))
	if catalog == "" {
		return ""
	}
	return catalog + "\n" + roleSkillAssemblyNote
}

// TeammateSystemPrompt 把装配集合的技能目录接到基座提示词末尾（空目录原样返回）。
func TeammateSystemPrompt(base string, registry *skill.Registry, plugins []string) string {
	return appendSkillCatalog(base, TeammateSkillCatalog(registry, plugins))
}

func skillInfosOf(skills []skill.Skill) []model.SkillInfo {
	infos := make([]model.SkillInfo, 0, len(skills))
	for _, item := range skills {
		infos = append(infos, item.ToInfo())
	}
	return infos
}

func appendSkillCatalog(prompt, catalog string) string {
	if strings.TrimSpace(catalog) == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return catalog
	}
	return strings.TrimRight(prompt, "\n") + "\n\n" + catalog
}
