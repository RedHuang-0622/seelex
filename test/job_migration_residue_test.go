package test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// containsToken 判定 token 是否作为**独立名字**出现（前后都不紧邻标识符字符）。
//
// 为什么不用 strings.Contains：旧名 `job_manage` 是 `bg_job_manage` 的后缀，裸子串判定会把
// 仍在服役的名字判成残留，门禁于是长期红着、失去可信度（判据被噪声淹没比没有判据更糟）。
func containsToken(line, token string) bool {
	for offset := 0; offset <= len(line)-len(token); {
		index := strings.Index(line[offset:], token)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(token)
		beforeOK := start == 0 || !isIdentByte(line[start-1])
		afterOK := end == len(line) || !isIdentByte(line[end])
		if beforeOK && afterOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func isIdentByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// TestRetiredJobToolNamesLeaveNoResidue 是打点 L-2/L-4/L-7 的落地判据（TC-L2-3 /
// TC-L7-1）：旧名字 `async_output` / `async_kill` 必须在**代码与配置**里零残留。
//
// 为什么值得一条仓库级用例：工具下线最容易死在"注册删了、权限组还留着"或"注释里
// 还写着旧名字"——前者是一条活着的注册路径，后者会让下一个人照着写回来。允许出现的
// 只有**明确标注为迁移说明**的行（已下线 / 旧名 / 替代 / 残留），以及 docs/ 与
// CHANGELOG.md 这类历史记录。
func TestRetiredJobToolNamesLeaveNoResidue(t *testing.T) {
	// 作业面按动词拆分后，下面这些名字全部**物理删除**（不再保留别名壳）：
	//   `job_manage` → `bg_job_manage` / `bg_manage` / `jobs_manage` → `job_*`
	//   `fork_subagents` / `subagent_manage` → `subagents_*`
	//
	// 别名壳的代价是提示词继续教旧名、内部调用继续写旧字面量，新面在行为上等于没上线。
	// 判据因此收紧为"代码、配置与插件白名单零残留"。
	//
	// 判定用**token 边界**，不是 `strings.Contains`：`bg_job_manage` 里正好含
	// `job_manage`（bg_ 之后就是它），裸子串判定会让旧名互相误伤。边界规则：匹配片段的
	// 前后都不能紧邻 `[A-Za-z0-9_]`，这样每个旧名只命中它自己。
	retired := []string{
		"async_output", "async_kill", "job_manage",
		"bg_job_manage", "bg_manage", "jobs_manage", "subagent_manage", "fork_subagents",
	}
	markers := []string{"已下线", "下线", "已作废", "旧名", "旧入参", "旧 ", "旧`", "替代", "迁移", "残留", "retired"}
	skipDirs := map[string]bool{
		".git": true, ".tmp": true, "vendor": true, "dist": true, "node_modules": true,
		"_tmp": true, "_logs": true, "tmp": true, "local": true, ".seelex": true,
		".venv": true, "bin": true, "docs": true, ".claude": true, ".qoder": true,
		".gocache": true, ".githooks": true, ".github": true,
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
		name := info.Name()
		isGo := strings.HasSuffix(name, ".go")
		isConfig := strings.HasSuffix(name, ".yaml") && strings.HasPrefix(filepath.ToSlash(path), "config/")
		// 插件白名单也是一条活着的注册路径：plugin.md 的 include 里还列旧名，
		// 插件装配就会把已删除的工具重新点名（装配失败或静默缺项）。
		isPluginManifest := name == "plugin.md" && strings.HasPrefix(filepath.ToSlash(path), "plugins/")
		if !isGo && !isConfig && !isPluginManifest {
			return nil
		}
		if name == "CHANGELOG.md" {
			return nil
		}
		// 门禁用例本身必须点名退役名单（那是它的输入），不参与"零残留"扫描。
		if name == "job_migration_residue_test.go" || name == "job_tool_naming_teaching_test.go" {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		scanned++
		for index, line := range strings.Split(string(data), "\n") {
			for _, token := range retired {
				if !containsToken(line, token) {
					continue
				}
				allowed := false
				for _, marker := range markers {
					if strings.Contains(line, marker) {
						allowed = true
						break
					}
				}
				if !allowed {
					hits = append(hits, filepath.ToSlash(path)+":"+strconv.Itoa(index+1)+": "+strings.TrimSpace(line))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("没有扫到任何 .go / config 文件：用例本身失效，比断言失败更糟")
	}
	if len(hits) > 0 {
		t.Fatalf("旧作业工具名仍有残留（%d 处）——名字下线必须是「代码与配置零残留」：\n%s",
			len(hits), strings.Join(hits, "\n"))
	}
}
