package sessiondapp

import (
	"fmt"
	"sync"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是**审批事实的生产接线**（wi-p5-approval-truth 缺口 ②）。
//
// 此前的形状：`host.approval.open/closed` 这两个方法板上早就实现了（pinned
// awaiting_approval + 落盘 + 读面投影），但**没有生产调用者**——只有测试手搓
// 帧。真实链路上，宿主进程里的 broker 开出待批项时，板上什么也看不见：
//
//	broker.Request（宿主进程内，工具在等点头）
//	  → GUI 记账（SetObserver，单槽位已占用）    ✅ 本进程可见
//	  → 板子的 awaiting_approval / 待批卡         ❌ 从来没人上报
//
// 缺口 ② 的两半分都在这里收口：broker 侧加"可叠加观察面"（AddObserver），
// boot 侧把宿主上报口注册成那个叠加面。于是同一次通知有两家收到：
// GUI 记账（主槽位，语义不变）与 hub 记账（叠加面，走管道上报）。
//
// 三条纪律：
//  1. 只报**本会话**的待批：broker 在一个进程里可能同时握着多个会话的审批
//     （subagent/teammate 在别的会话里跑），跨会话上报会把 A 会话的卡画到
//     B 会话上；
//  2. 串行 + 不反压：上报走同一把锁，失败只记一行——审批本身照旧挂着等人，
//     绝不因为"报不上去"就把决策点撤掉（那等于替人跳过了一次拍板）；
//  3. 结案不带选项内容：观察面的形状只有 (sessionID, requestID, interaction)，
//     选的是哪个选项由裁决路径自己报（`interaction.answer` → `host.resolve`
//     → 宿主解析后回 `host.approval.closed`）。不在这里补一份"猜测的选项"。

// approvalReporter 是审批事实的宿主上报口（`*SessiondHost` 满足它）。
//
// 用接口而不是具体类型：这样"接线是否真的把事实送出去了"可以直接用假宿主
// 断在 boot 包里，不必为了测一行接线起一整个 hub + 管道。
type approvalReporter interface {
	ReportApprovalOpenWithPrompt(decisionID string, prompt *contracthub.InteractionView) error
	ReportApprovalClosed(decisionID, optionID string) error
}

// wireApprovalReporter 把 broker 的待批变化接到宿主上报口。
//
// 返回 error 只为与 wireJobReporter 同形（本函数不做 I/O，恒 nil）：注册本身
// 不会失败，真正会上报失败的是之后的每一次回调，那些只记日志。
func (a *SessiondApp) wireApprovalReporter(host approvalReporter, assembly *SessionAssembly) error {
	if host == nil || assembly == nil || assembly.Approval == nil {
		return nil
	}
	sessionID := a.opts.SessionID
	var mu sync.Mutex
	assembly.Approval.AddObserver(func(owner, requestID string, interaction *model.Interaction) {
		if owner != sessionID {
			// 别的会话的待批：本宿主的管道只代表自己那条会话（写权边界 D11）。
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var err error
		if interaction != nil {
			// 投影的事实源是 broker 手里那份待批项（唯一投影点：ApprovalInteractionView）。
			view := ApprovalInteractionView(*interaction)
			err = host.ReportApprovalOpenWithPrompt(requestID, &view)
		} else {
			err = host.ReportApprovalClosed(requestID, "")
		}
		if err != nil {
			_, _ = fmt.Fprintf(a.opts.ErrOut,
				"[sessiond] 审批上报失败（decision=%s open=%v）：%v（板子上没有这笔待批；本机审批照常等人）\n",
				requestID, interaction != nil, err)
		}
	})
	return nil
}
