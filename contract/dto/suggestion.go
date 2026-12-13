// 输入补全的**契约词表**（sigil + 候选形状）。
//
// 为什么落在 contract/dto：这三件事同时被两处消费——应用层算候选（application/input），
// 驱动渲染候选（TUI 输入框、GUI 输入框）。字符表一旦留在 application/*，任何想画补全
// 列表的前端都必须把 application 整个实现图拖进自己的二进制；而它其实只是三个常量
// 加一个前缀判定，没有任何状态、没有任何 owner 逻辑。
//
// 纪律：本文件只放**形状与判定**，不放候选目录（命令/Skill/Plugin 的清单仍在应用层
// 装配时注入）。`application/input` 对这里做别名与转发，词表只有这一份。
package dto

import "strings"

const (
	SigilCommand = "/"
	SigilPlugin  = "#"
	SigilSkill   = "$"
)

// sigils 是权威顺序：命令 → 插件 → Skill（`Parse` 按此顺序取首个匹配前缀）。
var sigils = []string{SigilCommand, SigilPlugin, SigilSkill}

const (
	SuggestionKindCommand = "command"
	SuggestionKindSkill   = "skill"
	SuggestionKindPlugin  = "plugin"
)

// Suggestion 是一条可直接执行的输入候选。
type Suggestion struct {
	Text        string `json:"text"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
}

// Sigils 返回权威 sigil 顺序的副本。
func Sigils() []string {
	return append([]string(nil), sigils...)
}

// Parse 拆出输入的前缀 sigil 与其余候选前缀。
// `#` 仅匹配裸 `#`（输入补全）或单个无空白插件标识 `#name`；
// Markdown 标题（`# 标题`、`## 标题`）与多词/多行正文不视作插件激活 sigil。
func Parse(value string) (trigger, prefix string, ok bool) {
	for _, sigil := range sigils {
		if !strings.HasPrefix(value, sigil) {
			continue
		}
		rest := strings.TrimPrefix(value, sigil)
		if sigil == "#" && !isPluginSigilRest(rest) {
			return "", "", false
		}
		return sigil, rest, true
	}
	return "", "", false
}

func isPluginSigilRest(rest string) bool {
	if rest == "" {
		return true
	}
	if strings.HasPrefix(rest, "#") {
		return false
	}
	return !strings.ContainsAny(rest, " \t\r\n")
}

// HasSigilPrefix 报告输入是否以权威 sigil 开头。
func HasSigilPrefix(value string) bool {
	_, _, ok := Parse(value)
	return ok
}

// SigilOf 返回开头的 sigil；普通输入返回空串。
func SigilOf(value string) string {
	trigger, _, ok := Parse(value)
	if !ok {
		return ""
	}
	return trigger
}
