package dto

// 插件文档读面的文档类别常量：与前端「插件 Skill」页的三个只读文档入口一字对应。
const (
	PluginDocKindPluginMD = "plugin_md"
	PluginDocKindReadme   = "readme"
	PluginDocKindSkillMD  = "skill_md"
)

// PluginDocument 是单个插件的 plugin.md、README.md 或随包 Skill 的 SKILL.md 只读载荷。
// 文档正文不进运行快照，按用户点击按需拉取。
type PluginDocument struct {
	Plugin  string `json:"plugin"`
	Kind    string `json:"kind"`
	Skill   string `json:"skill,omitempty"`
	Title   string `json:"title,omitempty"`
	Path    string `json:"path,omitempty"`
	Exists  bool   `json:"exists"`
	Content string `json:"content,omitempty"`
}
