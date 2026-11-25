package server

import (
	"context"
	"encoding/json"

	applicationhub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 `session.attach`（v23，B3；v24 增 no_wake）在板侧的实现：驱动回会话的**一次原子挂接**。
//
// 它是既有读面的**编排**，不是第二份读面：
//
//	session.snapshot 的形状（基线一屏 + 宿主视图现场）
//	+ session.events 的分页形状（书签之后的持久补读页）
//	+ 索引里的宿主期号（换宿主判据）
//
// 纪律（与 read_rpc.go 同源，标 ★ 的两条是本方法新增的）：
//   - 只读：不申请租约、不推进 epoch、不改索引；
//   - ★ 快照与补读都是跨进程 RPC，在拿到会话归属后就交给读面执行，不在任何
//     全局锁内等待宿主回话——三段式切换"看起来会卡"的那个阻塞点，本方法从
//     形状上就不许它复发（真正的锁序由 server 收件循环保证：handler 串行、
//     索引查询自持锁、隧道读持 conn 上下文）；
//   - 失败不假装：没有宿主 / 宿主没回各是各的事实，一条都不折叠成空回执；
//   - ★ 坐标不混用：AfterSourceSeq/Watermark 是 source_seq（持久 transcript
//     行号），HostEpoch 是宿主期号，二者永不互相比较。

// handleSessionAttach 编排一次挂接：基线一屏 + 水位 + 补读页 + 宿主期号。
func handleSessionAttach(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionAttachParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.attach 参数无法解析: "+err.Error(),
			"参数形如 {session_id, after_source_seq?, known_host_epoch?, limit?}")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			"参数形如 {session_id, after_source_seq?, known_host_epoch?, limit?}；"+
				"after_source_seq=0 表示无可信缓存，走整份基线")
	}
	entry, protocol := s.sessionEntry(ctx, params.SessionID, "session.attach")
	if protocol != nil {
		return nil, protocol
	}
	// 后台书签轮询的唤醒闸门（v24 no_wake）：请求方声明"宿主不在就别拉起"。
	// 判据只有一条——路由表里没有这条会话的活宿主。它放在 sessionEntry 之后，
	// 保住"会话不存在 = SESSION_NOT_FOUND"优先于"宿主不可达"的错误码判据；
	// 放在 reads.Snapshot 之前，是因为读面穿过宿主隧道时会先过激活门
	// （ensureHostForInvoke→Wake），到那里再拦就晚了——进程已经拉起来了。
	if params.NoWake {
		if _, _, bound := s.hostConn(params.SessionID); !bound {
			return nil, protocolError(contracthub.ErrCodeHostUnreachable,
				"会话 "+params.SessionID+" 当前没有在线宿主（no_wake=true 不拉起宿主进程）",
				"后台书签轮询不拉起宿主：本次失败按轮询退避处理；用户真正回到该会话时走前台 attach（no_wake 缺省 false）照常唤醒")
		}
	}
	epoch := entry.UPID.Epoch
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	if s.isUnmaterializedEmptyDraft(entry) {
		return &contracthub.SessionAttachResult{
			SessionID:   params.SessionID,
			HostEpoch:   epoch,
			Watermark:   0,
			State:       entry.State,
			Title:       entry.Title,
			Rows:        []contracthub.ConversationRow{},
			Window:      readWindow(applicationhub.SessionContent{}, limit, s.opts.HistoryWindow),
			Interaction: s.residency.PendingPrompt(params.SessionID),
			GeneratedAt: s.opts.Now().UTC(),
		}, nil
	}
	reads := s.sessionReads()
	content, err := reads.Snapshot(ctx, params.SessionID, limit)
	if err != nil {
		return nil, s.readFailure("session.attach", err)
	}
	resync := attachResync(params, epoch)
	var catchup *contracthub.SessionEventsResult
	// 期号对不上 = 旧缓存已不可核验：整份基线是唯一正确答案，补读页没有意义。
	if params.AfterSourceSeq > 0 && resync == "" {
		if reader, ok := reads.(applicationhub.SessionEventReader); ok {
			page, pageErr := reader.Events(ctx, params.SessionID, params.AfterSourceSeq, limit, nil)
			if pageErr != nil {
				return nil, s.readFailure("session.attach", pageErr)
			}
			if page.Events == nil {
				page.Events = []contracthub.SessionEventRow{}
			}
			catchup = &page
		}
		// 旧读面不支持 session.events：catchup 保持 nil——基线仍完整，
		// 驱动按整份基线安装即可，不许把"没有补读"装成"没有增量"。
	}
	return &contracthub.SessionAttachResult{
		SessionID:   params.SessionID,
		HostEpoch:   epoch,
		Watermark:   attachWatermark(content),
		State:       entry.State,
		Title:       firstNonEmpty(content.Title, entry.Title),
		Rows:        nonNilRows(content.Rows),
		Window:      readWindow(content, limit, s.opts.HistoryWindow),
		View:        content.View,
		Interaction: s.residency.PendingPrompt(params.SessionID),
		Catchup:     catchup,
		Resync:      resync,
		GeneratedAt: s.opts.Now().UTC(),
	}, nil
}

// attachWatermark 从基线内容里取出水位（source_seq 坐标）。
//
// 首选宿主视图的 conversation_revision：它就是"当前会话事件流最大 Seq"（快照
// 可能只含窗口内的行，但 ≥ 水位的增量必然不在基线里）。视图缺席（老宿主/老数据）
// 时退回基线行里的最大行号——保守取小只会让补读页多带几行已见过的行，驱动按行
// 身份幂等合并，不会丢也不会重。
func attachWatermark(content applicationhub.SessionContent) uint64 {
	if len(content.View) > 0 {
		var view struct {
			ConversationRevision uint64 `json:"conversation_revision"`
		}
		if json.Unmarshal(content.View, &view) == nil && view.ConversationRevision > 0 {
			return view.ConversationRevision
		}
	}
	var max uint64
	for _, row := range content.Rows {
		if row.RowSeq > max {
			max = row.RowSeq
		}
	}
	return max
}

// attachResync 判定本地缓存还能不能增量拼：宿主期号对不上就整份重装。
// 期号是宿主换代的 fencing token——上一任写的缓存，这一任没有义务也没有办法
// 验证，宁可重装也不拼出一个半懂状态。任一侧期号缺失（0）时无法判定，按可拼
// 处理：书签坐标本身是 store 的 source_seq，跨宿主仍然单调，这是它比"推送 seq
// 缓存"安全的根本原因。
func attachResync(params contracthub.SessionAttachParams, epoch uint64) string {
	if params.KnownHostEpoch == 0 || epoch == 0 {
		return ""
	}
	if params.KnownHostEpoch != epoch {
		return contracthub.ResyncAttachFull
	}
	return ""
}
