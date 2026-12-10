package gui

// driver_status_facts_test.go —— F4 红测 4：`session.list` 的状态事实必须被真实映射。
//
// 背景（gui/driver_deps.go 旧注释）：split 形态下 ListSessions 只填 ID/Name/UpdatedAt，
// Status/ApprovalCount/Unread/FailureKind 一律留零。于是后台会话的绿点/红点永远
// 不出现——板子给了事实，驱动把它丢了。"留零"不是缺省，是丢失事实。

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestDriverListSessionsMapsStatusFacts(t *testing.T) {
	catalog := &stubCatalog{summaries: []port.SessionSummary{
		{
			SessionID: "s-unread", Title: "跑完未看",
			Status: dto.SessionStatusIdle, Unread: true,
		},
		{
			SessionID: "s-failed", Title: "模型挂了",
			Status: dto.SessionStatusIdle, FailureKind: "quota_exhausted",
		},
		{
			SessionID: "s-awaiting", Title: "等决策",
			Status: dto.SessionStatusAwaitingApproval, ApprovalCount: 2,
		},
	}}
	deps := testDependencies(t, &stubReads{}, catalog, &stubTurns{},
		&stubAnswers{}, &stubLifecycle{}, "s-unread")
	sessions := deps.SessionCatalog.ListSessions(context.Background())
	if len(sessions) != 3 {
		t.Fatalf("目录行数 = %d，期望 3：%+v", len(sessions), sessions)
	}

	unread := sessions[0]
	if unread.ID != "s-unread" || unread.Status != dto.SessionStatusIdle || !unread.Unread ||
		unread.FailureKind != "" || unread.ApprovalCount != 0 {
		t.Fatalf("未读事实丢失：%+v", unread)
	}
	failed := sessions[1]
	if failed.Status != dto.SessionStatusIdle || failed.FailureKind != "quota_exhausted" || failed.Unread {
		t.Fatalf("失败分类丢失：%+v", failed)
	}
	awaiting := sessions[2]
	if awaiting.Status != dto.SessionStatusAwaitingApproval || awaiting.ApprovalCount != 2 {
		t.Fatalf("审批事实丢失：%+v", awaiting)
	}
}

// 没有事实的行必须原样留零（旧 hub / 未上报）：驱动不得补一个 idle 或 false。
func TestDriverListSessionsKeepsMissingFactsMissing(t *testing.T) {
	catalog := &stubCatalog{summaries: []port.SessionSummary{
		{SessionID: "s-legacy", Title: "旧板子"},
	}}
	deps := testDependencies(t, &stubReads{}, catalog, &stubTurns{},
		&stubAnswers{}, &stubLifecycle{}, "s-legacy")
	sessions := deps.SessionCatalog.ListSessions(context.Background())
	if len(sessions) != 1 {
		t.Fatalf("目录行数 = %d，期望 1", len(sessions))
	}
	row := sessions[0]
	if row.Status != dto.SessionStatusUnknown || row.Unread || row.FailureKind != "" || row.ApprovalCount != 0 {
		t.Fatalf("没有事实时必须留零（灰点），不得伪造：%+v", row)
	}
}
