package boot

// sessiond_reads.go —— 会话读面的**执行体**（W4）：宿主的两个单元读方法。
//
// ## 为什么执行体在这里
//
// 读一行会话内容需要两样东西：那个会话的 store 句柄，以及"这个会话属于哪个项目"
// 的绑定查询。两样都在 sessiond 这一侧：`RunSessionAssembly` 已经打开同一个数据根
// 的 store（`assembly.Store`，带会话写权作用域），workspace 绑定表也在同一个根上。
// 板子不需要再开一份——W4 之前它开了（`boot/hub_reads.go` 的 storeSessionReads），
// 那正是 C6 要拆的耦合：hub 是网关不是引擎。
//
// ## 形状
//
//   - 方法名与参数形状：`application/hub/reads_invoke.go`（两端同一个类型）；
//   - 回执：`apphub.SessionContent` 本身（带 json 标签），行用 `contracthub.ConversationRow`。
//
// 于是"宿主回什么"与"板解什么"之间没有第二份声明可以漂开（审美 §5.2-2）。
//
// ## 错误姿态：原样上抛
//
// 为什么不把 store 的 `fs.ErrNotExist` 翻成 `apphub.ErrSessionNotFound`：存储侧出现
// `fs.ErrNotExist` 的场合不止一种（会话目录缺失、分片被并发清理删掉），把它一律说成
// "这个会话不存在"是假事实——后者其实是可重试的读写竞态。而"会话是否存在"本来就有
// 唯一判据：板子的索引行（`server.sessionEntry`）在调用读面之前已经判过。
// 于是这里只回答盘上有什么；读不出来就把 `INVOKE_FAILED` 交回去，板侧再映射成
// 可重试的 READ_FAILED（见 `server.readFailure`）。

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// SessionReadInvocations 在**既有 store 句柄**上装配两个单元读方法（不新开数据根）。
//
// 返回 nil = 本进程没有 store（未装配会话存储）：注册表缺席，板子调过来会得到
// METHOD_NOT_IMPLEMENTED——这是"这块进程不承载内容"的诚实回答，而不是空页。
func SessionReadInvocations(stores *store.Stores, storePath string) map[string]InvokeHandler {
	if stores == nil || stores.Router == nil {
		return nil
	}
	reads := store.NewSessionReads(stores.Router, sessionProjectLookup(filepath.Dir(storePath)))
	return map[string]InvokeHandler{
		apphub.UnitMethodSessionSnapshot: sessionReadHandler(apphub.UnitMethodSessionSnapshot,
			func(ctx context.Context, params apphub.SessionReadInvokeParams) (store.SessionPage, error) {
				return reads.Snapshot(ctx, params.SessionID, params.Limit)
			}),
		apphub.UnitMethodSessionHistory: sessionReadHandler(apphub.UnitMethodSessionHistory,
			func(ctx context.Context, params apphub.SessionReadInvokeParams) (store.SessionPage, error) {
				return reads.History(ctx, params.SessionID, params.BeforeSeq, params.Limit)
			}),
	}
}

// sessionReadHandler 是两个读方法共用的薄壳：解参数 → 读一页 → 交回线上形状。
//
// `page` 是"这次读法"的唯一差异（快照 vs 带接缝的一页）；其余（参数校验、
// 行投影、Limit 取实际行数）两种读法一字不差，所以只写一遍。
//
// 执行体在宿主收件循环里**同步**跑（`SessiondHost.handleInvoke`）：读一页是两次
// 小 I/O，比"为读面再起一套协程池"便宜；真出现慢盘时该优化的是 store，不是这里。
func sessionReadHandler(method string, page func(context.Context, apphub.SessionReadInvokeParams) (store.SessionPage, error)) InvokeHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params apphub.SessionReadInvokeParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, fmt.Errorf("boot: %s 参数无法解析: %w", method, err)
			}
		}
		if strings.TrimSpace(params.SessionID) == "" {
			return nil, fmt.Errorf("boot: %s 缺少 session_id", method)
		}
		// limit 必须由调用方收敛（窗口口径在板子一处）：这里不补缺省值——
		// 补一个就是第二份窗口口径，迟早与 limits.history_window 漂开。
		if params.Limit <= 0 {
			return nil, fmt.Errorf("boot: %s 需要正数 limit（窗口口径只能来自板子的 limits.history_window）", method)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := page(ctx, params)
		if err != nil {
			return nil, err
		}
		return sessionContentOf(result), nil
	}
}

// sessionContentOf 是端口投影的唯一实现（字段逐个搬，不重算语义）。
//
// `Limit` 取**本页实际行数**：快照恰好到底时它小于请求值，这是事实而不是错误；
// 服务端在 `Limit<=0`（空会话）时才回填调用方收敛后的值。
// `WindowSize` 故意留 0：窗口口径只有一个来源（`limits.history_window`），
// 由板侧服务端填，宿主不重复一次。
func sessionContentOf(page store.SessionPage) apphub.SessionContent {
	rows := make([]contracthub.ConversationRow, 0, len(page.Rows))
	for _, row := range page.Rows {
		rows = append(rows, contracthub.ConversationRow{
			RowSeq: row.Seq,
			// RowID 是同一逻辑单元的稳定身份（`message_id`）：驱动用它按内容对齐，
			// 空 = 这一行没有稳定身份，驱动必须退化成按 row_seq 对齐。
			RowID:   row.MessageID,
			Role:    row.Role,
			Content: row.Content,
			At:      row.CreatedAt,
		})
	}
	return apphub.SessionContent{
		SessionID: page.SessionID,
		Title:     page.Title,
		Limit:     len(rows),
		Rows:      rows,
		HasMore:   page.HasMore,
		SeamFound: page.SeamFound,
	}
}

// sessionReadInvocationsOf 取本进程那份 store 句柄来装配读面注册表（W4）。
//
// 装配产物缺席 = nil 注册表 = 板子调过来会得到 METHOD_NOT_IMPLEMENTED
// （"这个进程不承载内容"的诚实回答）。注意别把 typed nil 交出去：
// `(*store.Stores)(nil)` 装进接口不等于 nil，所以先在装配层判空。
func sessionReadInvocationsOf(assembly *SessionAssembly, storePath string) map[string]InvokeHandler {
	if assembly == nil || assembly.Store == nil {
		return nil
	}
	return SessionReadInvocations(assembly.Store.Stores, storePath)
}

// sessionProjectLookup 回答"这个会话属于哪个项目"。
//
// 每次调用都重新读盘，**刻意不缓存**：hub 与 GUI/sessiond 是两个进程，GUI 新建
// 会话时写的是 workspace_index.json；宿主缓存住一份绑定表，新会话在板上就会
// 表现为"读不到历史"（而那是假事实）。一次读一个小 JSON 的代价远小于一个假读数。
func sessionProjectLookup(dataRoot string) store.SessionProjectLookup {
	return func(sessionID string) (string, bool) {
		repo, err := storeworkspace.NewRepoWithStore(dataRoot)
		if err != nil {
			return "", false
		}
		bound, ok := repo.SessionWorkspace(sessionID)
		if !ok || strings.TrimSpace(bound.ID) == "" {
			return "", false
		}
		return bound.ID, true
	}
}
