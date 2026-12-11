package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 本文件是 docs/2026-12-12-child-session-management/plan.md §5.2「新增 lint 与结构门禁」
// 的落点，每条门禁带阴性对照（先证明判据会红，再拿它守仓库）。

const (
	// pointerJudgmentChainName 是会话指针管辖权判定链的函数名（全仓唯一）。
	pointerJudgmentChainName = "AuthorizePointerOp"
	// pointerKernelDir 是指针核所在的目录（相对仓库根）：状态与操作词表、
	// Normalize、FoldPointers 与判定链的唯一实现。
	pointerKernelDir = "store/pointer"
)

// pointerJudgmentChainViolation 是判据本体：func AuthorizePointerOp 在 root 下的
// Go 源文件里恰好有一处顶层定义，且落在指针核目录。返回空串表示合规，否则返回
// 人可读的违规说明。只认顶层自由函数：方法与调用点都不算定义。
func pointerJudgmentChainViolation(root string, paths []string) string {
	var found []string
	for _, path := range paths {
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Recv != nil || function.Name.Name != pointerJudgmentChainName {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			found = append(found, filepath.ToSlash(rel))
		}
	}
	sort.Strings(found)
	if len(found) != 1 {
		return "func " + pointerJudgmentChainName + " 必须只有一处定义，实测 " +
			strconv.Itoa(len(found)) + " 处：" + strings.Join(found, ", ")
	}
	if filepath.ToSlash(filepath.Dir(found[0])) != pointerKernelDir {
		return "func " + pointerJudgmentChainName + " 的唯一实现必须位于 " + pointerKernelDir +
			"，实测位于 " + found[0]
	}
	return ""
}

// TestPointerJudgmentChainIsSingle 钉判据（plan §5.2 第 1 条）：
// AuthorizePointerOp 的函数定义全仓只有一处，且在指针核 store/pointer。
func TestPointerJudgmentChainIsSingle(t *testing.T) {
	if violation := pointerJudgmentChainViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Errorf("%s\n同一条判定链不许有第二份（AGENTS §8.3、plan §0「一条判定链」）："+
			"Dot 会话指针与会话指针共用指针核这一份。", violation)
	}
}

// TestPointerJudgmentChainDetectorCatchesCopies 是阴性对照：证明上面那条门禁的判据
// 真的会红——零处（只剩调用点）、两处、一处但在别的包，三种形状都必须被点名；
// 合规形状（指针核一处定义 + 调用点）必须放行。
func TestPointerJudgmentChainDetectorCatchesCopies(t *testing.T) {
	const definition = "package sample\n\nfunc " + pointerJudgmentChainName + "() error { return nil }\n"
	const call = "package sample\n\nfunc use() error { return " + pointerJudgmentChainName + "() }\n"
	cases := []struct {
		name    string
		files   map[string]string // 相对路径 → 源码
		wantBad bool
	}{
		{
			name:    "zero-definitions-only-call-sites",
			files:   map[string]string{"store/dot/pointer_store.go": call},
			wantBad: true,
		},
		{
			name: "single-definition-in-kernel",
			files: map[string]string{
				pointerKernelDir + "/pointer.go":  definition,
				"store/dot/pointer_store.go":      call,
				"boot/hubapp/hub_dot_sessions.go": call,
			},
			wantBad: false,
		},
		{
			name: "kernel-plus-copy",
			files: map[string]string{
				pointerKernelDir + "/pointer.go": definition,
				"store/dot/pointer.go":           definition,
			},
			wantBad: true,
		},
		{
			name:    "single-definition-outside-kernel",
			files:   map[string]string{"store/dot/pointer.go": definition},
			wantBad: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var paths []string
			for rel, source := range tc.files {
				path := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, path)
			}
			violation := pointerJudgmentChainViolation(root, paths)
			if tc.wantBad && violation == "" {
				t.Fatalf("判据漏报：这组文件应当被判定为违规")
			}
			if !tc.wantBad && violation != "" {
				t.Fatalf("判据误报：合规形状被判为违规：%s", violation)
			}
		})
	}
}
