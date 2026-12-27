package hubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	session_runtime "github.com/RedHuang-0622/seelex/application/session/runtime"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// 本文件是 hub 冷启动的**索引重建**装配（wi-p3-reindex）：
// store 侧扫描器（store.SessionScanner）→ 应用层重建（apphub.Reindex）→
// 推送 seq 起点（apphub.Fanout.SeedSeq）。
//
// 为什么这段必须在 boot：application/hub 不许 import store（依赖方向），
// store 也不许 import application/hub；两侧的接缝只能落在装配层。

// storeScanAdapter 把 store 的扫描结果翻译成 application/hub 的扫描端口形状。
type storeScanAdapter struct {
	scanner *store.SessionScanner
	// titleFor 把"盘上会话头没有标题"的索引行标题从转录重建出来
	// （transcriptTitleRebuilder.TitleFor；nil = 不重建）。
	titleFor func(sessionID string) string
}

// ScanSessions 实现 apphub.StoreScanner。
func (a storeScanAdapter) ScanSessions(ctx context.Context) (apphub.StoreScan, error) {
	if a.scanner == nil {
		return apphub.StoreScan{}, nil
	}
	scan, err := a.scanner.ScanSessions(ctx)
	if err != nil {
		return apphub.StoreScan{}, err
	}
	out := apphub.StoreScan{
		Sessions: make([]apphub.StoreSession, 0, len(scan.Sessions)),
		Failures: make([]apphub.StoreScanFailure, 0, len(scan.Failures)),
	}
	for _, session := range scan.Sessions {
		topologyView, topologyErr := decodeSessionTopology(session.SessionID, session.Topology)
		if topologyErr == "" {
			topologyErr = session.TopologyError
		}
		out.Sessions = append(out.Sessions, apphub.StoreSession{
			SessionID:     session.SessionID,
			Title:         session.Title,
			UpdatedAt:     session.UpdatedAt,
			IsSubsession:  session.IsSubsession,
			Ephemeral:     session.Ephemeral,
			LastSeq:       session.LastSeq,
			Parents:       session.Parents,
			Launch:        session.Launch,
			Topology:      topologyView,
			TopologyError: topologyErr,
		})
	}
	for _, failure := range scan.Failures {
		out.Failures = append(out.Failures, apphub.StoreScanFailure{
			Path: failure.Path, Reason: failure.Reason,
		})
	}
	// 标题重建（QA 2026-11-13 发现 3）：会话头已有标题的行原样保留（运行期写穿
	// 是权威首写事实）；没有标题的行从转录首条用户输入派生——读与截断判据全部
	// 复用运行期实现（见 transcriptTitleRebuilder），这里只做装配接线。
	if a.titleFor != nil {
		for index := range out.Sessions {
			if err := ctx.Err(); err != nil {
				return apphub.StoreScan{}, err
			}
			if strings.TrimSpace(out.Sessions[index].Title) != "" {
				continue
			}
			if rebuilt := a.titleFor(out.Sessions[index].SessionID); rebuilt != "" {
				out.Sessions[index].Title = rebuilt
			}
		}
	}
	return out, nil
}

// transcriptTitleRebuilder 把"会话头没有标题"的会话从转录重建标题（只读）。
//
// QA 2026-11-13 发现 3 的丢失链：标题在回合开始时由 sessiond 写穿
// （head.Meta.Summary），但写穿有缺口——标题先于首次提交设置（布局未建时
// setMessageTitleStored 跳过），此后靠 record 落盘补写；回合失败的会话没有那次
// 补写，于是"有转录、无标题"。冷启动 reindex 只读会话头，标题就丢了，侧栏回退
// "未命名会话"。这里对无标题会话按转录首条用户输入派生索引行标题。
//
// 派生判据全部复用运行期实现，不写第二份：
//   - 读：SessionGranularStore.FirstUserInputs（有界读首个消息分片；内部注入行
//     过滤在 store 侧 userInputText，与写入端 classifyTranscriptEventKind 同一条
//     规则，`<!-- seelex:` 注入行不充当标题）——与 kernel/session 标题回填
//     （deriveCatalogTitle）走的是同一个 store 读面；
//   - 项目作用域：SessionGranularStore.ResolveProjectForSession（绑定 → 数据
//     实际所在 → 未关联，store 的权威定序，不在这里手写第二份）；
//   - 截断：session_runtime.SessionTitle（首行 48 rune，与目录/侧栏同一份）。
//
// 只读纪律：标题留在索引行（派生数据），**不回写会话头**——写穿仍是 sessiond
// （application 层）的职责，会话下次被打开时它的目录回填（kernel/session
// backfillCatalogTitle）会补写；hub 写会话内容会越过 W4 的读写分工。
type transcriptTitleRebuilder struct {
	sessions   *store.SessionGranularStore
	workspaces *storeworkspace.Repo
}

// newTranscriptTitleRebuilder 装配标题重建器（router 缺失或 storePath 为空时
// 返回 nil = 不装配：调用方只在 eventHistoryStores 已开时才走到这里，两者缺一
// 都退回"只读会话头"的旧行为）。
func newTranscriptTitleRebuilder(router *store.Router, storePath string) (*transcriptTitleRebuilder, error) {
	if router == nil || strings.TrimSpace(storePath) == "" {
		var unwired *transcriptTitleRebuilder // 缺少 router 或 storePath 时不装配
		return unwired, nil
	}
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("boot: 打开标题重建的工作区绑定: %w", err)
	}
	// 项目作用域解析注入与 sessiondapp 同一形状（绑定 → 已知项目按数据实际
	// 所在 → 未关联），判据本体在 store（ResolveProjectForSession）。
	sessions := store.NewSessionGranularStore(router)
	sessions.SetWorkspaceResolver(func(sessionID string) string {
		if workspace, ok := workspaces.SessionWorkspace(sessionID); ok {
			return workspace.ID
		}
		return ""
	})
	sessions.SetProjectSource(func() []string {
		items := workspaces.List()
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		return ids
	})
	return &transcriptTitleRebuilder{sessions: sessions, workspaces: workspaces}, nil
}

// refresh 重载工作区绑定（只读消费方的契约：投影 session→workspace 归属前先刷）。
// 读失败不阻断启动：绑定读不出来按缺省项目兜底（与 legacy 事件读面同一取向）。
func (r *transcriptTitleRebuilder) refresh() {
	if r == nil {
		return
	}
	_ = r.workspaces.Refresh()
}

// TitleFor 返回一个会话的重建标题（"" = 重建不出来：无已发布行 / 跳过注入行
// 之后没有用户输入）。失败宽容：单个会话标题读失败不得让整轮索引重建失败。
func (r *transcriptTitleRebuilder) TitleFor(sessionID string) string {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	projectID := r.sessions.ResolveProjectForSession(sessionID)
	inputs, hasLayout, err := r.sessions.FirstUserInputs(
		projectID, sessionID, store.FirstUserInputProbeRows)
	if err != nil || !hasLayout {
		return ""
	}
	for _, input := range inputs {
		if title := session_runtime.SessionTitle(input); title != "" {
			return title
		}
	}
	return ""
}

// reindexIndexFromStore 从 `<filepath.Dir(StorePath)>/sessions-json` 重建索引。
//
// 返回的 error 只表示**装配失败**（数据根参数非法）；盘面读不出来会以
// Failures 的形式出现在报告里，不阻断启动——一块起不来的板子连诊断面都没有。
func reindexIndexFromStore(storePath string, index apphub.SessionIndex, seeder apphub.SeqSeeder, now func() time.Time, rebuilder *transcriptTitleRebuilder, graph *apphub.SessionGraph) (apphub.ReindexReport, error) {
	if strings.TrimSpace(storePath) == "" {
		return apphub.ReindexReport{}, nil
	}
	// 与 resolveLeases/buildLegacyEventReader 同一口径：repository.root =
	// `<dataRoot>/sessions-json`（用 Config.Normalize 求，不自己拼）。
	config, err := storesession.Config{}.Normalize(filepath.Dir(storePath))
	if err != nil {
		return apphub.ReindexReport{}, fmt.Errorf("boot: 索引重建数据根: %w", err)
	}
	scanner := store.NewSessionScanner(config.Path)
	// 无标题会话的转录读面用工作区绑定解析项目作用域；绑定盘面在扫描前刷一次
	// （冷启动此刻还没有宿主进程，不会有并发改绑）。
	rebuilder.refresh()
	adapter := storeScanAdapter{scanner: scanner}
	if rebuilder != nil {
		adapter.titleFor = rebuilder.TitleFor
	}
	report, err := apphub.Reindex(context.Background(), apphub.ReindexOptions{
		Scanner: adapter,
		Index:   index,
		Seeder:  seeder,
		Now:     now,
		Graph:   graph,
	})
	if err != nil {
		return apphub.ReindexReport{}, err
	}
	report.Root = scanner.Root()
	return report, nil
}

// prepareIndex 装配索引并跑冷启动重建。
//
// 返回的索引一定是 ReportedIndex（哪怕没跑重建）：board.state 的
// `reindex` 字段是运维唯一的"这块板到底重建过什么"的读面，缺了它，
// 一条没被索引的会话目录就只会表现为"会话列表少一行"。
func prepareIndex(opts HubOptions, index apphub.SessionIndex, seeder apphub.SeqSeeder, rebuilder *transcriptTitleRebuilder, graph *apphub.SessionGraph) (apphub.SessionIndex, error) {
	reported := apphub.NewReportedIndex(index)
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	report, err := reindexIndexFromStore(opts.StorePath, reported, seeder, now, rebuilder, graph)
	if err != nil {
		return nil, err
	}
	// 没给 StorePath = 没有数据根 = 这不是"重建失败"，而是"没有可重建的盘"。
	if strings.TrimSpace(opts.StorePath) != "" {
		reported.RecordReindex(report)
		logReindex(opts.Out, report)
	}
	return reported, nil
}

// logReindex 在启动回显里写一行重建摘要（失败逐条列出，不折叠成"部分失败"）。
func logReindex(out io.Writer, report apphub.ReindexReport) {
	if out == nil {
		return
	}
	fmt.Fprintf(out, "索引重建：扫描 %d 个会话目录 → 索引 %d 行，seq 起点 %d 个，失败 %d 条，耗时 %s（根=%s）\n",
		report.Scanned, report.Indexed, report.Seeded, len(report.Failures),
		report.Elapsed.Round(time.Microsecond), report.Root)
	for _, failure := range report.Failures {
		fmt.Fprintf(out, "  ! 未索引 %s：%s\n", describeFailurePath(failure), failure.Reason)
	}
}

func describeFailurePath(failure apphub.ReindexFailure) string {
	if failure.Path != "" {
		return failure.Path
	}
	if failure.SessionID != "" {
		return failure.SessionID
	}
	return "<未知路径>"
}

// decodeSessionTopology 把扫描行里拓扑表的载荷原文解码并规整成端口读数。
//
// 解码与指针行的规整只有 store/sessiontopology 这一份。读不动时带回原因而不是把
// 会话判坏：拓扑表是可选装饰，图索引会按溯源一侧建边并记一笔冲突。
func decodeSessionTopology(sessionID string, raw json.RawMessage) (dto.SessionTopologyView, string) {
	if len(raw) == 0 {
		return dto.SessionTopologyView{}, ""
	}
	topology, err := sessiontopology.Decode(raw)
	if err != nil {
		return dto.SessionTopologyView{}, fmt.Sprintf("拓扑表载荷不可用：%v", err)
	}
	return dto.SessionTopologyView{Edges: topology.Edges(sessionID)}, ""
}
