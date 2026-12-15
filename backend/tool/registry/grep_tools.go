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

type scopedGrepInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	Glob       string `json:"glob,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
	Regex      bool   `json:"regex,omitempty"`
}

type scopedGrepResult struct {
	Path    string `json:"path"`
	LineNum int    `json:"line_num"`
	Content string `json:"content"`
}

// lineMatcher 是 grep_search 的行匹配判据：默认字面包含，regex:true 时按 Go
// 正则逐行匹配。判据只在 newLineMatcher 一处构造，避免"编译一次"与"逐行匹配"
// 两处漂移。
type lineMatcher func(line string) bool

func newLineMatcher(pattern string, useRegex bool) (lineMatcher, error) {
	if !useRegex {
		return func(line string) bool {
			return strings.Contains(line, pattern)
		}, nil
	}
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
		return "[]", nil
	}
	matches, err := newLineMatcher(input.Pattern, input.Regex)
	if err != nil {
		return "", err
	}
	root, err := r.resolveNodePath(ctx, input.Path, false)
	if err != nil {
		return "", err
	}
	if input.MaxResults <= 0 {
		input.MaxResults = r.deps.GrepMaxResults // limits.grep_max_results（默认 20）
	}
	walkCtx, cancelWalk := walkContext(ctx, r.walkTimeout())
	defer cancelWalk()
	results := make([]scopedGrepResult, 0)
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
		if input.Glob != "" {
			matched, matchErr := filepath.Match(input.Glob, info.Name())
			if matchErr != nil || !matched {
				return nil
			}
		}
		select {
		case <-walkCtx.Done():
			return filepath.SkipAll // 超时 = 另一种截断，返回已收集结果
		default:
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		for index, line := range strings.Split(string(data), "\n") {
			if matches(line) {
				display, _ := r.deps.ProjectScope.RelativeFor(r.sessionKey(ctx), path)
				results = append(results, scopedGrepResult{Path: display, LineNum: index + 1, Content: strings.TrimSpace(line)})
				if len(results) >= input.MaxResults {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil && len(results) == 0 {
		return "", fmt.Errorf("grep_search: walk: %w", err)
	}
	// 遍历超时：与 MaxResults 同语义的另一种截断——返回已收集的部分
	// 结果（契约保持数组；模型可从数量感知不完整）。
	output, err := json.Marshal(results)
	if err != nil {
		return "", fmt.Errorf("grep_search: marshal: %w", err)
	}
	return string(output), nil
}

// grepDescription 说明 grep_search 的匹配语义：默认字面包含，regex:true 才按
// Go 正则逐行匹配；含 `|` / 锚点 / 字符类等写法必须显式打开，否则会按字面匹配
// 并可能返回空数组。
func grepDescription() string {
	return "Search file contents inside the bound project. Matching is literal " +
		"substring by default; set regex:true to treat pattern as a Go regular " +
		"expression matched per line (alternation like `a|b`, anchors, and " +
		"character classes require regex:true; without it they match literally and " +
		"may return no results). Returns a JSON array of {path, line_num, content}, " +
		"truncated at max_results."
}

func grepSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type": "string",
				"description": "Text to search for in each line. Literal substring by default; " +
					"when regex is true, a Go regular expression (e.g. `a|b`, `^func `).",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Optional relative directory or file inside the bound project to search (default: project root).",
			},
			"glob": map[string]interface{}{
				"type":        "string",
				"description": "Optional filename glob filter matched against the file's base name, e.g. `*.go`.",
			},
			"max_results": map[string]interface{}{
				"type": "integer",
				"description": "Optional maximum number of matching lines to return " +
					"(default: configured grep_max_results, 20). Results beyond the limit are truncated.",
			},
			"regex": map[string]interface{}{
				"type": "boolean",
				"description": "Optional, default false. When true, pattern is compiled as a Go regular " +
					"expression and matched per line; invalid syntax returns an error. Use true for " +
					"alternation (`|`), anchors, or classes.",
			},
		},
		"required": []string{"pattern"},
	}
}
