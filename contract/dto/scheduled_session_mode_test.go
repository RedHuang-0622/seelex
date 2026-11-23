package dto

import "testing"

// TestScheduledSessionModeWords 钉住定时任务**落点模式**的词表与默认值：
// 空 = new_session（旧定义没有这一格，保持向后兼容）；词表封闭（未知值显式
// 拒绝，不静默降级成"新开会话"）。
func TestScheduledSessionModeWords(t *testing.T) {
	mode, err := NormalizeScheduledSessionMode("")
	if err != nil || mode != ScheduledSessionModeNew {
		t.Fatalf("空模式的默认值 = %q, %v（want new_session）", mode, err)
	}
	for _, raw := range []string{" continue_task ", "CONTINUE_TASK"} {
		mode, err := NormalizeScheduledSessionMode(raw)
		if err != nil || mode != ScheduledSessionModeContinue {
			t.Fatalf("%q 归一失败: %q, %v", raw, mode, err)
		}
	}
	if _, err := NormalizeScheduledSessionMode("reuse"); err == nil {
		t.Fatal("未知模式必须显式报错（不静默降级）")
	}
	modes := ScheduledSessionModes()
	if len(modes) != 2 || modes[0] != string(ScheduledSessionModeNew) || modes[1] != string(ScheduledSessionModeContinue) {
		t.Fatalf("词表 = %v", modes)
	}
}
