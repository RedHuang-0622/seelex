package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// grepInlineLimit 对齐 DSH grep 的内联上限：最多返回 250 条命中，超出时在末尾
// 输出一行截断提示并保留前 250 条；不再把上限做成模型参数，减少调用形状负担。
const grepInlineLimit = 250

type scopedGrepInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
	Include string `json:"include,omitempty"`
}

// lineMatcher 是 grep_search 的行匹配判据：按 Go 正则逐行匹配。
// 判据只在 newLineMatcher 一处构造，避免"编译一次"与"逐行匹配"两处漂移。
type lineMatcher func(line string) bool

func newLineMatcher(pattern string) (lineMatcher, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("grep_search: invalid args: invalid regex: %w", err)
	}
	return re.MatchString, nil
}

func (r *Router) scopedGrep(ctx context.Context, argsJSON string) (string, error) {
	var input scopedGrepInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("grep_search: invalid args: %w", err)
	}
	if input.Pattern == "" {
		return "", fmt.Errorf("grep_search: pattern is required")
	}
	matches, err := newLineMatcher(input.Pattern)
	if err != nil {
		return "", err
	}
	root, err := r.resolveNodePath(ctx, input.Path, false)
	if err != nil {
		return "", err
	}
	walkCtx, cancelWalk := walkContext(ctx, r.walkTimeout())
	defer cancelWalk()
	lines := make([]string, 0, 16)
	truncated := false
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if (strings.HasPrefix(info.Name(), ".") || heavyDirNames[info.Name()]) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if input.Include != "" && !grepIncludeMatches(input.Include, root, path) {
			return nil
		}
		select {
		case <-walkCtx.Done():
			truncated = true
			return filepath.SkipAll
		default:
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		display, _ := r.deps.ProjectScope.RelativeFor(r.sessionKey(ctx), path)
		display = filepath.ToSlash(display)
		for index, line := range strings.Split(string(data), "\n") {
			if !matches(line) {
				continue
			}
			if len(lines) >= grepInlineLimit {
				truncated = true
				return filepath.SkipAll
			}
			lines = append(lines, fmt.Sprintf("%s:%d:%s", display, index+1, strings.TrimSuffix(line, "\r")))
		}
		return nil
	})
	if err != nil && len(lines) == 0 {
		return "", fmt.Errorf("grep_search: walk: %w", err)
	}
	if truncated {
		lines = append(lines, fmt.Sprintf("[grep_search: truncated at %d matches; narrow path or include]", grepInlineLimit))
	}
	if len(lines) == 0 {
		return "No matches found.", nil
	}
	return strings.Join(lines, "\n"), nil
}

// grepIncludeMatches 用 slash 相对路径或 basename 匹配单个 include glob
// （复用 glob_match.go 的 matchGlobPattern，支持 **；`*.go` 仍按文件名匹配）。
func grepIncludeMatches(include, root, path string) bool {
	if rel, err := filepath.Rel(root, path); err == nil {
		if matchGlobPattern(include, filepath.ToSlash(rel)) {
			return true
		}
	}
	return matchGlobPattern(include, filepath.Base(path))
}

// grepDescription 说明 grep_search 的极简契约：正则匹配、path/include 可选、
// 紧凑 path:line:content 文本输出、固定 250 条内联上限与截断提示。
func grepDescription() string {
	return "Search file contents inside the bound project with a Go regular expression " +
		"(matched per line). Optional `path` narrows to a file or directory; optional " +
		"`include` is a single glob filter supporting ** (e.g. `*.go`, `pkg/**/*.go`). " +
		"Returns up to 250 matches as compact `path:line:content` lines with original " +
		"indentation preserved; if the limit is exceeded a final truncation notice line " +
		"is appended. Returns `No matches found.` when nothing matches."
}

func grepSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Go regular expression to search for, matched per line (e.g. `HeadRefName|headRefName`).",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Optional file or directory relative to the bound project (default: project root).",
			},
			"include": map[string]interface{}{
				"type":        "string",
				"description": "Optional single glob filter for file paths, supporting ** (e.g. `*.go`, `pkg/**/*.go`).",
			},
		},
		"required": []string{"pattern"},
	}
}
