package sessiondapp

import (
	"errors"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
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

// recordingFactPublisher 记录宿主上报的 kind / session / 载荷（假 publisher）。
type recordingFactPublisher struct {
	calls []publishedFact
	err   error
}

type publishedFact struct {
	kind      string
	sessionID string
	payload   any
}

func (p *recordingFactPublisher) PublishSessionFact(kind, sessionID string, payload any) error {
	p.calls = append(p.calls, publishedFact{kind: kind, sessionID: sessionID, payload: payload})
	return p.err
}

// F4：sessiond 只上报观察，不再持有账本（Facts/Flush 必须为空——那是 hub 的格）。
func TestNewSessionStatusPortsPublishesObservations(t *testing.T) {
	publisher := &recordingFactPublisher{}
	ports := NewSessionStatusPorts(publisher)
	if ports.Facts != nil || ports.Flush != nil {
		t.Fatal("sessiond 不再拥有账本：Facts/Flush 必须交给 hub 装配")
	}
	if ports.NoteChat == nil || ports.MarkViewed == nil || ports.Forget == nil || ports.ModelFailureKind == nil {
		t.Fatal("上报面不该有缺格")
	}

	if !ports.NoteChat("s-1", true, false, "") {
		t.Fatal("上报成功应返回 true（应用层据此继续发布 chat 状态）")
	}
	if len(publisher.calls) != 1 {
		t.Fatalf("应上报一条观察，实得 %d 条", len(publisher.calls))
	}
	first := publisher.calls[0]
	if first.kind != contracthub.HostEventSessionStatus || first.sessionID != "s-1" {
		t.Fatalf("kind/session = %q/%q", first.kind, first.sessionID)
	}
	observation, ok := first.payload.(contracthub.SessionStatusObservation)
	if !ok {
		t.Fatalf("载荷类型 = %T，期望 SessionStatusObservation", first.payload)
	}
	if !observation.Running || observation.Active || observation.FailureKind != "" {
		t.Fatalf("观察载荷 = %+v", observation)
	}

	if !ports.NoteChat("s-1", false, false, "timeout") {
		t.Fatal("终态观察也应上报")
	}
	observation, _ = publisher.calls[1].payload.(contracthub.SessionStatusObservation)
	if observation.Running || observation.FailureKind != "timeout" {
		t.Fatalf("终态载荷 = %+v", observation)
	}

	if !ports.MarkViewed("s-1") {
		t.Fatal("MarkViewed 应上报")
	}
	if publisher.calls[2].kind != contracthub.HostEventSessionViewed {
		t.Fatalf("MarkViewed kind = %q", publisher.calls[2].kind)
	}
	if !ports.Forget("s-1") {
		t.Fatal("Forget 应上报")
	}
	if publisher.calls[3].kind != contracthub.HostEventSessionForget {
		t.Fatalf("Forget kind = %q", publisher.calls[3].kind)
	}
}

// 上报失败：返回 false（应用层知道这条事实没送到），但不 panic、不阻塞回合。
func TestNewSessionStatusPortsReportsPublishFailure(t *testing.T) {
	publisher := &recordingFactPublisher{err: errors.New("link lost")}
	ports := NewSessionStatusPorts(publisher)
	if ports.NoteChat("s-1", true, false, "") {
		t.Fatal("上报失败必须返回 false，不得假装事实已送达")
	}
	if ports.MarkViewed("s-1") || ports.Forget("s-1") {
		t.Fatal("上报失败时 MarkViewed/Forget 也不得报成功")
	}

	// 装配早期（host.register 之前）桥未绑定是正常时序，不是故障：不刷日志、
	// 也不让应用层把这次观察当成"失败"处理。下一次观察会重新带上完整事实。
	unbound := &recordingFactPublisher{err: ErrLiveBridgeUnbound}
	ports = NewSessionStatusPorts(unbound)
	if !ports.NoteChat("s-1", true, false, "") {
		t.Fatal("桥未绑定时应静默接受（等下一次观察），不得当成上报失败")
	}
}

// 没有宿主动通道（测试/旧装配）：写面为空 = 应用层按"没有状态事实"缺省，
// 不落盘、不伪造；分类器仍然可用。
func TestNewSessionStatusPortsWithoutPublisherIsInert(t *testing.T) {
	ports := NewSessionStatusPorts(nil)
	if ports.NoteChat != nil || ports.MarkViewed != nil || ports.Forget != nil ||
		ports.Facts != nil || ports.Flush != nil {
		t.Fatal("没有上报通道时写/读面必须为空（不伪造事实）")
	}
	if ports.ModelFailureKind == nil {
		t.Fatal("分类器与上报通道无关，仍应装配")
	}
}
