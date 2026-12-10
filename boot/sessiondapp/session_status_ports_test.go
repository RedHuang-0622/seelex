package sessiondapp

import (
	"errors"
	"testing"
)

// 合并判据：账号资格（额度/凭据）与 provider 传输失败都算"模型原因"，
// 普通业务错误不算。两边词表各只有一份实现（本函数只做连接）。
func TestModelFailureKindJoinsProviderAndAccount(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"额度耗尽(402)", errors.New(`stream with account "a": HTTP 402 insufficient_balance`), "quota_exhausted"},
		{"欠费中文", errors.New("账号额度不足（已尝试：a）"), "quota_exhausted"},
		{"凭据被拒", errors.New("HTTP 401 invalid api key"), "auth_rejected"},
		{"上游宕机", errors.New("HTTP 503 server_error"), "server_unavailable"},
		{"超时", errors.New("request timeout"), "timeout"},
		// 用户裁决：窗口满了会自动压缩；走到这里说明压缩也没兜住，算极端情况兜底。
		{"上下文溢出", errors.New("context window exceeds limit"), "context_exhausted"},
		{"记录不合法", errors.New("must be followed by tool messages"), "invalid_history"},
		{"业务错误不算模型原因", errors.New("session not found"), ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := ModelFailureKind(testCase.err); got != testCase.want {
				t.Fatalf("ModelFailureKind(%v) = %q, want %q", testCase.err, got, testCase.want)
			}
		})
	}
}

// 装配面：内存模式（storePath 为空）也要能用——写入即读得到，Flush 不报错。
func TestNewSessionStatusPortsMemoryMode(t *testing.T) {
	ports := NewSessionStatusPorts("")
	if ports.NoteChat == nil || ports.Facts == nil || ports.Flush == nil ||
		ports.MarkViewed == nil || ports.Forget == nil || ports.ModelFailureKind == nil {
		t.Fatal("装配面不该有缺格")
	}
	ports.NoteChat("s-1", true, false, "")
	ports.NoteChat("s-1", false, false, "timeout")
	if err := ports.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	unread, failureKind, ok := ports.Facts("s-1")
	if !ok || !unread || failureKind != "timeout" {
		t.Fatalf("Facts = (%v, %q, %v)", unread, failureKind, ok)
	}
	if _, _, ok := ports.Facts("s-absent"); ok {
		t.Fatal("账本里没有的会话不该报 ok")
	}
	if !ports.MarkViewed("s-1") {
		t.Fatal("MarkViewed 应清掉未读")
	}
	if unread, failureKind, _ := ports.Facts("s-1"); unread || failureKind != "timeout" {
		t.Fatalf("打开会话只清未读，不清失败分类：(%v, %q)", unread, failureKind)
	}
	if !ports.Forget("s-1") {
		t.Fatal("Forget 应删掉该格")
	}
	if _, _, ok := ports.Facts("s-1"); ok {
		t.Fatal("删除后不该还有该格")
	}
}
