package session_runtime

import (
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	switching "github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
)

const defaultLocateCacheCapacity = 2048

type locateCacheKey struct {
	coord     *Coordinator
	sessionID string
}

type locateCacheEntry struct {
	projectID string
	meta      model.SessionInfo
}

type locateCache struct {
	mu      sync.RWMutex
	entries map[locateCacheKey]locateCacheEntry
	order   []locateCacheKey
}

var sessionLocateCache = locateCache{
	entries: make(map[locateCacheKey]locateCacheEntry, 64),
	order:   make([]locateCacheKey, 0, 64),
}

func (lc *locateCache) get(coord *Coordinator, sessionID string) (locateCacheEntry, bool) {
	if coord == nil || sessionID == "" {
		return locateCacheEntry{}, false
	}
	lc.mu.RLock()
	entry, ok := lc.entries[locateCacheKey{coord: coord, sessionID: sessionID}]
	lc.mu.RUnlock()
	return entry, ok
}

func (lc *locateCache) set(coord *Coordinator, sessionID, projectID string, meta model.SessionInfo) {
	if coord == nil || sessionID == "" {
		return
	}
	key := locateCacheKey{coord: coord, sessionID: sessionID}
	entry := locateCacheEntry{projectID: projectID, meta: meta}
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if _, exists := lc.entries[key]; exists {
		lc.entries[key] = entry
		return
	}
	if len(lc.entries) >= defaultLocateCacheCapacity {
		for len(lc.order) > 0 {
			evict := lc.order[0]
			lc.order[0] = locateCacheKey{}
			lc.order = lc.order[1:]
			if _, ok := lc.entries[evict]; ok {
				delete(lc.entries, evict)
				break
			}
		}
	}
	lc.entries[key] = entry
	lc.order = append(lc.order, key)
}

func (lc *locateCache) delete(coord *Coordinator, sessionID string) {
	if coord == nil || sessionID == "" {
		return
	}
	lc.mu.Lock()
	delete(lc.entries, locateCacheKey{coord: coord, sessionID: sessionID})
	lc.mu.Unlock()
}

// FirstUserInputProbeRows 是标题回填一次取几条候选用户输入（首个分片内的
// 前若干条 user_input 行；首条用户输入通常就是第一行，预算内足够跳过注入行）。
const FirstUserInputProbeRows = 4

// titleBackfillBudgetPerRefresh 是一轮目录刷新最多回填几个会话：老会话极多
// （标题写穿上线前落盘的库）时按轮次摊销，单轮刷新的时延有界（每个会话只有
// 一次首分片读，回填成功后写穿会话头，此后零正文读）。
const titleBackfillBudgetPerRefresh = 16

// sessionCatalogProject 枚举单个项目的会话集合（G6：目录按 projectID 分格，
// 项目 = 会话集合；worker 逐项目刷新格子）。返回该项目会话行与该轮发现的工作
// 区绑定（projectID != "" 的会话即归属该项目）。
//
// 标题来源（三层，由上到下只在上一层缺失时才走下一层）：
//
//  1. 枚举行自带标题——存储层把会话标题持久化在 message head 的目录枚举面
//     （head.Meta.Summary），枚举（SessionsOf）读的就是 head：稳态零额外读；
//  2. header-only 兜底（只打开 metadata/message.json）；
//  3. 一次性回填：老会话（标题写穿上线前落盘）两层都没有标题，从存储的
//     **首个消息分片**取最早的用户输入重建"用户第一问"标题，并写穿进会话头
//     （此后回到第 1 层）；每会话每进程只探一次，单轮刷新预算有界。
//
// 目录面因此不再有"每轮刷新读正文猜标题"路径（旧实现 sessionNameFromTail 会
// 为每个无标题会话打开历史窗口：3 个会话就是 6 次正文读，且长会话是全量读）。
func (c *Coordinator) sessionCatalogProject(granular SessionGranularPort, projectID string) ([]model.SessionInfo, map[string]string) {
	discovered := map[string]string{}
	sessions := []model.SessionInfo{}
	for _, info := range granular.SessionsOf(projectID) {
		// C2 归档过滤：archived 是 record 级粘性状态，归档会话不进常规目录
		// 行（按项目分格过滤，避免在别的项目格/全局数组上留标记位）。存储层
		// 枚举仍返回归档行——按 ID 冷读/重开/定位不受影响。
		if info.Status == model.SessionStatusArchived {
			continue
		}
		// 派生会话（子代理 / teammate）**不进常规目录行**（2026-10-30 用户口径）：
		// 它们不是一个"用户要打开的会话"，而是某个会话的执行面——只在工作台的
		// Work Item 执行会话子页 / 成员入口里按会话号读（ConversationView、
		// WorkItemExecution、TeammateSessionLive 都不走目录）。
		//
		// 判据是会话号形态（sessionpolicy.IsDerivedSessionID，与活体补行同一个判据），
		// 不查绑定：父会话没绑定时也必须挡住，否则「未关联会话」格里会继续攒派生会话
		// （修复前正是这样）。目录行是投影不是事实源：行不在了，按 ID 冷读/删除/归档照旧。
		if switching.IsDerivedSessionID(info.ID) {
			continue
		}
		if projectID != "" {
			discovered[info.ID] = projectID
		}
		if info.Name == "" {
			if title, ok := c.sessionTitleHeader(projectID, info.ID); ok {
				info.Name = title
			}
		}
		if info.Name == "" {
			if title := c.backfillCatalogTitle(projectID, info.ID); title != "" {
				info.Name = title
			}
		}
		sessions = append(sessions, info)
	}
	return sessions, discovered
}

// catalogRootRows 滤掉派生会话行（legacy 单列表端口的目录投影用）。
//
// granular 路径的过滤在 sessionCatalogProject 里（逐格、与归档过滤同处）；这里是
// 同一条判据在旧端口上的落点——两条路径分叉出两种可见性，就等于同一台机器上
// 「换个宿主实现」能看到不同的会话列表。
func catalogRootRows(rows []model.SessionInfo) []model.SessionInfo {
	if len(rows) == 0 {
		return rows
	}
	kept := make([]model.SessionInfo, 0, len(rows))
	for _, info := range rows {
		if switching.IsDerivedSessionID(info.ID) {
			continue
		}
		kept = append(kept, info)
	}
	return kept
}

// resetTitleBackfillBudgetLocked 重置本轮目录刷新的标题回填预算（调用方持有
// catalogMu；每轮刷新开始时调用一次）。
func (c *Coordinator) resetTitleBackfillBudgetLocked() {
	c.titleBackfillBudget = titleBackfillBudgetPerRefresh
}

// forgetTitleBackfillLocked 丢弃某会话的回填记忆（调用方持有 catalogMu）：
// 应用侧刚把权威标题写进标题表时调用——回填只是"老数据没有标题"的补丁，
// 权威值出现后不该再用旧探针结论（探测失败/无输入）挡住它。
func (c *Coordinator) forgetTitleBackfillLocked(sessionID string) {
	if c.titleBackfills == nil {
		return
	}
	delete(c.titleBackfills, sessionID)
}

// backfillCatalogTitle 回填一个会话的标题（目录枚举行与会话头都没有标题时
// 调用）：从存储首个消息分片取最早的用户输入，按 displayUserInput + SessionTitle
// 归一化为标题，并写穿回会话头（一次性成本）。同进程内按会话记忆探针结论，
// 单轮刷新预算有界（预算用尽则本轮跳过，下一轮继续）。
//
// projectID 是枚举格（该行的物理归属），直接交给有界读面——不按会话绑定二次
// 解析项目（那会给每个会话塞一次 O(会话数) 的索引扫描）。
func (c *Coordinator) backfillCatalogTitle(projectID, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	c.catalogMu.Lock()
	if title, probed := c.titleBackfills[sessionID]; probed {
		c.catalogMu.Unlock()
		return title
	}
	if c.titleBackfillBudget <= 0 {
		c.catalogMu.Unlock()
		return ""
	}
	c.titleBackfillBudget--
	c.catalogMu.Unlock()

	title, definitive := c.deriveCatalogTitle(projectID, sessionID)
	if definitive {
		// 只有确定的结论才进记忆：新会话尚无已发布行时存储"答不上来"，
		// 必须留给下一轮（否则该会话的标题要等重启才补）。
		c.catalogMu.Lock()
		if c.titleBackfills == nil {
			c.titleBackfills = make(map[string]string)
		}
		c.titleBackfills[sessionID] = title
		c.catalogMu.Unlock()
	}
	if title == "" {
		return ""
	}
	// 写穿：标题落进会话头（与 SetSessionTitleLocked 同一持久化面），此后
	// 目录刷新直接读会话头，不再碰正文。写失败不阻断本轮显示。
	if store, ok := c.Core.Deps.Sessions.(SessionTitlePort); ok {
		_ = store.SaveSessionTitle(sessionID, title)
	}
	return title
}

// deriveCatalogTitle 从存储重建会话标题（用户第一问）。返回 definitive=false
// 表示存储暂时答不上来（会话尚无已发布行），调用方下一轮再试。
func (c *Coordinator) deriveCatalogTitle(projectID, sessionID string) (string, bool) {
	store, ok := c.Core.Deps.Sessions.(FirstUserInputPort)
	if !ok {
		// 端口缺失（宿主未落地有界读面）：不读任何正文——目录面维持
		// "稳态零正文读"，标题留空由前端回退显示，不在应用层猜。
		return "", true
	}
	inputs, hasLayout, err := store.FirstUserInputs(projectID, sessionID, FirstUserInputProbeRows)
	if err != nil || !hasLayout {
		return "", false
	}
	display := c.displayUserInput
	if display == nil {
		display = func(input string) string { return input }
	}
	for _, input := range inputs {
		// displayUserInput 剥掉 provider 侧信封（技能/恢复注入）后取首行标题：
		// 注入行被剥空 → 跳过；真用户输入 → 用户第一问。
		if title := SessionTitle(display(input)); title != "" {
			return title, true
		}
	}
	return "", true
}

// sessionTitleHeader 走 header-only 标题读（可选能力端口：只打开会话头，不读
// 消息分片）。端口缺失/未命中/出错一律按"无标题"处理：单个会话标题读失败不得
// 让整轮目录刷新失败，更不能退化成读正文。
func (c *Coordinator) sessionTitleHeader(projectID, sessionID string) (string, bool) {
	store, ok := c.Core.Deps.Sessions.(SessionTitlePort)
	if !ok {
		return "", false
	}
	title, ok, err := store.SessionTitle(projectID, sessionID)
	if err != nil || !ok {
		return "", false
	}
	return title, true
}

// SessionTitleFromHistory 从历史窗口内的首条可见 user 消息提取标题。
func SessionTitleFromHistory(history []contract.EngineMessage, displayUserInput func(string) string) string {
	for _, message := range history {
		if message.Role != "user" {
			continue
		}
		if title := SessionTitle(displayUserInput(message.Content)); title != "" {
			return title
		}
	}
	return ""
}

// SessionTitle 从输入首行提取会话标题（>48 rune 截断）。
func SessionTitle(input string) string {
	for _, line := range strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 48 {
			return string(runes[:47]) + "…"
		}
		return line
	}
	return ""
}

// ShortSessionID 按 limits.session_name_runes 截断会话 ID 显示。
func (c *Coordinator) ShortSessionID(id string) string {
	runes := []rune(strings.TrimSpace(id))
	maxRunes := c.limits().SessionNameRunes // limits.session_name_runes（默认 16）
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes])
}

// allProjectIDs 返回目录枚举的项目集合（空项目 = 当前 active scope + 全部
// workspace 绑定项目；去重）。
func (c *Coordinator) allProjectIDs() []string {
	seen := map[string]bool{"": true}
	projects := []string{""}
	if c.Core.Deps.Workspace == nil {
		return projects
	}
	for _, item := range c.Core.Deps.Workspace.List() {
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		projects = append(projects, item.ID)
	}
	return projects
}

// AllProjectIDs 返回目录枚举的项目集合（公开观察面：冷启动草稿恢复需要跨
// 项目找 record，与 worker 的枚举范围一致）。
func (c *Coordinator) AllProjectIDs() []string {
	return c.allProjectIDs()
}

// LocateSession 定位会话（workspace 绑定优先；支持 scoped 读取时遍历全部
// 工作区，否则退化为当前绑定/默认定位）。需要"到底解析到了没有"的落盘路径请用
// LocateSessionResolved——它把"归属不明"与"归属默认项目"分开。
func (c *Coordinator) LocateSession(sessionID string) Location {
	location, _ := c.LocateSessionResolved(sessionID)
	return location
}

// LocateSessionResolved 是 LocateSession 的"解析结果"变体：resolved=false 表示
// 绑定、已知项目枚举、默认项目里都没有这个会话（归属不明）。
//
// 为什么需要这个布尔：Location.WorkspaceID == "" 有两种完全不同的含义——
// 「会话确实未关联（数据就在默认项目里）」与「根本没找到这个会话」。落盘路径不
// 能把后者当成前者，更不能在没找到时回退活跃写作用域去猜一个项目：那样压缩
// checkpoint 会把整份 transcript 写进用户正在看的项目，同一会话于是在第二个项目
// 目录里长出完整 message head（目录枚举按项目分格 ⇒ 前端多出一行"没有 fork 指令
// 的第二个会话"，R3 键漂移）。resolved=false 的正确处理是**不落盘**。
//
// 另注：WorkspaceID 是**存储键**，Workspace 只是展示元数据（RootPath/Name）。
// 项目在工作区仓库里取不到（Workspace.Get 失败）时键必须保持 projectID——旧实现
// 把键与元数据绑在一起（Get 失败 ⇒ 键留空 ⇒ 整份快照落到默认项目），是同一族
// 漂移的第二个入口。
func (c *Coordinator) LocateSessionResolved(sessionID string) (Location, bool) {
	sessionID = strings.TrimSpace(sessionID)
	var boundWorkspace *model.WorkspaceInfo
	if c.Core.Deps.Workspace != nil {
		if workspace, ok := c.Core.Deps.Workspace.SessionWorkspace(sessionID); ok {
			boundWorkspace = &workspace
		}
	}

	granular, ok := c.Core.Deps.Sessions.(SessionGranularPort)
	if !ok {
		// 没有 scoped 枚举面：绑定是唯一（也是权威）的归属事实。
		location := Location{Meta: model.SessionInfo{ID: sessionID}}
		if boundWorkspace != nil {
			location.WorkspaceID = boundWorkspace.ID
			location.Workspace = boundWorkspace
			return location, true
		}
		return location, false
	}

	boundID := WorkspaceID(boundWorkspace)
	titlePort, hasTitlePort := c.Core.Deps.Sessions.(SessionTitlePort)

	// 快路径 1：已绑定工作区时，preferSessionLocation 保证 boundID 内的命中严格
	// 优于其它项目；优先只查 boundID（有 SessionTitlePort 时走 O(1) 单文件头校验，
	// 避免 O(P×S) 全盘扫描）。
	boundScanned := false
	if boundID != "" {
		if hasTitlePort {
			if title, exists, err := titlePort.SessionTitle(boundID, sessionID); err == nil && exists {
				info := c.locatedSessionInfo(boundID, sessionID, title)
				sessionLocateCache.set(c, sessionID, boundID, info)
				return c.buildSessionLocation(boundID, info, boundWorkspace), true
			}
		} else {
			boundScanned = true
			if loc, found := c.locateInProject(granular, boundID, sessionID, boundWorkspace); found {
				sessionLocateCache.set(c, sessionID, boundID, loc.Meta)
				return loc, true
			}
		}
	}

	// 快路径 2：有 SessionTitlePort 时，先 O(1) 校验上次定位缓存的 projectID，
	// 未命中再对各已知项目做 O(P) 单文件头探测；仅在跨项目重名（>1 命中）时
	// 才对命中的少量项目调 SessionsOf 比较 UpdatedAt。
	if hasTitlePort {
		if cached, hit := sessionLocateCache.get(c, sessionID); hit && (boundID == "" || cached.projectID != boundID) {
			if title, exists, err := titlePort.SessionTitle(cached.projectID, sessionID); err == nil && exists {
				info := cached.meta
				if info.ID == "" {
					info.ID = sessionID
				}
				if title != "" {
					info.Name = title
				}
				sessionLocateCache.set(c, sessionID, cached.projectID, info)
				return c.buildSessionLocation(cached.projectID, info, boundWorkspace), true
			}
			sessionLocateCache.delete(c, sessionID)
		}

		type titleMatch struct {
			projectID string
			title     string
		}
		var matches []titleMatch
		for _, projectID := range c.allProjectIDs() {
			if boundID != "" && projectID == boundID {
				continue
			}
			if title, exists, err := titlePort.SessionTitle(projectID, sessionID); err == nil && exists {
				matches = append(matches, titleMatch{projectID: projectID, title: title})
			}
		}
		if len(matches) == 1 {
			m := matches[0]
			info := c.locatedSessionInfo(m.projectID, sessionID, m.title)
			sessionLocateCache.set(c, sessionID, m.projectID, info)
			return c.buildSessionLocation(m.projectID, info, boundWorkspace), true
		}
		if len(matches) > 1 {
			var selected Location
			found := false
			for _, m := range matches {
				if loc, ok := c.locateInProject(granular, m.projectID, sessionID, boundWorkspace); ok {
					if !found || preferSessionLocation(loc, selected, boundID) {
						selected = loc
						found = true
					}
				}
			}
			if found {
				sessionLocateCache.set(c, sessionID, selected.WorkspaceID, selected.Meta)
				return selected, true
			}
		}
	}

	var selected Location
	found := false
	for _, projectID := range c.allProjectIDs() {
		if boundScanned && projectID == boundID {
			continue
		}
		if loc, ok := c.locateInProject(granular, projectID, sessionID, boundWorkspace); ok {
			if !found || preferSessionLocation(loc, selected, boundID) {
				selected = loc
				found = true
			}
		}
	}
	if found {
		sessionLocateCache.set(c, sessionID, selected.WorkspaceID, selected.Meta)
		return selected, true
	}
	sessionLocateCache.delete(c, sessionID)
	if boundWorkspace != nil {
		return Location{WorkspaceID: boundWorkspace.ID, Workspace: boundWorkspace, Meta: model.SessionInfo{ID: sessionID}}, true
	}
	return Location{Meta: model.SessionInfo{ID: sessionID}}, false
}

func (c *Coordinator) buildSessionLocation(projectID string, info model.SessionInfo, boundWorkspace *model.WorkspaceInfo) Location {
	// 键取自"数据实际所在的项目"（projectID 可能是 "" = 默认项目），
	// 与能不能取到该项目的展示元数据无关。
	location := Location{Meta: info, WorkspaceID: projectID}
	if boundWorkspace != nil && boundWorkspace.ID == projectID {
		location.Workspace = boundWorkspace
		return location
	}
	if projectID != "" && c.Core.Deps.Workspace != nil {
		if workspace, err := c.Core.Deps.Workspace.Get(projectID); err == nil {
			location.Workspace = &workspace
		}
	}
	return location
}

func (c *Coordinator) locatedSessionInfo(projectID, sessionID, title string) model.SessionInfo {
	if cached, ok := sessionLocateCache.get(c, sessionID); ok && cached.projectID == projectID {
		info := cached.meta
		if info.ID == "" {
			info.ID = sessionID
		}
		if title != "" {
			info.Name = title
		}
		return info
	}
	if info, ok := c.catalogSessionInfo(projectID, sessionID); ok {
		if title != "" {
			info.Name = title
		}
		return info
	}
	return model.SessionInfo{ID: sessionID, Name: title}
}

func (c *Coordinator) catalogSessionInfo(projectID, sessionID string) (model.SessionInfo, bool) {
	c.catalogMu.Lock()
	rows := c.catalogGrid[projectID]
	for _, info := range rows {
		if info.ID == sessionID {
			c.catalogMu.Unlock()
			return info, true
		}
	}
	c.catalogMu.Unlock()
	return model.SessionInfo{}, false
}

func (c *Coordinator) locateInProject(granular SessionGranularPort, projectID, sessionID string, boundWorkspace *model.WorkspaceInfo) (Location, bool) {
	boundID := WorkspaceID(boundWorkspace)
	var selected Location
	found := false
	for _, info := range granular.SessionsOf(projectID) {
		if info.ID != sessionID {
			continue
		}
		location := c.buildSessionLocation(projectID, info, boundWorkspace)
		if !found || preferSessionLocation(location, selected, boundID) {
			selected = location
			found = true
		}
	}
	return selected, found
}

func preferSessionLocation(candidate, current Location, boundWorkspaceID string) bool {
	if boundWorkspaceID != "" {
		if candidate.WorkspaceID == boundWorkspaceID && current.WorkspaceID != boundWorkspaceID {
			return true
		}
		if current.WorkspaceID == boundWorkspaceID && candidate.WorkspaceID != boundWorkspaceID {
			return false
		}
	}
	return candidate.Meta.UpdatedAt.After(current.Meta.UpdatedAt)
}

func preferSessionInfo(candidate, current model.SessionInfo) bool {
	return candidate.UpdatedAt.After(current.UpdatedAt)
}

// WorkspaceID 返回工作区指针的 ID（nil → ""）。
func WorkspaceID(workspace *model.WorkspaceInfo) string {
	if workspace == nil {
		return ""
	}
	return workspace.ID
}

// LoadSessionHistory 加载会话 provider 历史（scoped 端口优先；回退切换写
// 作用域后读回并恢复）。
func (c *Coordinator) LoadSessionHistory(location Location, sessionID string) ([]contract.EngineMessage, error) {
	if granular, ok := c.Core.Deps.Sessions.(SessionGranularPort); ok {
		return granular.LoadHistory(sessionID)
	}
	previous := c.Core.Deps.Sessions.Workspace()
	c.Core.Deps.Sessions.SetWorkspace(location.WorkspaceID)
	history, err := c.Core.Deps.Sessions.LoadHistory(sessionID)
	if err != nil {
		c.Core.Deps.Sessions.SetWorkspace(previous)
	}
	return history, err
}

// LoadSessionHistoryRange 按偏移量窗口加载历史（scoped 端口优先）。
func (c *Coordinator) LoadSessionHistoryRange(workspaceID, sessionID string, offset, limit int) ([]contract.EngineMessage, int, error) {
	if granular, ok := c.Core.Deps.Sessions.(SessionGranularPort); ok {
		return granular.LoadHistoryRange(sessionID, offset, limit)
	}
	return c.Core.Deps.Sessions.LoadHistoryRange(sessionID, offset, limit)
}
