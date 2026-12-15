package registry

// path_gate.go —— 路径门**前移**（M2-C5 / P1）：在权限判定与审批之前先做
// ProjectScope 越界检查。
//
// 现场：以前顺序是 事件 → 权限判定（ask 就地弹审批）→ 诊断 → handler，而路径
// 越界只在 handler 里才被发现。后果是越界路径会先弹一次完全没用的审批，用户
// 批准之后仍然被拒。现在顺序是 事件 → 路径门 → 权限门 → 诊断 → handler：
// 越界直接拒，不弹窗；根始终是项目根。
//
// 判据不在这里复制：路径根解析仍只有 resolveScopedPath 一处（与 handler 同源），
// 本文件只负责"哪个工具的哪个入参是路径"这张表。解析失败（JSON 坏）不在此报错
// ——交给后面原有的参数校验，避免把同一类错误挪成两种文案。

import (
	"context"
	"encoding/json"
	"strings"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
)

// PathGate 返回路径检查中间件。scope 为 nil 时返回 nil（未装配 = 不启用）。
func PathGate(deps Deps) frameworktools.MetaMiddleware {
	if deps.ProjectScope == nil {
		return nil
	}
	return func(name string, _ frameworktools.ToolMeta, next frameworktools.ToolHandler) frameworktools.ToolHandler {
		return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
			targets := pathGateTargets(name, argsJSON)
			for _, target := range targets {
				if _, err := resolveScopedPath(deps, ctx, target.path, target.write); err != nil {
					return "", err
				}
			}
			return next.Execute(ctx, argsJSON)
		})
	}
}

type pathTarget struct {
	path  string
	write bool
}

// pathGateTargets 是"工具名 → 路径入参"的清单。它只负责把**本工具真正要检查
// 的入参**交给抽取器（pathArgsTargets，唯一实现）；权限门的 Env.Targets 读的是
// 同一份抽取（按声明里的 PathArgs 取目标）。没有路径语义的工具返回 nil，中间件
// 直接放行。bash 的 workdir 按读口径解析（与 ResolveWorkdir 同义：空值取会话根）；
// 命令正文里的路径不在这里猜——那属权限模式表的职责。
func pathGateTargets(toolName, argsJSON string) []pathTarget {
	switch toolName {
	case ReadFileToolName:
		return pathTargetsForArgs([]string{"path", "reads[].path"}, argsJSON, false)
	case GrepSearchToolName, GlobToolName:
		return pathTargetsForArgs([]string{"path"}, argsJSON, false)
	case WriteFileToolName, EditFileToolName:
		return pathTargetsForArgs([]string{"path"}, argsJSON, true)
	case BashToolName, "bash_bg":
		var args struct {
			Workdir string `json:"workdir"`
		}
		if json.Unmarshal([]byte(argsJSON), &args) != nil || args.Workdir == "" {
			return nil
		}
		return []pathTarget{{path: args.Workdir}}
	case "read_batch":
		return pathTargetsForArgs([]string{"paths"}, argsJSON, false)
	}
	return nil
}

// pathArgsTargets 按声明的路径参数名从 argsJSON 抽出原始目标路径。**唯一实现**：
// 路径门（pathGateTargets）与权限门（permission_judge.go 的 resolveTargets）都调它，
// 谁都不再自己解析 JSON——否则"哪个入参是路径"会有两张表（D7）。
//
// 支持三种声明形态（见 backend/limit/policy/decls.go）：
//
//	"path"           字符串入参
//	"paths"          字符串数组入参
//	"files[].path"   对象数组里的一个字符串字段
//
// 非法 JSON / 类型不符一律返回 nil（不猜）：调用方随后的参数校验会给出真正的错误。
func pathArgsTargets(pathArgs []string, argsJSON string) []string {
	if len(pathArgs) == 0 || strings.TrimSpace(argsJSON) == "" {
		return nil
	}
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(argsJSON), &args) != nil {
		return nil
	}
	targets := make([]string, 0, len(pathArgs))
	for _, arg := range pathArgs {
		if raw, ok := args[arg]; ok {
			targets = appendStringTargets(targets, raw)
			continue
		}
		// 对象数组形态："files[].path" → 数组键 files，字段 path。
		if index := strings.Index(arg, "[]."); index > 0 {
			targets = appendFieldTargets(targets, args[arg[:index]], arg[index+3:])
		}
	}
	return targets
}

// appendStringTargets 追加一个"字符串或字符串数组"入参里的非空路径。
func appendStringTargets(targets []string, raw json.RawMessage) []string {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if single != "" {
			targets = append(targets, single)
		}
		return targets
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, item := range many {
			if item != "" {
				targets = append(targets, item)
			}
		}
	}
	return targets
}

// appendFieldTargets 追加对象数组里某个字符串字段的非空值。
func appendFieldTargets(targets []string, raw json.RawMessage, field string) []string {
	if len(raw) == 0 {
		return targets
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return targets
	}
	for _, item := range items {
		value, ok := item[field]
		if !ok {
			continue
		}
		var single string
		if json.Unmarshal(value, &single) == nil && single != "" {
			targets = append(targets, single)
		}
	}
	return targets
}

// pathTargetsForArgs 把抽取结果折成路径门的检查项（write 决定按写/读口径解析）。
func pathTargetsForArgs(pathArgs []string, argsJSON string, write bool) []pathTarget {
	paths := pathArgsTargets(pathArgs, argsJSON)
	if len(paths) == 0 {
		return nil
	}
	targets := make([]pathTarget, 0, len(paths))
	for _, path := range paths {
		targets = append(targets, pathTarget{path: path, write: write})
	}
	return targets
}
