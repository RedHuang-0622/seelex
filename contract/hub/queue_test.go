package hub_test

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// queue_commit_test.go — 就绪队列**整批提交**契约（`queue.commit`）的判据。
//
// 这一批提交是"编辑队列 → 就绪队列"的唯一入口（M2 实现）：整批保序、幂等。
// 契约层只钉四件事：会话非空、批次非空、每条 client_msg_id 与正文非空、批内
// client_msg_id 唯一（它是幂等键，重复会让同一条消息入队两次）。

func validQueueCommitParams() hub.QueueCommitParams {
	return hub.QueueCommitParams{
		SessionID: "sess-1",
		Items: []protocol.QueueCommitItem{
			{ClientMsgID: "m-1", Content: "第一条"},
			{ClientMsgID: "m-2", Content: "第二条"},
		},
	}
}

func TestQueueCommitParamsValidateAcceptsWellFormedBatch(t *testing.T) {
	if err := validQueueCommitParams().Validate(); err != nil {
		t.Fatalf("合法批次被拒：%v", err)
	}
}

func TestQueueCommitParamsValidateRejectsMalformedBatch(t *testing.T) {
	cases := []struct {
		name   string
		params hub.QueueCommitParams
		want   string
	}{
		{
			name:   "空 session_id",
			params: hub.QueueCommitParams{Items: []protocol.QueueCommitItem{{ClientMsgID: "m-1", Content: "x"}}},
			want:   "session_id",
		},
		{
			name:   "空白 session_id",
			params: hub.QueueCommitParams{SessionID: "   ", Items: []protocol.QueueCommitItem{{ClientMsgID: "m-1", Content: "x"}}},
			want:   "session_id",
		},
		{
			name:   "空 items",
			params: hub.QueueCommitParams{SessionID: "sess-1"},
			want:   "items",
		},
		{
			name: "空 client_msg_id",
			params: hub.QueueCommitParams{
				SessionID: "sess-1",
				Items:     []protocol.QueueCommitItem{{Content: "x"}},
			},
			want: "client_msg_id",
		},
		{
			name: "空 content",
			params: hub.QueueCommitParams{
				SessionID: "sess-1",
				Items:     []protocol.QueueCommitItem{{ClientMsgID: "m-1"}},
			},
			want: "content",
		},
		{
			name: "批内 client_msg_id 重复",
			params: hub.QueueCommitParams{
				SessionID: "sess-1",
				Items: []protocol.QueueCommitItem{
					{ClientMsgID: "m-1", Content: "第一条"},
					{ClientMsgID: "m-1", Content: "重复的幂等键"},
				},
			},
			want: "client_msg_id",
		},
	}
	for _, entry := range cases {
		t.Run(entry.name, func(t *testing.T) {
			err := entry.params.Validate()
			if err == nil {
				t.Fatalf("非法批次被放行（期望报错）")
			}
			if !strings.Contains(err.Error(), entry.want) {
				t.Fatalf("报错文案 = %q，期望提到 %q", err.Error(), entry.want)
			}
		})
	}
}

// 回执形状：是否接受 / 实际入队条数 / 被幂等跳过的条数 / 会话 id。
func TestQueueCommitResultCarriesReceipt(t *testing.T) {
	result := hub.QueueCommitResult{
		Receipt: protocol.QueueCommitReceipt{
			Accepted:  true,
			SessionID: "sess-1",
			Enqueued:  2,
			Skipped:   1,
		},
	}
	if !result.Receipt.Accepted {
		t.Fatal("回执必须带接受标志")
	}
	if result.Receipt.Enqueued != 2 || result.Receipt.Skipped != 1 {
		t.Fatalf("回执条数不对：enqueued=%d skipped=%d", result.Receipt.Enqueued, result.Receipt.Skipped)
	}
	if result.Receipt.SessionID != "sess-1" {
		t.Fatalf("回执会话 id = %q，期望 sess-1", result.Receipt.SessionID)
	}
}
