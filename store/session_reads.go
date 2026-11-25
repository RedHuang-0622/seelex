// 本文件是 hub 驱动只读面（`session.snapshot` / `session.history` /
// `session.events`）的**存储侧读数**（wi-p4-store-reads）。端口形状在
// `application/hub/ports.go`（SessionReads / SessionContent），线上形状在
// `contract/hub/read.go`；本文件只回答"盘上有什么"：按 `row_seq` 反向取一页、
// 相邻页**含接缝行**、被 LRU 淘汰的前缀以摘要行承接。
//
// "会话的已落盘行落在盘上哪个作用域"（含"刚建、还没有任何提交 = 空读"）由
// locateSessionRows 统一回答——page（pageAt/pageElsewhere）与 Events 两条读法
// 共用同一判据，判据只出现这一处。
//
// 三条纪律：
//  1. 窗口口径**不在本层**：limit 由调用方按 `contracthub.NormalizeReadLimit` 收敛
//     （上限来自 `limits.history_window`）。本层连"缺省 20"都不写——写一个就是第二份
//     窗口口径，迟早和配置漂开。limit<=0 一律显式报错（ErrSessionReadLimitRequired）。
//  2. 接缝行**含**在页里：`History(before_seq)` 返回 seq 区间
//     `(before_seq-limit, before_seq]`，于是相邻两页必然重叠 >=1 行。这是
//     `docs/2026-09-11-session-history-paging-wheel` 那次"整窗翻页丢锚点"事故的修法，
//     驱动侧的滚动修复（锚点行还原视口）就建立在这条保证上。
//  3. 不猜项目作用域：会话落在哪个 `project-*` 由绑定表回答（装配层注入
//     SessionProjectLookup）。绑定与盘上目录不一致时**显式报错**，
//     绝不返回"空历史"——空页会被驱动渲染成"这个会话没有历史"，而那是假事实。
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// ErrSessionReadLimitRequired 表示调用方没有给出页大小。
//
// 它不是"参数写错了"这么简单：会话读面的 limit 是**窗口口径**，只允许由
// `kernel/limit` 的 `limits.history_window` 经 `contracthub.NormalizeReadLimit`
// 收敛后传进来。存储层替调用方补一个默认值，就等于在数据层又写了一份窗口。
var ErrSessionReadLimitRequired = errors.New("session storage: session reads need an explicit limit")

// ErrSessionReadProjectMismatch 表示会话不在绑定表指出的项目目录里。
//
// 为什么宁可报错也不"扫一遍看哪有就读哪"：会话目录名是 `session-<Hash(session_id)>`，
// 项目目录名是 `project-<Hash(project_id)>` —— hash 不可逆，扫到目录也**构造不出
// Key**。硬读默认项目会让"读错会话"看起来像"读到了"，那比读不出来更坏。
var ErrSessionReadProjectMismatch = errors.New("session storage: session is not under the resolved project directory")

// SessionProjectLookup 回答"这个会话属于哪个存储作用域（项目）"。
//
// 返回 ("", false) = 用默认项目（未绑定会话的老口径，与 EventStore 的
// workspaceResolver、SessionGranularStore.ResolveProjectForSession 同一取向）。
// 事实源是 workspace 绑定表（`<dataRoot>/workspace_index.json`），由装配层注入：
// store 不 import workspace 仓库，也不认识"工作区"这个上层概念。
type SessionProjectLookup func(sessionID string) (projectID string, ok bool)

// SessionPage 是存储侧的一页会话行（板侧 SessionContent 的事实来源）。
//
// Rows 按 Seq 升序，且**首尾相接**：页内没有空洞（已淘汰的前缀用
// `pageHistoryRows` 的摘要行承接，行号连续），跨页靠"含接缝行"重叠。
type SessionPage struct {
	SessionID string
	// Title 是会话标题（message head 的目录枚举面）。空 = 该会话还没有标题。
	Title string
	// Rows 是这一页的行（含接缝行；可能含 LRU 摘要占位行）。
	Rows []Event
	// Total 是会话已落盘的最大行号（head.LastSeq），诊断用：驱动不必读它。
	Total uint64
	// HasMore 表示本页最老一行之前还有行。
	HasMore bool
	// SeamFound 表示请求的 before_seq 在会话里真实存在（false = 越界/被删，
	// 驱动必须按回执里的行重建锚点，不得假设"我上传的接缝一定在"）。
	SeamFound bool
	// ProjectID 是这次实际读的存储作用域（"这些行到底是从哪个 project 读出来的"）。
	ProjectID string
}

// SessionReads 是 `application/hub.SessionReads` 端口在存储侧的实现。
//
// 它不缓存任何行：会话内容会被 LRU 淘汰、压缩、fork 改写，缓存一份就等于给
// 驱动一个"看起来稳定"的第二真相。每次读都走 store 的已发布 head 快照。
type SessionReads struct {
	router *Router
	lookup SessionProjectLookup
}

// NewSessionReads 在给定的存储路由上装配会话只读面。
//
// lookup 为 nil = 只认默认项目（老会话/无绑定表的数据根）。
func NewSessionReads(router *Router, lookup SessionProjectLookup) *SessionReads {
	return &SessionReads{router: router, lookup: lookup}
}

// Snapshot 读最新 limit 行（按 Seq 升序）。
func (reads *SessionReads) Snapshot(ctx context.Context, sessionID string, limit int) (SessionPage, error) {
	return reads.page(ctx, sessionID, 0, limit, false)
}

// History 读"以 before_seq 为最后一行"的一页（含接缝行；before_seq=0 = 最新一页）。
func (reads *SessionReads) History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (SessionPage, error) {
	return reads.page(ctx, sessionID, beforeSeq, limit, true)
}

// Events reads a bounded durable transcript page after a source seq. It is the
// recovery source for frontend gaps; volatile item.delta is never stored here.
func (reads *SessionReads) Events(
	ctx context.Context,
	sessionID string,
	afterSeq uint64,
	limit int,
	kinds []string,
) (contracthub.SessionEventsResult, error) {
	if reads == nil || reads.router == nil {
		return contracthub.SessionEventsResult{}, errors.New("session storage: session reads are not assembled")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return contracthub.SessionEventsResult{}, errors.New("session storage: session events need a session id")
	}
	if limit <= 0 {
		return contracthub.SessionEventsResult{}, fmt.Errorf("%w: limit=%d", ErrSessionReadLimitRequired, limit)
	}
	if err := ctx.Err(); err != nil {
		return contracthub.SessionEventsResult{}, err
	}
	projectID := ""
	if reads.lookup != nil {
		if resolved, ok := reads.lookup(sessionID); ok {
			projectID = strings.TrimSpace(resolved)
		}
	}
	// 会话行的落点判据只有一处（locateSessionRows，与 page/pageAt/pageElsewhere
	// 同一答案）：刚建、还没有任何提交的会话（盘上没有会话目录）= 空页，
	// 不把"目录缺失"的 fs.ErrNotExist（"file does not exist"）当作调用失败
	// 抛给 hub —— 那正是前端补读新会话事件炸出 INVOKE_FAILED 的根因。
	// 分片真缺失（head 存在但分片被并发清理删掉）不经过这条分支：
	// locateSessionRows 判 here 之后才读，withPublishedHead 的
	// "重试一次后仍失败就原样上抛"语义完整保留。
	location, err := reads.locateSessionRows(sessionID, projectID)
	if err != nil {
		return contracthub.SessionEventsResult{}, err
	}
	if location == sessionRowsInDefault {
		// 盘上唯一可构造 Key 的位置是默认项目目录：改读那里。
		projectID = ""
	}
	from := afterSeq + 1
	if from == 0 {
		from = 1
	}
	allowed := make(map[string]struct{}, len(kinds))
	for _, kind := range kinds {
		if kind = strings.TrimSpace(kind); kind != "" {
			allowed[kind] = struct{}{}
		}
	}
	result := contracthub.SessionEventsResult{
		SessionID: sessionID, Events: make([]contracthub.SessionEventRow, 0, limit), NextAfterSeq: afterSeq,
	}
	if location == sessionRowsNowhere {
		return result, nil
	}
	if len(allowed) == 0 {
		rows, err := reads.router.LoadEventRangeWorkspace(projectID, sessionID, from, from+uint64(limit))
		if err != nil {
			return contracthub.SessionEventsResult{}, err
		}
		return appendSessionEventRows(result, rows, nil, limit, false)
	}

	// Filtered reads must keep scanning raw rows until the page is full or the
	// event source ends. Otherwise a sparse kind filter falsely reports
	// has_more=false after only the first raw window.
	const rawChunk = 256
	scanFrom := from
	for {
		chunk, err := reads.router.LoadEventRangeWorkspace(
			projectID, sessionID, scanFrom, scanFrom+rawChunk-1,
		)
		if err != nil {
			return contracthub.SessionEventsResult{}, err
		}
		if len(chunk) == 0 {
			return result, nil
		}
		next, err := appendSessionEventRows(result, chunk, allowed, limit, len(chunk) == rawChunk)
		if err != nil {
			return contracthub.SessionEventsResult{}, err
		}
		result = next
		if result.HasMore || len(result.Events) >= limit {
			return result, nil
		}
		scanFrom = chunk[len(chunk)-1].Seq + 1
		if len(chunk) < rawChunk {
			return result, nil
		}
	}
}

func appendSessionEventRows(
	result contracthub.SessionEventsResult,
	rows []Event,
	allowed map[string]struct{},
	limit int,
	remainingRaw bool,
) (contracthub.SessionEventsResult, error) {
	for _, row := range rows {
		if allowed != nil {
			if _, ok := allowed[row.Kind]; !ok {
				result.NextAfterSeq = row.Seq
				continue
			}
		}
		if len(result.Events) >= limit {
			result.HasMore = true
			return result, nil
		}
		payload, err := json.Marshal(row)
		if err != nil {
			return contracthub.SessionEventsResult{}, err
		}
		result.Events = append(result.Events, contracthub.SessionEventRow{
			SourceSeq: row.Seq, Kind: row.Kind, At: row.CreatedAt, Payload: payload,
		})
		result.NextAfterSeq = row.Seq
	}
	if remainingRaw {
		result.HasMore = true
	}
	return result, nil
}

// page 是两种读法共用的实现（seam=false 时忽略 beforeSeq，只取尾部）。
func (reads *SessionReads) page(ctx context.Context, sessionID string, beforeSeq uint64, limit int, seam bool) (SessionPage, error) {
	if reads == nil || reads.router == nil {
		return SessionPage{}, errors.New("session storage: session reads are not assembled")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return SessionPage{}, errors.New("session storage: session reads need a session id")
	}
	if limit <= 0 {
		return SessionPage{}, fmt.Errorf("%w: limit=%d（窗口口径只能来自 limits.history_window）",
			ErrSessionReadLimitRequired, limit)
	}
	if err := ctx.Err(); err != nil {
		return SessionPage{}, err
	}
	projectID := ""
	if reads.lookup != nil {
		if resolved, ok := reads.lookup(sessionID); ok {
			projectID = strings.TrimSpace(resolved)
		}
	}
	page, found, err := reads.pageAt(ctx, sessionID, projectID, beforeSeq, limit, seam)
	if err != nil || found {
		return page, err
	}
	// 兜底：绑定表指的目录里没有这个会话。先确认它不是落在别的项目目录里
	// （那时要显式报错，不能拿空页顶）；确实一处都没有 = 空会话（板子刚建、
	// 还没有任何提交），如实交回空页。
	return reads.pageElsewhere(ctx, sessionID, projectID, beforeSeq, limit, seam)
}

// sessionRowsLocation 是"这个会话的已落盘行落在盘上哪个作用域"的判据结果
// （page 与 Events 两条读法共用）。
type sessionRowsLocation int

const (
	// sessionRowsHere：会话目录就在绑定表指出的作用域里。
	sessionRowsHere sessionRowsLocation = iota
	// sessionRowsNowhere：整个数据根都没有它的会话目录（刚建、还没有任何提交）。
	sessionRowsNowhere
	// sessionRowsInDefault：只出现在默认项目目录（盘上唯一可构造 Key 的位置）。
	sessionRowsInDefault
	// sessionRowsElsewhere：出现在无法构造 Key 的项目目录，err 携带
	// ErrSessionReadProjectMismatch。
	sessionRowsElsewhere
)

// locateSessionRows 回答"这个会话的已落盘内容在盘上哪个作用域"，是 page
// （pageAt/pageElsewhere）与 Events 共用的**唯一判据落点**（AGENTS.md §8：
// 同一判据 = 一处函数）：
//
//   - "这里"的判定复用 `jsonRepository.active` —— 那正是 `ReadEventRange`
//     返回 fs.ErrNotExist 的同一开关，两条读法不许对"会话有没有落盘内容"
//     给出不同答案；
//   - 绑定作用域里没有时扫数据根（pageElsewhere 原三种结局）："一处都没有"
//     = nowhere；只在默认项目目录 = inDefault；落在别的项目目录 = elsewhere
//     显式报错，绝不冒充空读。**扫描只认会话目录**（与 `active` 同一判据：
//     guide.json 存在），散落的审计事件目录不算"会话在别的项目"。
//
// err != nil 只在真实 IO 错误与 elsewhere 时出现。
func (reads *SessionReads) locateSessionRows(sessionID, projectID string) (sessionRowsLocation, error) {
	here := false
	err := reads.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return errors.New("session storage: session reads require the json session layout")
		}
		here = jsonRepository.active(Key{ProjectID: resolvedProjectID, SessionID: sessionID})
		return nil
	})
	if err != nil {
		return sessionRowsHere, err
	}
	if here {
		return sessionRowsHere, nil
	}
	// 绑定作用域里没有会话目录：扫一遍数据根，把原因说清楚。
	repository, ok := reads.router.jsonRepository()
	if !ok {
		return sessionRowsNowhere, nil
	}
	want := "session-" + storeroot.Hash(sessionID)
	resolvedDir := filepath.Join(repository.root, "project-"+storeroot.Hash(projectID))
	var found []string
	entries, err := os.ReadDir(repository.root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// 全新安装：连数据根都还没有 → 空会话。
			return sessionRowsNowhere, nil
		}
		return sessionRowsHere, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "project-") {
			continue
		}
		directory := filepath.Join(repository.root, entry.Name())
		if directory == resolvedDir {
			continue
		}
		// "什么算会话目录"与 here 的判定同一个口径（`active` → IsSessionDir →
		// metadata/guide.json）：只有审计事件的散落目录（未物化的草稿在绑定项目里
		// 留下的 `framework-events.json`）不是会话目录。用它判"会话数据在别的项目"
		// 会逼出一个构造不出 Key 的显式错误，而那种目录一处已发布行都没有——正确
		// 结局是 nowhere（空页），不是 elsewhere。2026-11-25 现场即此：绑定工作区
		// 后首次快照炸 INVOKE_FAILED。
		if !isLayoutSessionDir(filepath.Join(directory, want)) {
			continue
		}
		found = append(found, entry.Name())
	}
	switch len(found) {
	case 0:
		return sessionRowsNowhere, nil
	case 1:
		if found[0] == "project-"+storeroot.Hash("") {
			return sessionRowsInDefault, nil
		}
		return sessionRowsElsewhere, fmt.Errorf(
			"%w：会话 %q 绑定表说在 project %q，盘上却在 %s（项目目录名是 project-<hash>，无法反推出 projectID）",
			ErrSessionReadProjectMismatch, sessionID, projectID, found[0])
	default:
		return sessionRowsElsewhere, fmt.Errorf(
			"%w：会话 %q 绑定表说在 project %q，盘上却在多个项目目录 %v",
			ErrSessionReadProjectMismatch, sessionID, projectID, found)
	}
}

// pageAt 在指定项目作用域里读一页；found=false 表示该作用域里没有这个会话目录。
func (reads *SessionReads) pageAt(ctx context.Context, sessionID, projectID string, beforeSeq uint64, limit int, seam bool) (SessionPage, bool, error) {
	found := false
	page := SessionPage{SessionID: sessionID, ProjectID: projectID, Rows: []Event{}}
	err := reads.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return errors.New("session storage: session reads require the json session layout")
		}
		key := Key{ProjectID: resolvedProjectID, SessionID: sessionID}
		directory := jsonRepository.sessionDir(key)
		if _, statErr := os.Stat(directory); statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				// 目录不存在 = 这个会话在这个作用域里还没有任何已落盘内容。
				// **不在这里报"会话不存在"**：会话是否存在由板子的索引判
				// （`server.sessionEntry`），而"刚建、还没提交"与"索引陈旧"
				// 在盘上长得一模一样——把后者说成前者会让人以为刚建的会话
				// 打不开。
				return nil
			}
			return statErr
		}
		engine := jsonRepository.layout
		found = true
		head, err := engine.readMessageHead(key)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		page.Title = head.Meta.Summary
		page.Total = head.LastSeq
		page.ProjectID = resolvedProjectID
		// 页尾：tail 读 = 最新一行；带接缝的读 = 调用方给的 before_seq。
		end := head.LastSeq
		if seam && beforeSeq > 0 {
			if beforeSeq <= head.LastSeq {
				end = beforeSeq
				page.SeamFound = true
			}
			// before_seq > last_seq = 越界（会话被截短/换了数据根）：按最新一页读，
			// SeamFound 保持 false，让驱动按回执重建锚点而不是硬钉一个不存在的行。
		}
		if end == 0 {
			return nil
		}
		// 行区间 (end-limit, end]：seq 是 1 起的连续坐标，所以起点是 end-limit+1。
		from := uint64(1)
		if end >= uint64(limit) {
			from = end - uint64(limit) + 1
		}
		// pageHistoryRows 是"按行坐标取一页"的唯一实现：它按 1..last_seq 的坐标
		// 补齐 LRU 淘汰区的摘要占位行（空间洞不错位），也就把"页内无空洞"这条
		// 判据做在了同一处，不在这里再写一份。
		rows, _, err := engine.pageHistoryRows(key, int(from-1), limit)
		if err != nil {
			return err
		}
		page.Rows = make([]Event, 0, len(rows))
		for _, row := range rows {
			page.Rows = append(page.Rows, row.Event)
		}
		page.HasMore = from > 1
		return nil
	})
	if err != nil {
		return SessionPage{}, false, err
	}
	return page, found, nil
}

// pageElsewhere 处理"绑定表指的目录里没有这个会话"：目录扫描与三种结局的
// 判据在 locateSessionRows（page 与 Events 共用的唯一落点），本函数只把判据
// 结果翻成 page 语义。
//
// 结局：
//   - nowhere（一处都没有）→ 交回**空页**，不冒充"会话不存在"（会话是否存在
//     是板子索引的判据）；
//   - inDefault（恰好落在默认项目目录 `project-<Hash("")>`）→ 直接读那里：
//     那是**盘上唯一**的位置，默认项目的 projectID 是 ""，能构造出 Key，不算猜；
//   - elsewhere（落在别的项目目录）→ ErrSessionReadProjectMismatch：hash 不可逆，
//     读不出来就必须说"读不出来"，不能拿空页顶。
func (reads *SessionReads) pageElsewhere(ctx context.Context, sessionID, projectID string, beforeSeq uint64, limit int, seam bool) (SessionPage, error) {
	empty := SessionPage{SessionID: sessionID, ProjectID: projectID, Rows: []Event{}}
	// 目录扫描判据在 locateSessionRows（page 与 Events 共用的唯一落点）。
	location, err := reads.locateSessionRows(sessionID, projectID)
	if err != nil {
		// 真实 IO 错误与 ErrSessionReadProjectMismatch（elsewhere）都从这里上抛。
		return SessionPage{}, err
	}
	switch location {
	case sessionRowsNowhere:
		return empty, nil
	case sessionRowsInDefault:
		pageInDefault, _, pageErr := reads.pageAt(ctx, sessionID, "", beforeSeq, limit, seam)
		return pageInDefault, pageErr
	default:
		// sessionRowsHere 理论上到不了（pageAt 的 stat 已确认该作用域没有会话
		// 目录，locateSessionRows 的 active 判定只会更严）；防御性按空页兜底，
		// 不冒充其它作用域的答案。
		return empty, nil
	}
}
