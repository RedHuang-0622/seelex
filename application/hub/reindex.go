package hub

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**索引重建**（wi-p3-reindex）：hub 冷启动时从 store 数据根把
// SessionIndex 扫出来，并且把每个会话的**最大已落盘 seq** 读回来当推送 seq 的
// 起点。
//
// 为什么必须重建：P1 的索引只有 create/register 填内存，重启即空——这不是
// "少几条目录"的问题，而是**推送 seq 会从头重复**。P2 实测：推送 seq 与落盘
// seq 是两套编号，hub 重启后同会话的 seq 又从 1 开始，观察者按
// (session_id, seq) 去重会把新事件当旧的丢掉。所以这里做两件事，且顺序固定：
//
//  1. 先把 last_seq 灌进扇出器的 seq 起点（安全事实，优先级最高）；
//  2. 再把索引行写进 SessionIndex（派生数据，写失败只进报告不致命）。
//
// 反过来的两种失败模式都不可接受：只重建索引不灌 seq = 线上继续丢事件；
// 一条目录损坏让整体失败 = 一块看得见盘却起不来的板子。

// StoreSession 是从 store 数据根扫出来的一行事实（**只放盘上读得到的东西**）。
type StoreSession struct {
	SessionID    string    `json:"session_id"`
	Title        string    `json:"title,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
	IsSubsession bool      `json:"is_subsession,omitempty"`
	Ephemeral    bool      `json:"ephemeral,omitempty"`
	// LastSeq 是该会话事件库里最大的已落盘 seq（0 = 还没有事件）。
	// 它必须来自**内容**（读事件库文件），不许由目录名/目录 mtime 推断。
	LastSeq uint64 `json:"last_seq"`
	// 下面四格是会话指针图的两侧读数（docs/arch/session-lineage.md）：Parents / Launch 是
	// 下级档案里的溯源与启动信息，Topology 是上级拓扑表里的指针行。旧会话都为空。
	Parents       []string                `json:"parents,omitempty"`
	Launch        *dto.SessionLaunch      `json:"launch,omitempty"`
	Topology      dto.SessionTopologyView `json:"topology,omitempty"`
	TopologyError string                  `json:"topology_error,omitempty"`
}

// StoreScanFailure 是一条扫不动的会话目录（单条损坏，不影响其余）。
type StoreScanFailure struct {
	// Path 是数据根相对路径（绝对路径会把用户主目录带进协议回执）。
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// StoreScan 是一次扫描的结果：能用的行 + 扫不动的目录。
type StoreScan struct {
	Sessions []StoreSession     `json:"sessions"`
	Failures []StoreScanFailure `json:"failures,omitempty"`
}

// StoreScanner 是"从数据根扫会话"的端口（实现方在 store 侧，本包不 import store）。
//
// 契约：
//   - 单条目录损坏 → 进 StoreScan.Failures 并**继续扫**，不得整体失败；
//   - 返回 error 只表示"数据根整体读不出来"（不存在按空目录处理，不算错误）；
//   - 不做淘汰/排序决策（那是调用方的事）。
type StoreScanner interface {
	ScanSessions(ctx context.Context) (StoreScan, error)
}

// SeqSeeder 是"把推送 seq 的起点抬到盘上事实"的端口（*Fanout 实现它）。
//
// 只允许往上抬：SeedSeq 永远不把 seq 往回拨——往回拨会立刻造出重复 seq。
type SeqSeeder interface {
	SeedSeq(sessionID string, lastSeq uint64)
}

// ReindexOptions 是一次重建的输入。
type ReindexOptions struct {
	// Scanner 扫数据根（必填；nil 是装配错误，不是"没有会话"）。
	Scanner StoreScanner
	// Index 是目标索引（必填）。
	Index SessionIndex
	// Seeder 可选：通常是扇出器。装配了它，重启后新事件的 seq 才严格大于盘上最大值。
	Seeder SeqSeeder
	// Now 可注入时钟（报告时间戳）；nil 用 time.Now。
	Now func() time.Time
	// Graph 可选：会话指针图的内存索引。装配了它，重建会扫描两侧落盘数据取并集建图，
	// 逐边核对，不一致的进报告的 GraphConflicts 并以拓扑表为准。
	Graph *SessionGraph
}

// ReindexFailure 是一条重建失败（索引写失败 / 会话 ID 重复 / 数据根读不出来）。
type ReindexFailure struct {
	Path      string `json:"path,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Reason    string `json:"reason"`
}

// ReindexReport 是重建结果（board.state 直接展示它）。
type ReindexReport struct {
	Scanned int
	Indexed int
	Seeded  int
	// Failures 是**逐目录**的失败；非空不代表重建失败（其余会话照常可用）。
	Failures []ReindexFailure
	// Root 是数据根（相对路径由实现方决定；空表示未给出）。
	Root     string
	Elapsed  time.Duration
	At       time.Time
	SeededOK bool
	// GraphEdges 是图索引建起来的在册边数（未装配图索引时为 0）。
	GraphEdges int
	// GraphConflicts 是两侧落盘数据逐边核对出来的不一致；这些边在图索引里仍按并集
	// 入图，也不表示这些会话没被索引。写者按这份清单对账补齐自己那一侧。
	GraphConflicts []GraphDiscrepancy
}

// Clone 深拷贝报告（切片不共享）。
func (r ReindexReport) Clone() ReindexReport {
	clone := r
	clone.Failures = append([]ReindexFailure(nil), r.Failures...)
	clone.GraphConflicts = append([]GraphDiscrepancy(nil), r.GraphConflicts...)
	return clone
}

// Healthy 报告是否没有逐目录失败。
func (r ReindexReport) Healthy() bool { return len(r.Failures) == 0 }

// IndexStatus 是"索引带重建报告"的可选端口。实现它，board.state 就能显示
// 哪些会话目录没被重建（以及为什么），而不是让它们静默消失。
type IndexStatus interface {
	ReindexReport() (ReindexReport, bool)
}

// ReportedIndex 给任意 SessionIndex 挂上最近一次重建报告。
//
// 为什么用包装而不是改 SessionIndex 接口：索引端口是 P1 的稳定契约（宿主与
// 驱动都对着它写），报告是运维观察面，不该逼所有实现都记它。
type ReportedIndex struct {
	SessionIndex

	mu     sync.RWMutex
	report ReindexReport
	ran    bool
}

// NewReportedIndex 包装一个索引实现（nil 返回 nil）。
func NewReportedIndex(index SessionIndex) *ReportedIndex {
	if index == nil {
		return nil
	}
	return &ReportedIndex{SessionIndex: index}
}

var _ IndexStatus = (*ReportedIndex)(nil)

// RecordReindex 记录一次重建结果。
func (r *ReportedIndex) RecordReindex(report ReindexReport) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.report = report.Clone()
	r.ran = true
	r.mu.Unlock()
}

// ReindexReport 实现 IndexStatus。
func (r *ReportedIndex) ReindexReport() (ReindexReport, bool) {
	if r == nil {
		return ReindexReport{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.report.Clone(), r.ran
}

// Reindex 从 store 数据根重建索引并把 seq 起点抬到盘上事实。
//
// 返回的 error 只在**装配错误**时非 nil（Scanner/Index 为空）；数据根读不出来
// 记进 Failures 并继续返回报告——一块"看得见盘却拒绝启动"的板子比一块
// "索引不全但如实说明"的板子更糟（前者连诊断面都没有）。
func Reindex(ctx context.Context, opts ReindexOptions) (ReindexReport, error) {
	if opts.Scanner == nil {
		return ReindexReport{}, errors.New("hub: reindex 缺少 StoreScanner")
	}
	if opts.Index == nil {
		return ReindexReport{}, errors.New("hub: reindex 缺少 SessionIndex")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	started := time.Now()
	report := ReindexReport{At: now().UTC()}

	scan, err := opts.Scanner.ScanSessions(ctx)
	if err != nil {
		// 数据根整体读不出来：记一条失败，索引留空。绝不假装"没有会话"。
		report.Failures = append(report.Failures, ReindexFailure{
			Path:   "<store 数据根>",
			Reason: fmt.Sprintf("扫描数据根失败：%v", err),
		})
		report.Elapsed = time.Since(started)
		return report, nil
	}
	for _, failure := range scan.Failures {
		report.Failures = append(report.Failures, ReindexFailure{
			Path: failure.Path, Reason: failure.Reason,
		})
	}
	report.Scanned = len(scan.Sessions) + len(scan.Failures)

	// 同一 session_id 出现在多个 project-* 目录：取较大的 last_seq（宁可把起点
	// 抬高，也不许把小号灌进去），并如实记一条重复失败。图索引的两侧读数取并集
	// （溯源合并、拓扑行拼接、启动信息与读错误取先到者）——同一会话散在两个目录里
	// 时，丢掉任何一侧的边都会让遍历漏掉一个上级或一个后代。
	order := make([]string, 0, len(scan.Sessions))
	merged := make(map[string]StoreSession, len(scan.Sessions))
	for _, session := range scan.Sessions {
		sessionID := strings.TrimSpace(session.SessionID)
		if sessionID == "" {
			report.Failures = append(report.Failures, ReindexFailure{
				Reason: "扫描结果里有空 session_id（实现方违约：会话身份必须来自内容）",
			})
			continue
		}
		session.SessionID = sessionID
		previous, seen := merged[sessionID]
		if !seen {
			merged[sessionID] = session
			order = append(order, sessionID)
			continue
		}
		report.Failures = append(report.Failures, ReindexFailure{
			SessionID: sessionID,
			Reason:    "同一 session_id 出现在多个会话目录（取较大的 last_seq，其余目录未索引）",
		})
		if session.LastSeq > previous.LastSeq {
			previous.LastSeq = session.LastSeq
		}
		if session.IsSubsession {
			previous.IsSubsession = true
		}
		if session.Ephemeral {
			previous.Ephemeral = true
		}
		if session.UpdatedAt.After(previous.UpdatedAt) {
			previous.UpdatedAt = session.UpdatedAt
			if session.Title != "" {
				previous.Title = session.Title
			}
		}
		previous.Parents = dto.NormalizeSessionParents(append(previous.Parents, session.Parents...))
		previous.Topology.Edges = append(previous.Topology.Edges, session.Topology.Edges...)
		if previous.Launch == nil {
			previous.Launch = session.Launch
		}
		if previous.TopologyError == "" {
			previous.TopologyError = session.TopologyError
		}
		merged[sessionID] = previous
	}
	sort.Strings(order)

	for _, sessionID := range order {
		session := merged[sessionID]
		if session.Ephemeral {
			continue
		}
		// 先灌 seq：安全事实优先于派生数据。Put 失败也不许让 seq 起点退回 0。
		if opts.Seeder != nil {
			opts.Seeder.SeedSeq(sessionID, session.LastSeq)
			report.Seeded++
		}
		updatedAt := session.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = report.At
		}
		entry := contracthub.SessionEntry{
			SessionID: sessionID,
			// 冷启动时没有任何宿主在跑：这是**事实**（不是猜测），宿主 register 后会改成 active。
			State:        contracthub.SessionStateDormant,
			Title:        session.Title,
			UpdatedAt:    updatedAt,
			LastActiveAt: updatedAt,
			LastSeq:      session.LastSeq,
			IsSubsession: session.IsSubsession,
		}
		if err := opts.Index.Put(ctx, entry); err != nil {
			report.Failures = append(report.Failures, ReindexFailure{
				SessionID: sessionID,
				Reason:    fmt.Sprintf("写索引失败：%v", err),
			})
			continue
		}
		report.Indexed++
	}
	if opts.Graph != nil {
		sides := make([]SessionSides, 0, len(order))
		for _, sessionID := range order {
			session := merged[sessionID]
			sides = append(sides, SessionSides{
				SessionID:     sessionID,
				Parents:       session.Parents,
				Launch:        session.Launch,
				Topology:      session.Topology,
				TopologyError: session.TopologyError,
			})
		}
		report.GraphConflicts = opts.Graph.Rebuild(sides)
		report.GraphEdges = len(opts.Graph.LiveEdges())
	}
	report.SeededOK = opts.Seeder != nil
	report.Elapsed = time.Since(started)
	return report, nil
}
