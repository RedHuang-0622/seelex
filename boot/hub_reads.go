package boot

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// 本文件是 hub 驱动只读面的**装配**（wi-p4-store-reads）：把 store 的行读数
// （`store.SessionReads`）接成板侧端口（`apphub.SessionReads`），并接进 RunHub。
//
// 为什么接缝必须落在这里：`application/hub` 只依赖 `contract/hub`（端口形状里出现
// `apphub.SessionContent`，store 无法用结构满足它），而 store 也不许 import
// application —— 与 `boot/hub_index.go` 的 storeScanAdapter、`boot/hub_journal.go`
// 的 hostEventJournal 同一条取向：**两侧的接缝只能落在装配层**。
//
// 本文件只做三件事，不做判断：
//   - 行投影（`store.Event` → `contracthub.ConversationRow`，带上行身份）；
//   - 错误姿态（原样上抛，见下面"错误翻译"那一段的理由）；
//   - 会话→项目的绑定查询（事实源 = workspace 绑定表）。
//
// 窗口口径**不在这里**：`WindowSize` 留 0，由服务端用 `limits.history_window` 填
// （`application/hub/server.readWindow` 的同一处）。装配层再写一个 200 就是第二份口径。

// storeSessionReads 把 store 行的读数翻译成板侧端口形状。
type storeSessionReads struct {
	reads *store.SessionReads
}

// 端口一致性的编译期断言：形状一旦漂开，先崩装配而不是运行期悄悄不再满足端口。
var _ apphub.SessionReads = storeSessionReads{}

// Snapshot 读最新 limit 行（板侧 `session.snapshot`）。
func (adapter storeSessionReads) Snapshot(ctx context.Context, sessionID string, limit int) (apphub.SessionContent, error) {
	page, err := adapter.reads.Snapshot(ctx, sessionID, limit)
	if err != nil {
		return apphub.SessionContent{}, err
	}
	return sessionContentOf(page), nil
}

// History 读"以 before_seq 为最后一行"的一页（含接缝行；板侧 `session.history`）。
func (adapter storeSessionReads) History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error) {
	page, err := adapter.reads.History(ctx, sessionID, beforeSeq, limit)
	if err != nil {
		return apphub.SessionContent{}, err
	}
	return sessionContentOf(page), nil
}

// sessionContentOf 是端口投影的唯一实现（字段逐个搬，不重算语义）。
//
// `Limit` 取**本页实际行数**：快照恰好到底时它小于请求值，这是事实而不是错误；
// 服务端在 `Limit<=0`（空会话）时才回填调用方收敛后的值。
// `WindowSize` 故意留 0：窗口口径只有一个来源（`limits.history_window`），
// 由服务端填，装配层不重复一次。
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
	content := apphub.SessionContent{
		SessionID: page.SessionID,
		Title:     page.Title,
		Limit:     len(rows),
		Rows:      rows,
		HasMore:   page.HasMore,
		SeamFound: page.SeamFound,
	}
	return content
}

// 错误翻译刻意只有一条：**原样上抛**。
//
// 为什么不把 `fs.ErrNotExist` 翻成 `apphub.ErrSessionNotFound`：存储侧出现
// `fs.ErrNotExist` 的场合不止一种（会话目录缺失、分片被并发清理删掉），把它一律
// 说成"这个会话不存在"是假事实——后者其实是可重试的读写竞态。而"会话是否存在"
// 本来就有唯一判据：板子的索引行（`server.sessionEntry`）在调用本端口之前已经判过。
// 于是这里只回答盘上有什么；读不出来原样交给服务端映射 `READ_FAILED`（可重试）。

// newStoreSessionReads 在既有 store 句柄上装配读面（不新开数据根）。
//
// storePath 只用来定位**同一个数据根**上的 workspace 绑定表：与
// `boot.InitWorkspaceRepo`/`sessionKeyFor` 同一口径（`filepath.Dir(storePath)`）。
func newStoreSessionReads(stores *store.Stores, storePath string) apphub.SessionReads {
	return storeSessionReads{reads: store.NewSessionReads(stores.Router, sessionProjectLookup(filepath.Dir(storePath)))}
}

// sessionProjectLookup 回答"这个会话属于哪个项目"。
//
// 每次调用都重新读盘，**刻意不缓存**：hub 与 GUI/sessiond 是两个进程，GUI 新建
// 会话时写的是 workspace_index.json；hub 缓存住一份绑定表，新会话在板子上就会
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

// resolveReads 选会话读面实现：显式注入 > 复用事件库已打开的 store 句柄 >
// 自行打开数据根 > 未装配（显式 METHOD_NOT_IMPLEMENTED）。
//
// 第二返回非 nil = 本函数自己打开的句柄，应由 HubApp 在 Shutdown 里关掉；
// 复用时返回 nil（句柄归事件库所有，关两次会让还在跑的事件库拿到已关闭的路由）。
func resolveReads(opts HubOptions, stores *store.Stores) (apphub.SessionReads, *store.Stores, error) {
	if opts.Reads != nil {
		return opts.Reads, nil, nil
	}
	storePath := strings.TrimSpace(opts.StorePath)
	if storePath == "" {
		// 没有数据根 = 没有可读的盘：不是"降级"，而是"这块板本来就不带内容"。
		return nil, nil, nil
	}
	if stores != nil {
		return newStoreSessionReads(stores, storePath), nil, nil
	}
	// 事件库被显式注入（不归本进程的句柄）但数据根仍在：读面需要自己的句柄。
	// allowMultiProcess 与 buildHostEventJournal 同口径（hub 与 sessiond 共写一个根）。
	allowMultiProcess := true
	opened, err := store.OpenStores(filepath.Dir(storePath), storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		return nil, nil, fmt.Errorf("boot: 打开 hub 会话读面失败: %w", err)
	}
	return newStoreSessionReads(opened, storePath), opened, nil
}
