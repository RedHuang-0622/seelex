package hubclient

// session_list_test.go —— `session.list` → 端口视图的字段映射（B8-1）。
//
// 判据（plan E11）：hub 保留 `is_subsession` 行，过滤是客户端的事；驱动必须把
// 这一格与 `pending` 状态**逐字**搬进 `port.SessionSummary`，不得在驱动侧剔除
// 或翻译。跨语言一致性：TUI 的 `sessionRowVisible` 与会话列表的
// `is_subsession` 语义与此处同一张输入/输出表。

import (
	"testing"

	contractdto "github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestSummaryOfCarriesSubsessionMarker(t *testing.T) {
	summary := summaryOf(contracthub.SessionEntry{
		SessionID:    "child",
		Title:        "下级",
		IsSubsession: true,
		Status:       contractdto.SessionStatusPending,
	})
	if !summary.IsSubsession {
		t.Fatal("summaryOf 必须逐字搬运 is_subsession：客户端按它过滤，驱动不得替 hub 剔除")
	}
	if summary.Status != contractdto.SessionStatusPending {
		t.Fatalf("status = %v, want pending", summary.Status)
	}
}

func TestSummaryOfTopLevelRowKeepsFalseMarker(t *testing.T) {
	summary := summaryOf(contracthub.SessionEntry{SessionID: "parent"})
	if summary.IsSubsession {
		t.Fatal("缺 is_subsession 的顶层行必须保持 false，不得被补成下级")
	}
}
