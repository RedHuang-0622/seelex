package hubclient

// session.go —— 会话生命周期的客户端实现（`session.create/resume/evict/pin/unpin`）。
//
// 这一组是 W4/M2 补上的：此前板子**服务**这五个方法，但驱动面一条都没实现，于是
// "驱动只经帧拿数据"这件事在会话生命周期的命令侧是空话（端口上有声明、线上无人调，
// 就是 §5.2-4 说的装饰）。
//
// 纪律与 read.go 一致：形状转换只在这里做，端口包不认识线上类型；回执里的
// "板子怎么想的"（索引行、epoch、淘汰后状态）原样翻译成 port 的事实，不压缩成 error。

import (
	"context"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var _ port.SessionLifecycle = (*Client)(nil)

// pinReason 是驱动发起 pin/unpin 时写进板日志的原因词：板子按它区分
// "人钉的"与"审批挂起钉的"（后者不受 unpin 影响）。
const pinReason = "driver"

// CreateSession 新建一条会话索引行（`session.create`）。
//
// 回执里的 `Session` 是板子索引里的那一行——驱动不要自己拼一条同形的：两份
// 一旦漂移，UI 上会出现"列表里有、点进去没有"的幽灵会话。
// `Created=false` 表示该 ID 已存在（板子不会覆盖别人的行，见 handler 注释）。
func (c *Client) CreateSession(ctx context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	params := contracthub.SessionCreateParams{
		SessionID:   request.SessionID,
		Title:       request.Title,
		State:       request.State,
		WorkspaceID: request.WorkspaceID,
	}
	reply, err := c.call(ctx, contracthub.MethodSessionCreate, params)
	if err != nil {
		return port.CreateSessionReceipt{}, err
	}
	var result contracthub.SessionCreateResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.CreateSessionReceipt{}, fmt.Errorf("session.create 回执无法解析: %w", err)
	}
	return port.CreateSessionReceipt{Session: summaryOf(result.Session), Created: result.Created}, nil
}

// ResumeSession 唤醒一条会话（`session.resume`）。
//
// 它与 `turn.on` 走板侧的同一条唤醒路径（`Server.Wake`），所以这里只发命令、
// 只翻译回执：驱动不得自己补"等注册"这类动作（那份逻辑在板与宿主之间）。
func (c *Client) ResumeSession(ctx context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	params := contracthub.SessionRefParams{SessionID: sessionID}
	reply, err := c.callWithTimeout(ctx, contracthub.MethodSessionResume, params, LifecycleWakeBudget)
	if err != nil {
		return port.ResumeSessionReceipt{}, err
	}
	var result contracthub.SessionResumeResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.ResumeSessionReceipt{}, fmt.Errorf("session.resume 回执无法解析: %w", err)
	}
	return port.ResumeSessionReceipt{
		SessionID: result.SessionID,
		State:     result.State,
		Epoch:     result.Epoch,
	}, nil
}

// EvictSession 显式淘汰一条会话（`session.evict`）：只释放驻留，不删记录。
//
// 会话正忙时板子回 `SESSION_BUSY{reasons}`——这条错误必须原样上抛（`CodeOf` +
// `BusyReasonsOf` 让调用方按原因分支），不要折成"淘汰成功"。
func (c *Client) EvictSession(ctx context.Context, sessionID string) (port.EvictSessionReceipt, error) {
	params := contracthub.SessionRefParams{SessionID: sessionID}
	reply, err := c.call(ctx, contracthub.MethodSessionEvict, params)
	if err != nil {
		return port.EvictSessionReceipt{}, err
	}
	var result contracthub.SessionEvictResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.EvictSessionReceipt{}, fmt.Errorf("session.evict 回执无法解析: %w", err)
	}
	return port.EvictSessionReceipt{
		Evicted: result.Evicted,
		Epoch:   result.Epoch,
		State:   result.State,
	}, nil
}

// SetSessionPinned 钉住/取消钉住（`session.pin` / `session.unpin`）。
//
// 两个方法是同一个语义的两端，所以这里合成一个入口：调用方传 bool，驱动选方法名。
func (c *Client) SetSessionPinned(ctx context.Context, sessionID string, pinned bool) (port.PinReceipt, error) {
	method := contracthub.MethodSessionPin
	if !pinned {
		method = contracthub.MethodSessionUnpin
	}
	params := contracthub.SessionPinParams{SessionID: sessionID, Reason: pinReason}
	reply, err := c.call(ctx, method, params)
	if err != nil {
		return port.PinReceipt{}, err
	}
	var result contracthub.SessionPinResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.PinReceipt{}, fmt.Errorf("%s 回执无法解析: %w", method, err)
	}
	return port.PinReceipt{Session: summaryOf(result.Session), Pinned: result.Pinned}, nil
}

// summaryOf 把板子的会话行翻成端口视图。
//
// BusyReasons 只在板子给了才非空：空切片与 nil 在 UI 上是同一件事（"不忙"），
// 别在这里造一个长度 0 的切片让调用方误以为"有原因但都空"。
//
// 状态事实四格逐字搬运：板子没给（旧 hub / 未上报）时保持零值，**不补** idle 或
// false——"没有事实"必须原样传给前端（灰点），驱动不替板子伪造状态。
func summaryOf(entry contracthub.SessionEntry) port.SessionSummary {
	summary := port.SessionSummary{
		SessionID:     entry.SessionID,
		Title:         entry.Title,
		State:         string(entry.State),
		LastSeq:       entry.LastSeq,
		UpdatedAt:     entry.UpdatedAt,
		LastActiveAt:  entry.LastActiveAt,
		Status:        entry.Status,
		ApprovalCount: entry.ApprovalCount,
		Unread:        entry.Unread,
		FailureKind:   entry.FailureKind,
		IsSubsession:  entry.IsSubsession,
	}
	if len(entry.BusyReasons) > 0 {
		reasons := make([]string, 0, len(entry.BusyReasons))
		for _, reason := range entry.BusyReasons {
			reasons = append(reasons, string(reason))
		}
		summary.BusyReasons = reasons
	}
	return summary
}
