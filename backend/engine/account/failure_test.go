package account

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestClassifyFailure_402InsufficientBalance(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want FailureKind
	}{
		{
			name: "nil",
			err:  nil,
			want: FailureNone,
		},
		{
			name: "deepseek 402 insufficient_balance_error json",
			err: errors.New(
				`session loop 0: seelex: stream with account "agent-1": ChatClient stream: HTTP 402: {"error":{"message":"Insufficient Balance","type":"insufficient_balance_error","param":null,"code":"invalid_request_error"}}`,
			),
			want: FailureQuota,
		},
		{
			name: "insufficient_balance_error without http prefix",
			err:  errors.New(`provider error: type="insufficient_balance_error"`),
			want: FailureQuota,
		},
		{
			name: "status 402",
			err:  errors.New(`upstream status 402 payment required`),
			want: FailureQuota,
		},
		{
			name: "http 401 unauthorized",
			err:  errors.New(`ChatClient stream: HTTP 401: invalid_api_key`),
			want: FailureAuth,
		},
		{
			name: "context canceled short-circuits",
			err:  fmt.Errorf("HTTP 402: %w", context.Canceled),
			want: FailureNone,
		},
		{
			name: "network reset is FailureNone",
			err:  errors.New(`read tcp 10.0.0.1:443: connection reset by peer`),
			want: FailureNone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyFailure(tc.err); got != tc.want {
				t.Fatalf("ClassifyFailure(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestFormatExhaustedError(t *testing.T) {
	cause := errors.New(`seelex: stream with account "agent-1": ChatClient stream: HTTP 402: {"error":{"message":"Insufficient Balance","type":"insufficient_balance_error"}}`)

	err := FormatExhaustedError(FailureQuota, []string{"agent-1", "agent-2"}, cause)
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	msg := err.Error()
	for _, want := range []string{"账号额度不足", "agent-1, agent-2", "余额", "充值"} {
		if !strings.Contains(msg, want) {
			t.Errorf("formatted error %q missing %q", msg, want)
		}
	}
	if !errors.Is(err, cause) {
		t.Errorf("formatted error must wrap original cause")
	}

	authErr := FormatExhaustedError(FailureAuth, []string{"agent-1"}, cause)
	if !strings.Contains(authErr.Error(), "账号凭据被拒绝") || !strings.Contains(authErr.Error(), "API Key") {
		t.Errorf("unexpected auth error format: %q", authErr.Error())
	}
}
