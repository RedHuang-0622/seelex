package registry

import (
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"strings"
	"testing"
)

// 实际壳的**单一事实源**判据（2026-10-15 审计 D4）。
//
// 缺陷本体：执行层每次调用现算"用哪个壳"，而模型面（工具描述/系统提示）与权限免打断表
// 都按 POSIX 写死。三者一旦不一致，模型写出的命令就"过闸即死"——白名单放行（模式是
// POSIX 形态）、执行层跑的是另一个壳、命令失败，模型只拿到一条执行错误。

// TestShellFactIsResolvedOnceAndDrivesExecution：解析一次、执行层与它同源。
func TestShellFactIsResolvedOnceAndDrivesExecution(t *testing.T) {
	first := ResolveShellFact()
	second := ResolveShellFact()
	if first != second {
		t.Fatalf("解析结果必须稳定（进程内缓存）：%+v vs %+v", first, second)
	}
	if first.Kind == "" || first.Path == "" || first.Name == "" {
		t.Fatalf("壳结论必须完整（kind/path/name）：%+v", first)
	}
	// 执行层读同一份结论：起命令位与 argv 尾巴都由它派生。
	path, args := scopedBashCommand("echo fact")
	if path != first.Path {
		t.Fatalf("执行层用的壳 %q 与事实源 %q 不一致", path, first.Path)
	}
	wantArgs := shellCommandArgs(first.Kind, "echo fact")
	if strings.Join(args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("argv 与方言表不一致：%v vs %v", args, wantArgs)
	}
}

// TestShellDialectIsCarriedToTheModel：模型面必须拿到**方言**（工具描述 + 系统提示环境段）——
// 不然它会照着 POSIX 写，而本机壳可能根本不认那些命令。
func TestShellDialectIsCarriedToTheModel(t *testing.T) {
	cases := []struct {
		kind         policy.ShellKind
		hintWants    []string
		sectionWants []string
		hintAbsent   []string
	}{
		{
			kind:         policy.ShellPowerShell,
			hintWants:    []string{"Get-ChildItem", "Select-String", "do NOT work"},
			sectionWants: []string{"PowerShell", "Get-ChildItem"},
			hintAbsent:   []string{"POSIX syntax applies"},
		},
		{
			kind:         policy.ShellBash,
			hintWants:    []string{"POSIX syntax applies"},
			sectionWants: []string{"POSIX syntax applies"},
			hintAbsent:   []string{"do NOT work"},
		},
		{
			kind:         policy.ShellCmd,
			hintWants:    []string{"cmd.exe", "dir"},
			sectionWants: []string{"cmd.exe", "dir"},
			hintAbsent:   []string{"POSIX syntax applies"},
		},
	}
	for _, testCase := range cases {
		fact := ShellFact{Kind: testCase.kind, Path: "x", Name: "test-shell"}
		hint := fact.DialectHint()
		section := fact.PromptSection()
		for _, want := range testCase.hintWants {
			if !strings.Contains(hint, want) {
				t.Fatalf("%s：工具描述缺方言标记 %q：%q", testCase.kind, want, hint)
			}
		}
		for _, want := range testCase.sectionWants {
			if !strings.Contains(section, want) {
				t.Fatalf("%s：环境段缺 %q：%q", testCase.kind, want, section)
			}
		}
		for _, unwanted := range testCase.hintAbsent {
			if strings.Contains(hint, unwanted) {
				t.Fatalf("%s：工具描述不该说 %q：%q", testCase.kind, unwanted, hint)
			}
		}
		// 环境段必须点名**这个壳**（模型据此决定写哪种方言）。
		if !strings.Contains(section, "test-shell") {
			t.Fatalf("%s：环境段没点名实际壳：%q", testCase.kind, section)
		}
	}
}

// bash_read 已删除（2026-10-15 用户裁决），命令面的免打断规则表也随权限 v2 S3b
// 退场：这里只保证执行层与模型面读同一份壳事实（见上一条用例）。
