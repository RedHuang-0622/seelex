package dotsessiondapp

import (
	"context"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
)

// sessiond_dot_pending.go —— 群聊静默记账的**宿主归并面**（v30 D4，S04 后半）：
// 宿主是聊天会话分片的唯一写者（epoch 租约不变式），Hub 写进
// pending_context.jsonl 的静默期消息由宿主在**回合开始时首步 Drain**——归并
// 结果随本次回合的输入一起进入正式分片（输入文本本来就持久化），LLM 因此
// "完整理解前文"。Drain 幂等：读完即清空，不会重复归并。

// pendingMergeTurnRunner 是 Dot 回合执行器的归并装饰层：RunTurn 前把缓冲里
// 的静默期消息拼到输入前部（只服务 master/dot-session 装配；普通会话直通）。
type pendingMergeTurnRunner struct {
	Inner    sessiondapp.TurnRunner
	DataRoot string
}

// RunTurn 归并缓冲后透传（缓冲读失败不吞：显式失败优于静默丢上下文）。
func (r *pendingMergeTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if r == nil || r.Inner == nil {
		return errors.New("boot: 群聊归并层缺少执行器")
	}
	merged, err := mergePendingChatContext(r.DataRoot, sessionID, input)
	if err != nil {
		return err
	}
	return r.Inner.RunTurn(ctx, sessionID, turnID, merged, emit)
}

// mergePendingChatContext 是可测核心：读回缓冲并拼装前缀块（空缓冲字节不变）。
func mergePendingChatContext(dataRoot, sessionID, input string) (string, error) {
	if strings.TrimSpace(dataRoot) == "" {
		return input, nil
	}
	rows, err := chatstore.New().DrainPendingContext(dataRoot, sessionID)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return input, nil
	}
	var b strings.Builder
	b.WriteString("[群聊静默期消息——先理解这些再回应本次消息]\n")
	for _, row := range rows {
		who := strings.TrimSpace(row.SenderName)
		if who == "" {
			who = "成员"
		}
		b.WriteString("- " + who + "：" + strings.TrimSpace(row.Text) + "\n")
	}
	return strings.TrimSpace(b.String()) + "\n\n" + input, nil
}

// mergePendingChatContext 之上没有别的写入口；测试见 sessiond_dot_pending_test.go。
