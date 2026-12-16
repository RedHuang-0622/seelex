package execution

// async_notice_contract_test.go —— 前端「作业完成通知」判据与 Go 侧文案的同源门禁。
//
// 为什么要有这一条：前端要在**呈现层**忽略应用自己提交的那条「用户消息」（不画用户
// 气泡 / 不当会话标题 / 不当目标文本），判据是正文首行的前缀
// （gui/frontend/dist/async-notice.js 的 ASYNC_NOTICE_PREFIXES）。这两串文案在两端各写
// 一份（跨语言无法共用代码），一边改措辞、另一边就会静默失效——用户气泡又冒出来，
// 而两边各自的用例都还是绿的。这条用例把两端钉在一起：
//   · Go 常量必须**逐字**出现在前端判据文件里（改前端文案 → 这里先红）；
//   · Go 自己写出来的通知正文必须以该常量 + "\n" 开头（提常量不许顺手改格式 →
//     改格式 → 这里先红）。
//
// 手法与 kernel/limit/limits_project_board_test.go 读出厂配置同一路：直接读仓内文件，
// 不引入新的构建期依赖。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// frontendAsyncNoticePath 是前端判据文件相对本包（application/execution）的路径。
func frontendAsyncNoticePath() string {
	return filepath.Join("..", "..", "gui", "frontend", "dist", "async-notice.js")
}

// TestAsyncNoticePrefixesPinnedInFrontend：Go 的两个前缀常量必须逐字长在前端判据里。
func TestAsyncNoticePrefixesPinnedInFrontend(t *testing.T) {
	content, err := os.ReadFile(frontendAsyncNoticePath())
	if err != nil {
		t.Fatalf("读前端判据 %s: %v", frontendAsyncNoticePath(), err)
	}
	frontend := string(content)
	for name, prefix := range map[string]string{
		"AsyncChildCompletionNoticePrefix": AsyncChildCompletionNoticePrefix,
		"AsyncJobCompletionNoticePrefix":   AsyncJobCompletionNoticePrefix,
	} {
		if !strings.Contains(frontend, `"`+prefix+`"`) {
			t.Fatalf("前端判据里找不到 Go 常量 %s 的字符串字面量 %q：两端文案已漂移，"+
				"呈现层的忽略会静默失效（见 gui/frontend/dist/async-notice.js）", name, prefix)
		}
	}
	// 反向：前端不得再多认一个 Go 侧不存在的「首行前缀」——判据数组里出现第三串
	// （比如旧措辞没删干净）同样是漂移。
	if got := strings.Count(frontend, `已完成，请取回结果并`); got != 2 {
		t.Fatalf("前端判据里的通知前缀字样出现 %d 次，want 2（两种通知各一次，不许留旧措辞）", got)
	}
}

// TestAsyncCompletionPromptStartsWithExportedPrefix：提常量是**纯提取**，正文格式一字不改。
func TestAsyncCompletionPromptStartsWithExportedPrefix(t *testing.T) {
	application := NewCompletion(CompletionDeps{EvidenceChars: func() int { return 8 }})

	child := application.asyncCompletionPrompt(dto.AsyncRunRecord{
		Handle: "s-child-1", Kind: "child_session", State: dto.AsyncStateDone, Description: "调研模块 A",
	})
	if !strings.HasPrefix(child, AsyncChildCompletionNoticePrefix+"\n") {
		t.Fatalf("子代理通知首行变了：%q", child)
	}
	if !strings.Contains(child, "\n- handle: s-child-1（kind=child_session）\n") {
		t.Fatalf("子代理通知的 `- handle:` 结构行变了（前端判据的第二条依赖它）：%q", child)
	}

	job := application.asyncCompletionPrompt(dto.AsyncRunRecord{
		Handle: "job-1", Kind: "process", State: dto.AsyncStateDone, ExitCode: 2,
	})
	if !strings.HasPrefix(job, AsyncJobCompletionNoticePrefix+"\n") {
		t.Fatalf("后台作业通知首行变了：%q", job)
	}
	if !strings.Contains(job, "\n- handle: job-1（kind=process）\n") {
		t.Fatalf("后台作业通知的 `- handle:` 结构行变了（前端判据的第二条依赖它）：%q", job)
	}
}
