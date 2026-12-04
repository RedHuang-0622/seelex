// Package pluginstest 是「仓库里没有 plugins/ 就跳过」的唯一判据。
//
// 为什么需要它：`plugins/` 是**随发布包分发的外包内容**，不再入库（见根 README 的
// 「插件目录」段）。克隆下来的仓库里可能根本没有这个目录，于是所有"读真实插件根"
// 的用例都会报一个看起来像缺陷的失败。判据只在这里写一次：缺件就 `t.Skip`，
// 说明原因；目录在就照常跑，断言一个字节都不放松。
package pluginstest

import (
	"os"
	"path/filepath"
	"testing"
)

// Dir 返回当前可用的插件根；没有就返回空串。
//
// 解析顺序与生产一致的两步：先看 `$SEELEX_PLUGINS`（用例常常自己 t.Setenv 指到
// 临时根或仓库根），再从工作目录向上找 `go.mod` 定位仓库根，取它的 `plugins/`。
func Dir() string {
	if configured := os.Getenv("SEELEX_PLUGINS"); configured != "" {
		if info, err := os.Stat(configured); err == nil && info.IsDir() {
			return configured
		}
		return ""
	}
	root, err := repoRoot()
	if err != nil {
		return ""
	}
	candidate := filepath.Join(root, "plugins")
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return ""
}

// SkipIfMissing 在插件根缺件时跳过当前用例。
//
// 用例若先 `t.Setenv("SEELEX_PLUGINS", …)` 再调用它，就以那个值为准——所以它既服务
// "读仓库根的真实插件"这一类，也服务"指到临时根"这一类（临时根刚建好就在，不会跳）。
func SkipIfMissing(t testing.TB) {
	t.Helper()
	if Dir() != "" {
		return
	}
	t.Skip("插件根缺件（plugins/ 是随发布包分发的外包内容，不入库）：跳过读真实插件根的用例")
}

// repoRoot 从工作目录向上找第一个含 go.mod 的目录。
func repoRoot() (string, error) {
	current, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, statErr := os.Stat(filepath.Join(current, "go.mod")); statErr == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", os.ErrNotExist
		}
		current = parent
	}
}
