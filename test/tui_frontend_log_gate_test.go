package test

// tui_frontend_log_gate_test.go —— bbc2e044（TUI 前端日志落数据根按日文件）的
// 组合根出口门禁。
//
// 分工（AGENTS §8：同一判据只许一份实现，跨层补的是单元测不到的那半边）：
//   - 渲染预算 T1-T5（plan/queue 高度预算、折行、截断）由 tui/plan_test.go 与
//     tui/queue_edit_test.go 的 TestRenderPlan*/TestRenderQueue* 钉住，不重复；
//   - 日志出口的单元语义（按天滚动 / 数据根缺失退 io.Discard / 打开失败退
//     io.Discard）由 infra/tui/frontend_log_test.go 的 TestTUIFrontendOut* 钉住，
//     不重复；
//   - 本文件钉的是**组合根这一格**：infra/tui/main.go 必须把 tuiFrontendOut 的
//     返回值（而不是 os.Stderr/os.Stdout）接到 ServeTUI 的日志出口上。出口选错
//     的后果只在"组合根装配"时发生——单元判据全部绿、进程仍然冲帧，这正是
//     P2 修复前的现象形态。

import (
	"strings"
	"testing"
)

// TestTUIComposeRootLogSinkNeverStderr 是源级门禁：读 infra/tui/main.go，
// 断言日志出口链路上没有 stderr/stdout（readRepoFile 复用 build_layout_test.go
// 的同一份实现；TestMain 已把工作目录切到仓库根）。
func TestTUIComposeRootLogSinkNeverStderr(t *testing.T) {
	main := readRepoFile(t, "infra/tui/main.go")

	// ① 出口装配点必须存在：run() 里调用 tuiFrontendOut，且入参是启动参数里的
	//    store 路径（数据根的派生口）。
	if !strings.Contains(main, "tuiFrontendOut(launchFlags.StorePath") {
		t.Errorf("infra/tui/main.go 丢失 tuiFrontendOut(launchFlags.StorePath…) 装配：日志出口退回默认流（帧日志会直写终端冲帧）")
	}

	// ② ServeTUI 的日志出口必须是 logOut（tuiFrontendOut 的返回值），不是 stderr/stdout。
	if !strings.Contains(main, "logOut)") {
		t.Errorf("infra/tui/main.go 的 ServeTUI 日志出口不是 logOut（组合根把帧日志接回了终端流）")
	}

	// ③ 出口的兜底语义在 frontend_log.go 里必须仍是 io.Discard（数据根不可得或
	//    打开失败时），而不是任何终端流。两处失败分支（store 缺失 / open 失败）
	//    各一处 io.Discard 降级。
	logSink := readRepoFile(t, "infra/tui/frontend_log.go")
	if got := strings.Count(logSink, "return io.Discard, func() {}"); got != 2 {
		t.Errorf("infra/tui/frontend_log.go 的 io.Discard 降级分支 = %d 处，期望 2（store 缺失 + 打开失败）；出口兜底被改动", got)
	}
	// 只查代码不查注释：frontend_log.go 的文档注释里有"不得退回 os.Stderr/os.Stdout"
	// 的警示语，那是合法文本；判据打的是可执行代码。
	var code strings.Builder
	for _, line := range strings.Split(logSink, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "//") {
			code.WriteString(line)
			code.WriteString("\n")
		}
	}
	if strings.Contains(code.String(), "os.Stderr") || strings.Contains(code.String(), "os.Stdout") {
		t.Errorf("infra/tui/frontend_log.go 的代码引用了 os.Stderr/os.Stdout：日志出口在兜底路径上接回了终端流（altscreen 下必冲帧）")
	}
}
