package sessiondapp

// 审批卡「能直接看 diff」的路径来源（HITL 证据面 H1）。
//
// 生态位：待批请求的正文（contract.ApprovalRequest）里已经带着工具调用的原始参数
// JSON（Seele 的 NewApprovalRequest 把 argsJSON 原样放在 Arguments；Preview 只是它
// 截断到 80 字符的展示串）。本文件从那份参数里认出**文件路径**，随审批交互下发
// （Interaction.DiffPaths），GUI 再按路径走只读 diff 通道（Bridge.WorkspaceDiff）。
//
// 三条边界，缺一条都会长歪：
//  1. **只做形状识别，不做可见性判断**：敏感文件名、落在工作区根之外的路径由 diff
//     通道那条既有可见性边界（workspace.sanitizeWorkspaceRelPath）拦下并计入
//     Filtered——边界只有一处实现，这里复制第二份必然漂移成"审批卡能看见、
//     资源管理器看不见"。
//  2. **不带正文**：这里只产路径。补丁是会变的大正文，塞进审批交互就等于每次开卡
//     都拖一遍全文（与 gitchanges.go 的元数据面同一条理由）。
//  3. **有界**：最多 dto.DiffMaxTargets 条（与 diff 通道的批量上限同数），去重、
//     丢掉明显不是工作区相对路径的输入（绝对路径、含 `..`、超长串）——参数里的
//     "path" 并不总是文件（可能是 URL、可能是 glob）。

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// approvalDiffPathKeys 是"这条调用指向哪个文件"的已知参数键（单值）。
var approvalDiffPathKeys = []string{
	"path", "file_path", "filePath", "filepath",
	"target_path", "targetPath", "filename", "file",
}

// approvalDiffPathListKeys 是"这批调用指向哪些文件"的已知参数键（数组；元素可以是
// 字符串，也可以是带 path 的对象——批量工具两种形态都有）。
var approvalDiffPathListKeys = []string{"paths", "files"}

// approvalDiffPaths 从工具参数 JSON 里认出候选文件路径（工作区相对、去重、有界）。
// 参数不是 JSON 对象、或认不出任何路径时返回 nil（= 这次调用不指向具体文件，
// 审批卡不显示 diff 区，而不是显示一片空白）。
func approvalDiffPaths(arguments string) []string {
	if strings.TrimSpace(arguments) == "" {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(arguments), &payload); err != nil {
		return nil
	}
	out := make([]string, 0, len(approvalDiffPathKeys))
	seen := make(map[string]bool, len(approvalDiffPathKeys))
	appendPath := func(raw string) {
		if len(out) >= dto.DiffMaxTargets {
			return
		}
		path, ok := workspaceRelativePathShape(raw)
		if !ok || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	for _, key := range approvalDiffPathKeys {
		if value, ok := payload[key].(string); ok {
			appendPath(value)
		}
	}
	for _, key := range approvalDiffPathListKeys {
		list, ok := payload[key].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			switch value := item.(type) {
			case string:
				appendPath(value)
			case map[string]any:
				for _, nested := range approvalDiffPathKeys {
					if inner, okInner := value[nested].(string); okInner {
						appendPath(inner)
					}
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// workspaceRelativePathShape 判断一个字符串像不像"工作区相对路径"。
// 只判形状（非空、非绝对、不逃逸、长度有界）；是否真的可读（敏感名/忽略目录）
// 不在这里判——那是 diff 通道的可见性边界。
func workspaceRelativePathShape(raw string) (string, bool) {
	path := strings.TrimSpace(raw)
	if path == "" || len(path) > 512 {
		return "", false
	}
	if strings.ContainsAny(path, "\x00\n\r") {
		return "", false
	}
	if isAbsolutePathCrossPlatform(path) {
		return "", false
	}
	if strings.Contains(path, "://") {
		// URL 不是文件路径：认成路径会让卡片去给一条不存在的改动找 diff。
		return "", false
	}
	for _, segment := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if segment == ".." {
			return "", false
		}
	}
	return path, true
}

// isAbsolutePathCrossPlatform 跨平台识别绝对路径（Linux 下 filepath.IsAbs 不识别
// Windows 盘符路径如 `C:\Windows\win.ini` 或 UNC 路径 `\\server\share`）。
func isAbsolutePathCrossPlatform(path string) bool {
	if filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) {
		return true
	}
	if len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') {
		c := path[0]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}
