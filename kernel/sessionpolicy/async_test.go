package switching

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件钉后台作业终态触发的判据（M5-R6-async-completion 接收者转移）：
// 终态词表、两条触发正文（用户行文本的字段收窄与工具指向）、以及 teammate 作业表的窄端口读取。

func TestAsyncCompletionTriggersVocabulary(t *testing.T) {
	tri := []dto.AsyncState{dto.AsyncStateDone, dto.AsyncStateFailed}
	for _, state := range tri {
		if !AsyncCompletionTriggers(state) {
			t.Fatalf("%q 应触发", state)
		}
	}
	// killed 不是"作业有了结果"（是被终止）；running 不是终态；空值不触发。
	for _, state := range []dto.AsyncState{
		dto.AsyncStateKilled, dto.AsyncStateRunning, dto.AsyncStateUnknown,
	} {
		if AsyncCompletionTriggers(state) {
			t.Fatalf("%q 不该触发", state)
		}
	}
}
