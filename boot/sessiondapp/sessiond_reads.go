package sessiondapp

// sessiond_reads.go — 「会话读面」的**执行体**（W4）：宿主的两个单元读方法。
//
// ## 为什么执行体在这
//
// 读一行会话内容需要两样东西：那个会话的 store 句柄，以及「这个会话属于哪个项目」
// 的绑定查询。两样都在 sessiond 这一侧：`RunSessionAssembly` 已经打开同一个数据根
// 上的 store（`assembly.Store`，带会话写权作用域），workspace 绑定表也在同一个根上。
// 板子不需要再开一份——W4 之前它开了（`boot/hub_reads.go` 的 storeSessionReads），
// 那正是 C6 要拆的耦合：hub 是网关不是引擎。
//
// ## 形状：本文件只认 apphub 与本文件声明的窄接口
//
//   - 方法名与参数形状：`application/hub/reads_invoke.go`（两端同一个类型）；
//   - 回执：`apphub.SessionContent` 本身（带 json 标签），行用 `contracthub.ConversationRow`。
//
// 于是「宿主回什么」与「板解什么」之间没有第二份声明可以漂开（审计 §5.2-2）。
// 读法只有两个（快照 / 带接缝的一页），本文件把它们收成 `SessionPageReader`——
// 一个方法就是它真正用到的那两三个读法。**store 的类型一个都不出现在本文件**：
// 根 store 的构造与 page→回执投影在 `boot/application.go`（理由见那里的注释），
// 所以 M10 的 import ratchet 里「生产代码直接 import 根 store 的文件」只减不增。
//
// ## 错误姿态：原样上抛
//
// 为什么不把 store 的 `fs.ErrNotExist` 翻成 `apphub.ErrSessionNotFound`：存储侧出现
// `fs.ErrNotExist` 的场合不止一种（会话目录缺失、分片被并发清理删掉），把它一律说成
// 「这个会话不存在」是假事实——后者其实是可重试的读写竞态。「会话是否存在」本来就有
// 唯一判据：板子的索引行（`server.sessionEntry`）在调用读面之前已经判过了。
// 于是这里只回答盘上有什么；读不出来就把 `INVOKE_FAILED` 交回去，板侧再映射成
// 可重试的 READ_FAILED（见 `server.readFailure`）。
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SessionPageReader 是宿主读面**唯一**依赖的存储窄口（两个读法，一个不多）。
//
// 为什么是一格本文件声明的接口而不是某个具体类型：执行体只需要「按会话读一页」这个
// 动作，把根 store 的具体类型在签名上固定下来，就等于把 store 的类型面绑进宿主收件
// 循环（读面单测也得先开一个真数据根）。窄口同时让 `boot/application.go` 的适配器与
// 测试夹具可以互换，而回执形状仍是同一个 `apphub.SessionContent`。
//
// nil = 本进程没有可用的读面（未装配存储 / 未注入读者）：注册表缺席，见
// `sessionReadInvocations`。
type SessionPageReader interface {
	// Snapshot 读最新 limit 行（按 Seq 升序）。
	Snapshot(ctx context.Context, sessionID string, limit int) (apphub.SessionContent, error)
	// History 读以 before_seq 为末尾的一页（含接缝行；before_seq=0 = 最新一页）。
	History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error)
	Events(ctx context.Context, sessionID string, afterSeq uint64, limit int, kinds []string) (contracthub.SessionEventsResult, error)
}

// FrontendSnapshotProvider is the sessiond's complete application-owned view.
// Paged store rows remain the history authority; this projection supplies the
// runtime/task/tool facts only the owning Application can assemble.
type FrontendSnapshotProvider interface {
	FrontendSnapshot() (protocol.Snapshot, error)
}

// sessionReadInvocations 把读面窄口装配成两个单元方法（`session.snapshot` / `session.history`）。
//
// reader == nil = 返回 nil 注册表：板子调过来会得到 METHOD_NOT_IMPLEMENTED——这是
// 「这块进程不承载内层」的诚实回答，而不是空页。
func sessionReadInvocations(reader SessionPageReader, snapshotters ...FrontendSnapshotProvider) map[string]InvokeHandler {
	if reader == nil {
		return nil
	}
	var snapshotter FrontendSnapshotProvider
	if len(snapshotters) > 0 {
		snapshotter = snapshotters[0]
	}
	return map[string]InvokeHandler{
		apphub.UnitMethodSessionSnapshot: sessionReadHandler(apphub.UnitMethodSessionSnapshot,
			func(ctx context.Context, params apphub.SessionReadInvokeParams) (apphub.SessionContent, error) {
				content, err := reader.Snapshot(ctx, params.SessionID, params.Limit)
				if err != nil || snapshotter == nil {
					return content, err
				}
				view, err := snapshotter.FrontendSnapshot()
				if err != nil {
					return apphub.SessionContent{}, fmt.Errorf("boot: session frontend snapshot unavailable: %w", err)
				}
				raw, err := json.Marshal(view)
				if err != nil {
					return apphub.SessionContent{}, fmt.Errorf("boot: session frontend snapshot encode: %w", err)
				}
				content.View = raw
				return content, nil
			}),
		apphub.UnitMethodSessionHistory: sessionReadHandler(apphub.UnitMethodSessionHistory,
			func(ctx context.Context, params apphub.SessionReadInvokeParams) (apphub.SessionContent, error) {
				return reader.History(ctx, params.SessionID, params.BeforeSeq, params.Limit)
			}),
		apphub.UnitMethodSessionEvents: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params apphub.SessionReadInvokeParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, fmt.Errorf("boot: session.events 参数无法解析: %w", err)
				}
			}
			if strings.TrimSpace(params.SessionID) == "" {
				return nil, fmt.Errorf("boot: session.events 缺少 session_id")
			}
			if params.Limit <= 0 {
				return nil, fmt.Errorf("boot: session.events 需要正的 limit")
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return reader.Events(ctx, params.SessionID, params.AfterSeq, params.Limit, params.Kinds)
		},
	}
}

// sessionReadHandler 是两个读方法共用的薄壳：解参 → 读一次 → 交回线上形状。
//
// `read` 是这次读法「唯一的差异」（快照 vs 带接缝的一页）；其余（参数校验、行投影、
// Limit 取实际行数）两种读法一字不差，所以只写一遍。
//
// 执行体在宿主收件循环里**同步**跑（`SessiondHost.handleInvoke`）：读一页是两次
// 小 I/O，比「为读面再起一套协程池」便宜；真出现慢盘时该优化的是 store，不是这里。
func sessionReadHandler(method string, read func(context.Context, apphub.SessionReadInvokeParams) (apphub.SessionContent, error)) InvokeHandler {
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
			return nil, fmt.Errorf("boot: %s 需要正的 limit（窗口口径只能来自板子的 limits.history_window）", method)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		content, err := read(ctx, params)
		if err != nil {
			return nil, err
		}
		return content, nil
	}
}

// sessionReadInvocationsOf 取本进程那份 store 句柄来装配读面注册表（W4）。
//
// 装配产物缺席 = nil 注册 = 板子调过来会得到 METHOD_NOT_IMPLEMENTED
// （「这个进程不承载内层」的诚实回答）。注意别把 typed nil 交出去：
// `(*store.Stores)(nil)` 装进接口不等于 nil，所以先在装配层判空。
func sessionReadInvocationsOf(assembly *SessionAssembly, storePath string) map[string]InvokeHandler {
	if assembly == nil || assembly.Store == nil {
		return nil
	}
	// 这里只转交装配产物，不出现 store 的类型名：构造与适配都在 boot/application.go。
	invocations := SessionReadInvocations(assembly.Store.Stores, storePath, sessionFrontendSnapshotter{service: assembly.Application})
	if invocations == nil {
		return nil
	}
	// 全量用户输入索引走 application 层（InputIndexApplication），不读数据根页面。
	// provider 缺席 = 不注册 = 板子显式拿 METHOD_NOT_IMPLEMENTED，不回空索引。
	if assembly.Application != nil {
		invocations[apphub.UnitMethodSessionInputIndex] = sessionInputIndexHandler(
			sessionInputIndexProvider{service: assembly.Application})
	}
	return invocations
}

// SessionInputIndexProvider 是宿主侧对全量用户输入索引的窄依赖面。
type SessionInputIndexProvider interface {
	SessionInputIndex(sessionID string) (protocol.SessionInputIndex, error)
}

type sessionInputIndexProvider struct {
	service *application.Service
}

func (provider sessionInputIndexProvider) SessionInputIndex(sessionID string) (protocol.SessionInputIndex, error) {
	return provider.service.SessionInputIndex(sessionID)
}

// sessionInputIndexHandler 是 session.input_index 的宿主执行体：解参 → 交给
// application 的唯一实现。窗口/摘要/loaded 语义都不在这里重算。
func sessionInputIndexHandler(provider SessionInputIndexProvider) InvokeHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params apphub.SessionReadInvokeParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, fmt.Errorf("boot: session.input_index 参数无法解析: %w", err)
			}
		}
		sessionID := strings.TrimSpace(params.SessionID)
		if sessionID == "" {
			return nil, fmt.Errorf("boot: session.input_index 缺少 session_id")
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return provider.SessionInputIndex(sessionID)
	}
}

type sessionFrontendSnapshotter struct {
	service *application.Service
}

func (snapshotter sessionFrontendSnapshotter) FrontendSnapshot() (protocol.Snapshot, error) {
	return assembly.FrontendSnapshot(snapshotter.service)
}
