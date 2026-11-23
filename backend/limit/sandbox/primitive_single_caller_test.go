package sandbox

// primitive_single_caller_test.go —— 机械门禁：进程树原语的生产调用点只有沙箱 provider。
//
// 原 backend/tool/registry 的同款门禁（2026-11-20 沙箱改造随装配下沉）：
// `security.NewProcessTree` / `security.ConfigureProcessTree` 在 backend/ 的非测试
// 代码里**只允许出现在本包的两个 provider 里**——nativeProvider.Start（装配序列的
// 唯一家）与 restrictedProvider.Start（同域的 Windows 变体，复用同一 Job 机制）。
// 工具域（backend/tool/registry）经 ExecutionGateway 消费执行体，**不再自己起进程**。
//
// 为什么要有它：装配回归用例只能钉住"传进去的输入没变"，钉不住"没人偷偷在第三处
// 再拼一遍"（AGENTS §8：证据是"只剩一份实现"，不是"用例全绿"）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seamNewFactoryLine 是唯一允许出现在装配函数**之外**的那一行：建树工厂的注入缝
// （"Job 建不出来"退化路径可测性；一处引用，不是第二份装配）。
const seamNewFactoryLine = "var NewProcessTreeFactory = security.NewProcessTree"

// allowedPrimitiveFiles 是进程树原语允许出现的文件（provider 的装配点）。
var allowedPrimitiveFiles = map[string]bool{
	"backend/limit/sandbox/native.go":               true,
	"backend/limit/sandbox/restricted_windows.go":   true,
	"backend/limit/sandbox/appcontainer_windows.go": true,
}

func TestProcessTreePrimitivesStayInsideProviders(t *testing.T) {
	hits := scanPrimitiveCallers(t)
	if len(hits) == 0 {
		t.Fatal("没扫到任何进程树原语调用点：provider 的装配不见了？")
	}
	seams := 0
	for _, hit := range hits {
		file, line, isSeam := hit[0], hit[1], hit[2] == "seam"
		normalized := normalizeSandboxPath(file)
		if !allowedPrimitiveFiles[normalized] {
			t.Fatalf("进程树原语只许出现在 provider 装配点内，实际另有 %s:%s", file, line)
		}
		if isSeam {
			seams++
		}
	}
	// 注入缝恰好一处（少了 = 缝被删掉退化路径不可测；多了 = 又长出一份装配）。
	if seams != 1 {
		t.Fatalf("建树工厂注入缝 = %d 处，want 1", seams)
	}
}

// TestBothChainsGoThroughTheGateway 钉住：工具域的两条链都经网关消费执行体——
// registry 里不允许再出现 exec.CommandContext（旁路即缺陷）。
func TestBothChainsGoThroughTheGateway(t *testing.T) {
	for _, file := range []string{"../../tool/registry/router.go", "../../tool/registry/async_run.go"} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", file, err)
		}
		if strings.Contains(string(source), "exec.CommandContext(") {
			t.Fatalf("%s 自己起进程：旁路了执行网关（只收一份，不是两边都留）", file)
		}
		if !strings.Contains(string(source), "r.gateway.") {
			t.Fatalf("%s 没有经执行网关（找不到 r.gateway. 调用）", file)
		}
	}
}

// scanPrimitiveCallers 扫 backend/ 的非测试 .go 文件，回报每处进程树原语的
// 文件、行号与分类（"seam" = 注入缝；"assembly" = 装配点）。
func scanPrimitiveCallers(t *testing.T) [][3]string {
	t.Helper()
	var hits [][3]string
	err := filepath.Walk("..", func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			if path == ".." {
				return nil
			}
			if info.Name() == "testdata" || strings.HasPrefix(info.Name(), ".") || info.Name() == "gate" {
				// gate 是原语的定义包（本扫描只关心跨包调用点）。
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		lines := strings.Split(string(data), "\n")
		for _, line := range lines {
			isSeam := strings.TrimSpace(line) == seamNewFactoryLine
			if !isSeam && !strings.Contains(line, "security.NewProcessTree") &&
				!strings.Contains(line, "security.ConfigureProcessTree") &&
				!strings.Contains(line, "NewProcessTreeFactory()") {
				continue
			}
			hits = append(hits, [3]string{filepath.ToSlash(path), line, seamOrAssembly(isSeam)})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫 backend/ 失败: %v", err)
	}
	return hits
}

// seamOrAssembly 给命中行分类。
func seamOrAssembly(isSeam bool) string {
	if isSeam {
		return "seam"
	}
	return "assembly"
}

// normalizeSandboxPath 把扫描路径归一成仓库相对斜杠路径（Windows 反斜杠 → /）。
func normalizeSandboxPath(path string) string {
	normalized := strings.TrimPrefix(filepath.ToSlash(path), "../")
	if index := strings.Index(normalized, "backend/limit/sandbox"); index >= 0 {
		return normalized[index:]
	}
	// 本包内文件（walk 起点 = 本包目录）扫出来是 "sandbox/<file>" 形态。
	if strings.HasPrefix(normalized, "sandbox/") {
		return "backend/limit/" + normalized
	}
	return normalized
}
