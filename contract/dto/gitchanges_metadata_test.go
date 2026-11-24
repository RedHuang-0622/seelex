package dto

// gitchanges_metadata_test.go —— 「元数据面不带补丁」的结构守卫（HITL 证据面 H1）。
//
// 为什么需要一条反射测试：把 diff 塞进 WorkspaceChangesResult 是这条边界**最容易**
// 失守的方式——加一个字段而已，一次列改动就悄悄变成拖全文，而且没人会立刻发现
// （面板还是能显示）。所以字段清单在这里钉死：新增字段必须显式改这份测试，改的时候
// 就会被问一句"它属于元数据面还是证据面"。
//
// 同时钉住另一件事：diff 通道（gitdiff.go）的返回形状**不**与元数据面共享任何嵌入
// 类型——两条通道各自成形状，谁都不能靠"顺手复用"把正文带回来。

import (
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceChangesResultStaysMetadataOnly(t *testing.T) {
	want := []string{
		"Entries", "Branch", "Total", "Staged", "Unstaged", "Untracked",
		"Conflicted", "Filtered", "Truncated", "Root", "Error",
	}
	if got := fieldNames(reflect.TypeOf(WorkspaceChangesResult{})); !equalStrings(got, want) {
		t.Fatalf("WorkspaceChangesResult 字段表变了：\n got %v\nwant %v\n"+
			"（新增字段前先想清楚：这是元数据面还是证据面？补丁只能走按需拉取的 diff 通道）", got, want)
	}
	entryWant := []string{"Path", "OldPath", "Kind", "Status", "Index", "Worktree", "Staged", "Additions", "Deletions", "Binary"}
	if got := fieldNames(reflect.TypeOf(WorkspaceChangeEntry{})); !equalStrings(got, entryWant) {
		t.Fatalf("WorkspaceChangeEntry 字段表变了：\n got %v\nwant %v", got, entryWant)
	}
	for _, forbidden := range []string{"diff", "patch", "text", "content", "body", "base64", "bytes"} {
		for _, field := range append(fieldNames(reflect.TypeOf(WorkspaceChangesResult{})), fieldNames(reflect.TypeOf(WorkspaceChangeEntry{}))...) {
			if strings.Contains(strings.ToLower(field), forbidden) {
				t.Fatalf("元数据面出现疑似正文/补丁字段 %q（禁止：diff 必须走按需拉取的独立通道）", field)
			}
		}
	}
}

func TestWorkspaceDiffResultCarriesThePatchNotTheMetadata(t *testing.T) {
	// diff 通道的形状：正文（占位为每条 WorkspaceDiffFile.Text）+ 过滤/截断读数；
	// 它不复用 WorkspaceChangesResult，也不被元数据面复用。
	want := []string{"Diffs", "Filtered", "Truncated", "LimitBytes", "LimitLines", "Root", "Error"}
	if got := fieldNames(reflect.TypeOf(WorkspaceDiffResult{})); !equalStrings(got, want) {
		t.Fatalf("WorkspaceDiffResult 字段表变了：\n got %v\nwant %v", got, want)
	}
	fileWant := []string{"Path", "OldPath", "Origin", "Text", "Lines", "Bytes", "Truncated", "Binary"}
	if got := fieldNames(reflect.TypeOf(WorkspaceDiffFile{})); !equalStrings(got, fileWant) {
		t.Fatalf("WorkspaceDiffFile 字段表变了：\n got %v\nwant %v", got, fileWant)
	}
}

func fieldNames(value reflect.Type) []string {
	names := make([]string, 0, value.NumField())
	for index := 0; index < value.NumField(); index++ {
		names = append(names, value.Field(index).Name)
	}
	return names
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
