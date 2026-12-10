package test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestJobToolNamingInTeachingSurfaces 是"教新名"的落地判据。
//
// 为什么需要它，而 `TestRetiredJobToolNamesLeaveNoResidue` 不够：那条只扫 `.go` 与
// `config/*.yaml`，**压根不看 `.md`**。于是出现过一个很典型的错位——工具面已经切成
// `job_*` / `subagents_*`，SKILL.md 与系统提示词却还在教 `bg_job_manage` /
// `subagent_manage` / `fork_subagents`：模型照着提示词去调旧名，旧名又只是别名壳，
// 于是"新面已上线"在行为上等于没上线。教旧名的文档比没有文档更贵。
//
// 允许出现的只有**明确标注为迁移说明**的行（别名 / 退役 / 旧名 / 过渡 / 迁移），这样
// 「旧名 X 已退役为别名」这种正确的说明不会被判为残留。
func TestJobToolNamingInTeachingSurfaces(t *testing.T) {
	deprecated := []string{
		"bg_job_manage",
		"bg_manage",
		"jobs_manage",
		"subagent_manage",
		"fork_subagents",
	}
	markers := []string{"别名", "退役", "旧名", "已下线", "下线", "过渡", "迁移", "兼容", "残留", "retired", "deprecated"}
	skipDirs := map[string]bool{
		".git": true, ".tmp": true, "vendor": true, "dist": true, "node_modules": true,
		"_tmp": true, "_logs": true, "tmp": true, "local": true, ".seelex": true,
		".venv": true, "bin": true, "docs": true, ".claude": true, ".qoder": true,
		".gocache": true, ".githooks": true, ".github": true,
	}

	// teachingSurface 只认"会进模型上下文"的文档：技能 SKILL.md、插件白名单 plugin.md
	// 与提示词资产。plugin.md 既是白名单也是"该用哪个工具"的教学面：旧名留在 include
	// 里，插件装配就会继续按旧名找工具。
	teachingSurface := func(path string, name string) bool {
		slash := filepath.ToSlash(path)
		if (name == "SKILL.md" || name == "plugin.md") && strings.HasPrefix(slash, "plugins/") {
			return true
		}
		if strings.HasPrefix(slash, "kernel/prompt/") && strings.HasSuffix(name, ".md") {
			return true
		}
		return false
	}

	scanned := 0
	var hits []string
	err := filepath.Walk(".", func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !teachingSurface(path, info.Name()) {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		scanned++
		for index, line := range strings.Split(string(data), "\n") {
			// 一行里同时出现多个旧名只报一次：逐 token 报会把同一行刷成三遍，
			// 人读到的是噪声而不是位置。
			matched := false
			for _, token := range deprecated {
				if containsToken(line, token) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			allowed := false
			// 大小写不敏感：标记表是小写，而提示词里常出现在句首（"Deprecated aliases ..."）。
			// 区分大小写会让一句正确标注的迁移说明被判成残留——判据把人逼着改对的东西，就会先被关掉。
			lower := strings.ToLower(line)
			for _, marker := range markers {
				if strings.Contains(lower, strings.ToLower(marker)) {
					allowed = true
					break
				}
			}
			if !allowed {
				hits = append(hits, filepath.ToSlash(path)+":"+strconv.Itoa(index+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("没有扫到任何教学面文档：用例本身失效，比断言失败更糟")
	}
	if len(hits) > 0 {
		t.Fatalf("教学面仍在教已退役的工具名（%d 处）——提示词教旧名 = 新面形同没上线：\n%s",
			len(hits), strings.Join(hits, "\n"))
	}
}
