package hub

import (
	"fmt"
	"strings"
)

// 本文件是 `host.resolve`（板 → 宿主）的参数形状：把人做的一次裁决交给真正持有
// 这个决策点的宿主进程。
//
// 为什么裁决必须下发给宿主、板子自己不能"记一笔就算了"：待决项的所有者是宿主的
// 审批 broker（`backend/limit/approval`），只有它知道这条决策点等着哪个工具调用。
// 板子只是路由——它与 `turn.on` / `host.deliver` 同构：受理不代表执行，真实结果
// 由宿主随后推的 `host.approval.closed` 决定。

// HostResolveParams 是一次裁决的下行参数。
//
// ClientMsgID 是驱动侧的幂等键，原样带到宿主：宿主可以用它把"同一次点击的两次
// 重试"合成一次裁决（网络重试不该让人被问两遍、也不该让一次点击生效两次）。
type HostResolveParams struct {
	UPID        UPID   `json:"upid"`
	DecisionID  string `json:"decision_id"`
	OptionID    string `json:"option_id"`
	ClientMsgID string `json:"client_msg_id,omitempty"`
}

// Validate 校验下行参数（缺 upid / decision_id / option_id 一律拒绝）。
func (p HostResolveParams) Validate() error {
	if err := p.UPID.Normalize().Validate(); err != nil {
		return fmt.Errorf("hub: host.resolve: %w", err)
	}
	if strings.TrimSpace(p.DecisionID) == "" {
		return fmt.Errorf("hub: host.resolve: %w", ErrMissingInteraction)
	}
	if strings.TrimSpace(p.OptionID) == "" {
		return fmt.Errorf("hub: host.resolve: %w", ErrMissingOptionID)
	}
	return nil
}
