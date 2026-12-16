// subagent_role_labels.go —— 子代理 role（Agent Profile id）→ 展示名 的终端侧翻译表。
//
// 口径（用户裁决 2026-12）：role 一律写 id（`backend-coding`），显示名由**前端**翻译。
// TUI 是一个前端：它渲染的 `SubsessionSummary.Role` 现在是 id，若原样打到屏幕上就是
// 退化成"给用户看 id"。所以这里持一份 id → 名字的表，名字取自出厂 Agent Profile 目录
// `agents/<id>/agent.md` 的 name 字段（与后端 `agent_list` 同一份）。
//
// 为什么是内建表而不是读目录：TUI 的分层判据（test/tui_imports_test.go）只许依赖
// contract/* 与 kernel/event，`backend/engine/agentprofile` 在闭包外——读盘会把实现层
// 拽进 TUI 产物。代价是"后端改真名、这张表没跟上"的漂移风险，因此由
// `subagent_role_labels_test.go` 读仓库 `../agents/*/agent.md` 逐个对齐（跑 `go test ./tui/`
// 就红），把漂移变成红灯而不是靠人记。
//
// 认不出的串（用户自建 profile / 后端新加的 profile / 老记录里存的显示名）**原样返回**：
// 宁可显示 `backend-coding`，也不许显示空白或自造词。
package tui

import "strings"

// subagentRoleNames 与前端 gui/frontend/dist/agent-profile-labels.js 的表同源同内容
// （两边都由各自的用例对着 agents/ 目录钉住）。
var subagentRoleNames = map[string]string{
	"art-direction":                "Art Direction",
	"backend-coding":               "Backend Coding",
	"code-reviewer":                "Code Reviewer",
	"de-ai-writing":                "De-AI Writing",
	"figma-operator":               "Figma Operator",
	"firmware-embedded":            "Firmware Embedded",
	"frontend-taste-review-coding": "Frontend Taste & Coding",
	"general-purpose":              "General Purpose Subagent",
	"hardware-cad":                 "Hardware CAD",
	"literature-verification":      "Literature Verification",
	"main-agent":                   "Main Agent",
	"paper-review":                 "Paper Review",
	"paper-writing":                "Paper Writing",
	"pdf-review":                   "PDF Review",
	"poster-design":                "Poster Design",
	"product-manager":              "Product Manager",
	"prompt-optimizer":             "Prompt Optimizer",
	"teacher":                      "Teacher",
	"test-case-building":           "Test Case Building",
	"ux-researcher":                "UX Researcher",
	"video-editing":                "Video Editing",
	"video-production":             "Video Production",
	"word-review":                  "Word Review",
}

// subagentRoleLabel 把 role 串翻成展示名：认得出 id 给名字，认不出原样返回；
// 只有空串才回落调用方给的占位符（占位符是"没有角色"的写法，不是"查不到"）。
func subagentRoleLabel(role, fallback string) string {
	raw := strings.TrimSpace(role)
	if raw == "" {
		return fallback
	}
	if name, ok := subagentRoleNames[raw]; ok && name != "" {
		return name
	}
	return raw
}
