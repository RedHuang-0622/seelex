package server

// host_reads.go —— 会话读面的**隧道实现**（W4）。
//
// ## 原来是什么样，为什么换
//
// 读面原来由板进程自己链 `store` 回答（`boot/hub_reads.go` 的 storeSessionReads，
// 板给 `--store-path` 就自己开数据根查库）。那与 C6 相反：hub 是网关不是引擎，
// 它不该持有数据的第二份读法。读的执行体在 sessiond——那里本来就开着同一个数据根
// 的 store 句柄（`boot.RunSessionAssembly`），读一行不需要板再开一份。
//
// 于是本文件只做三件事，不做判断：
//   - 把端口调用翻译成一次 `host.invoke`（方法名与参数形状见
//     `application/hub/reads_invoke.go`，两端同一个类型）；
//   - 把回执 JSON 解回 `apphub.SessionContent`（宿主回的字段逐个搬，不重算语义）；
//   - 失败**原样上抛**（下面"错误姿态"那一段）。
//
// ## 错误姿态：三种失败不许折叠成空内容
//
//   - 没有宿主绑定 → `apphub.ErrHostNotBound`（服务端映射 HOST_UNREACHABLE）；
//   - 宿主没注册这个方法 → 宿主回的 METHOD_NOT_IMPLEMENTED，原样交回；
//   - 宿主没回（超时 / 写不进去）→ 明确的"宿主没回"，也原样交回。
//
// 一条都不许变成"空页"：空页会被驱动渲染成"这个会话没有历史"，而那是假事实。
// 相反，"会话是否存在"这个判据也不在这里——板子的索引行（`server.sessionEntry`）
// 在调用本端口之前已经判过；这里只回答"宿主那边有什么"。这与旧适配器同一条取向：
// 存储侧的 `fs.ErrNotExist` 有不止一种来由（会话目录缺失、分片被并发清理删掉），
// 把它一律说成"这个会话不存在"是假事实——后者其实是可以重试的读写竞态。
// 读不出来就原样交给服务端映射（`readFailure`），可重试的事实不冒充不存在。

import (
	"context"
	"encoding/json"
	"fmt"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// hostSessionReads 是 `apphub.SessionReads` 的隧道实现（板侧）。
type hostSessionReads struct {
	server *Server
}

// 端口一致性的编译期断言：形状一旦漂开，先崩装配而不是运行期悄悄不再满足端口。
var _ apphub.SessionReads = hostSessionReads{}
var _ apphub.SessionEventReader = hostSessionReads{}
var _ apphub.SessionInputIndexReader = hostSessionReads{}

// Snapshot 读最新 limit 行（由该会话的宿主执行）。
func (reads hostSessionReads) Snapshot(ctx context.Context, sessionID string, limit int) (apphub.SessionContent, error) {
	return reads.read(ctx, apphub.UnitMethodSessionSnapshot, apphub.SessionReadInvokeParams{
		SessionID: sessionID, Limit: limit,
	})
}

// History 读"以 before_seq 为最后一行"的一页（含接缝行）。
func (reads hostSessionReads) History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error) {
	return reads.read(ctx, apphub.UnitMethodSessionHistory, apphub.SessionReadInvokeParams{
		SessionID: sessionID, BeforeSeq: beforeSeq, Limit: limit,
	})
}

// InputIndex reads the full-session user-input index from the owning sessiond.
func (reads hostSessionReads) InputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	if reads.server == nil {
		return protocol.SessionInputIndex{}, fmt.Errorf("hub: %s 没有装配隧道（server 句柄为空）", apphub.UnitMethodSessionInputIndex)
	}
	raw, err := reads.server.InvokeHost(ctx, sessionID, apphub.UnitMethodSessionInputIndex,
		apphub.SessionReadInvokeParams{SessionID: sessionID})
	if err != nil {
		return protocol.SessionInputIndex{}, err
	}
	var index protocol.SessionInputIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return protocol.SessionInputIndex{}, fmt.Errorf("hub: 宿主回执不是 session.input_index 形状: %w", err)
	}
	return index, nil
}

// Events reads durable transcript rows from the owning sessiond.
func (reads hostSessionReads) Events(
	ctx context.Context,
	sessionID string,
	afterSeq uint64,
	limit int,
	kinds []string,
) (contracthub.SessionEventsResult, error) {
	if reads.server == nil {
		return contracthub.SessionEventsResult{}, fmt.Errorf("hub: %s 没有装配隧道（server 句柄为空）", apphub.UnitMethodSessionEvents)
	}
	raw, err := reads.server.InvokeHost(ctx, sessionID, apphub.UnitMethodSessionEvents,
		apphub.SessionReadInvokeParams{
			SessionID: sessionID, AfterSeq: afterSeq, Kinds: kinds, Limit: limit,
		})
	if err != nil {
		return contracthub.SessionEventsResult{}, err
	}
	var result contracthub.SessionEventsResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return contracthub.SessionEventsResult{}, fmt.Errorf("hub: 宿主回执不是 session.events 形状: %w", err)
	}
	return result, nil
}

// read 是两种读法共用的那一次往返（参数形状、解回执、错误原样上抛都只有这一处）。
func (reads hostSessionReads) read(ctx context.Context, method string, params apphub.SessionReadInvokeParams) (apphub.SessionContent, error) {
	if reads.server == nil {
		return apphub.SessionContent{}, fmt.Errorf("hub: %s 没有装配隧道（server 句柄为空）", method)
	}
	raw, err := reads.server.InvokeHost(ctx, params.SessionID, method, params)
	if err != nil {
		return apphub.SessionContent{}, err
	}
	var content apphub.SessionContent
	if err := json.Unmarshal(raw, &content); err != nil {
		return apphub.SessionContent{}, fmt.Errorf("hub: 宿主回执不是会话内容形状（%s）: %w", method, err)
	}
	// 宿主不回 `window_size`（窗口口径只有板一处）：端口字段保持 0，由服务端填
	// （`readWindow` 的同一处），与旧适配器一字不差。
	content.WindowSize = 0
	return content, nil
}
